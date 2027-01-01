// Package interfaces exposes VaultAuthorization and VaultCredentialIssuance
// (proto/vault/v1/vault.proto) over JSON/HTTP.
//
// SANDBOX NOTE: this project's internal transport is specified as gRPC
// (docs/api/grpc/README.md). google.golang.org/grpc and
// google.golang.org/protobuf could not be fetched in this build sandbox —
// see /NOTES_SANDBOX.md at the repo root for the exact network constraint.
// This HTTP/JSON layer implements the same request/response shapes as the
// .proto messages, field for field, so it can be swapped for generated
// gRPC code later without touching internal/application or internal/domain.
package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

type HTTPServer struct {
	svc     *application.VaultService
	metrics http.Handler

	// CallerFromCertificate makes the identity of the proxy redeeming a scope
	// the one in its client certificate (ADR-0010), instead of the one it writes
	// in the request. Set when mutual TLS is on. Left unset, the claim in the
	// body is believed — development only, where nothing authenticates anyone.
	CallerFromCertificate bool
}

// WithMetrics installs the internal PostgreSQL pool metrics handler (ADR-0135).
func (s *HTTPServer) WithMetrics(handler http.Handler) *HTTPServer {
	s.metrics = handler
	return s
}

func NewHTTPServer(svc *application.VaultService) *HTTPServer {
	return &HTTPServer{svc: svc}
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/vault/v1/onboard-account", s.handleOnboardAccount)
	mux.HandleFunc("/vault/v1/rotate", s.handleRotate)
	mux.HandleFunc("/vault/v1/rotate-after-use", s.handleRotateAfterUse)
	mux.HandleFunc("/vault/v1/authorize-scope", s.handleAuthorizeScope)
	mux.HandleFunc("/vault/v1/fetch-credential", s.handleFetchCredential)
	mux.HandleFunc("/vault/v1/accounts", s.handleListAccounts)            // exact path — distinct ServeMux pattern from the subtree below
	mux.HandleFunc("/vault/v1/usable-accounts", s.handleUsableAccounts)   // ADR-0161
	mux.HandleFunc("/vault/v1/accounts/", s.handleAccountItem)            // subtree — GET and DELETE by id
	mux.HandleFunc("/vault/v1/declared-targets", s.handleDeclaredTargets) // ADR-0242, target-discovery only
	mux.HandleFunc("GET /vault/v1/target-declarations", s.handleListDeclarations)
	mux.HandleFunc("POST /vault/v1/target-declarations/{namespace}/{name}/adoption", s.handleAdoptDeclaration)
	mux.HandleFunc("POST /vault/v1/target-declarations/{namespace}/{name}/dismissal", s.handleDismissDeclaration)
	mux.HandleFunc("/vault/v1/shadow-policy/", s.handleGetShadowPolicy) // runtime policy, Session Broker only
	mux.HandleFunc("/healthz", s.handleHealthz)
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics)
	} else {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		})
	}
	return mux
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// -- onboard-account (mirrors POST /vault/accounts, docs/api/rest/openapi.yaml) -------------

type onboardAccountRequest struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Username       string   `json:"username"`
	TargetHost     string   `json:"targetHost"`
	Protocol       string   `json:"protocol"`
	RotationPolicy string   `json:"rotationPolicy"`
	InitialSecret  []byte   `json:"initialSecret"`
	ActorRoles     []string `json:"actorRoles"`
	// ActorID is who asked, as the Gateway verified it: the actor of the audit event (ADR-0242).
	ActorID string `json:"actorId"`

	// ReconciliationAccountID: the account of the same target that can change this one's
	// password (ADR-0037); empty — the account cannot be rotated.
	ReconciliationAccountID string `json:"reconciliationAccountId"`
	// HostKey is required for SSH; VNC/RDP must set a TLS pin after onboarding (ADR-0071).
	HostKey string `json:"hostKey"`
	// RotationIntervalDays: required for rotationPolicy "scheduled", refused otherwise (ADR-0040).
	RotationIntervalDays int `json:"rotationIntervalDays"`
	// ApprovalRequired: sessions wait for another person's approval, with a ticket (ADR-0067).
	ApprovalRequired bool `json:"approvalRequired"`
	// SSHAuthentication: "password" (default) or "certificate", which stores no secret (ADR-0226).
	SSHAuthentication string `json:"sshAuthentication"`
	// DatabaseName: the database a postgresql account opens (ADR-0237); refused for any other.
	DatabaseName string `json:"databaseName"`
	// Kubernetes: the cluster and the container of a kubernetes account (ADR-0238); refused for any other.
	Kubernetes *kubetarget.Target `json:"kubernetes"`
	// Owner: who answers for the account (ADR-0127).
	Owner string `json:"owner"`
	// Site whose agents reach the target (ADR-0250); empty: OpenBastion reaches it itself.
	Site string `json:"site"`
}

func (s *HTTPServer) handleOnboardAccount(w http.ResponseWriter, r *http.Request) {
	var req onboardAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err := s.svc.OnboardPinned(r.Context(), req.ActorRoles, application.OnboardInput{ActorID: req.ActorID, ID: req.ID, Name: req.Name, Username: req.Username,
		TargetHost: req.TargetHost, Protocol: req.Protocol, Policy: domain.RotationPolicy(req.RotationPolicy), InitialSecret: req.InitialSecret,
		ReconciliationAccountID: req.ReconciliationAccountID, HostKey: req.HostKey, RotationIntervalDays: req.RotationIntervalDays,
		ApprovalRequired: req.ApprovalRequired, SSHAuthentication: req.SSHAuthentication, DatabaseName: req.DatabaseName, Kubernetes: req.Kubernetes, Owner: req.Owner, Site: req.Site})
	if err != nil {
		writeAdminError(w, "onboarding account "+req.ID, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

// -- rotate (mirrors POST /vault/accounts/{id}/rotate, docs/api/rest/openapi.yaml) ---------

type rotateRequest struct {
	AccountID  string   `json:"accountId"`
	NewSecret  []byte   `json:"newSecret"`
	ActorRoles []string `json:"actorRoles"`
	// ActorID is who asked, as the Gateway verified it: the actor of the audit events.
	ActorID string `json:"actorId"`
}

func (s *HTTPServer) handleRotate(w http.ResponseWriter, r *http.Request) {
	var req rotateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.svc.RotateAs(r.Context(), req.ActorID, req.ActorRoles, req.AccountID, req.NewSecret); err != nil {
		writeAdminError(w, "rotating account "+req.AccountID, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// -- rotate-after-use: a session on the account ended (ADR-0037), from the Broker ----

type rotateAfterUseRequest struct {
	AccountID string `json:"accountId"`
	SessionID string `json:"sessionId"`
	// EndedAt is when the session ended (ADR-0044): an account rotated since owes nothing, so a
	// repeated notice is harmless. Absent (an older Broker): now.
	EndedAt *time.Time `json:"endedAt"`
}

// handleRotateAfterUse answers 200 once the rotation owed is RECORDED — paid or not, the Vault
// sees it through (ADR-0044); 404 for an account it does not have (nothing is owed); 503 if it
// could not even record it, for the Broker to tell it again.
func (s *HTTPServer) handleRotateAfterUse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req rotateAfterUseRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.AccountID == "" {
		http.Error(w, "the body is not a rotate-after-use request", http.StatusBadRequest)
		return
	}
	endedAt := time.Now()
	if req.EndedAt != nil {
		endedAt = *req.EndedAt
	}
	// The same notice, told until it is recorded, ends the account made for the session (ADR-0240).
	if err := s.svc.EndDatabaseSession(r.Context(), req.SessionID); err != nil {
		log.Printf("password-vault: the end of session %s could not be recorded: %v", req.SessionID, err)
		http.Error(w, "the end of the session could not be recorded, tell it again", http.StatusServiceUnavailable)
		return
	}
	res, err := s.svc.RotateAfterUse(r.Context(), req.AccountID, endedAt)
	if errors.Is(err, domain.ErrNotFound) {
		http.Error(w, "account not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("password-vault: the rotation after session %s of account %s could not be recorded: %v", req.SessionID, req.AccountID, err)
		http.Error(w, "the rotation after use could not be recorded, tell it again", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"owed": res.Owed, "rotated": res.Rotated})
}

// writeAdminError answers a failed administrative operation (ADR-0043): a refusal with its own
// reason, a failure of a dependency — Authorization, a store — with a generic 503 and its
// cause in this log. What a client reads never carries a dependency's text.
func writeAdminError(w http.ResponseWriter, what string, err error) {
	status := adminErrorStatus(err)
	var msg string
	switch {
	case errors.Is(err, domain.ErrNotFound):
		msg = "account not found"
	case errors.Is(err, domain.ErrAlreadyExists):
		msg = domain.ErrAlreadyExists.Error()
	case errors.Is(err, domain.ErrDeclarationNotFound), errors.Is(err, domain.ErrDeclarationChanged), errors.Is(err, application.ErrBadStatusFilter), errors.Is(err, application.ErrBadAccountID),
		errors.Is(err, application.ErrNamespaceNotWatched), errors.Is(err, application.ErrSnapshotRefused):
		msg = err.Error()
	case errors.Is(err, application.ErrCreatorUnreached):
		msg = application.ErrCreatorUnreached.Error() // why is in this log
	case errors.Is(err, application.ErrAuditUnavailable):
		msg = application.ErrAuditUnavailable.Error()
	case errors.Is(err, application.ErrAccessDenied),
		errors.Is(err, application.ErrBadHostKey), errors.Is(err, application.ErrBadTLSPin), errors.Is(err, application.ErrBadTargetDomain), errors.Is(err, application.ErrUnsupportedProtocol), errors.Is(err, application.ErrBadRotationInterval),
		errors.Is(err, application.ErrNoReconciliation), errors.Is(err, application.ErrNoHostKey), errors.Is(err, application.ErrNoTLSPin),
		errors.Is(err, application.ErrBadSSHAuthentication), errors.Is(err, application.ErrErasureNotConfirmed), errors.Is(err, sshcert.ErrAccountID), errors.Is(err, application.ErrNoSSHAuthority), errors.Is(err, application.ErrNoStoredSecret), errors.Is(err, domain.ErrReconcilesOthers),
		errors.Is(err, domain.ErrRotationInProgress), errors.Is(err, application.ErrRotationOff),
		// What the target answered: an administrator configured it, and needs it to act.
		errors.Is(err, application.ErrRotationRefused), errors.Is(err, application.ErrRotationUnverified),
		errors.Is(err, domain.ErrInvalidScreenProfile), errors.Is(err, domain.ErrInvalidShadowPolicy), errors.Is(err, application.ErrNotRDP), errors.Is(err, application.ErrNotSSH), errors.Is(err, application.ErrNoShell),
		errors.Is(err, domain.ErrInvalidKerberos), errors.Is(err, application.ErrKerberosNotRDP), errors.Is(err, application.ErrKerberosNeedsName), errors.Is(err, sshtunnel.ErrInvalidPolicy), errors.Is(err, cmdpolicy.ErrInvalidPolicy), errors.Is(err, judge.ErrInvalidTrial),
		errors.Is(err, domain.ErrInvalidDatabaseName), errors.Is(err, domain.ErrInvalidDatabaseMode), errors.Is(err, application.ErrNotDatabase), errors.Is(err, domain.ErrInvalidDatabaseProfile), errors.Is(err, application.ErrPerSessionEngine), errors.Is(err, application.ErrPerSessionOff), errors.As(err, new(*application.CreatorRefused)),
		errors.Is(err, kubetarget.ErrInvalid), errors.Is(err, kubetarget.ErrInvalidToken), errors.Is(err, application.ErrBadClusterAddress), errors.Is(err, application.ErrNotKubernetes), errors.Is(err, domain.ErrBadOwner), errors.Is(err, application.ErrBadSite), errors.Is(err, application.ErrSiteUnsupported), errors.Is(err, application.ErrSiteRotation):
		msg = err.Error()
	default:
		status, msg = http.StatusServiceUnavailable, "a dependency of the Vault is unavailable: nothing was changed, try again shortly"
	}
	if status >= 500 {
		log.Printf("password-vault: %s: %v", what, err)
	}
	http.Error(w, msg, status)
}

// adminErrorStatus maps a failed account-admin operation (rotate, delete)
// onto an HTTP status: domain.ErrNotFound — unknown OR disabled account, which
// the Vault deliberately does not distinguish — is 404; everything else
// (RBAC denial, Authorization unreachable and therefore fail-closed) stays
// 403, exactly as before. The RBAC check runs before the existence check in
// VaultService, so an unauthorized caller always gets 403 whether or not the
// account exists: the 404 cannot be used to probe which accounts exist.
func adminErrorStatus(err error) int {
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrDeclarationNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrDeclarationChanged):
		return http.StatusConflict
	case errors.Is(err, application.ErrBadStatusFilter), errors.Is(err, application.ErrBadAccountID):
		return http.StatusBadRequest
	case errors.Is(err, application.ErrNamespaceNotWatched):
		return http.StatusForbidden
	case errors.Is(err, application.ErrSnapshotRefused):
		return http.StatusUnprocessableEntity
	case errors.Is(err, application.ErrNoReconciliation), errors.Is(err, domain.ErrRotationInProgress), errors.Is(err, application.ErrNoHostKey), errors.Is(err, application.ErrNoTLSPin),
		errors.Is(err, application.ErrKerberosNeedsName), errors.Is(err, application.ErrNoStoredSecret), errors.Is(err, domain.ErrReconcilesOthers), errors.As(err, new(*application.CreatorRefused)),
		errors.Is(err, application.ErrPerSessionOff), errors.Is(err, application.ErrCreatorUnreached): // a 5xx would reach the administrator without its text
		return http.StatusConflict
	case errors.Is(err, application.ErrRotationRefused), errors.Is(err, application.ErrRotationUnverified):
		return http.StatusBadGateway
	case errors.Is(err, application.ErrRotationOff), errors.Is(err, application.ErrNoSSHAuthority):
		return http.StatusNotImplemented
	case errors.Is(err, application.ErrAuditUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(err, domain.ErrAlreadyExists):
		return http.StatusConflict
	case errors.Is(err, application.ErrBadSSHAuthentication), errors.Is(err, application.ErrErasureNotConfirmed), errors.Is(err, sshcert.ErrAccountID), errors.Is(err, application.ErrBadHostKey), errors.Is(err, application.ErrBadTLSPin), errors.Is(err, application.ErrBadTargetDomain), errors.Is(err, application.ErrUnsupportedProtocol), errors.Is(err, application.ErrBadRotationInterval),
		errors.Is(err, domain.ErrInvalidScreenProfile), errors.Is(err, domain.ErrInvalidShadowPolicy), errors.Is(err, application.ErrNotRDP), errors.Is(err, application.ErrNotSSH), errors.Is(err, application.ErrNoShell),
		errors.Is(err, domain.ErrInvalidKerberos), errors.Is(err, application.ErrKerberosNotRDP), errors.Is(err, sshtunnel.ErrInvalidPolicy), errors.Is(err, cmdpolicy.ErrInvalidPolicy), errors.Is(err, judge.ErrInvalidTrial),
		errors.Is(err, domain.ErrInvalidDatabaseName), errors.Is(err, domain.ErrInvalidDatabaseMode), errors.Is(err, application.ErrNotDatabase), errors.Is(err, domain.ErrInvalidDatabaseProfile), errors.Is(err, application.ErrPerSessionEngine),
		errors.Is(err, kubetarget.ErrInvalid), errors.Is(err, kubetarget.ErrInvalidToken), errors.Is(err, application.ErrBadClusterAddress), errors.Is(err, application.ErrNotKubernetes), errors.Is(err, domain.ErrBadOwner), errors.Is(err, application.ErrBadSite), errors.Is(err, application.ErrSiteUnsupported), errors.Is(err, application.ErrSiteRotation):
		return http.StatusBadRequest
	case errors.Is(err, application.ErrAccessDenied):
		return http.StatusForbidden
	}
	return http.StatusServiceUnavailable
}

// -- authorize-scope (VaultAuthorization.AuthorizeScope) -------------------

type authorizeScopeRequest struct {
	SessionID           string `json:"session_id"`
	PrivilegedAccountID string `json:"privileged_account_id"`
	ProxyServiceID      string `json:"proxy_service_id"`
	TTLSeconds          int    `json:"ttl_seconds"`
	// For an account that makes one for each session (ADR-0240): whose it is, and when it ends.
	OperatorID    string     `json:"operator_id,omitempty"`
	SessionEndsAt *time.Time `json:"session_ends_at,omitempty"`
	// Site the Broker will have the proxy go through (ADR-0250).
	Site string `json:"site,omitempty"`
}

type authorizeScopeResponse struct {
	ScopeToken string    `json:"scope_token"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (s *HTTPServer) handleAuthorizeScope(w http.ResponseWriter, r *http.Request) {
	var req authorizeScopeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	scope := application.ScopeRequest{SessionID: req.SessionID, AccountID: req.PrivilegedAccountID, ProxyServiceID: req.ProxyServiceID,
		TTL: time.Duration(req.TTLSeconds) * time.Second, OperatorID: req.OperatorID, Site: req.Site}
	if req.SessionEndsAt != nil {
		scope.SessionEndsAt = *req.SessionEndsAt
	}
	token, expiresAt, err := s.svc.AuthorizeSessionScope(r.Context(), scope)
	if err != nil {
		// The refusal says its reason by a stable code (ADR-0042): the Broker tells the operator
		// what to do from the code, never from this text.
		if errors.Is(err, application.ErrNoHostKey) {
			writeRefusal(w, http.StatusConflict, RefusalNoPinnedHostKey, err.Error()) // pin it first (ADR-0039)
			return
		}
		if errors.Is(err, application.ErrNoTLSPin) {
			writeRefusal(w, http.StatusConflict, RefusalNoPinnedTLSPin, err.Error()) // pin the graphical target first (ADR-0071)
			return
		}
		if code := sessionAccountRefusal(err); code != "" {
			writeRefusal(w, http.StatusConflict, code, err.Error())
			return
		}
		if errors.Is(err, application.ErrCreatorNeverGiven) {
			writeRefusal(w, http.StatusConflict, RefusalCreator, err.Error())
			return
		}
		writeRefusal(w, http.StatusForbidden, RefusalRefused, err.Error())
		return
	}
	writeJSON(w, authorizeScopeResponse{ScopeToken: token, ExpiresAt: expiresAt})
}

// -- fetch-credential (VaultCredentialIssuance.FetchCredential) ------------
//
// The single endpoint in the whole system that returns secret material —
// ADR-0003. Called only by a proxy, never by the control plane.

type fetchCredentialRequest struct {
	ScopeToken string `json:"scope_token"`
	// CallingProxyID is a claim. With CallerFromCertificate it is optional, and
	// refused if it disagrees with the certificate; without, it is all there is.
	CallingProxyID string `json:"calling_proxy_id"`
	// SSHPublicKey is signed for an account that opens with a certificate (ADR-0226).
	SSHPublicKey string `json:"ssh_public_key"`
}

type fetchCredentialResponse struct {
	CredentialType     string `json:"credential_type"`
	CredentialMaterial []byte `json:"credential_material"`
	// The target identity for the secret: SSH host key or graphical TLS pin/name (ADR-0039, ADR-0071).
	TargetHost string `json:"target_host"`
	// Site whose agents reach target_host (ADR-0250); absent: the proxy reaches it itself.
	Site       string `json:"site,omitempty"`
	HostKey    string `json:"host_key"`
	TargetUser string `json:"target_user"`
	// ClientUser: what a native client calls itself, when target_user was made for its session (ADR-0240).
	ClientUser           string `json:"client_user,omitempty"`
	TLSCertificateSHA256 string `json:"tls_certificate_sha256"`
	TargetDomain         string `json:"target_domain"`
	// The account's realm and KDCs (ADR-0100): set, the session authenticates with Kerberos alone,
	// never NTLM; absent: NTLMv2.
	KerberosRealm      string   `json:"kerberos_realm,omitempty"`
	WindowsLogonDomain string   `json:"windows_logon_domain,omitempty"`
	KerberosKDCs       []string `json:"kerberos_kdcs,omitempty"`
	// The database of the account, and whether a session may write to it (ADR-0237).
	DatabaseName string `json:"database_name,omitempty"`
	DatabaseMode string `json:"database_mode,omitempty"`
	// The cluster and the container of a Kubernetes account (ADR-0238).
	Kubernetes *kubetarget.Target `json:"kubernetes,omitempty"`
}

func (s *HTTPServer) handleFetchCredential(w http.ResponseWriter, r *http.Request) {
	var req fetchCredentialRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	callingProxy := req.CallingProxyID
	if s.CallerFromCertificate {
		// Who is redeeming this scope is a fact the transport established, not a
		// sentence in the request: holding a scope token is not enough to pass
		// for the proxy it was issued to.
		id, ok := mtls.CallerFrom(r.Context())
		if !ok {
			http.Error(w, "caller identity required", http.StatusUnauthorized)
			return
		}
		if req.CallingProxyID != "" && req.CallingProxyID != id {
			http.Error(w, "claimed identity does not match the client certificate", http.StatusForbidden)
			return
		}
		callingProxy = id
	}
	d, err := s.svc.FetchCredential(r.Context(), req.ScopeToken, callingProxy, req.SSHPublicKey)
	if err != nil {
		if errors.Is(err, domain.ErrKeysUnavailable) {
			// A dependency, not a refusal (ADR-0049): the cause — an address, a status — stays
			// in this log.
			log.Printf("password-vault: fetch-credential: %v", err)
			http.Error(w, "the keys that seal the secrets are unavailable: nothing was opened, try again shortly", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, application.ErrSSHAuthorityUnavailable) || errors.Is(err, application.ErrAuditUnavailable) {
			log.Printf("password-vault: fetch-credential: %v", err)
			http.Error(w, "nothing could be delivered: try again shortly", http.StatusServiceUnavailable)
			return
		}
		if code := sessionAccountRefusal(err); code != "" {
			log.Printf("password-vault: fetch-credential: %v", err)
			writeRefusal(w, http.StatusConflict, code, "no account could be created for the session: the log of the Vault says why")
			return
		}
		if errors.Is(err, application.ErrSSHPublicKeyRequired) {
			writeRefusal(w, http.StatusConflict, RefusalSSHPublicKeyRequired, err.Error())
			return
		}
		status := http.StatusForbidden
		if errors.Is(err, application.ErrNoHostKey) || errors.Is(err, application.ErrNoTLSPin) || errors.Is(err, application.ErrKerberosNeedsName) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	response := fetchCredentialResponse{CredentialType: d.Type, CredentialMaterial: d.Material, TargetHost: d.TargetHost, Site: d.Site, HostKey: d.HostKey, TargetUser: d.TargetUser, ClientUser: d.ClientUser, TLSCertificateSHA256: d.TLSCertificateSHA256, TargetDomain: d.TargetDomain}
	if d.DatabaseName != "" {
		response.DatabaseName, response.DatabaseMode = d.DatabaseName, d.DatabaseMode
	}
	response.Kubernetes = d.Kubernetes
	if d.Kerberos != nil {
		response.KerberosRealm, response.WindowsLogonDomain, response.KerberosKDCs = d.Kerberos.Realm, d.Kerberos.WindowsLogonDomain, d.Kerberos.KDCs
	}
	writeJSON(w, response)
}

// -- GET /vault/v1/accounts/{id}, DELETE /vault/v1/accounts/{id} -----------
// (mirrors GET and DELETE /vault/accounts/{id}, docs/api/rest/openapi.yaml)
//
// Metadata only — target host, username, protocol — never a secret, not
// even encrypted. GET is what the Session Broker calls to resolve where
// and as whom to connect, before ever touching the Vault's scope/credential
// endpoints; it returns 404 for a disabled account exactly as for an
// unknown one (application.VaultService.GetAccount), which is what makes
// DELETE below actually block new sessions against the account it disabled.

type accountResponse struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Username       string     `json:"username"`
	TargetHost     string     `json:"targetHost"`
	Protocol       string     `json:"protocol"`
	RotationPolicy string     `json:"rotationPolicy"`
	LastRotatedAt  *time.Time `json:"lastRotatedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	DisabledAt     *time.Time `json:"disabledAt,omitempty"`
	// The pinned host key of the target and its fingerprint (ADR-0039); empty: not pinned.
	HostKey              string `json:"hostKey"`
	HostKeyFingerprint   string `json:"hostKeyFingerprint"`
	TLSCertificateSHA256 string `json:"tlsCertificateSha256"`
	TargetDomain         string `json:"targetDomain"`
	// RotationIntervalDays and NextRotationAt: a scheduled account's cadence and next due
	// time (ADR-0040); absent for any other.
	RotationIntervalDays int        `json:"rotationIntervalDays,omitempty"`
	NextRotationAt       *time.Time `json:"nextRotationAt,omitempty"`
	// RotationFailures: scheduled rotations failed in a row (ADR-0041); absent at 0.
	RotationFailures int `json:"rotationFailures,omitempty"`
	// RotationOwedSince: a session ended and left a rotation owed (ADR-0044); absent: none.
	RotationOwedSince *time.Time `json:"rotationOwedSince,omitempty"`
	// RotationUnconfirmedSince: the last rotation began then, and what the target took is unknown until
	// it is asked again (ADR-0127); absent: nothing is in doubt.
	RotationUnconfirmedSince *time.Time `json:"rotationUnconfirmedSince,omitempty"`
	// Owner: who answers for the account (ADR-0127); absent: nobody is named.
	Owner string `json:"owner,omitempty"`
	// Site whose agents reach the target (ADR-0250); absent: OpenBastion reaches it itself.
	Site string `json:"site,omitempty"`
	// ApprovalRequired: a session waits for another person's approval (ADR-0067).
	ApprovalRequired bool `json:"approvalRequired"`
	// ScreenProfile: what a session on an RDP account may use for its screen (ADR-0132); absent:
	// everything, the graphics pipeline and 32 bits by default.
	ScreenProfile *domain.ScreenProfile `json:"screenProfile,omitempty"`
	// BrowserSFTPPolicy: per-direction browser SFTP opt-ins (ADR-0202); both false by default.
	BrowserSFTPPolicy domain.BrowserSFTPPolicy `json:"browserSftpPolicy"`
	// SSHTunnelPolicy: exact account-scoped TCP destinations allowed for local SSH forwarding (ADR-0204).
	SSHTunnelPolicy sshtunnel.Policy `json:"sshTunnelPolicy"`
	// CommandPolicy: which commands of an SSH or Kubernetes session are permitted, signalled or refused (ADR-0228).
	CommandPolicy cmdpolicy.Policy `json:"commandPolicy"`
	// Kerberos: the realm and KDCs of an RDP account that authenticates with Kerberos alone
	// (ADR-0100); absent: NTLMv2.
	Kerberos *domain.KerberosSettings `json:"kerberos,omitempty"`
	// SSHAuthentication of an SSH account, and the line to install on the target of one that opens
	// with a certificate (ADR-0226).
	SSHAuthentication string `json:"sshAuthentication,omitempty"`
	SSHAuthorityLine  string `json:"sshAuthorityLine,omitempty"`
	// DatabaseName and DatabaseMode of an account that opens a database (ADR-0237); absent: it opens none.
	DatabaseName string `json:"databaseName,omitempty"`
	DatabaseMode string `json:"databaseMode,omitempty"`
	// DatabaseIdentity: who its sessions are on the target, and the profile they get (ADR-0240).
	DatabaseIdentity string `json:"databaseIdentity,omitempty"`
	DatabaseProfile  string `json:"databaseProfile,omitempty"`
	// SessionRefusal: no session opens with the account, and why, a refusal code of authorize-scope
	// (ADR-0240). Said of one account, not in a list; absent: nothing is known against it.
	SessionRefusal string `json:"sessionRefusal,omitempty"`
	// StuckSessionAccounts: how many accounts of past sessions could not be removed from the database
	// (ADR-0240). Said in a list only; absent: none.
	StuckSessionAccounts int `json:"stuckSessionAccounts,omitempty"`
	// Declaration it was adopted from (ADR-0242). Said in a list only; absent: created by hand, or its
	// namespace is no longer watched.
	Declaration *accountDeclaration `json:"declaration,omitempty"`
	// Kubernetes: the cluster and the container of a kubernetes account (ADR-0238); absent: another protocol.
	Kubernetes *kubetarget.Target `json:"kubernetes,omitempty"`
}

// toAccountResponse is the single place that maps domain.PrivilegedAccount
// onto the wire shape — used by both handleAccountItem's GET branch and
// handleListAccounts, so the two can never drift out of sync the way
// rotationPolicy/lastRotatedAt/createdAt had, undetected, until this
// increment (see NOTES_SANDBOX.md: docs/api/rest/openapi.yaml's PrivilegedAccount schema
// documented all three from the start; this HTTP layer never populated
// them).
func (s *HTTPServer) toAccountResponse(a *domain.PrivilegedAccount) accountResponse {
	out := accountResponse{
		ID: a.ID, Name: a.Name, Username: a.Username,
		TargetHost: a.TargetHost, Protocol: a.Protocol, RotationPolicy: string(a.RotationPolicy),
		LastRotatedAt: a.LastRotatedAt, CreatedAt: a.CreatedAt, DisabledAt: a.DisabledAt,
		HostKey: a.HostKey, HostKeyFingerprint: application.HostKeyFingerprint(a.HostKey),
		TLSCertificateSHA256: a.TLSCertificateSHA256, TargetDomain: a.TargetDomain,
		RotationIntervalDays: a.RotationIntervalDays, NextRotationAt: a.RotationDueAt(), RotationFailures: a.RotationFailures, RotationOwedSince: a.RotationOwedSince,
		RotationUnconfirmedSince: a.RotationUnconfirmedSince, Owner: a.Owner, Site: a.Site,
		ApprovalRequired: a.ApprovalRequired, ScreenProfile: a.ScreenProfile, BrowserSFTPPolicy: a.BrowserSFTPPolicy, SSHTunnelPolicy: a.SSHTunnelPolicy, CommandPolicy: a.CommandPolicy, Kerberos: a.Kerberos, Kubernetes: a.Kubernetes,
	}
	if a.Protocol == "ssh" {
		out.SSHAuthentication, out.SSHAuthorityLine = a.SSHAuthentication, s.svc.SSHAuthorityLine(a)
	}
	if domain.IsDatabase(a.Protocol) {
		out.DatabaseName, out.DatabaseMode = a.DatabaseName, a.DatabaseMode
		out.DatabaseIdentity, out.DatabaseProfile = a.DatabaseIdentity, a.DatabaseProfile
	}
	return out
}

func (s *HTTPServer) handleAccountItem(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Path[len("/vault/v1/accounts/"):]
	if id == "" {
		http.Error(w, "missing account id", http.StatusBadRequest)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/host-key"); ok {
		s.handleSetHostKey(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/tls-pin"); ok {
		s.handleSetTLSPin(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/screen-profile"); ok {
		s.handleSetScreenProfile(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/browser-sftp-policy"); ok {
		s.handleSetBrowserSFTPPolicy(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/ssh-tunnel-policy"); ok {
		s.handleSetSSHTunnelPolicy(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/command-policy/trial"); ok {
		s.handleTryCommandPolicy(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/command-policy"); ok {
		s.handleSetCommandPolicy(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/database-identity"); ok {
		s.handleSetDatabaseIdentity(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/session-accounts"); ok {
		s.handleSessionAccounts(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/database-mode"); ok {
		s.handleSetDatabaseMode(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/kubernetes-authority"); ok {
		s.handleSetKubernetesAuthority(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/kubernetes-node-access"); ok {
		s.handleSetKubernetesNodeAccess(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/shadow-policy"); ok {
		s.handleAccountShadowPolicy(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/kerberos"); ok {
		s.handleSetKerberos(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/ssh-authentication"); ok {
		s.handleSetSSHAuthentication(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/owner"); ok {
		s.handleSetOwner(w, r, accountID)
		return
	}
	if accountID, ok := strings.CutSuffix(id, "/approval"); ok {
		s.handleSetApproval(w, r, accountID)
		return
	}

	switch r.Method {
	case http.MethodGet:
		account, err := s.svc.GetAccount(r.Context(), id)
		if err != nil {
			writeAdminError(w, "reading account "+id, err)
			return
		}
		out := s.toAccountResponse(account)
		refused, err := s.svc.OpensNoSession(r.Context(), account)
		if err != nil {
			writeAdminError(w, "reading account "+id, err)
			return
		}
		if refused {
			out.SessionRefusal = RefusalCreator
		}
		writeJSON(w, out)

	case http.MethodDelete:
		// actorRoles travels in the query string, not a JSON body — a
		// DELETE conventionally carries none, unlike onboard/rotate's
		// POST bodies. The Gateway builds this same query parameter
		// (api-gateway/internal/interfaces/http.go).
		actorRoles := splitCommaList(r.URL.Query().Get("actorRoles"))
		if err := s.svc.DisableAccount(r.Context(), r.URL.Query().Get("actorId"), actorRoles, id); err != nil {
			writeAdminError(w, "disabling account "+id, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// -- GET /vault/v1/accounts (mirrors GET /vault/accounts, docs/api/rest/openapi.yaml) -------

type listAccountsResponse struct {
	Items      []accountResponse `json:"items"`
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalItems int               `json:"totalItems"`
}

func (s *HTTPServer) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	actorRoles := splitCommaList(q.Get("actorRoles"))

	// Clamping (page < 1 → 1, pageSize out of [1,100] → defaulted) happens
	// in application.VaultService.ListAccounts, not here — see its doc
	// comment. A missing or unparsable query param becomes 0, which that
	// clamping also handles correctly (0 < minPage/minPageSize).
	accounts, totalItems, err := s.svc.ListAccounts(r.Context(), actorRoles, page, pageSize)
	if err != nil {
		writeAdminError(w, "listing accounts", err)
		return
	}

	// Report the page that was SERVED (same rule ListAccounts applied), not
	// the one requested: a request with no parameters is page 1, size 20.
	page, pageSize = application.ClampPage(page, pageSize)

	stuck, err := s.svc.StuckRemovals(r.Context(), accounts)
	if err != nil {
		writeAdminError(w, "listing accounts", err)
		return
	}
	declared, err := s.svc.DeclarationsOf(r.Context(), accounts)
	if err != nil {
		writeAdminError(w, "listing accounts", err)
		return
	}
	items := make([]accountResponse, 0, len(accounts))
	for _, a := range accounts {
		item := s.toAccountResponse(a)
		item.StuckSessionAccounts, item.Declaration = stuck[a.ID], toAccountDeclaration(declared[a.ID])
		items = append(items, item)
	}
	writeJSON(w, listAccountsResponse{Items: items, Page: page, PageSize: pageSize, TotalItems: totalItems})
}

func splitCommaList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// -- PUT /vault/v1/accounts/{id}/host-key (ADR-0039), from the Gateway ---------

type setHostKeyRequest struct {
	HostKey    string   `json:"hostKey"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleSetHostKey(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setHostKeyRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "the body is not a host key", http.StatusBadRequest)
		return
	}
	fp, err := s.svc.SetHostKey(r.Context(), req.ActorID, req.ActorRoles, accountID, req.HostKey)
	if err != nil {
		writeAdminError(w, "pinning the host key of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"hostKeyFingerprint": fp})
}

// -- PUT /vault/v1/accounts/{id}/tls-pin (ADR-0071), from the Gateway ---------

type setTLSPinRequest struct {
	TLSCertificateSHA256 string   `json:"tlsCertificateSha256"`
	TargetDomain         string   `json:"targetDomain"`
	ActorRoles           []string `json:"actorRoles"`
	ActorID              string   `json:"actorId"`
}

func (s *HTTPServer) handleSetTLSPin(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setTLSPinRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid TLS pin request", http.StatusBadRequest)
		return
	}
	pin, name, err := s.svc.SetTLSPin(r.Context(), req.ActorID, req.ActorRoles, accountID, req.TLSCertificateSHA256, req.TargetDomain)
	if err != nil {
		writeAdminError(w, "pinning the TLS target of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"tlsCertificateSha256": pin, "targetDomain": name})
}

// -- PUT /vault/v1/accounts/{id}/approval (ADR-0067), from the Gateway ---------

type setApprovalRequest struct {
	ApprovalRequired *bool    `json:"approvalRequired"`
	ActorRoles       []string `json:"actorRoles"`
	ActorID          string   `json:"actorId"`
}

func (s *HTTPServer) handleSetApproval(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setApprovalRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || req.ApprovalRequired == nil {
		http.Error(w, "the body is {\"approvalRequired\": true|false}", http.StatusBadRequest)
		return
	}
	if err := s.svc.SetApprovalRequired(r.Context(), req.ActorID, req.ActorRoles, accountID, *req.ApprovalRequired); err != nil {
		writeAdminError(w, "setting the approval of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]bool{"approvalRequired": *req.ApprovalRequired})
}

// -- PUT /vault/v1/accounts/{id}/owner (ADR-0127), from the Gateway ---------

type setOwnerRequest struct {
	Owner      *string  `json:"owner"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleSetOwner(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setOwnerRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || req.Owner == nil {
		http.Error(w, "the body requires owner (empty: nobody)", http.StatusBadRequest)
		return
	}
	if err := s.svc.SetOwner(r.Context(), req.ActorID, req.ActorRoles, accountID, *req.Owner); err != nil {
		writeAdminError(w, "setting the owner of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"owner": *req.Owner})
}

// -- PUT /vault/v1/accounts/{id}/ssh-authentication (ADR-0226), from the Gateway ---------

type setSSHAuthenticationRequest struct {
	SSHAuthentication string `json:"sshAuthentication"`
	// EraseStoredPassword is the caller's word that the stored password may be erased for good.
	EraseStoredPassword bool     `json:"eraseStoredPassword"`
	ActorRoles          []string `json:"actorRoles"`
	ActorID             string   `json:"actorId"`
}

func (s *HTTPServer) handleSetSSHAuthentication(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setSSHAuthenticationRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, application.ErrErasureNotConfirmed.Error(), http.StatusBadRequest)
		return
	}
	if err := s.svc.ConvertToSSHCertificate(r.Context(), req.ActorID, req.ActorRoles, accountID, req.SSHAuthentication, req.EraseStoredPassword); err != nil {
		writeAdminError(w, "converting account "+accountID+" to a certificate", err)
		return
	}
	writeJSON(w, map[string]string{"sshAuthentication": domain.SSHCertificate})
}

// -- PUT /vault/v1/accounts/{id}/screen-profile (ADR-0132), from the Gateway ---------

type setScreenProfileRequest struct {
	// ScreenProfile: the profile; null removes it (everything allowed).
	ScreenProfile *domain.ScreenProfile `json:"screenProfile"`
	ActorRoles    []string              `json:"actorRoles"`
	ActorID       string                `json:"actorId"`
}

func (s *HTTPServer) handleSetScreenProfile(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setScreenProfileRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the body is {\"screenProfile\": {\"channels\": [...], \"defaultChannel\": ..., \"colorDepths\": [...], \"defaultColorDepth\": ...} | null}", http.StatusBadRequest)
		return
	}
	if err := s.svc.SetScreenProfile(r.Context(), req.ActorID, req.ActorRoles, accountID, req.ScreenProfile); err != nil {
		writeAdminError(w, "setting the screen profile of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]*domain.ScreenProfile{"screenProfile": req.ScreenProfile})
}

// -- PUT /vault/v1/accounts/{id}/browser-sftp-policy (ADR-0202) ---------------------

type setBrowserSFTPPolicyRequest struct {
	BrowserSFTPPolicy *struct {
		UploadEnabled   *bool `json:"uploadEnabled"`
		DownloadEnabled *bool `json:"downloadEnabled"`
	} `json:"browserSftpPolicy"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleSetBrowserSFTPPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setBrowserSFTPPolicyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.BrowserSFTPPolicy == nil || req.BrowserSFTPPolicy.UploadEnabled == nil || req.BrowserSFTPPolicy.DownloadEnabled == nil {
		http.Error(w, "the body requires browserSftpPolicy.uploadEnabled and browserSftpPolicy.downloadEnabled booleans", http.StatusBadRequest)
		return
	}
	policy := domain.BrowserSFTPPolicy{UploadEnabled: *req.BrowserSFTPPolicy.UploadEnabled, DownloadEnabled: *req.BrowserSFTPPolicy.DownloadEnabled}
	if err := s.svc.SetBrowserSFTPPolicy(r.Context(), req.ActorID, req.ActorRoles, accountID, policy); err != nil {
		writeAdminError(w, "setting the browser SFTP policy of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]domain.BrowserSFTPPolicy{"browserSftpPolicy": policy})
}

// -- PUT /vault/v1/accounts/{id}/ssh-tunnel-policy (ADR-0204) -----------------------

type setSSHTunnelPolicyRequest struct {
	SSHTunnelPolicy *sshtunnel.Policy `json:"sshTunnelPolicy"`
	ActorRoles      []string          `json:"actorRoles"`
	ActorID         string            `json:"actorId"`
}

func (s *HTTPServer) handleSetSSHTunnelPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setSSHTunnelPolicyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.SSHTunnelPolicy == nil || req.SSHTunnelPolicy.Destinations == nil {
		http.Error(w, "the body requires sshTunnelPolicy.destinations (an empty list disables tunnels)", http.StatusBadRequest)
		return
	}
	policy, err := s.svc.SetSSHTunnelPolicy(r.Context(), req.ActorID, req.ActorRoles, accountID, *req.SSHTunnelPolicy)
	if err != nil {
		writeAdminError(w, "setting the SSH tunnel policy of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]sshtunnel.Policy{"sshTunnelPolicy": policy})
}

// -- PUT /vault/v1/accounts/{id}/database-mode (ADR-0237) ---------------------------

type setDatabaseModeRequest struct {
	DatabaseMode string   `json:"databaseMode"`
	ActorRoles   []string `json:"actorRoles"`
	ActorID      string   `json:"actorId"`
}

func (s *HTTPServer) handleSetDatabaseMode(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setDatabaseModeRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.DatabaseMode == "" {
		http.Error(w, "the body requires databaseMode, read_only or read_write", http.StatusBadRequest)
		return
	}
	if err := s.svc.SetDatabaseMode(r.Context(), req.ActorID, req.ActorRoles, accountID, req.DatabaseMode); err != nil {
		writeAdminError(w, "setting the database mode of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"databaseMode": req.DatabaseMode})
}

// -- PUT /vault/v1/accounts/{id}/database-identity (ADR-0240) -----------------------

type setDatabaseIdentityRequest struct {
	DatabaseIdentity string   `json:"databaseIdentity"`
	DatabaseProfile  string   `json:"databaseProfile"`
	ActorRoles       []string `json:"actorRoles"`
	ActorID          string   `json:"actorId"`
}

func (s *HTTPServer) handleSetDatabaseIdentity(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setDatabaseIdentityRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.DatabaseIdentity != domain.DatabasePerSession {
		http.Error(w, "the body requires databaseIdentity, per_session, and databaseProfile; an account is not made shared again", http.StatusBadRequest)
		return
	}
	if err := s.svc.SetDatabasePerSession(r.Context(), req.ActorID, req.ActorRoles, accountID, req.DatabaseProfile); err != nil {
		writeAdminError(w, "setting the database identity of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"databaseIdentity": domain.DatabasePerSession, "databaseProfile": req.DatabaseProfile})
}

// -- GET /vault/v1/accounts/{id}/session-accounts (ADR-0240) ------------------------

type sessionAccountResponse struct {
	Role       string `json:"role"`
	SessionID  string `json:"sessionId"`
	OperatorID string `json:"operatorId"`
	Profile    string `json:"profile"`
	State      string `json:"state"`
	// SessionEndsAt is when the session ends at the latest.
	SessionEndsAt time.Time  `json:"sessionEndsAt"`
	RemovingSince *time.Time `json:"removingSince,omitempty"`
	Attempts      int        `json:"attempts,omitempty"`
	// Reason of the last removal that failed: a closed code, never the text of the database.
	Reason string `json:"reason,omitempty"`
}

func (s *HTTPServer) handleSessionAccounts(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	made, total, err := s.svc.SessionAccountsOf(r.Context(), splitCommaList(r.URL.Query().Get("actorRoles")), accountID)
	if err != nil {
		writeAdminError(w, "listing the session accounts of account "+accountID, err)
		return
	}
	items := make([]sessionAccountResponse, 0, len(made))
	for _, a := range made {
		items = append(items, sessionAccountResponse{Role: a.Role, SessionID: a.SessionID, OperatorID: a.OperatorID, Profile: a.Profile, State: string(a.State),
			SessionEndsAt: a.EndsAt, RemovingSince: a.RemovingSince, Attempts: a.Attempts, Reason: a.LastError})
	}
	writeJSON(w, map[string]any{"items": items, "totalItems": total, "maxPendingRemovals": domain.MaxPendingRemovals})
}

// -- PUT /vault/v1/accounts/{id}/kubernetes-authority and /kubernetes-node-access (ADR-0238) --

type setKubernetesAuthorityRequest struct {
	Authority  string   `json:"certificateAuthority"`
	ServerName string   `json:"serverName"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleSetKubernetesAuthority(w http.ResponseWriter, r *http.Request, accountID string) {
	var req setKubernetesAuthorityRequest
	if !decodeSetting(w, r, &req, "the body requires certificateAuthority and serverName") {
		return
	}
	target, err := s.svc.SetKubernetesAuthority(r.Context(), req.ActorID, req.ActorRoles, accountID, req.Authority, req.ServerName)
	if err != nil {
		writeAdminError(w, "pinning the cluster of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]string{"certificateAuthority": target.Authority, "serverName": target.ServerName})
}

type setKubernetesNodeAccessRequest struct {
	Allowed    *bool    `json:"nodeAccessAllowed"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleSetKubernetesNodeAccess(w http.ResponseWriter, r *http.Request, accountID string) {
	const need = "the body requires nodeAccessAllowed, true or false"
	var req setKubernetesNodeAccessRequest
	if !decodeSetting(w, r, &req, need) {
		return
	}
	if req.Allowed == nil {
		http.Error(w, need, http.StatusBadRequest)
		return
	}
	target, err := s.svc.SetKubernetesNodeAccess(r.Context(), req.ActorID, req.ActorRoles, accountID, *req.Allowed)
	if err != nil {
		writeAdminError(w, "setting the node access of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]bool{"nodeAccessAllowed": target.NodeAccess})
}

// decodeSetting reads the body of a PUT that sets one thing of an account, or answers.
func decodeSetting(w http.ResponseWriter, r *http.Request, into any, need string) bool {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		http.Error(w, need, http.StatusBadRequest)
		return false
	}
	return true
}

// -- PUT /vault/v1/accounts/{id}/command-policy (ADR-0228) --------------------------

type setCommandPolicyRequest struct {
	CommandPolicy *cmdpolicy.Policy `json:"commandPolicy"`
	ActorRoles    []string          `json:"actorRoles"`
	ActorID       string            `json:"actorId"`
}

func (s *HTTPServer) handleSetCommandPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setCommandPolicyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.CommandPolicy == nil || req.CommandPolicy.Rules == nil || req.CommandPolicy.Otherwise == "" {
		http.Error(w, "the body requires commandPolicy.rules and commandPolicy.otherwise (no rule and allow: every command is permitted)", http.StatusBadRequest)
		return
	}
	policy, err := s.svc.SetCommandPolicy(r.Context(), req.ActorID, req.ActorRoles, accountID, *req.CommandPolicy)
	if err != nil {
		writeAdminError(w, "setting the command policy of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]cmdpolicy.Policy{"commandPolicy": policy})
}

// -- POST /vault/v1/accounts/{id}/command-policy/trial (ADR-0228) -------------------

type tryCommandPolicyRequest struct {
	CommandPolicy *cmdpolicy.Policy `json:"commandPolicy"`
	Lines         []string          `json:"lines"`
	ActorRoles    []string          `json:"actorRoles"`
}

func (s *HTTPServer) handleTryCommandPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req tryCommandPolicyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.CommandPolicy == nil || req.CommandPolicy.Rules == nil || req.CommandPolicy.Otherwise == "" {
		http.Error(w, "the body requires commandPolicy.rules, commandPolicy.otherwise and lines", http.StatusBadRequest)
		return
	}
	results, err := s.svc.TryCommandPolicy(r.Context(), req.ActorRoles, accountID, *req.CommandPolicy, req.Lines)
	if err != nil {
		writeAdminError(w, "trying a command policy on account "+accountID, err)
		return
	}
	writeJSON(w, map[string][]judge.Tried{"results": results})
}

// -- Shadow policy (ADR-0205): runtime read is a dedicated Broker-only route. ----------------

type shadowPolicyRequest struct {
	Enabled                *bool    `json:"enabled"`
	ConsentRequired        *bool    `json:"consentRequired"`
	DefaultDurationMinutes *int     `json:"defaultDurationMinutes"`
	TakeoverMaxMinutes     *int     `json:"takeoverMaxMinutes"` // absent: unchanged (ADR-0206)
	ActorRoles             []string `json:"actorRoles"`
	ActorID                string   `json:"actorId"`
}

type shadowPolicyRuntimeResponse struct {
	AccountID              string `json:"account_id"`
	Enabled                bool   `json:"enabled"`
	ConsentRequired        bool   `json:"consent_required"`
	DefaultDurationMinutes int    `json:"default_duration_minutes"`
	MaxDurationMinutes     int    `json:"max_duration_minutes"`
	TakeoverMaxMinutes     int    `json:"takeover_max_minutes"`
}

func (s *HTTPServer) handleGetShadowPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	accountID := strings.TrimPrefix(r.URL.Path, "/vault/v1/shadow-policy/")
	if accountID == "" || strings.Contains(accountID, "/") {
		http.Error(w, "missing account id", http.StatusBadRequest)
		return
	}
	policy, err := s.svc.GetShadowPolicy(r.Context(), accountID)
	if err != nil {
		writeAdminError(w, "reading Shadow policy for account "+accountID, err)
		return
	}
	writeJSON(w, shadowPolicyRuntimeResponse{
		AccountID: accountID, Enabled: policy.Enabled, ConsentRequired: policy.ConsentRequired,
		DefaultDurationMinutes: policy.DefaultDurationMinutes, MaxDurationMinutes: domain.ShadowMaxDurationMinutes,
		TakeoverMaxMinutes: policy.TakeoverMaxMinutes,
	})
}

func (s *HTTPServer) handleAccountShadowPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	switch r.Method {
	case http.MethodGet:
		policy, err := s.svc.GetShadowPolicyForAdmin(r.Context(), splitCommaList(r.URL.Query().Get("actorRoles")), accountID)
		if err != nil {
			writeAdminError(w, "reading Shadow policy for account "+accountID, err)
			return
		}
		writeJSON(w, map[string]any{
			"accountId":              accountID,
			"enabled":                policy.Enabled,
			"consentRequired":        policy.ConsentRequired,
			"defaultDurationMinutes": policy.DefaultDurationMinutes,
			"maxDurationMinutes":     domain.ShadowMaxDurationMinutes,
			"takeoverMaxMinutes":     policy.TakeoverMaxMinutes,
		})
	case http.MethodPut:
		s.handleSetShadowPolicy(w, r, accountID)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *HTTPServer) handleSetShadowPolicy(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req shadowPolicyRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Enabled == nil || req.ConsentRequired == nil || req.DefaultDurationMinutes == nil {
		http.Error(w, "the body requires enabled, consentRequired and defaultDurationMinutes", http.StatusBadRequest)
		return
	}
	policy := domain.ShadowPolicy{Enabled: *req.Enabled, ConsentRequired: *req.ConsentRequired, DefaultDurationMinutes: *req.DefaultDurationMinutes}
	if req.TakeoverMaxMinutes != nil {
		if *req.TakeoverMaxMinutes == 0 { // zero would read as "unchanged"
			http.Error(w, "takeoverMaxMinutes is between 1 and 15", http.StatusBadRequest)
			return
		}
		policy.TakeoverMaxMinutes = *req.TakeoverMaxMinutes
	}
	policy, err := s.svc.SetShadowPolicy(r.Context(), req.ActorID, req.ActorRoles, accountID, policy)
	if err != nil {
		writeAdminError(w, "setting Shadow policy for account "+accountID, err)
		return
	}
	writeJSON(w, map[string]any{
		"accountId":              accountID,
		"enabled":                policy.Enabled,
		"consentRequired":        policy.ConsentRequired,
		"defaultDurationMinutes": policy.DefaultDurationMinutes,
		"maxDurationMinutes":     domain.ShadowMaxDurationMinutes,
		"takeoverMaxMinutes":     policy.TakeoverMaxMinutes,
	})
}

// -- PUT /vault/v1/accounts/{id}/kerberos (ADR-0100), from the Gateway --------------

type setKerberosRequest struct {
	// Kerberos: the realm and KDCs; null removes them (NTLMv2).
	Kerberos   *domain.KerberosSettings `json:"kerberos"`
	ActorRoles []string                 `json:"actorRoles"`
	ActorID    string                   `json:"actorId"`
}

func (s *HTTPServer) handleSetKerberos(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req setKerberosRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the body is {\"kerberos\": {\"realm\": ..., \"kdcs\": [\"host:port\", ...]} | null}", http.StatusBadRequest)
		return
	}
	stored, err := s.svc.SetKerberos(r.Context(), req.ActorID, req.ActorRoles, accountID, req.Kerberos)
	if err != nil {
		writeAdminError(w, "setting the Kerberos settings of account "+accountID, err)
		return
	}
	writeJSON(w, map[string]*domain.KerberosSettings{"kerberos": stored})
}

// Refusal codes of authorize-scope (ADR-0042): the contract a caller reads.
const (
	RefusalNoPinnedHostKey = "no_pinned_host_key"
	RefusalNoPinnedTLSPin  = "no_pinned_tls_pin"
	RefusalCreator         = "creator_never_given" // ADR-0240
	RefusalRefused         = "refused"
	// Of fetch-credential (ADR-0226): the account has no stored secret, only certificates.
	RefusalSSHPublicKeyRequired = "ssh_public_key_required"
	// Of fetch-credential, for an account that makes one for each session (ADR-0240).
	RefusalSessionAccountFailed  = "session_account_failed"
	RefusalSessionAccountPending = "session_accounts_pending" // too many could not be removed
	RefusalSessionAccountLimit   = "session_accounts_limit"   // one session opened too many connections
	RefusalSessionEnded          = "session_ended"
)

func sessionAccountRefusal(err error) string {
	switch {
	case errors.Is(err, domain.ErrTooManyRemovals):
		return RefusalSessionAccountPending
	case errors.Is(err, domain.ErrTooManySessionAccounts):
		return RefusalSessionAccountLimit
	case errors.Is(err, domain.ErrSessionEnded):
		return RefusalSessionEnded
	case errors.Is(err, application.ErrSessionAccount):
		return RefusalSessionAccountFailed
	}
	return ""
}

// writeRefusal answers status with {"code": code, "error": message}.
func writeRefusal(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "error": message})
}
