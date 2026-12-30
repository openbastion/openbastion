package infrastructure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/workbench"
)

var ErrScreenAttachInvalid = errors.New("screen attach is unknown, expired, or already used")

// ScreenAttach holds one connection to the screen proxy. Neither the endpoint nor the proxy ticket
// may be serialized into a browser response.
type ScreenAttach struct {
	SessionID string
	UserID    string
	Protocol  string
	AttachID  string
	Endpoint  string
	Ticket    string
	ExpiresAt time.Time
}

// ErrAttachStoreUnavailable: the shared registry did not answer. It says nothing of the caller.
var ErrAttachStoreUnavailable = errors.New("attach registry unavailable")

// ScreenAttachStore keeps the two-step attachments of the screens, or of the workbenches (ADR-0201,
// ADR-0237). A Gateway alone keeps them in its memory; several share them in Redis (ADR-0241 §16).
// A refusal is ErrScreenAttachInvalid; anything else means the store did not answer.
type ScreenAttachStore interface {
	// EnsureSessionCookie returns the cookie of this user for this session: the same one until it
	// expires, at the latest deadline the Broker has given for the session.
	EnsureSessionCookie(ctx context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error)
	// HoldsCookie says whether this cookie was given for this session and still stands.
	HoldsCookie(ctx context.Context, cookie, sessionID string, now time.Time) (bool, error)
	// Register keeps a connection the Broker has just opened and returns its attach ID. A screen
	// replaces the session's connections nobody has attached yet; a workbench keeps them, up to its places.
	Register(ctx context.Context, a ScreenAttach) (string, error)
	// IssueAttachTicket exchanges a waiting connection for its one-use ticket, for the user who
	// opened it and holds the session's cookie. The connection is then known by its ticket alone.
	IssueAttachTicket(ctx context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, ScreenAttach, error)
	// Consume spends a ticket, once, and holds one of the session's places. A ticket presented with
	// another cookie or on another session's path is not spent: whoever learnt one half could
	// otherwise void it.
	Consume(ctx context.Context, cookie, ticket, sessionID string, now time.Time) (ScreenAttach, error)
	// Keep renews the place an attachment holds, every ScreenPlaceRenewal; ErrScreenAttachInvalid
	// when others have taken all the places meanwhile. Release gives it back.
	Keep(ctx context.Context, sessionID, attachID string) error
	Release(ctx context.Context, sessionID, attachID string) error
	// RevokeSession voids the cookies, the waiting connections and the tickets of a session the
	// Broker has ended. The proxy closes the attached stream itself, with its reason.
	RevokeSession(ctx context.Context, sessionID string) error
	// AllowUpgrade bounds the WebSocket upgrades to ten per user per minute.
	AllowUpgrade(ctx context.Context, userID string, now time.Time) (bool, error)
}

var _ ScreenAttachStore = (*ScreenAttachRegistry)(nil)

type screenCookie struct {
	SessionID, UserID string
	ExpiresAt         time.Time
}

const screenUpgradesPerMinute = 10

type upgradeWindow struct {
	startedAt time.Time
	count     int
}

// ScreenAttachRegistry applies the two-step attachment of ADR-0201 to the RDP and VNC screens: a
// cookie, stable for a user and a session, which never opens a stream by itself, then a one-use
// ticket per connection. A session has one place for a screen, several for a workbench (ADR-0237). The
// state is this process's: one Gateway only.
type ScreenAttachRegistry struct {
	places      int // connections of one session at once
	mu          sync.Mutex
	cookies     map[string]screenCookie        // opaque cookie -> who holds it, for which session
	connections map[string]ScreenAttach        // attach ID -> connection waiting for its ticket
	tickets     map[string]ScreenAttach        // attach ticket -> connection waiting for its WebSocket
	active      map[string]map[string]struct{} // session -> attach IDs holding a place
	upgrades    map[string]upgradeWindow
}

func NewScreenAttachRegistry() *ScreenAttachRegistry { return newAttachRegistry(1) }

// NewWorkbenchAttachRegistry gives a session the connections a database session may have.
func NewWorkbenchAttachRegistry() *ScreenAttachRegistry {
	return newAttachRegistry(workbench.MaxConnectionsPerSession)
}

func newAttachRegistry(places int) *ScreenAttachRegistry {
	return &ScreenAttachRegistry{
		places:  places,
		cookies: make(map[string]screenCookie), connections: make(map[string]ScreenAttach), tickets: make(map[string]ScreenAttach),
		active: make(map[string]map[string]struct{}), upgrades: make(map[string]upgradeWindow),
	}
}

func opaqueScreenToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("screen attach token generation failed")
	}
	return hex.EncodeToString(b), nil
}

func (r *ScreenAttachRegistry) EnsureSessionCookie(_ context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error) {
	now := time.Now()
	if sessionID == "" || userID == "" || !expires.After(now) {
		return "", time.Time{}, ErrScreenAttachInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	for token, c := range r.cookies {
		if c.SessionID == sessionID && c.UserID == userID {
			if expires.After(c.ExpiresAt) {
				c.ExpiresAt = expires
				r.cookies[token] = c
			}
			return token, c.ExpiresAt, nil
		}
	}
	token, err := opaqueScreenToken()
	if err != nil {
		return "", time.Time{}, err
	}
	r.cookies[token] = screenCookie{SessionID: sessionID, UserID: userID, ExpiresAt: expires}
	return token, expires, nil
}

func (r *ScreenAttachRegistry) HoldsCookie(_ context.Context, cookie, sessionID string, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cookieLocked(cookie, sessionID, now)
	return ok, nil
}

func (r *ScreenAttachRegistry) cookieLocked(cookie, sessionID string, now time.Time) (screenCookie, bool) {
	c, ok := r.cookies[cookie]
	return c, ok && cookie != "" && c.SessionID == sessionID && now.Before(c.ExpiresAt)
}

func (r *ScreenAttachRegistry) Register(_ context.Context, a ScreenAttach) (string, error) {
	if a.SessionID == "" || a.UserID == "" || a.Protocol == "" || a.Endpoint == "" || a.Ticket == "" || a.ExpiresAt.IsZero() {
		return "", ErrScreenAttachInvalid
	}
	id, err := opaqueScreenToken()
	if err != nil {
		return "", err
	}
	a.AttachID = id
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(time.Now())
	if r.places == 1 {
		r.dropPendingLocked(a.SessionID)
	}
	if len(r.active[a.SessionID])+r.pendingLocked(a.SessionID) >= r.places {
		return "", ErrScreenAttachInvalid
	}
	r.connections[id] = a
	return id, nil
}

func (r *ScreenAttachRegistry) IssueAttachTicket(_ context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, ScreenAttach, error) {
	ticket, err := opaqueScreenToken()
	if err != nil {
		return "", ScreenAttach{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cookieLocked(cookie, sessionID, now)
	if !ok || c.UserID != userID {
		return "", ScreenAttach{}, ErrScreenAttachInvalid
	}
	a, ok := r.connections[attachID]
	if !ok || a.SessionID != sessionID || a.UserID != userID || !now.Before(a.ExpiresAt) {
		return "", ScreenAttach{}, ErrScreenAttachInvalid
	}
	delete(r.connections, attachID)
	r.tickets[ticket] = a
	return ticket, a, nil
}

func (r *ScreenAttachRegistry) Consume(_ context.Context, cookie, ticket, sessionID string, now time.Time) (ScreenAttach, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cookieLocked(cookie, sessionID, now)
	if !ok {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	a, ok := r.tickets[ticket]
	if !ok || ticket == "" || a.SessionID != sessionID || a.UserID != c.UserID {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	delete(r.tickets, ticket)
	if !now.Before(a.ExpiresAt) {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	if len(r.active[sessionID]) >= r.places {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	if r.active[sessionID] == nil {
		r.active[sessionID] = make(map[string]struct{})
	}
	r.active[sessionID][a.AttachID] = struct{}{}
	return a, nil
}

func (r *ScreenAttachRegistry) RevokeSession(_ context.Context, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for token, c := range r.cookies {
		if c.SessionID == sessionID {
			delete(r.cookies, token)
		}
	}
	r.dropPendingLocked(sessionID)
	return nil
}

func (r *ScreenAttachRegistry) pendingLocked(sessionID string) (n int) {
	for _, a := range r.connections {
		if a.SessionID == sessionID {
			n++
		}
	}
	for _, a := range r.tickets {
		if a.SessionID == sessionID {
			n++
		}
	}
	return n
}

func (r *ScreenAttachRegistry) dropPendingLocked(sessionID string) {
	for id, a := range r.connections {
		if a.SessionID == sessionID {
			delete(r.connections, id)
		}
	}
	for ticket, a := range r.tickets {
		if a.SessionID == sessionID {
			delete(r.tickets, ticket)
		}
	}
}

func (r *ScreenAttachRegistry) AllowUpgrade(_ context.Context, userID string, now time.Time) (bool, error) {
	if userID == "" {
		return false, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	w := r.upgrades[userID]
	if w.startedAt.IsZero() || now.Before(w.startedAt) || now.Sub(w.startedAt) >= time.Minute {
		w = upgradeWindow{startedAt: now}
	}
	if w.count >= screenUpgradesPerMinute {
		r.upgrades[userID] = w
		return false, nil
	}
	w.count++
	r.upgrades[userID] = w
	return true, nil
}

// Keep has nothing to renew here: a place in this process's memory dies with the process.
func (r *ScreenAttachRegistry) Keep(context.Context, string, string) error { return nil }

func (r *ScreenAttachRegistry) Release(_ context.Context, sessionID, attachID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active[sessionID], attachID)
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
	}
	return nil
}

func (r *ScreenAttachRegistry) pruneLocked(now time.Time) {
	for token, c := range r.cookies {
		if !now.Before(c.ExpiresAt) {
			delete(r.cookies, token)
		}
	}
	for id, a := range r.connections {
		if !now.Before(a.ExpiresAt) {
			delete(r.connections, id)
		}
	}
	for ticket, a := range r.tickets {
		if !now.Before(a.ExpiresAt) {
			delete(r.tickets, ticket)
		}
	}
	for user, window := range r.upgrades {
		if now.Before(window.startedAt) || now.Sub(window.startedAt) >= time.Minute {
			delete(r.upgrades, user)
		}
	}
}

type ScreenWebSocketDialer struct{ Runtime *mtls.Runtime }

func (d *ScreenWebSocketDialer) Dial(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrScreenAttachInvalid
	}
	proxy, err := d.Runtime.UpstreamAt(mtls.RDPVNCProxy, endpoint)
	if err != nil {
		return nil, ErrScreenAttachInvalid
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, proxy.BaseURL+"/internal/v1/screen", &websocket.DialOptions{HTTPClient: proxy.Client, HTTPHeader: headers, Subprotocols: []string{"openbastion.screen.v1"}})
	if err != nil {
		return nil, fmt.Errorf("screen proxy attach failed")
	}
	conn.SetReadLimit((4 << 20) + 4096)
	return conn, nil
}

// WorkbenchDialer opens the private channel of a Database Proxy (ADR-0237).
type WorkbenchDialer struct{ Runtime *mtls.Runtime }

func (d *WorkbenchDialer) Dial(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrScreenAttachInvalid
	}
	proxy, err := d.Runtime.UpstreamAt(mtls.DatabaseProxy, endpoint)
	if err != nil {
		return nil, ErrScreenAttachInvalid
	}
	conn, _, err := websocket.Dial(ctx, proxy.BaseURL+"/internal/v1/workbench", &websocket.DialOptions{HTTPClient: proxy.Client,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}}, Subprotocols: []string{workbench.ProxySubprotocol}})
	if err != nil {
		return nil, fmt.Errorf("database proxy attach failed")
	}
	if conn.Subprotocol() != workbench.ProxySubprotocol {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("database proxy attach failed")
	}
	conn.SetReadLimit(workbench.MaxResponseBytes)
	return conn, nil
}

// DialTakeover opens the ticketed administrator input channel on the existing RDP/VNC proxy.
// The proxy ticket remains server-side and is sent only in the mTLS WebSocket Authorization header.
func (d *ScreenWebSocketDialer) DialTakeover(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrScreenAttachInvalid
	}
	proxy, err := d.Runtime.UpstreamAt(mtls.RDPVNCProxy, endpoint)
	if err != nil {
		return nil, ErrScreenAttachInvalid
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, proxy.BaseURL+"/internal/v1/takeover-screen", &websocket.DialOptions{HTTPClient: proxy.Client, HTTPHeader: headers, Subprotocols: []string{"openbastion.screen.v1"}})
	if err != nil {
		return nil, fmt.Errorf("takeover screen proxy attach failed")
	}
	conn.SetReadLimit((4 << 20) + 4096)
	return conn, nil
}

// DialShadow opens only the internal read-only observer route. The proxy capability remains
// in the Gateway process and is never placed in a browser-visible URL or message.
func (d *ScreenWebSocketDialer) DialShadow(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrScreenAttachInvalid
	}
	proxy, err := d.Runtime.UpstreamAt(mtls.RDPVNCProxy, endpoint)
	if err != nil {
		return nil, ErrScreenAttachInvalid
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, proxy.BaseURL+"/internal/v1/shadow-screen", &websocket.DialOptions{HTTPClient: proxy.Client, HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		return nil, fmt.Errorf("Shadow screen proxy attach failed")
	}
	conn.SetReadLimit((4 << 20) + 4096)
	return conn, nil
}
