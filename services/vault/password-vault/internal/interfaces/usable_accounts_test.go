package interfaces_test

// GET /vault/v1/usable-accounts (ADR-0161).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

// rolesAuthz allows session:create for the role "dba" alone, or fails.
type rolesAuthz struct{ fail bool }

func (rolesAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "", nil
}

func (a rolesAuthz) AllowedExact(_ context.Context, _ *accesscontext.Facts, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	if a.fail {
		return nil, nil, errors.New("dial tcp 10.9.8.3:8083: connection refused")
	}
	out := make([]bool, len(resources))
	for i := range resources {
		out[i] = action == "session:create" && len(roles) == 1 && roles[0] == "dba"
	}
	return out, nil, nil
}

func usableServer(t *testing.T, authz application.AuthorizationClient) http.Handler {
	t.Helper()
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewInMemoryStore()
	if err := store.Create(context.Background(), &domain.PrivilegedAccount{ID: "acc_db", Name: "db", Username: "postgres", TargetHost: "10.1.2.3:22",
		Protocol: "ssh", RotationPolicy: domain.RotationManual, HostKey: "ssh-ed25519 AAAA"}); err != nil {
		t.Fatal(err)
	}
	return interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, authz)).Routes()
}

func getUsable(h http.Handler, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/vault/v1/usable-accounts"+query, nil))
	return rec
}

func TestUsableAccountsRoute_TheCatalogueAndNothingElse(t *testing.T) {
	h := usableServer(t, rolesAuthz{})
	rec := getUsable(h, "?actorRoles=dba")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"accounts":[{"id":"acc_db","name":"db","protocol":"ssh","approvalRequired":false}],"truncated":false}` {
		t.Fatalf("body %s", got)
	}
	for _, leak := range []string{"10.1.2.3", "postgres", "ssh-ed25519", "hostKey", "targetHost", "username"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("the catalogue carries %q: %s", leak, rec.Body)
		}
	}
	var other struct{ Accounts []any }
	_ = json.Unmarshal(getUsable(h, "?actorRoles=auditor").Body.Bytes(), &other)
	if len(other.Accounts) != 0 {
		t.Fatalf("another role sees %v", other.Accounts)
	}
}

func TestUsableAccountsRoute_RefusesWhatItDoesNotTake_AndFailsClosed(t *testing.T) {
	h := usableServer(t, rolesAuthz{})
	for _, q := range []string{"?actorRoles=dba&requestedBy=u1", "?actorRoles=dba&actorRoles=admin", "?page=2"} {
		if rec := getUsable(h, q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, rec.Code)
		}
	}
	rec := getUsable(usableServer(t, rolesAuthz{fail: true}), "?actorRoles=dba")
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.3") || strings.Contains(rec.Body.String(), "acc_db") {
		t.Fatalf("Authorization down: %d %s, want 503 without the cause or a partial list", rec.Code, rec.Body)
	}
	if rec := httptest.NewRecorder(); true {
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/vault/v1/usable-accounts", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST: %d", rec.Code)
		}
	}
}

type awayAuthz struct{ rolesAuthz }

func (awayAuthz) AllowedExact(_ context.Context, known *accesscontext.Facts, _ []string, _ string, resources []string) ([]bool, [][]string, error) {
	if known != nil && known.SourceAddress == netip.MustParseAddr("10.0.0.7") {
		return []bool{true}, nil, nil
	}
	return []bool{false}, [][]string{{"network"}}, nil
}

// ADR-0236: the Gateway's header says whence the request comes; the query never does.
func TestUsableAccountsRoute_JudgesTheRequestTheGatewayDescribes(t *testing.T) {
	h := usableServer(t, awayAuthz{})
	from := func(address string) string {
		req := httptest.NewRequest(http.MethodGet, "/vault/v1/usable-accounts?actorRoles=dba", nil)
		if address != "" {
			accesscontext.Facts{SourceAddress: netip.MustParseAddr(address)}.Write(req.Header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return strings.TrimSpace(rec.Body.String())
	}
	for address, want := range map[string]string{
		"10.0.0.7":    `{"accounts":[{"id":"acc_db","name":"db","protocol":"ssh","approvalRequired":false}],"truncated":false}`,
		"203.0.113.9": `{"accounts":[{"id":"acc_db","name":"db","protocol":"ssh","approvalRequired":false,"unmet":["network"]}],"truncated":false}`,
		"":            `{"accounts":[],"truncated":false}`,
	} {
		if got := from(address); got != want {
			t.Errorf("from %q: %s", address, got)
		}
	}
	if rec := getUsable(h, "?actorRoles=dba&source_address=10.0.0.7"); rec.Code != http.StatusBadRequest {
		t.Errorf("an address in the query: %d", rec.Code)
	}
}
