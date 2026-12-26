package infrastructure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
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

type screenCookie struct {
	SessionID, UserID string
	ExpiresAt         time.Time
}

type upgradeWindow struct {
	startedAt time.Time
	count     int
}

// ScreenAttachRegistry applies the two-step attachment of ADR-0201 to the RDP and VNC screens: a
// cookie, stable for a user and a session, which never opens a stream by itself, then a one-use
// ticket per connection. At most one screen is attached to a session. The state is this process's.
type ScreenAttachRegistry struct {
	mu             sync.Mutex
	cookies        map[string]screenCookie // opaque cookie -> who holds it, for which session
	connections    map[string]ScreenAttach // attach ID -> connection waiting for its ticket
	tickets        map[string]ScreenAttach // attach ticket -> connection waiting for its WebSocket
	activeSessions map[string]string
	upgrades       map[string]upgradeWindow
}

func NewScreenAttachRegistry() *ScreenAttachRegistry {
	return &ScreenAttachRegistry{
		cookies: make(map[string]screenCookie), connections: make(map[string]ScreenAttach), tickets: make(map[string]ScreenAttach),
		activeSessions: make(map[string]string), upgrades: make(map[string]upgradeWindow),
	}
}

func opaqueScreenToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("screen attach token generation failed")
	}
	return hex.EncodeToString(b), nil
}

// EnsureSessionCookie returns the cookie of this user for this session: the same one until it
// expires, at the latest deadline the Broker has given for the session.
func (r *ScreenAttachRegistry) EnsureSessionCookie(sessionID, userID string, expires time.Time) (string, time.Time, error) {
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

// HoldsCookie says whether this cookie was given for this session and still stands.
func (r *ScreenAttachRegistry) HoldsCookie(cookie, sessionID string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cookieLocked(cookie, sessionID, now)
	return ok
}

func (r *ScreenAttachRegistry) cookieLocked(cookie, sessionID string, now time.Time) (screenCookie, bool) {
	c, ok := r.cookies[cookie]
	return c, ok && cookie != "" && c.SessionID == sessionID && now.Before(c.ExpiresAt)
}

// Register keeps a connection the Broker has just opened and returns its attach ID. It replaces the
// session's connections nobody has attached yet.
func (r *ScreenAttachRegistry) Register(a ScreenAttach) (string, error) {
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
	if _, active := r.activeSessions[a.SessionID]; active {
		return "", ErrScreenAttachInvalid
	}
	r.dropPendingLocked(a.SessionID)
	r.connections[id] = a
	return id, nil
}

// IssueAttachTicket exchanges a waiting connection for its one-use ticket, for the user who opened
// it and holds the session's cookie. The connection is then known by its ticket alone.
func (r *ScreenAttachRegistry) IssueAttachTicket(cookie, sessionID, userID, attachID string, now time.Time) (string, ScreenAttach, error) {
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

// Consume spends a ticket, once, and holds the session's only place. A ticket presented with
// another cookie or on another session's path is not spent: whoever learnt one half could
// otherwise void it.
func (r *ScreenAttachRegistry) Consume(cookie, ticket, sessionID string, now time.Time) (ScreenAttach, error) {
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
	if _, active := r.activeSessions[sessionID]; active {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	r.activeSessions[sessionID] = a.UserID
	return a, nil
}

// RevokeSession voids the cookies, the waiting connections and the tickets of a session the Broker
// has ended. The proxy closes the attached screen itself, with its reason.
func (r *ScreenAttachRegistry) RevokeSession(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for token, c := range r.cookies {
		if c.SessionID == sessionID {
			delete(r.cookies, token)
		}
	}
	r.dropPendingLocked(sessionID)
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

// AllowUpgrade bounds successful screen WebSocket upgrades to ten per user per minute.
func (r *ScreenAttachRegistry) AllowUpgrade(userID string, now time.Time) bool {
	if userID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	w := r.upgrades[userID]
	if w.startedAt.IsZero() || now.Before(w.startedAt) || now.Sub(w.startedAt) >= time.Minute {
		w = upgradeWindow{startedAt: now}
	}
	if w.count >= 10 {
		r.upgrades[userID] = w
		return false
	}
	w.count++
	r.upgrades[userID] = w
	return true
}

func (r *ScreenAttachRegistry) ReleaseSession(sessionID string) {
	r.mu.Lock()
	delete(r.activeSessions, sessionID)
	r.mu.Unlock()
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
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" || strings.ContainsAny(endpoint, "/?#@") {
		return nil, ErrScreenAttachInvalid
	}
	scheme := "https"
	if !d.Runtime.Enabled() {
		scheme = "http"
	}
	base := scheme + "://" + endpoint
	u, err := url.Parse(base)
	if err != nil || u.Host != endpoint {
		return nil, ErrScreenAttachInvalid
	}
	client, err := d.Runtime.Client(mtls.Peer{URL: base, Service: mtls.RDPVNCProxy})
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, base+"/internal/v1/screen", &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers, Subprotocols: []string{"openbastion.screen.v1"}})
	if err != nil {
		return nil, fmt.Errorf("screen proxy attach failed")
	}
	conn.SetReadLimit((4 << 20) + 4096)
	return conn, nil
}

// DialTakeover opens the ticketed administrator input channel on the existing RDP/VNC proxy.
// The proxy ticket remains server-side and is sent only in the mTLS WebSocket Authorization header.
func (d *ScreenWebSocketDialer) DialTakeover(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrScreenAttachInvalid
	}
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" || strings.ContainsAny(endpoint, "/?#@") {
		return nil, ErrScreenAttachInvalid
	}
	scheme := "https"
	if !d.Runtime.Enabled() {
		scheme = "http"
	}
	base := scheme + "://" + endpoint
	u, err := url.Parse(base)
	if err != nil || u.Host != endpoint {
		return nil, ErrScreenAttachInvalid
	}
	client, err := d.Runtime.Client(mtls.Peer{URL: base, Service: mtls.RDPVNCProxy})
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, base+"/internal/v1/takeover-screen", &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers, Subprotocols: []string{"openbastion.screen.v1"}})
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
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" || strings.ContainsAny(endpoint, "/?#@") {
		return nil, ErrScreenAttachInvalid
	}
	scheme := "https"
	if !d.Runtime.Enabled() {
		scheme = "http"
	}
	base := scheme + "://" + endpoint
	if u, err := url.Parse(base); err != nil || u.Host != endpoint {
		return nil, ErrScreenAttachInvalid
	}
	client, err := d.Runtime.Client(mtls.Peer{URL: base, Service: mtls.RDPVNCProxy})
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, base+"/internal/v1/shadow-screen", &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		return nil, fmt.Errorf("Shadow screen proxy attach failed")
	}
	conn.SetReadLimit((4 << 20) + 4096)
	return conn, nil
}
