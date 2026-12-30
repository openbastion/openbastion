package integration_test

// Since ADR-0064 the Authentication Service issues no token it could not write to the audit first,
// and since ADR-0225 the Authorization Service creates no allow it could not write there first. Most
// scenarios here are not about the audit: one of the two that they start without AUDIT_URL writes to this sink, which answers like the Audit Service and keeps what it was given.
// A scenario about the audit passes its own AUDIT_URL — a real Audit Service, or a dead address.

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type sunkEvent struct {
	ActorID      string `json:"actor_id"`
	Action       string `json:"action"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Success      bool   `json:"success"`
}

var auditSink struct {
	once   sync.Once
	srv    *httptest.Server
	mu     sync.Mutex
	events []sunkEvent
}

func auditSinkURL() string {
	auditSink.once.Do(func() {
		auditSink.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
				http.NotFound(w, r)
				return
			}
			var e sunkEvent
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&e); err != nil {
				http.Error(w, "bad event", http.StatusBadRequest)
				return
			}
			auditSink.mu.Lock()
			auditSink.events = append(auditSink.events, e)
			auditSink.mu.Unlock()
			_, _ = w.Write([]byte(`{"event_id":"sunk"}`))
		}))
	})
	return auditSink.srv.URL
}

// sunk returns the events the sink received for resourceID.
func sunk(resourceID string) []sunkEvent {
	auditSink.mu.Lock()
	defer auditSink.mu.Unlock()
	var out []sunkEvent
	for _, e := range auditSink.events {
		if e.ResourceID == resourceID {
			out = append(out, e)
		}
	}
	return out
}

// builtFrom is the package each binary of buildBinary was built from: a binary is recognised by
// what it is, not by the name a scenario gave it (authn-39, authentication-61…).
var builtFrom sync.Map

var noFactor struct {
	once sync.Once
	srv  *httptest.Server
}

// answersNoSecondFactor is the Authentication Service of an installation without a second factor, for
// the Authorization Service: since ADR-0232 an allow is created once that one has answered.
func answersNoSecondFactor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/auth/v1/internal/policy-proof" {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "second_factor_unavailable", http.StatusForbidden)
}

// insertAllow writes an allow straight into the database, for a scenario that is not about creating one
// and whose installation has a second factor.
func insertAllow(t *testing.T, db *sql.DB, role, resource, action string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES (md5($1 || $2 || $3), 'it', $1, $2, $3, 'allow')`, role, resource, action); err != nil {
		t.Fatal(err)
	}
}

func noFactorURL() string {
	noFactor.once.Do(func() { noFactor.srv = httptest.NewServer(http.HandlerFunc(answersNoSecondFactor)) })
	return noFactor.srv.URL
}

// withAuditSink adds AUDIT_URL=<sink> to the environment of an Authentication, an Authorization or a
// Password Vault Service started without one (no account is created without the audit, ADR-0242), and for the second AUTHENTICATION_URL=<no second factor>.
func withAuditSink(binPath string, env []string) []string {
	pkg, _ := builtFrom.Load(binPath)
	if p, _ := pkg.(string); !strings.HasSuffix(p, "/services/access/authentication/cmd/authentication") && !strings.HasSuffix(p, "/services/access/authorization/cmd/authorization") &&
		!strings.HasSuffix(p, "/services/vault/password-vault/cmd/password-vault") {
		return env
	}
	// Of two values of one variable, the process takes the last: what the scenario passes wins.
	defaults := []string{"AUDIT_URL=" + auditSinkURL()}
	if strings.HasSuffix(pkg.(string), "/authorization") {
		defaults = append(defaults, "AUTHENTICATION_URL="+noFactorURL())
	}
	return append(defaults, env...)
}
