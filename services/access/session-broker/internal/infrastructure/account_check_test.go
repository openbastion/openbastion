package infrastructure_test

// ADR-0043: CheckAccount tells an account that does not exist, one that is not pinned, and a
// Vault that fails — and reads only whether there is a pinned key.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestAccountLookup_CheckAccount(t *testing.T) {
	var approval bool
	var protocol string
	check := func(status int, body string) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.EscapedPath() != "/vault/v1/accounts/acc%2F1" {
				t.Errorf("asked %s", r.URL.EscapedPath())
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()
		var err error
		approval, protocol, err = (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).CheckAccount(context.Background(), "acc/1")
		return err
	}
	if err := check(http.StatusOK, `{"id":"acc/1","protocol":"ssh","hostKeyFingerprint":"SHA256:k"}`); err != nil || approval {
		t.Fatalf("pinned: %v, approval %v", err, approval)
	}
	// ADR-0067: the account says whether a session on it waits for another person.
	if err := check(http.StatusOK, `{"id":"acc/1","protocol":"ssh","hostKeyFingerprint":"SHA256:k","approvalRequired":true}`); err != nil || !approval {
		t.Fatalf("an account that requires approval: %v, approval %v", err, approval)
	}
	if err := check(http.StatusOK, `{"id":"acc/1","protocol":"ssh","hostKeyFingerprint":""}`); !errors.Is(err, domain.ErrAccountNotPinned) {
		t.Fatalf("not pinned: %v", err)
	}
	if err := check(http.StatusOK, `{"id":"vnc-1","protocol":"vnc","tlsCertificateSha256":"SHA256:cert","targetDomain":"vnc.example.test"}`); err != nil || protocol != "vnc" {
		t.Fatalf("VNC TLS-pinned account: protocol=%q err=%v", protocol, err)
	}
	if err := check(http.StatusOK, `{"id":"vnc-1","protocol":"vnc","targetDomain":"vnc.example.test"}`); !errors.Is(err, domain.ErrAccountTLSNotPinned) {
		t.Fatalf("VNC account without TLS pin: %v", err)
	}
	// ADR-0240: the Vault says that no session opens with the account; one that makes accounts opens.
	if err := check(http.StatusOK, `{"protocol":"postgresql","tlsCertificateSha256":"c","targetDomain":"db","sessionRefusal":"creator_never_given"}`); !errors.Is(err, domain.ErrAccountCreator) {
		t.Fatalf("a creator: %v", err)
	}
	if err := check(http.StatusOK, `{"protocol":"postgresql","tlsCertificateSha256":"c","targetDomain":"db","databaseIdentity":"per_session","databaseProfile":"app_ro"}`); err != nil {
		t.Fatalf("an account that makes one for each session: %v", err)
	}
	if err := check(http.StatusOK, `{"id":"k","protocol":"kubernetes","kubernetes":{"certificateAuthority":"PEM","serverName":"kubernetes"}}`); err != nil || protocol != "kubernetes" {
		t.Fatalf("a pinned cluster: protocol=%q err=%v", protocol, err)
	}
	for _, body := range []string{`{"protocol":"kubernetes"}`, `{"protocol":"kubernetes","kubernetes":{"serverName":"kubernetes"}}`, `{"protocol":"kubernetes","kubernetes":{"certificateAuthority":"PEM"}}`} {
		if err := check(http.StatusOK, body); !errors.Is(err, domain.ErrAccountTLSNotPinned) {
			t.Fatalf("a cluster not pinned, %s: %v", body, err)
		}
	}
	if err := check(http.StatusNotFound, "account not found"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusForbidden, http.StatusInternalServerError} {
		if err := check(status, "x"); err == nil || errors.Is(err, domain.ErrAccountNotFound) || errors.Is(err, domain.ErrAccountNotPinned) {
			t.Fatalf("%d taken for a refusal: %v", status, err)
		}
	}
	if err := check(http.StatusOK, "not json"); err == nil || errors.Is(err, domain.ErrAccountNotPinned) {
		t.Fatalf("an unreadable answer: %v", err)
	}
}

func TestAccountLookup_GetBrowserSFTPPolicy(t *testing.T) {
	var got domain.BrowserSFTPPolicy
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/vault/v1/accounts/acc%2F1" {
			t.Errorf("asked %s", r.URL.EscapedPath())
		}
		_, _ = w.Write([]byte(`{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false}}`))
	}))
	defer srv.Close()
	var err error
	got, err = (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).GetBrowserSFTPPolicy(context.Background(), "acc/1")
	if err != nil || got != (domain.BrowserSFTPPolicy{UploadEnabled: true}) {
		t.Fatalf("policy=%+v err=%v", got, err)
	}
}

func TestAccountLookup_GetDatabaseIdentity(t *testing.T) {
	answer := `{"username":"app","databaseName":"shop"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	client := &infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}
	if role, database, err := client.GetDatabaseIdentity(context.Background(), "acc1"); err != nil || role != "app" || database != "shop" {
		t.Fatalf("%q %q %v", role, database, err)
	}
	// The name of a creator opens nothing: the profile is what a client says.
	answer = `{"username":"maker","databaseName":"shop","databaseIdentity":"per_session","databaseProfile":"app_ro"}`
	if role, database, err := client.GetDatabaseIdentity(context.Background(), "acc1"); err != nil || role != "app_ro" || database != "shop" {
		t.Fatalf("%q %q %v", role, database, err)
	}
	for _, answer = range []string{`{"username":"maker","databaseName":"shop","databaseIdentity":"per_session"}`, `{"username":"app"}`, `{"databaseName":"shop"}`, `[]`} {
		if _, _, err := client.GetDatabaseIdentity(context.Background(), "acc1"); err == nil {
			t.Errorf("%s was taken", answer)
		}
	}
}
