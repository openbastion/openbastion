package interfaces_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

type allowAuthz struct{}

func (allowAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return true, "", nil
}

type okVault struct{}

func (okVault) AuthorizeScope(context.Context, application.ScopeRequest) (string, time.Time, error) {
	return "scope", time.Now().Add(time.Minute), nil
}

type quietAudit struct{}

func (quietAudit) EmitEvent(context.Context, string, string, string, string, bool) error { return nil }
func (quietAudit) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return nil
}

type approvalAuditEvent struct {
	action  string
	success bool
	details map[string]string
}

type approvalAudit struct{ events []approvalAuditEvent }

func (a *approvalAudit) EmitEvent(_ context.Context, _, action, _, _ string, success bool) error {
	a.events = append(a.events, approvalAuditEvent{action: action, success: success})
	return nil
}

func (a *approvalAudit) EmitEventWithDetails(_ context.Context, _, action, _, _ string, details map[string]string, success bool) error {
	a.events = append(a.events, approvalAuditEvent{action: action, success: success, details: details})
	return nil
}

type browserSFTPAccount struct{ policy domain.BrowserSFTPPolicy }

func (browserSFTPAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "ssh", nil
}
func (browserSFTPAccount) GetScreenProfile(context.Context, string) (*domain.ScreenProfile, error) {
	return nil, nil
}
func (a browserSFTPAccount) GetBrowserSFTPPolicy(context.Context, string) (domain.BrowserSFTPPolicy, error) {
	return a.policy, nil
}
func (browserSFTPAccount) GetDatabaseIdentity(context.Context, string) (string, string, error) {
	return "", "", nil
}
func (browserSFTPAccount) GetCommandPolicy(context.Context, string) (cmdpolicy.Policy, error) {
	return cmdpolicy.Policy{}, nil
}
func (browserSFTPAccount) GetSSHTunnelPolicy(context.Context, string) (sshtunnel.Policy, error) {
	return sshtunnel.Policy{}, nil
}
func (browserSFTPAccount) GetAccount(context.Context, string) (string, string, string, error) {
	return "10.0.0.5:22", "root", "", nil
}

type browserSFTPProxy struct{ policy domain.BrowserSFTPPolicy }

func (p *browserSFTPProxy) InjectVaultSecret(context.Context, string, string, string, string) error {
	return nil
}
func (p *browserSFTPProxy) EstablishSession(context.Context, string, string, string, string, string, time.Duration, bool, domain.ClipboardRights, domain.ScreenChoice) (string, string, error) {
	return "", "", errors.New("native path should not be used")
}
func (p *browserSFTPProxy) EstablishSessionWithBrowserSFTPPolicy(_ context.Context, _, _, _, _, _ string, _ time.Duration, _ bool, _ domain.ClipboardRights, _ domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error) {
	p.policy = policy
	return "ssh-proxy:2222", "opaque-ticket", nil
}
func (p *browserSFTPProxy) SupportsSSHTunnelPolicy(string) bool { return true }
func (p *browserSFTPProxy) EstablishSessionWithSSHTunnelPolicy(_ context.Context, _, _, _, _, _ string, _ time.Duration, _ bool, _ domain.ClipboardRights, _ domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, _, _ string, _ bool, _ sshtunnel.Policy, _ cmdpolicy.Policy, _ string) (string, string, error) {
	p.policy = browserSFTP
	return "ssh-proxy:2222", "opaque-ticket", nil
}
func (p *browserSFTPProxy) RevokeSession(context.Context, string, string, time.Duration) error {
	return nil
}

type oneAccount struct{}

func (oneAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "ssh", nil
}

func (oneAccount) GetScreenProfile(context.Context, string) (*domain.ScreenProfile, error) {
	return nil, nil
}
func (oneAccount) GetBrowserSFTPPolicy(context.Context, string) (domain.BrowserSFTPPolicy, error) {
	return domain.BrowserSFTPPolicy{}, nil
}
func (oneAccount) GetDatabaseIdentity(context.Context, string) (string, string, error) {
	return "", "", nil
}
func (oneAccount) GetCommandPolicy(context.Context, string) (cmdpolicy.Policy, error) {
	return cmdpolicy.Policy{}, nil
}
func (oneAccount) GetSSHTunnelPolicy(context.Context, string) (sshtunnel.Policy, error) {
	return sshtunnel.Policy{}, nil
}

func (oneAccount) GetAccount(context.Context, string) (string, string, string, error) {
	return "10.0.0.5:22", "root", "", nil
}

type failingProxy struct{ err error }

func (f failingProxy) InjectVaultSecret(context.Context, string, string, string, string) error {
	return f.err
}

func (p failingProxy) EstablishSession(context.Context, string, string, string, string, string, time.Duration, bool, domain.ClipboardRights, domain.ScreenChoice) (string, string, error) {
	return "", "", p.err
}
func (p failingProxy) SupportsSSHTunnelPolicy(string) bool { return true }
func (p failingProxy) EstablishSessionWithSSHTunnelPolicy(context.Context, string, string, string, string, string, time.Duration, bool, domain.ClipboardRights, domain.ScreenChoice, domain.BrowserSFTPPolicy, string, string, bool, sshtunnel.Policy, cmdpolicy.Policy, string) (string, string, error) {
	return "", "", p.err
}

// RevokeSession succeeds: the proxy of these tests has nothing open.
func (p failingProxy) RevokeSession(context.Context, string, string, time.Duration) error { return nil }

func connect(t *testing.T, proxyErr error) *httptest.ResponseRecorder {
	t.Helper()
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{err: proxyErr}, everyoneActive{})
	sess, err := svc.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", "ssh", "incident", "", 60)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(`{"callerId":"alice"}`)))
	return rec
}

// "I cannot connect because nothing could record me" is a 503 the operator can
// act on (try again shortly) — not the 409 that means the session itself is in
// the wrong state.
func TestConnect_ARecordingRefusalIsA503NotA409(t *testing.T) {
	rec := connect(t, fmt.Errorf("%w: establish-session refused by the proxy", domain.ErrRecordingUnavailable))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "recording unavailable") {
		t.Fatalf("the operator is not told why: %q", rec.Body.String())
	}
}

// A dependency that fails is not a state of the session (ADR-0042): 503, and its own text —
// which can name an address — never reaches the client. (This was a 409 with the cause until
// ADR-0042; docs/api/rest/openapi.yaml keeps 409 for a session that cannot be connected in its state.)
func TestConnect_AFailingDependencyIsA503_WithoutItsCause(t *testing.T) {
	rec := connect(t, fmt.Errorf("establish-session: Post \"https://10.9.8.7:8085/internal\": dial tcp 10.9.8.7:8085: connection refused"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "10.9.8.7") || strings.Contains(rec.Body.String(), "dial tcp") {
		t.Fatalf("the cause reached the client: %q", rec.Body.String())
	}
}

// pinlessVault refuses every scope as the Vault does for an account with no pinned host key.
type pinlessVault struct{}

func (pinlessVault) AuthorizeScope(context.Context, application.ScopeRequest) (string, time.Time, error) {
	return "", time.Time{}, fmt.Errorf("authorize-scope: %w", domain.ErrAccountNotPinned)
}

// The Vault's reason reaches the operator as what to do (ADR-0042, ADR-0039).
func TestConnect_AnUnpinnedAccountIsA409_ThatSaysWhatToDo(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, pinlessVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{})
	sess, err := svc.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", "ssh", "incident", "", 60)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(`{"callerId":"alice"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no pinned host key") || !strings.Contains(rec.Body.String(), "host-key") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestConnect_UnknownSessionIs404_AndAStateIs409(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{})
	srv := interfaces.NewHTTPServer(svc).Routes()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/session_nope/connect", strings.NewReader(`{"callerId":"alice"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session: %d", rec.Code)
	}
	sess, _ := svc.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", "ssh", "incident", "", 60)
	if _, err := svc.TerminateSession(context.Background(), sess.ID, "alice", []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(`{"callerId":"alice"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cannot connect a session in status") {
		t.Fatalf("a terminated session: %d %q", rec.Code, rec.Body.String())
	}
}

// failingAudit cannot write.
type failingAudit struct{}

func (failingAudit) EmitEvent(context.Context, string, string, string, string, bool) error {
	return fmt.Errorf("emit-event: dial tcp 10.9.8.5:8082: connection refused")
}
func (failingAudit) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return fmt.Errorf("emit-event: dial tcp 10.9.8.5:8082: connection refused")
}

// POST /sessions with a dependency down is the 503 docs/api/rest/openapi.yaml promises, without the cause; a refusal
// stays a 403 (ADR-0042).
func TestCreateSession_ADependencyDownIsA503_WithoutItsCause(t *testing.T) {
	for name, svc := range map[string]*application.SessionBrokerService{
		"authorization down": application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), downAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{}),
		"audit down":         application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, failingAudit{}, oneAccount{}, failingProxy{}, everyoneActive{}),
	} {
		rec := postSession(t, svc, `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"incident","durationMinutes":60}`)
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.") || strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
	}
	// Counter-proof: a refusal is a 403 that says why.
	rec := postSession(t, application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), denyAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{}),
		`{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"incident","durationMinutes":60}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access denied") {
		t.Fatalf("a refusal: %d %q", rec.Code, rec.Body.String())
	}
}

type denyAuthz struct{}

func (denyAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "no policy grants it", nil
}

// -- break-glass over HTTP (ADR-0009) --------------------------------------------

func postSession(t *testing.T, svc *application.SessionBrokerService, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions", strings.NewReader(body)))
	return rec
}

func newBreakGlassService(maxMinutes int) *application.SessionBrokerService {
	return application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{}).WithBreakGlass(maxMinutes).WithoutBreakGlassApproval() // ADR-0009 tests: approval has its own
}

const bgBody = `{"requestedBy":"oncall","actorRoles":["sre"],"targetAccountId":"acc1","protocol":"ssh","justification":"recorder down, P1 incident","durationMinutes":15%s}`

func TestPostSessions_BreakGlassIsAskedForByName(t *testing.T) {
	svc := newBreakGlassService(30)

	rec := postSession(t, svc, fmt.Sprintf(bgBody, `,"breakGlass":true`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	var got struct {
		BreakGlass bool `json:"breakGlass"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.BreakGlass {
		t.Fatalf("the response does not say the session is break-glass: %v %q", err, rec.Body.String())
	}

	// The same request without the member is an ordinary session, whatever the
	// platform allows: break-glass is requested, never assumed.
	rec = postSession(t, svc, fmt.Sprintf(bgBody, ``))
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	got.BreakGlass = true
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.BreakGlass {
		t.Fatalf("an ordinary session came back marked break-glass: %q", rec.Body.String())
	}
}

func TestPostSessions_ARefusedBreakGlassRequestIsAForbidden(t *testing.T) {
	rec := postSession(t, newBreakGlassService(0), fmt.Sprintf(bgBody, `,"breakGlass":true`)) // not enabled
	if rec.Code != http.StatusForbidden {
		t.Fatalf("got %d, want 403: %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "break-glass") {
		t.Fatalf("the refusal does not say what was refused: %q", rec.Body.String())
	}
}

// checkedAccount answers CheckAccount with err.
type checkedAccount struct {
	oneAccount
	err error
}

func (c checkedAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "ssh", c.err
}

// ADR-0043 over HTTP: POST /sessions says an unknown account (404) and an unpinned one (409);
// a Vault that cannot be asked is a 503 that names nothing of it.
func TestCreateSession_TheAccountIsCheckedFirst_OverHTTP(t *testing.T) {
	body := `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"incident","durationMinutes":60}`
	for name, c := range map[string]struct {
		err    error
		status int
		says   string
	}{
		"unknown":                   {domain.ErrAccountNotFound, http.StatusNotFound, "privileged account not found"},
		"unpinned SSH":              {domain.ErrAccountNotPinned, http.StatusConflict, "no pinned host key"},
		"a creator of accounts":     {domain.ErrAccountCreator, http.StatusConflict, "no session opens with it"},
		"unpinned graphical target": {domain.ErrAccountTLSNotPinned, http.StatusConflict, "no pinned TLS certificate"},
		"Vault down":                {fmt.Errorf("Get \"http://10.9.8.4:8081/vault/v1/accounts/acc1\": %s", leak), http.StatusServiceUnavailable, "try again shortly"},
	} {
		svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, checkedAccount{err: c.err}, failingProxy{}, everyoneActive{})
		rec := postSession(t, svc, body)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) || strings.Contains(rec.Body.String(), "10.9.8.") {
			t.Fatalf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
	}
}

// ADR-0043: the Authorization Service unreachable while a break-glass is asked is a 503 that
// names nothing of it (it was a 403 with its address).
func TestCreateBreakGlass_AuthorizationDownIsA503_ThatNamesNothing(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), breakGlassDownAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{}).WithBreakGlass(60)
	rec := postSession(t, svc, `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"the database is down, incident 42","durationMinutes":30,"breakGlass":true}`)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.") || strings.Contains(rec.Body.String(), "dial tcp") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

// breakGlassDownAuthz allows sessions, and cannot be reached for a break-glass decision.
type breakGlassDownAuthz struct{}

func (breakGlassDownAuthz) CheckAccess(_ context.Context, _ []string, resource, _ string) (bool, string, error) {
	if strings.HasPrefix(resource, "breakglass:") {
		return false, "", errors.New(leak)
	}
	return true, "", nil
}

// gatedAccount is an account that requires approval (ADR-0067).
type gatedAccount struct{ oneAccount }

func (gatedAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return true, "ssh", nil
}

// ADR-0067 over HTTP: on an account that requires approval, a request without a ticket, or
// with one out of format, is a 400 that says so; with one, it is a 201 pending_approval that
// carries the ticket back.
func TestCreateSession_AnAccountThatRequiresApproval_TakesATicket_OverHTTP(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, gatedAccount{}, failingProxy{}, everyoneActive{}).WithWorkflowApprovalClient(newTestWorkflow())
	base := `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"patch","durationMinutes":45`
	for _, body := range []string{base + `}`, base + `,"ticket":"INC 1; drop"}`} {
		rec := postSession(t, svc, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "ticket in the declared format") {
			t.Fatalf("%s: %d %q", body, rec.Code, rec.Body.String())
		}
	}

	rec := postSession(t, svc, base+`,"ticket":"CHG0001234"}`)
	var got struct {
		Status           string `json:"status"`
		ApprovalRequired bool   `json:"approvalRequired"`
		Ticket           string `json:"ticket"`
	}
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		got.Status != "pending_approval" || !got.ApprovalRequired || got.Ticket != "CHG0001234" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestCreateSession_NonStringTicketIsAuditedAsARefusal(t *testing.T) {
	audit := &approvalAudit{}
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, audit, gatedAccount{}, failingProxy{}, everyoneActive{}).WithWorkflowApprovalClient(newTestWorkflow())
	body := `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"patch","durationMinutes":45,"ticket":42}`
	rec := postSession(t, svc, body)
	if rec.Code != http.StatusBadRequest || len(audit.events) != 1 {
		t.Fatalf("%d %q; audit events: %+v", rec.Code, rec.Body.String(), audit.events)
	}
	if got := audit.events[0]; got.action != "session.approval_requested" || got.success || len(got.details) != 0 {
		t.Fatalf("malformed ticket audit = %+v", got)
	}
}

// vncAccount is a graphical account, pinned: only break-glass keeps it from a session.
type vncAccount struct{}

func (vncAccount) GetScreenProfile(context.Context, string) (*domain.ScreenProfile, error) {
	return nil, nil
}
func (vncAccount) GetBrowserSFTPPolicy(context.Context, string) (domain.BrowserSFTPPolicy, error) {
	return domain.BrowserSFTPPolicy{}, nil
}
func (vncAccount) GetDatabaseIdentity(context.Context, string) (string, string, error) {
	return "", "", nil
}
func (vncAccount) GetCommandPolicy(context.Context, string) (cmdpolicy.Policy, error) {
	return cmdpolicy.Policy{}, nil
}
func (vncAccount) GetSSHTunnelPolicy(context.Context, string) (sshtunnel.Policy, error) {
	return sshtunnel.Policy{}, nil
}

func (vncAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "vnc", nil
}

func (vncAccount) GetAccount(context.Context, string) (string, string, string, error) {
	return "10.0.0.6:5900", "operator", "", nil
}

// A break-glass request on a screen is a 409 that says why (ADR-0071 §8): its recording cannot be
// waived, whatever the platform's break-glass settings.
func TestCreateSession_ABreakGlassOnAScreenIsA409(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, pinlessVault{}, quietAudit{}, vncAccount{}, failingProxy{}, everyoneActive{}).WithBreakGlass(60)
	rec := httptest.NewRecorder()
	body := `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"vnc","justification":"incident 42","durationMinutes":30,"breakGlass":true}`
	interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions", strings.NewReader(body)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "recording cannot be waived") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}

func TestConnectWebSFTPRequiresAccountPolicyAndReturnsGrantedDirections(t *testing.T) {
	for _, tc := range []struct {
		name       string
		policy     domain.BrowserSFTPPolicy
		wantStatus int
	}{
		{name: "default deny", policy: domain.BrowserSFTPPolicy{}, wantStatus: http.StatusConflict},
		{name: "upload only", policy: domain.BrowserSFTPPolicy{UploadEnabled: true}, wantStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := &browserSFTPProxy{}
			svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, browserSFTPAccount{policy: tc.policy}, proxy, everyoneActive{})
			sess, err := svc.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", "ssh", "incident", "", 60)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(`{"callerId":"alice","transport":"web_sftp"}`))
			interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, request)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if tc.wantStatus == http.StatusOK {
				var response struct {
					BrowserSFTPPolicy domain.BrowserSFTPPolicy `json:"browserSftpPolicy"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if response.BrowserSFTPPolicy != tc.policy || proxy.policy != tc.policy {
					t.Fatalf("response policy=%+v proxy policy=%+v", response.BrowserSFTPPolicy, proxy.policy)
				}
			}
		})
	}
}

func (a allowAuthz) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}

func (a denyAuthz) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}

func (a breakGlassDownAuthz) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}

// databaseAccount is a PostgreSQL account, and nativeProxy the proxy that takes native clients of it.
type databaseAccount struct{ vncAccount }

func (databaseAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "postgresql", nil
}
func (databaseAccount) GetDatabaseIdentity(context.Context, string) (string, string, error) {
	return "app", "shop", nil
}

type nativeProxy struct {
	failingProxy
	err error
}

func (p nativeProxy) EstablishNativeDatabaseSession(context.Context, string, string, string, string, string, time.Duration) (string, string, time.Time, error) {
	return "bastion.example.org:5433", "native-ticket", time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), p.err
}

func TestConnectNative_ADatabaseSaysWhoToConnectAs(t *testing.T) {
	connect := func(proxyErr error, body string) *httptest.ResponseRecorder {
		svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, databaseAccount{}, nativeProxy{err: proxyErr}, everyoneActive{})
		sess, err := svc.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", "postgresql", "incident", "", 60)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(body)))
		return rec
	}
	rec := connect(nil, `{"callerId":"alice","transport":"native"}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"proxyEndpoint":"bastion.example.org:5433","ticket":"native-ticket","protocol":"postgresql","expiresAt":"2030-01-02T03:04:05Z","databaseUser":"app","databaseName":"shop"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := connect(domain.ErrNativeClientsDisabled, `{"callerId":"alice","transport":"native"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "native database clients") {
		t.Errorf("not served: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"callerId":"alice"}`, `{"callerId":"alice","transport":"native","screen":{"colorDepth":32}}`} {
		if rec := connect(nil, body); rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "native-ticket") {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

type podAccount struct{ vncAccount }

func (podAccount) CheckAccount(context.Context, string) (bool, string, error) {
	return false, "kubernetes", nil
}

type podProxy struct {
	failingProxy
	err error
}

func (p podProxy) EstablishVaultTargetSession(context.Context, string, string, string, string, string, time.Duration, domain.AccountCommands) (string, string, error) {
	return "kubernetes-proxy:8093", "pod-ticket", p.err
}

// ADR-0238 §1: a shell in a pod opens in the web terminal, at the internal address of the proxy.
func TestConnect_AShellInAPodOpensInTheWebTerminalOnly(t *testing.T) {
	connect := func(proxyErr error, body string) *httptest.ResponseRecorder {
		svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, podAccount{}, podProxy{err: proxyErr}, everyoneActive{})
		sess, err := svc.CreateSession(context.Background(), "alice", []string{"ops"}, "acc1", "kubernetes", "incident", "", 60)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sess.ID+"/connect", strings.NewReader(body)))
		return rec
	}
	const terminal = `{"callerId":"alice","transport":"web_terminal"}`
	rec := connect(nil, terminal)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), `{"proxyEndpoint":"kubernetes-proxy:8093","proxyControlEndpoint":"kubernetes-proxy:8093","ticket":"pod-ticket","protocol":"kubernetes",`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := connect(domain.ErrKubernetesDisabled, terminal); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not enabled") {
		t.Errorf("turned off: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"callerId":"alice"}`, `{"callerId":"alice","transport":"native"}`, `{"callerId":"alice","transport":"workbench"}`, `{"callerId":"bob","transport":"web_terminal"}`} {
		if rec := connect(nil, body); rec.Code != http.StatusConflict && rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "pod-ticket") {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}
