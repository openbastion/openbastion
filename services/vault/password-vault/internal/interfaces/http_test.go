package interfaces_test

import (
	"bytes"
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
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

type allowAll struct{}

func (allowAll) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return true, "", nil
}

func (a allowAll) AllowedExact(ctx context.Context, _ *accesscontext.Facts, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	return exactByCheck(ctx, a, roles, action, resources)
}

func exactByCheck(ctx context.Context, c interface {
	CheckAccess(context.Context, []string, string, string) (bool, string, error)
}, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	out := make([]bool, len(resources))
	for i, r := range resources {
		ok, _, err := c.CheckAccess(ctx, roles, r, action)
		if err != nil {
			return nil, nil, err
		}
		out[i] = ok
	}
	return out, nil, nil
}

// vaultWithScope returns a server and a scope token authorized for ssh-proxy.
func vaultWithScope(t *testing.T, fromCert bool) (*interfaces.HTTPServer, string) {
	t.Helper()
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, []string{"vault-admin"}, application.OnboardInput{ID: "acc1", Name: "target", Username: "root", TargetHost: "10.0.0.1:22",
		Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("s3cret"), HostKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := svc.AuthorizeScope(ctx, "sess1", "acc1", "ssh-proxy", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	srv.CallerFromCertificate = fromCert
	return srv, token
}

func fetch(srv *interfaces.HTTPServer, caller, token, claimed string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"scope_token": token, "calling_proxy_id": claimed})
	req := httptest.NewRequest(http.MethodPost, "/vault/v1/fetch-credential", bytes.NewReader(body))
	if caller != "" {
		req = req.WithContext(mtls.WithCaller(req.Context(), caller))
	}
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	return rec
}

func TestFetchCredential_WithCertificates_TheCallerIsTheCertificateNotTheClaim(t *testing.T) {
	t.Run("the proxy the scope was issued to redeems it, claiming nothing", func(t *testing.T) {
		srv, token := vaultWithScope(t, true)
		if rec := fetch(srv, "ssh-proxy", token, ""); rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
	})
	t.Run("and may state the same identity", func(t *testing.T) {
		srv, token := vaultWithScope(t, true)
		if rec := fetch(srv, "ssh-proxy", token, "ssh-proxy"); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
	})
	t.Run("a stolen scope token is useless to another service, whatever it claims", func(t *testing.T) {
		srv, token := vaultWithScope(t, true)
		// The Broker holds scope tokens. It claims to be the proxy.
		if rec := fetch(srv, "session-broker", token, "ssh-proxy"); rec.Code != http.StatusForbidden {
			t.Fatalf("a forged identity was accepted: %d", rec.Code)
		}
		// Claiming nothing, it is itself — which the scope was not issued to.
		if rec := fetch(srv, "session-broker", token, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("another service redeemed the scope: %d", rec.Code)
		}
		// Neither attempt burnt the token: the rightful proxy can still use it.
		if rec := fetch(srv, "ssh-proxy", token, ""); rec.Code != http.StatusOK {
			t.Fatalf("a refused attempt consumed the scope: %d", rec.Code)
		}
	})
	t.Run("no authenticated caller at all is refused", func(t *testing.T) {
		srv, token := vaultWithScope(t, true)
		if rec := fetch(srv, "", token, "ssh-proxy"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("status %d", rec.Code)
		}
	})
	t.Run("the credential itself is what comes back", func(t *testing.T) {
		srv, token := vaultWithScope(t, true)
		rec := fetch(srv, "ssh-proxy", token, "")
		var out struct {
			CredentialMaterial []byte `json:"credential_material"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if string(out.CredentialMaterial) != "s3cret" {
			t.Fatalf("material %q", out.CredentialMaterial)
		}
	})
}

func TestFetchCredential_WithoutCertificates_TheClaimIsAllThereIs(t *testing.T) {
	// INTERNAL_TLS=disabled: development, where nothing authenticates anyone.
	srv, token := vaultWithScope(t, false)
	if rec := fetch(srv, "", token, "someone-else"); rec.Code != http.StatusForbidden {
		t.Fatalf("a wrong claim: %d", rec.Code)
	}
	if rec := fetch(srv, "", token, "ssh-proxy"); rec.Code != http.StatusOK {
		t.Fatalf("the right claim: %d", rec.Code)
	}
}

// ADR-0039 over HTTP: fetch-credential hands the proxy the target with the secret; an
// unpinned account is a 409 at authorize-scope and fetch-credential; PUT host-key pins it.
func TestHostKey_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, []string{"vault-admin"}, application.OnboardInput{ID: "rec", Name: "rec", Username: "root", TargetHost: "10.0.0.1:22",
		Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("r"), HostKey: key}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(ctx, []string{"vault-admin"}, application.OnboardInput{ID: "acc1", Name: "target", Username: "app", TargetHost: "10.0.0.1:22",
		Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("s3cret"), ReconciliationAccountID: "rec", HostKey: key}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)
		return rec
	}
	scope := func() (*httptest.ResponseRecorder, string) {
		rec := call(http.MethodPost, "/vault/v1/authorize-scope", map[string]any{"session_id": "s", "privileged_account_id": "acc1", "proxy_service_id": "ssh-proxy", "ttl_seconds": 60})
		var out struct {
			Token string `json:"scope_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out.Token
	}

	_, token := scope()
	rec := fetch(srv, "", token, "ssh-proxy")
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got["target_host"] != "10.0.0.1:22" || got["host_key"] != key {
		t.Fatalf("fetch-credential: %d %v", rec.Code, got)
	}

	_, token = scope()
	_ = store.SetHostKey(ctx, "acc1", "") // as an account onboarded before ADR-0039
	if rec, _ := scope(); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"no_pinned_host_key"`) {
		t.Fatalf("authorize-scope of an unpinned account: %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPost, "/vault/v1/authorize-scope", map[string]any{"session_id": "s", "privileged_account_id": "nobody", "proxy_service_id": "ssh-proxy", "ttl_seconds": 60}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"refused"`) {
		t.Fatalf("authorize-scope of an unknown account: %d %s", rec.Code, rec.Body)
	}
	if rec := fetch(srv, "", token, "ssh-proxy"); rec.Code != http.StatusConflict || bytes.Contains(rec.Body.Bytes(), []byte("s3cret")) {
		t.Fatalf("fetch-credential of an unpinned account: %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPost, "/vault/v1/rotate", map[string]any{"accountId": "acc1", "actorRoles": []string{"vault-admin"}}); rec.Code != http.StatusConflict || !bytes.Contains(rec.Body.Bytes(), []byte("no pinned host key")) {
		t.Fatalf("rotate of an unpinned account: %d %s", rec.Code, rec.Body)
	}

	if rec := call(http.MethodPut, "/vault/v1/accounts/acc1/host-key", map[string]any{"hostKey": "nonsense", "actorId": "u", "actorRoles": []string{"vault-admin"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a key that does not read: %d", rec.Code)
	}
	rec = call(http.MethodPut, "/vault/v1/accounts/acc1/host-key", map[string]any{"hostKey": "10.0.0.1 " + key, "actorId": "u", "actorRoles": []string{"vault-admin"}})
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("SHA256:")) {
		t.Fatalf("PUT host-key: %d %s", rec.Code, rec.Body)
	}
	rec = call(http.MethodGet, "/vault/v1/accounts/acc1", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["hostKey"] != key || got["hostKeyFingerprint"] == "" {
		t.Fatalf("GET after the pin: %v", got)
	}
	if rec, _ := scope(); rec.Code != http.StatusOK {
		t.Fatalf("authorize-scope after the pin: %d", rec.Code)
	}
}

type okAudit struct{}

func (okAudit) EmitEvent(context.Context, string, string, string, string, bool) error { return nil }

// noTarget is a target that is never reached: every use is a failure of the test.
type noTarget struct{}

func (noTarget) SetPassword(context.Context, application.RotationTarget, string, []byte, string, []byte) error {
	panic("the target was reached")
}

func (noTarget) Verify(context.Context, application.RotationTarget, string, []byte) error {
	panic("the target was reached")
}

// ADR-0040 over HTTP: the schedule is checked at onboarding, and an account says its cadence
// and its next rotation; an account no schedule runs says neither.
func TestSchedule_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	srv := interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{}))
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(b)))
		return rec
	}
	onboard := func(id, policy string, days int, rec string) int {
		return call(http.MethodPost, "/vault/v1/onboard-account", map[string]any{"id": id, "name": id, "username": "root", "targetHost": "10.0.0.1:22",
			"protocol": "ssh", "rotationPolicy": policy, "rotationIntervalDays": days, "reconciliationAccountId": rec,
			"initialSecret": []byte("pw"), "hostKey": key, "actorRoles": []string{"vault-admin"}}).Code
	}
	if s := onboard("rec", "manual", 0, ""); s != http.StatusCreated {
		t.Fatalf("rec: %d", s)
	}
	if s := onboard("bad", "scheduled", 0, "rec"); s != http.StatusBadRequest {
		t.Fatalf("scheduled without an interval: %d", s)
	}
	if s := onboard("bad", "manual", 7, ""); s != http.StatusBadRequest {
		t.Fatalf("manual with an interval: %d", s)
	}
	if s := onboard("bad", "scheduled", 7, ""); s != http.StatusConflict {
		t.Fatalf("scheduled without a reconciliation account: %d", s)
	}
	if s := onboard("acc", "scheduled", 30, "rec"); s != http.StatusCreated {
		t.Fatalf("scheduled: %d", s)
	}
	var got map[string]any
	_ = json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/acc", nil).Body.Bytes(), &got)
	next, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(got["nextRotationAt"]))
	if got["rotationIntervalDays"] != float64(30) || time.Until(next) < 29*24*time.Hour || time.Until(next) > 30*24*time.Hour {
		t.Fatalf("scheduled account: %v", got)
	}
	got = nil
	_ = json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/rec", nil).Body.Bytes(), &got)
	if _, has := got["rotationIntervalDays"]; has {
		t.Fatalf("a manual account says an interval: %v", got)
	}
	if _, has := got["nextRotationAt"]; has {
		t.Fatalf("a manual account says a next rotation: %v", got)
	}
	if _, has := got["rotationFailures"]; has {
		t.Fatalf("an account with no failure says some: %v", got)
	}

	// ADR-0041: failures in a row are said.
	for i := 0; i < 2; i++ {
		_, _ = store.RecordRotationFailure(context.Background(), "acc")
	}
	got = nil
	_ = json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/acc", nil).Body.Bytes(), &got)
	if got["rotationFailures"] != float64(2) {
		t.Fatalf("failures not said: %v", got)
	}
}

// leakyAuthz fails like a real network would: with an address in its error.
type leakyAuthz struct{}

const leak = "dial tcp 10.9.8.3:8083: connect: connection refused"

func (leakyAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "", errors.New(leak)
}

func (a leakyAuthz) AllowedExact(ctx context.Context, _ *accesscontext.Facts, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	return exactByCheck(ctx, a, roles, action, resources)
}

type leakyAudit struct{}

func (leakyAudit) EmitEvent(context.Context, string, string, string, string, bool) error {
	return errors.New("emit-event: dial tcp 10.9.8.2:8082: connection refused")
}

// ADR-0043: an administrative route answers a refusal with its reason, and a failing
// dependency with a 503 that names nothing of it.
func TestAdminRoutes_ADependencyDownIsA503_ThatNamesNothing_AndARefusalSaysWhy(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	call := func(srv *interfaces.HTTPServer, method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(b)))
		return rec
	}
	onboard := func(id string) map[string]any {
		return map[string]any{"id": id, "name": id, "username": "root", "targetHost": "10.0.0.1:22", "protocol": "ssh",
			"rotationPolicy": "manual", "initialSecret": []byte("pw"), "hostKey": key, "actorRoles": []string{"vault-admin"}}
	}
	noLeak := func(t *testing.T, what string, rec *httptest.ResponseRecorder, want int) {
		t.Helper()
		if rec.Code != want || strings.Contains(rec.Body.String(), "10.9.8.") || strings.Contains(rec.Body.String(), "dial tcp") {
			t.Fatalf("%s: %d %q", what, rec.Code, rec.Body.String())
		}
	}

	kms, _ := infrastructure.NewLocalKMS()
	down := infrastructure.NewInMemoryStore()
	srvDown := interfaces.NewHTTPServer(application.NewVaultService(down, down, down, kms, leakyAuthz{}))
	noLeak(t, "onboarding, Authorization down", call(srvDown, http.MethodPost, "/vault/v1/onboard-account", onboard("a")), http.StatusServiceUnavailable)
	noLeak(t, "listing, Authorization down", call(srvDown, http.MethodGet, "/vault/v1/accounts?actorRoles=vault-admin", nil), http.StatusServiceUnavailable)

	store := infrastructure.NewInMemoryStore()
	srv := interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, leakyAudit{}))
	noLeak(t, "onboarding, audit down", call(srv, http.MethodPost, "/vault/v1/onboard-account", onboard("acc")), http.StatusServiceUnavailable)
	audited := interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, okAudit{}))
	if rec := call(audited, http.MethodPost, "/vault/v1/onboard-account", onboard("acc")); rec.Code != http.StatusCreated {
		t.Fatalf("onboard: %d %s", rec.Code, rec.Body)
	}
	noLeak(t, "withdrawing, audit down", call(srv, http.MethodDelete, "/vault/v1/accounts/acc?actorRoles=vault-admin", nil), http.StatusServiceUnavailable)
	if rec := call(srv, http.MethodPost, "/vault/v1/onboard-account", onboard("acc")); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already exists") {
		t.Fatalf("the same id twice: %d %q", rec.Code, rec.Body.String())
	}
	rec := call(srv, http.MethodPut, "/vault/v1/accounts/acc/host-key", map[string]any{"hostKey": key, "actorId": "u", "actorRoles": []string{"vault-admin"}})
	noLeak(t, "pinning, audit down", rec, http.StatusServiceUnavailable)
	if !strings.Contains(rec.Body.String(), "the audit is unavailable") {
		t.Fatalf("the operator is not told the audit is down: %q", rec.Body.String())
	}
	if rec := call(srv, http.MethodGet, "/vault/v1/accounts/nobody", nil); rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "account not found" {
		t.Fatalf("unknown account: %d %q", rec.Code, rec.Body.String())
	}

	// Counter-proof: a refusal says why.
	deny := interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, denyAll{}))
	if rec := call(deny, http.MethodPost, "/vault/v1/onboard-account", onboard("b")); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access denied: no policy") {
		t.Fatalf("a refusal: %d %q", rec.Code, rec.Body.String())
	}
}

type denyAll struct{}

func (denyAll) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "no policy grants it", nil
}

func (a denyAll) AllowedExact(ctx context.Context, _ *accesscontext.Facts, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	return exactByCheck(ctx, a, roles, action, resources)
}

// ADR-0044 over HTTP: rotate-after-use answers once the debt is recorded, says what came of it,
// 404 for an account the Vault does not have; a repeated notice owes nothing.
func TestRotateAfterUse_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "acc", Name: "acc", Username: "app", TargetHost: "10.0.0.1:22",
		Protocol: "ssh", Policy: domain.RotationPostUse, InitialSecret: []byte("pw"), HostKey: key}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/vault/v1/rotate-after-use", strings.NewReader(body)))
		return rec
	}
	// No reconciliation account: the rotation fails, the debt stays — still a 200.
	if rec := post(`{"accountId":"acc","sessionId":"s1","endedAt":"2026-10-31T10:00:00Z"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"owed":true`) || !strings.Contains(rec.Body.String(), `"rotated":false`) {
		t.Fatalf("a recorded debt: %d %s", rec.Code, rec.Body)
	}
	if a, _ := store.Get(context.Background(), "acc"); a.RotationOwedSince == nil {
		t.Fatal("the debt is not recorded")
	}
	if rec := post(`{"accountId":"nobody","sessionId":"s1"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown account: %d", rec.Code)
	}
	if rec := post(`{"sessionId":"s1"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("no account: %d", rec.Code)
	}
	var got map[string]any
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/vault/v1/accounts/acc", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["rotationOwedSince"] == nil {
		t.Fatalf("the account does not say it owes a rotation: %v", got)
	}
}

// ADR-0067 over HTTP: PUT /approval needs the field, sets it, and GET says it.
func TestApproval_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "acc1", Name: "target", Username: "app", TargetHost: "10.0.0.1:22",
		Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("s3cret"), HostKey: key}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)
		return rec
	}
	approval := func() any {
		var got map[string]any
		_ = json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/acc1", nil).Body.Bytes(), &got)
		return got["approvalRequired"]
	}
	if approval() != false {
		t.Fatalf("a new account: %v", approval())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/acc1/approval", map[string]any{"actorId": "u", "actorRoles": []string{"vault-admin"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("without the field: %d", rec.Code)
	}
	if rec := call(http.MethodPost, "/vault/v1/accounts/acc1/approval", map[string]any{"approvalRequired": true}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
	rec := call(http.MethodPut, "/vault/v1/accounts/acc1/approval", map[string]any{"approvalRequired": true, "actorId": "u", "actorRoles": []string{"vault-admin"}})
	if rec.Code != http.StatusOK || approval() != true {
		t.Fatalf("PUT: %d %s, then %v", rec.Code, rec.Body, approval())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/nobody/approval", map[string]any{"approvalRequired": true, "actorId": "u", "actorRoles": []string{"vault-admin"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown account: %d", rec.Code)
	}
}

// ADR-0127 over HTTP: the owner is given at onboarding, changed by PUT /owner, and read back; a value
// that cannot be shown on one line is refused.
func TestOwner_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(b)))
		return rec
	}
	onboard := func(id, owner string) int {
		return call(http.MethodPost, "/vault/v1/onboard-account", map[string]any{"id": id, "name": id, "username": "app", "targetHost": "10.0.0.1:22",
			"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("s3cret"), "hostKey": key, "owner": owner, "actorRoles": []string{"vault-admin"}}).Code
	}
	if code := onboard("bad", "a\nb"); code != http.StatusBadRequest {
		t.Fatalf("a line break at onboarding: %d", code)
	}
	if code := onboard("acc1", "Équipe bases"); code != http.StatusCreated {
		t.Fatalf("onboard: %d", code)
	}
	owner := func() any {
		var got map[string]any
		_ = json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/acc1", nil).Body.Bytes(), &got)
		return got["owner"]
	}
	if owner() != "Équipe bases" {
		t.Fatalf("read back %v", owner())
	}
	put := func(id string, body map[string]any) int {
		body["actorId"], body["actorRoles"] = "u", []string{"vault-admin"}
		return call(http.MethodPut, "/vault/v1/accounts/"+id+"/owner", body).Code
	}
	if code := put("acc1", map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("without the field: %d", code)
	}
	if code := put("acc1", map[string]any{"owner": " x"}); code != http.StatusBadRequest || owner() != "Équipe bases" {
		t.Fatalf("blanks: %d, then %v", code, owner())
	}
	if code := put("nobody", map[string]any{"owner": "x"}); code != http.StatusNotFound {
		t.Fatalf("an unknown account: %d", code)
	}
	if code := put("acc1", map[string]any{"owner": ""}); code != http.StatusOK || owner() != nil {
		t.Fatalf("removing it: %d, then %v", code, owner())
	}
}

// ADR-0202 over HTTP: the two browser SFTP directions are independent, disabled by default,
// and visible on the account read model after an audited update.
func TestBrowserSFTPPolicy_OverHTTP(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "ssh-acc", Name: "ssh", Username: "root", TargetHost: "10.0.0.1:22", Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("pw"), HostKey: key}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "rdp-acc", Name: "rdp", Username: "Administrator", TargetHost: "10.0.0.2:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	var account map[string]any
	if rec := call(http.MethodGet, "/vault/v1/accounts/ssh-acc", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET account: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	policy, _ := account["browserSftpPolicy"].(map[string]any)
	if policy["uploadEnabled"] != false || policy["downloadEnabled"] != false {
		t.Fatalf("new account policy=%v", policy)
	}
	tunnelPolicy, _ := account["sshTunnelPolicy"].(map[string]any)
	tunnelDestinations, ok := tunnelPolicy["destinations"].([]any)
	if !ok || len(tunnelDestinations) != 0 {
		t.Fatalf("new account SSH tunnel policy must be an empty array, got %v", account["sshTunnelPolicy"])
	}
	body := `{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false},"actorId":"operator","actorRoles":["vault-admin"]}`
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/browser-sftp-policy", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT policy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/rdp-acc/browser-sftp-policy", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("RDP policy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/browser-sftp-policy", `{"browserSftpPolicy":{"uploadEnabled":true}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("Vault accepted a partial policy: %d %s", rec.Code, rec.Body.String())
	}
}

// ADR-0204: account tunnel destinations are an exact list, empty by default, validated and
// audited by the Vault before they are stored. The GET account response exposes the policy
// to the Session Broker, never any credential material.
func TestSSHTunnelPolicy_OverHTTP(t *testing.T) {
	const hostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "ssh-acc", Name: "ssh", Username: "root", TargetHost: "10.0.0.1:22", Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("pw"), HostKey: hostKey}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, application.OnboardInput{ID: "rdp-acc", Name: "rdp", Username: "Administrator", TargetHost: "10.0.0.2:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	var account map[string]any
	if rec := call(http.MethodGet, "/vault/v1/accounts/ssh-acc", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET account: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	policy, _ := account["sshTunnelPolicy"].(map[string]any)
	destinations, _ := policy["destinations"].([]any)
	if len(destinations) != 0 {
		t.Fatalf("new account tunnel policy = %v", policy)
	}
	body := `{"sshTunnelPolicy":{"destinations":[{"host":"DB.INTERNAL.","port":5432}]},"actorId":"operator","actorRoles":["vault-admin"]}`
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/ssh-tunnel-policy", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT policy: %d %s", rec.Code, rec.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(call(http.MethodGet, "/vault/v1/accounts/ssh-acc", "").Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	stored, _ := response["sshTunnelPolicy"].(map[string]any)
	entries, _ := stored["destinations"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["host"] != "db.internal" {
		t.Fatalf("stored policy was not normalized: %v", stored)
	}
	for _, invalid := range []string{
		`{"sshTunnelPolicy":{"destinations":[{"host":"*","port":5432}]}}`,
		`{"sshTunnelPolicy":{"destinations":[{"host":"db.internal","port":0}]}}`,
		`{"sshTunnelPolicy":{"destinations":[]},"targetHost":"attacker"}`,
		`{"sshTunnelPolicy":{}}`,
	} {
		if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/ssh-tunnel-policy", invalid); rec.Code != http.StatusBadRequest {
			t.Errorf("invalid request accepted (%s): %d %s", invalid, rec.Code, rec.Body.String())
		}
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/rdp-acc/ssh-tunnel-policy", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("RDP policy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/ssh-tunnel-policy", `{"sshTunnelPolicy":{"destinations":[]}}`); rec.Code != http.StatusOK {
		t.Fatalf("empty policy should disable tunnels: %d %s", rec.Code, rec.Body.String())
	}
}

// ADR-0228: the command policy of an account, over HTTP.
func TestCommandPolicy_OverHTTP(t *testing.T) {
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	const hostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"
	for id, in := range map[string]application.OnboardInput{"ssh-acc": {TargetHost: "10.0.0.1:22", Protocol: "ssh", HostKey: hostKey}, "rdp-acc": {TargetHost: "10.0.0.2:3389", Protocol: "rdp"}} {
		in.ID, in.Name, in.Username, in.Policy, in.InitialSecret = id, id, "root", domain.RotationManual, []byte("pw")
		if err := svc.OnboardPinned(context.Background(), []string{"vault-admin"}, in); err != nil {
			t.Fatal(err)
		}
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	const none, some = `"commandPolicy":{"rules":[],"otherwise":"allow"}`, `"commandPolicy":{"rules":[{"command":"systemctl stop","outcome":"deny"}],"otherwise":"allow"}`
	if rec := call(http.MethodGet, "/vault/v1/accounts/ssh-acc", ""); !strings.Contains(rec.Body.String(), none) {
		t.Fatalf("a new account: %s", rec.Body.String())
	}
	body := `{"commandPolicy":{"rules":[{"command":"systemctl  stop","outcome":"deny"}],"otherwise":"allow"},"actorId":"operator","actorRoles":["vault-admin"]}`
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/command-policy", body); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "{"+some+"}" {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/rdp-acc/command-policy", body); rec.Code != http.StatusBadRequest {
		t.Errorf("an RDP account: %d", rec.Code)
	}
	if rec := call(http.MethodPost, "/vault/v1/accounts/ssh-acc/command-policy", body); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
	for invalid, why := range map[string]string{
		`{"commandPolicy":{"rules":[{"command":"/sbin/reboot","outcome":"deny"}],"otherwise":"allow"}}`: "is a path",
		`{"commandPolicy":{"rules":[{"command":"reboot","outcome":"later"}],"otherwise":"allow"}}`:      "outcome is",
		`{"commandPolicy":{"rules":[],"otherwise":"allow"},"targetHost":"x"}`:                           "requires",
		`{"commandPolicy":{"otherwise":"allow"}}`:                                                       "requires",
		`{"commandPolicy":{"rules":[]}}`:                                                                "requires",
		`{}`:                                                                                            "requires",
	} {
		if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/command-policy", invalid); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), why) {
			t.Errorf("%s: %d %s", invalid, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{"/vault/v1/accounts/ssh-acc", "/vault/v1/accounts"} {
		if rec := call(http.MethodGet, path, ""); !strings.Contains(rec.Body.String(), some) {
			t.Errorf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// A trial answers for the policy it is given, and stores nothing.
	const trial = "/vault/v1/accounts/ssh-acc/command-policy/trial"
	try := func(path, policy, lines string) *httptest.ResponseRecorder {
		return call(http.MethodPost, path, `{"commandPolicy":`+policy+`,"lines":`+lines+`,"actorRoles":["vault-admin"]}`)
	}
	const other = `{"rules":[{"command":"id","outcome":"alert"},{"command":"reboot","outcome":"deny"},{"command":"halt","outcome":"review"}],"otherwise":"allow"}`
	if rec := try(trial, other, `["halt","id","ls; reboot","systemctl stop x","if $X","if true; then"]`); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"results":[{"effect":"reviewed","rule":3,"otherwise":false,"unreadable":"","open":false},`+
		`{"effect":"alerted","rule":1,"otherwise":false,"unreadable":"","open":false},{"effect":"refused","rule":2,"otherwise":false,"unreadable":"","open":false},`+
		`{"effect":"sent","rule":0,"otherwise":false,"unreadable":"","open":false},{"effect":"refused","rule":0,"otherwise":false,"unreadable":"the name of a command is computed","open":false},`+
		`{"effect":"sent","rule":0,"otherwise":false,"unreadable":"","open":true}]}` {
		t.Errorf("a trial: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, "/vault/v1/accounts/ssh-acc", ""); !strings.Contains(rec.Body.String(), some) {
		t.Errorf("a trial changed the policy: %s", rec.Body.String())
	}
	long := `"` + strings.Repeat("a", 8192) + `"`
	if rec := try(trial, other, `[`+strings.Repeat(long+`,`, 19)+long+`]`); rec.Code != http.StatusOK {
		t.Errorf("the longest trial: %d %s", rec.Code, rec.Body.String())
	}
	for why, rec := range map[string]*httptest.ResponseRecorder{
		"from 1 to 20 lines": try(trial, other, `[]`),
		"control character":  try(trial, other, `["a\tb"]`),
		"is a path":          try(trial, `{"rules":[{"command":"/bin/ls","outcome":"deny"}],"otherwise":"allow"}`, `["ls"]`),
		"requires":           try(trial, `{"rules":[]}`, `["ls"]`),
	} {
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), why) {
			t.Errorf("%s: %d %s", why, rec.Code, rec.Body.String())
		}
	}
	if rec := try("/vault/v1/accounts/rdp-acc/command-policy/trial", other, `["ls"]`); rec.Code != http.StatusBadRequest {
		t.Errorf("a trial on an RDP account: %d", rec.Code)
	}
	if rec := try("/vault/v1/accounts/none/command-policy/trial", other, `["ls"]`); rec.Code != http.StatusNotFound {
		t.Errorf("a trial on an unknown account: %d", rec.Code)
	}
	if rec := call(http.MethodGet, trial, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET a trial: %d", rec.Code)
	}
	// The longest policy fits in a request.
	var rules []string
	for i := range 64 {
		rules = append(rules, fmt.Sprintf(`{"command":"c%d%s","outcome":"alert"}`, i, strings.Repeat("a", 190)))
	}
	if rec := call(http.MethodPut, "/vault/v1/accounts/ssh-acc/command-policy", `{"commandPolicy":{"rules":[`+strings.Join(rules, ",")+`],"otherwise":"deny"}}`); rec.Code != http.StatusOK {
		t.Errorf("the longest policy: %d %s", rec.Code, rec.Body.String())
	}
}

// ADR-0205: only the Broker's dedicated mTLS route reads the runtime policy;
// administrators change it through the audited Gateway route.
func TestShadowPolicy_OverHTTP(t *testing.T) {
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, &okAudit{})
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, []string{"vault-admin"}, application.OnboardInput{ID: "shadow-rdp", Name: "rdp", Username: "Administrator", TargetHost: "10.0.0.2:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	if rec := call(http.MethodGet, "/vault/v1/shadow-policy/shadow-rdp", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET runtime policy: %d %s", rec.Code, rec.Body.String())
	} else {
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got["enabled"] != false || got["consent_required"] != true || got["default_duration_minutes"] != float64(30) || got["max_duration_minutes"] != float64(60) || got["takeover_max_minutes"] != float64(15) {
			t.Fatalf("default policy = %v", got)
		}
	}
	body := `{"enabled":true,"consentRequired":false,"defaultDurationMinutes":20,"actorId":"operator","actorRoles":["vault-admin"]}`
	if rec := call(http.MethodPut, "/vault/v1/accounts/shadow-rdp/shadow-policy", body); rec.Code != http.StatusOK {
		t.Fatalf("PUT policy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, "/vault/v1/accounts/shadow-rdp/shadow-policy?actorRoles=vault-admin", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"defaultDurationMinutes":20`) {
		t.Fatalf("admin GET policy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, "/vault/v1/shadow-policy/shadow-rdp", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("read updated policy: %d %s", rec.Code, rec.Body.String())
	}
	// ADR-0206: the takeover maximum is set, then kept by a change that does not name it.
	for _, change := range []string{`,"takeoverMaxMinutes":5`, ``} {
		rec := call(http.MethodPut, "/vault/v1/accounts/shadow-rdp/shadow-policy", `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":20`+change+`}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"takeoverMaxMinutes":5`) {
			t.Fatalf("PUT %q: %d %s", change, rec.Code, rec.Body.String())
		}
	}
	if rec := call(http.MethodGet, "/vault/v1/accounts/shadow-rdp/shadow-policy?actorRoles=vault-admin", ""); !strings.Contains(rec.Body.String(), `"takeoverMaxMinutes":5`) {
		t.Fatalf("admin GET: %s", rec.Body.String())
	}
	if rec := call(http.MethodGet, "/vault/v1/shadow-policy/shadow-rdp", ""); !strings.Contains(rec.Body.String(), `"takeover_max_minutes":5`) {
		t.Fatalf("runtime GET: %s", rec.Body.String())
	}
	for _, invalid := range []string{`{"enabled":true}`, `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30,"takeoverMaxMinutes":0}`, `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30,"takeoverMaxMinutes":16}`, `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":61}`, `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30,"unexpected":true}`} {
		if rec := call(http.MethodPut, "/vault/v1/accounts/shadow-rdp/shadow-policy", invalid); rec.Code != http.StatusBadRequest {
			t.Errorf("invalid policy accepted (%s): %d %s", invalid, rec.Code, rec.Body.String())
		}
	}
}

func (okAudit) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return nil
}

func (leakyAudit) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return errors.New("emit-event: dial tcp 10.9.8.2:8082: connection refused")
}
