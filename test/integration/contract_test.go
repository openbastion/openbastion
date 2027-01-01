package integration_test

// ADR-0050: the internal routes speak HTTP/JSON under mutual TLS, with the field names of the
// messages in proto/ — the contract a gRPC implementation would have. This test holds them to it,
// both ways: a JSON field that is not in its message, or a message field that the route does not
// carry, fails the test unless it is declared below, with its reason. And every struct with
// snake_case JSON fields in a service's interfaces or infrastructure must be in the table: a new
// internal route cannot escape the check.
//
// It reads source, not packages (go/parser, and a small reader of .proto messages): the structs
// are unexported and live in internal packages, which this module may not import.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

type contractPair struct {
	file, goStruct string // the Go file (from the repository root) and its struct
	proto, message string // the .proto file and its message
	// jsonOnly and protoOnly are the declared divergences, field → reason.
	jsonOnly, protoOnly map[string]string
}

// Reasons used more than once.
const (
	whyContext     = "RequestContext is not carried: the caller is the certificate's (ADR-0010), the actor is a flat field"
	whyActor       = "context.actor_user_id, flattened"
	whyTTL         = "a duration rather than an absolute expires_at: the callee's clock decides the end"
	whyExpiresAt   = "carried as ttl_seconds"
	whyNoClipboard = "SSH has no clipboard channel (ADR-0096): the Broker sends false, the SSH proxy has nothing to read"
	whyNoScreen    = "SSH has no screen (ADR-0132): the Broker sends no screen choice, the SSH proxy has nothing to read"
	whySignature   = "the chain signs every event itself (HMAC, ADR-0027); an emitter's signature is not carried"
	whyDetails     = "details carries optional metadata (ADR-0068); this emitter has none to add"
	whyNoResend    = "optional (ADR-0247): this emitter does not send an event again under the same name yet"
	whyEventTime   = "the event's time stays in the chain; the emitter needs only the id"
)

var contractPairs = []contractPair{
	{"services/recording-audit/audit-service/internal/interfaces/http.go", "emitEventRequest", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature}},
	{"services/recording-audit/audit-service/internal/interfaces/http.go", "emitEventResponse", "proto/audit/v1/audit.proto", "EmitEventResponse",
		nil, map[string]string{"ts": whyEventTime}},
	{"services/access/session-broker/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/recording-audit/command-recorder/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/vault/password-vault/internal/interfaces/http.go", "authorizeScopeRequest", "proto/vault/v1/vault.proto", "AuthorizeScopeRequest",
		map[string]string{"ttl_seconds": whyTTL}, map[string]string{"context": whyContext, "expires_at": whyExpiresAt}},
	{"services/access/session-broker/internal/infrastructure/vault_client.go", "authorizeScopeRequestBody", "proto/vault/v1/vault.proto", "AuthorizeScopeRequest",
		map[string]string{"ttl_seconds": whyTTL}, map[string]string{"context": whyContext, "expires_at": whyExpiresAt}},
	{"services/vault/password-vault/internal/interfaces/http.go", "authorizeScopeResponse", "proto/vault/v1/vault.proto", "AuthorizeScopeResponse", nil, nil},
	{"services/access/session-broker/internal/infrastructure/vault_client.go", "authorizeScopeResponseBody", "proto/vault/v1/vault.proto", "AuthorizeScopeResponse", nil, nil},
	{"services/vault/password-vault/internal/interfaces/http.go", "fetchCredentialRequest", "proto/vault/v1/vault.proto", "FetchCredentialRequest", nil, nil},
	{"services/vault/password-vault/internal/interfaces/http.go", "fetchCredentialResponse", "proto/vault/v1/vault.proto", "FetchCredentialResponse",
		nil, map[string]string{"valid_until": "the material is good for one connection; the scope's end was checked when it was redeemed"}},
	{"services/proxy/ssh-proxy/internal/interfaces/http.go", "establishSessionRequest", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, map[string]string{"context": whyContext, "expires_at": whyExpiresAt, "clipboard_to_target": whyNoClipboard, "clipboard_from_target": whyNoClipboard, "screen_channel": whyNoScreen, "color_depth": whyNoScreen, "native": whyNative}},
	{"services/proxy/ssh-proxy/internal/interfaces/http.go", "establishSessionResponse", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse", nil, map[string]string{"ticket_expires_at": whyNative, "native": whyNative}},
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "establishRequest", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, map[string]string{"context": whyContext, "target_host": "the proxy resolves the target from the one-use Vault scope", "target_user": "the proxy resolves the username from the one-use Vault scope", "command_policy": "a screen has no command lines (ADR-0228)", "expires_at": "the HTTP request supplies ttl_seconds; the proxy computes the absolute expiry", "browser_sftp_upload_enabled": whyBrowserSFTP, "browser_sftp_download_enabled": whyBrowserSFTP, "ssh_tunnel_allowed": "RDP/VNC sessions cannot request SSH local forwarding", "ssh_tunnel_policy": "RDP/VNC sessions cannot request SSH local forwarding", "native": whyNative}},
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "establishResponse", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse",
		nil, map[string]string{"command_policy_sha256": "a screen has no command lines (ADR-0228)", "ticket_expires_at": whyNative, "native": whyNative}},
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "revokeRequest", "proto/proxy/v1/proxy_control.proto", "TerminateSessionRequest",
		map[string]string{"ttl_seconds": "how long the proxy must remember the revocation (ADR-0018)"}, map[string]string{"context": whyContext}},
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "revokeResponse", "proto/proxy/v1/proxy_control.proto", "TerminateSessionResponse",
		map[string]string{"tickets_revoked": "the HTTP proxy reports how many pending tickets were revoked", "connections_cut": "the HTTP proxy reports how many active connections were cut"}, map[string]string{"terminated": "the HTTP route returns counts rather than the gRPC boolean"}},
	{"services/proxy/rdp-vnc-proxy/internal/infrastructure/audit_client.go", "auditEventRequest", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/proxy/ssh-proxy/internal/interfaces/http.go", "revokeSessionRequest", "proto/proxy/v1/proxy_control.proto", "TerminateSessionRequest",
		map[string]string{"ttl_seconds": "how long the proxy must remember the revocation (ADR-0018)"},
		map[string]string{"context": whyContext}},
	{"services/proxy/ssh-proxy/internal/interfaces/http.go", "revokeSessionResponse", "proto/proxy/v1/proxy_control.proto", "TerminateSessionResponse",
		map[string]string{"tickets_revoked": "what was cut, for the Broker's log", "connections_cut": "what was cut, for the Broker's log"},
		map[string]string{"terminated": "the status says it: 200 only once nothing of the session is open (ADR-0018)"}},
	{"services/proxy/ssh-proxy/internal/infrastructure/command_recorder_client.go", "wireEntry", "proto/recording/v1/recording.proto", "CommandEntry",
		nil, map[string]string{"kind": whyDatabase, "statement": whyDatabase, "outcome": whyDatabase}},
	{"services/recording-audit/command-recorder/internal/interfaces/http.go", "commandEntryRequest", "proto/recording/v1/recording.proto", "CommandEntry", nil, nil},
	{"services/recording-audit/command-recorder/internal/interfaces/http.go", "entryOutcome", "proto/recording/v1/recording.proto", "StatementOutcome", nil, nil},
	{"services/recording-audit/command-recorder/internal/interfaces/http.go", "recordResponse", "proto/recording/v1/recording.proto", "StreamAck", nil, nil},
	// The Database Proxy (ADR-0237): its establish request names neither the target nor its account.
	{"services/proxy/database-proxy/internal/interfaces/control_http.go", "establishSessionRequest", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, notForDatabases},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "establishVaultTargetSessionRequestBody", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, notForTargets()},
	{"services/proxy/database-proxy/internal/interfaces/control_http.go", "establishSessionResponse", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse",
		nil, map[string]string{"command_policy_sha256": "a database has no command lines (ADR-0228)"}},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "establishVaultTargetSessionResponseBody", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse",
		nil, nil},
	{"services/proxy/database-proxy/internal/interfaces/control_http.go", "revokeSessionRequest", "proto/proxy/v1/proxy_control.proto", "TerminateSessionRequest",
		map[string]string{"ttl_seconds": "how long the proxy must remember the revocation (ADR-0018)"}, map[string]string{"context": whyContext}},
	{"services/proxy/database-proxy/internal/interfaces/control_http.go", "revokeSessionResponse", "proto/proxy/v1/proxy_control.proto", "TerminateSessionResponse",
		map[string]string{"tickets_revoked": "what was cut, for the Broker's log", "connections_cut": "what was cut, for the Broker's log"},
		map[string]string{"terminated": "the status says it: 200 only once nothing of the session is open (ADR-0018)"}},
	{"services/proxy/database-proxy/internal/infrastructure/vault_client.go", "fetchCredentialRequestBody", "proto/vault/v1/vault.proto", "FetchCredentialRequest",
		nil, map[string]string{"ssh_public_key": "a database takes no SSH certificate (ADR-0226)"}},
	{"services/proxy/database-proxy/internal/infrastructure/vault_client.go", "fetchCredentialResponseBody", "proto/vault/v1/vault.proto", "FetchCredentialResponse",
		nil, map[string]string{"kubernetes": whyKubernetes, "valid_until": "the material is good for one connection; the scope's end was checked when it was redeemed", "host_key": "a database is known by its TLS certificate",
			"kerberos_realm": whyKerberosRDP, "kerberos_kdcs": whyKerberosRDP, "windows_logon_domain": whyKerberosRDP}},
	{"services/proxy/database-proxy/internal/infrastructure/recorder_client.go", "wireEntry", "proto/recording/v1/recording.proto", "CommandEntry", nil, nil},
	{"services/proxy/database-proxy/internal/infrastructure/recorder_client.go", "wireOutcome", "proto/recording/v1/recording.proto", "StatementOutcome", nil, nil},
	{"services/proxy/database-proxy/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	// The Kubernetes Proxy (ADR-0238) is told as little.
	{"services/proxy/kubernetes-proxy/internal/interfaces/control_http.go", "establishSessionRequest", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, notForPods},
	{"services/proxy/kubernetes-proxy/internal/interfaces/control_http.go", "establishSessionResponse", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse",
		nil, map[string]string{"native": whyDatabase}},
	{"services/proxy/kubernetes-proxy/internal/interfaces/control_http.go", "revokeSessionRequest", "proto/proxy/v1/proxy_control.proto", "TerminateSessionRequest",
		map[string]string{"ttl_seconds": "how long the proxy must remember the revocation (ADR-0018)"}, map[string]string{"context": whyContext}},
	{"services/proxy/kubernetes-proxy/internal/interfaces/control_http.go", "revokeSessionResponse", "proto/proxy/v1/proxy_control.proto", "TerminateSessionResponse",
		map[string]string{"tickets_revoked": "what was cut, for the Broker's log", "connections_cut": "what was cut, for the Broker's log"},
		map[string]string{"terminated": "the status says it: 200 only once nothing of the session is open (ADR-0018)"}},
	{"services/proxy/kubernetes-proxy/internal/infrastructure/vault_client.go", "fetchCredentialRequestBody", "proto/vault/v1/vault.proto", "FetchCredentialRequest",
		nil, map[string]string{"ssh_public_key": "a cluster takes a service account token (ADR-0238)"}},
	{"services/proxy/kubernetes-proxy/internal/infrastructure/vault_client.go", "fetchCredentialResponseBody", "proto/vault/v1/vault.proto", "FetchCredentialResponse",
		nil, map[string]string{"valid_until": "the material is good for one connection; the scope's end was checked when it was redeemed", "host_key": "a cluster is known by its authority and its name",
			"kerberos_realm": whyKerberosRDP, "kerberos_kdcs": whyKerberosRDP, "windows_logon_domain": whyKerberosRDP, "database_name": whyDatabase, "database_mode": whyDatabase, "client_user": whyDatabase,
			"tls_certificate_sha256": "a cluster is known by its authority and its name", "target_domain": "idem"}},
	{"services/proxy/kubernetes-proxy/internal/infrastructure/recorder_client.go", "wireEntry", "proto/recording/v1/recording.proto", "CommandEntry",
		nil, map[string]string{"kind": whyDatabase, "statement": whyDatabase, "outcome": whyDatabase}},
	{"services/proxy/kubernetes-proxy/internal/infrastructure/recorder_client.go", "commandEntriesAck", "proto/recording/v1/recording.proto", "StreamAck", nil, map[string]string{"entries_received": "the HTTP status says it"}},
	{"services/proxy/kubernetes-proxy/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	// The clients' side of the same routes (they built their bodies as maps before).
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "establishSessionRequestBody", "proto/proxy/v1/proxy_control.proto", "EstablishSessionRequest",
		map[string]string{"ttl_seconds": whyTTL}, map[string]string{"context": whyContext, "expires_at": whyExpiresAt, "native": whyNative}},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "establishSessionResponseBody", "proto/proxy/v1/proxy_control.proto", "EstablishSessionResponse", nil, map[string]string{"ticket_expires_at": whyNative, "native": whyNative}},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "revokeSessionRequestBody", "proto/proxy/v1/proxy_control.proto", "TerminateSessionRequest",
		map[string]string{"ttl_seconds": "how long the proxy must remember the revocation (ADR-0018)"}, map[string]string{"context": whyContext}},
	{"services/proxy/ssh-proxy/internal/infrastructure/vault_client.go", "fetchCredentialRequestBody", "proto/vault/v1/vault.proto", "FetchCredentialRequest", nil, nil},
	{"services/proxy/ssh-proxy/internal/infrastructure/vault_client.go", "fetchCredentialResponseBody", "proto/vault/v1/vault.proto", "FetchCredentialResponse",
		nil, map[string]string{"kubernetes": whyKubernetes, "valid_until": "the material is good for one connection; the scope's end was checked when it was redeemed",
			"kerberos_realm": whyKerberosRDP, "kerberos_kdcs": whyKerberosRDP, "windows_logon_domain": whyKerberosRDP, "database_name": whyDatabase, "database_mode": whyDatabase, "client_user": whyDatabase}},
	{"services/proxy/rdp-vnc-proxy/internal/infrastructure/vault_client.go", "fetchCredentialRequestBody", "proto/vault/v1/vault.proto", "FetchCredentialRequest",
		nil, map[string]string{"ssh_public_key": "a screen target takes no SSH certificate (ADR-0226)"}},
	{"services/proxy/rdp-vnc-proxy/internal/infrastructure/vault_client.go", "fetchCredentialResponseBody", "proto/vault/v1/vault.proto", "FetchCredentialResponse",
		nil, map[string]string{"kubernetes": whyKubernetes, "database_name": whyDatabase, "database_mode": whyDatabase, "client_user": whyDatabase, "valid_until": "the material is good for one connection; the scope's end was checked when it was redeemed"}},
	{"services/proxy/ssh-proxy/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature}},
	{"services/vault/password-vault/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	// ADR-0064: the Authentication Service writes logins and the second factor's gestures.
	{"services/access/authentication/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	// ADR-0225: the Authorization Service writes the policies it creates.
	{"services/access/authorization/internal/infrastructure/audit_client.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	// ADR-0070: the Video Recorder's clients of the Authorization and Audit routes. It sends details:
	// the range a read served (ADR-0093).
	{"services/recording-audit/video-recorder/internal/infrastructure/http_clients.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/recording-audit/video-recorder/internal/infrastructure/http_clients.go", "emitEventResponseBody", "proto/audit/v1/audit.proto", "EmitEventResponse",
		nil, map[string]string{"ts": whyEventTime}},
	// ADR-0097: action-bound MFA step-up uses the Authentication contract over mTLS.
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "actionRequestContext", "proto/common/v1/common.proto", "RequestContext",
		nil, map[string]string{"trace_id": "no trace context is propagated by this HTTP adapter", "actor_roles": "the Broker's roles are independently checked by Authorization", "calling_service_id": "the caller is authenticated by its mTLS certificate, not a body field"}},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionStartRequest", "proto/authentication/v1/action_step_up.proto", "StartMFAActionStepUpRequest", nil, nil},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionStartResponse", "proto/authentication/v1/action_step_up.proto", "StartMFAActionStepUpResponse", nil, nil},
	{"services/access/api-gateway/internal/interfaces/http_user_admin.go", "accountChallengeUpstream", "proto/authentication/v1/action_step_up.proto", "StartMFAActionStepUpResponse", nil, nil},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionVerifyRequest", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpRequest", nil, nil},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionVerifyResponse", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpResponse", nil, nil},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionConsumeRequest", "proto/authentication/v1/action_step_up.proto", "ConsumeMFAActionGrantRequest", nil, nil},
	{"services/access/authentication/internal/interfaces/mfa_action_http.go", "mfaActionConsumeResponse", "proto/authentication/v1/action_step_up.proto", "ConsumeMFAActionGrantResponse", nil, nil},
	{"services/access/session-broker/internal/infrastructure/mfa_action_client.go", "mfaActionRequestContext", "proto/common/v1/common.proto", "RequestContext",
		nil, map[string]string{"trace_id": "no trace context is propagated by this HTTP adapter", "actor_roles": "the Broker checks the roles with Authorization before calling Authentication", "calling_service_id": "the caller is authenticated by its mTLS certificate, not a body field"}},
	{"services/access/session-broker/internal/infrastructure/mfa_action_client.go", "mfaActionStartRequestBody", "proto/authentication/v1/action_step_up.proto", "StartMFAActionStepUpRequest", nil, nil},
	{"services/access/session-broker/internal/infrastructure/mfa_action_client.go", "mfaActionVerifyRequestBody", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpRequest", nil, nil},
	{"services/access/session-broker/internal/infrastructure/mfa_action_client.go", "mfaActionConsumeRequestBody", "proto/authentication/v1/action_step_up.proto", "ConsumeMFAActionGrantRequest", nil, nil},
	{"services/access/session-broker/internal/infrastructure/mfa_action_client.go", "mfaActionConsumeResponseBody", "proto/authentication/v1/action_step_up.proto", "ConsumeMFAActionGrantResponse", nil, nil},
	// ADR-0138: hierarchy and approval contracts. Route IDs are deliberately derived from the path.
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowRequestContext", "proto/common/v1/common.proto", "RequestContext", nil, map[string]string{"trace_id": "no trace context is propagated by this HTTP adapter", "calling_service_id": "the caller is authenticated by its mTLS certificate, not a body field"}},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowManagerRelation", "proto/workflow/v1/approval_workflow.proto", "ManagerRelation", nil, nil},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowHierarchyPage", "proto/workflow/v1/approval_workflow.proto", "ListHierarchyResponse", nil, nil},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowDirectReport", "proto/workflow/v1/approval_workflow.proto", "DirectReport", nil, nil},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowReportsPage", "proto/workflow/v1/approval_workflow.proto", "ListDirectReportsResponse", nil, nil},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowSetManagerRequest", "proto/workflow/v1/approval_workflow.proto", "SetManagerRequest", nil, map[string]string{"user_id": "the user ID is carried in the HTTP route path"}},
	{"services/access/api-gateway/internal/interfaces/approval_hierarchy.go", "workflowDeleteManagerRequest", "proto/workflow/v1/approval_workflow.proto", "DeleteManagerRequest", nil, map[string]string{"user_id": "the user ID is carried in the HTTP route path"}},
	{"services/access/authentication/internal/interfaces/http.go", "userAuthorizationContextResponse", "proto/authentication/v1/user_directory.proto", "UserAuthorizationContext", nil, nil},
	{"services/access/workflow-service/internal/infrastructure/http_clients.go", "userAuthorizationContextResponse", "proto/authentication/v1/user_directory.proto", "UserAuthorizationContext", nil, nil},
	{"services/access/session-broker/internal/infrastructure/user_directory_client.go", "userAuthorizationContextResponse", "proto/authentication/v1/user_directory.proto", "UserAuthorizationContext", nil, nil},
	{"pkg/agentlink/client.go", "TunnelRequest", "proto/agent/v1/control.proto", "TunnelRequest", nil, nil},
	{"pkg/agentlink/client.go", "TunnelError", "proto/agent/v1/control.proto", "TunnelError", nil, nil},
	{"pkg/agentlink/message.go", "Message", "proto/agent/v1/control.proto", "AgentMessage", nil, nil},
	{"services/proxy/agent-control/internal/infrastructure/http_clients.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest", map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/recording-audit/host-telemetry/internal/infrastructure/http_clients.go", "emitEventRequestBody", "proto/audit/v1/audit.proto", "EmitEventRequest", map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"pkg/agentlink/hostevents/hostevents.go", "EnrollRequest", "proto/agent/v1/host_events.proto", "HostEnrollRequest", nil, nil},
	{"pkg/agentlink/hostevents/hostevents.go", "EnrollAnswer", "proto/agent/v1/host_events.proto", "HostEnrollAnswer", nil, nil},
	{"pkg/agentlink/hostevents/hostevents.go", "Batch", "proto/agent/v1/host_events.proto", "HostEventBatch", nil, nil},
	{"pkg/agentlink/hostevents/hostevents.go", "Ack", "proto/agent/v1/host_events.proto", "HostEventAck", nil, nil},
	{"pkg/agentlink/hostevents/hostevents.go", "Event", "proto/agent/v1/host_events.proto", "HostEvent", nil, nil},
	{"pkg/agentlink/hostevents/hostevents.go", "File", "proto/agent/v1/host_events.proto", "WatchedFile", nil, nil},
	{"services/access/workflow-service/internal/infrastructure/http_clients.go", "auditEmitEventRequest", "proto/audit/v1/audit.proto", "EmitEventRequest", map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
	{"services/access/workflow-service/internal/interfaces/http.go", "requestContext", "proto/common/v1/common.proto", "RequestContext", nil, map[string]string{"trace_id": "no trace context is propagated by this HTTP adapter", "calling_service_id": "the caller is authenticated by its mTLS certificate, not a body field"}},
	{"services/access/workflow-service/internal/interfaces/http.go", "setManagerRequest", "proto/workflow/v1/approval_workflow.proto", "SetManagerRequest", nil, map[string]string{"user_id": "the user ID is carried in the HTTP route path"}},
	{"services/access/workflow-service/internal/interfaces/http.go", "deleteManagerRequest", "proto/workflow/v1/approval_workflow.proto", "DeleteManagerRequest", nil, map[string]string{"user_id": "the user ID is carried in the HTTP route path"}},
	{"services/access/workflow-service/internal/interfaces/http.go", "managerRelationResponse", "proto/workflow/v1/approval_workflow.proto", "ManagerRelation", nil, nil},
	{"services/access/workflow-service/internal/interfaces/http.go", "hierarchyPageResponse", "proto/workflow/v1/approval_workflow.proto", "ListHierarchyResponse", nil, nil},
	{"services/access/workflow-service/internal/interfaces/http.go", "directReportResponse", "proto/workflow/v1/approval_workflow.proto", "DirectReport", nil, nil},
	{"services/access/workflow-service/internal/interfaces/http.go", "directReportsPageResponse", "proto/workflow/v1/approval_workflow.proto", "ListDirectReportsResponse", nil, nil},
	{"services/access/workflow-service/internal/interfaces/approval_http.go", "createApprovalHTTPRequest", "proto/workflow/v1/approval_workflow.proto", "CreateApprovalRequestRequest", nil, nil},
	{"services/access/workflow-service/internal/interfaces/approval_http.go", "decideApprovalHTTPRequest", "proto/workflow/v1/approval_workflow.proto", "DecideApprovalRequest", nil, map[string]string{"request_id": "the request ID is carried in the HTTP route path"}},
	{"services/access/workflow-service/internal/interfaces/approval_http.go", "cancelApprovalHTTPRequest", "proto/workflow/v1/approval_workflow.proto", "CancelApprovalRequest", nil, map[string]string{"request_id": "the request ID is carried in the HTTP route path"}},
	{"services/access/workflow-service/internal/interfaces/approval_http.go", "approvalRequestResponse", "proto/workflow/v1/approval_workflow.proto", "ApprovalRequest", nil, nil},
	{"services/access/workflow-service/internal/interfaces/approval_http.go", "approvalPageResponse", "proto/workflow/v1/approval_workflow.proto", "ListPendingApprovalsResponse", map[string]string{"truncated": "HTTP pagination metadata indicating the bounded scan window"}, nil},
	{"pkg/cmdguard/review_client.go", "commandReviewRequest", "proto/access/v1/session_orchestration.proto", "RequestCommandReviewRequest", nil, nil},
	{"pkg/cmdguard/review_client.go", "commandReviewStatus", "proto/access/v1/session_orchestration.proto", "CommandReviewStatus", nil, map[string]string{"decision_expires_at": "the proxy asks until the Broker says expired, and does not use the time"}},
	{"pkg/cmdguard/review_client.go", "commandReviewClaim", "proto/access/v1/session_orchestration.proto", "ClaimCommandReviewRequest", nil, map[string]string{"review_id": "the review ID is carried in the HTTP route path"}},
	{"pkg/cmdguard/review_client.go", "commandReviewCancel", "proto/access/v1/session_orchestration.proto", "CancelCommandReviewRequest", nil, map[string]string{"review_id": "the review ID is carried in the HTTP route path"}},
	{"services/proxy/ssh-proxy/internal/infrastructure/command_recorder_client.go", "commandEntriesAck", "proto/recording/v1/recording.proto", "StreamAck", nil, map[string]string{"entries_received": "the HTTP status says it"}},
	{"services/access/session-broker/internal/interfaces/command_reviews.go", "commandReviewCreateRequest", "proto/access/v1/session_orchestration.proto", "RequestCommandReviewRequest", nil, nil},
	{"services/access/session-broker/internal/interfaces/recognise_login.go", "recogniseLoginBody", "proto/access/v1/session_orchestration.proto", "RecogniseLoginRequest", nil, nil},
	{"services/access/session-broker/internal/interfaces/recognise_login.go", "recogniseLoginResponse", "proto/access/v1/session_orchestration.proto", "RecogniseLoginResponse", nil, nil},
	{"services/recording-audit/host-telemetry/internal/infrastructure/http_clients.go", "recogniseLoginRequest", "proto/access/v1/session_orchestration.proto", "RecogniseLoginRequest", nil, nil},
	{"services/recording-audit/host-telemetry/internal/infrastructure/http_clients.go", "recogniseLoginResponse", "proto/access/v1/session_orchestration.proto", "RecogniseLoginResponse", nil, nil},
	{"services/access/session-broker/internal/interfaces/command_reviews.go", "commandReviewStatusResponse", "proto/access/v1/session_orchestration.proto", "CommandReviewStatus", nil, nil},
	{"services/access/session-broker/internal/interfaces/command_reviews.go", "commandReviewClaimRequest", "proto/access/v1/session_orchestration.proto", "ClaimCommandReviewRequest", nil, map[string]string{"review_id": "the review ID is carried in the HTTP route path"}},
	{"services/access/session-broker/internal/interfaces/command_reviews.go", "commandReviewCancelRequest", "proto/access/v1/session_orchestration.proto", "CancelCommandReviewRequest", nil, map[string]string{"review_id": "the review ID is carried in the HTTP route path"}},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowContext", "proto/common/v1/common.proto", "RequestContext", nil, map[string]string{"trace_id": "no trace context is propagated by this HTTP adapter", "calling_service_id": "the caller is authenticated by its mTLS certificate, not a body field"}},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowCreateRequest", "proto/workflow/v1/approval_workflow.proto", "CreateApprovalRequestRequest", nil, nil},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowDecisionRequest", "proto/workflow/v1/approval_workflow.proto", "DecideApprovalRequest", nil, map[string]string{"request_id": "the request ID is carried in the HTTP route path"}},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowCancelRequest", "proto/workflow/v1/approval_workflow.proto", "CancelApprovalRequest", nil, map[string]string{"request_id": "the request ID is carried in the HTTP route path"}},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowRequestResponse", "proto/workflow/v1/approval_workflow.proto", "ApprovalRequest", nil, nil},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowManagerResponse", "proto/workflow/v1/approval_workflow.proto", "ManagerRelation", nil, nil},
	{"services/access/session-broker/internal/infrastructure/workflow_client.go", "workflowPageResponse", "proto/workflow/v1/approval_workflow.proto", "ListPendingApprovalsResponse", map[string]string{"truncated": "HTTP pagination metadata indicating the bounded scan window"}, nil},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "injectVaultSecretRequestBody", "proto/proxy/v1/proxy_control.proto", "InjectVaultSecretRequest", nil,
		map[string]string{"context": whyContext}},
	{"services/access/session-broker/internal/infrastructure/proxy_client.go", "authorizePasteRequestBody", "proto/proxy/v1/proxy_control.proto", "AuthorizePasteRequest", nil,
		map[string]string{"context": whyContext}},
	{"services/proxy/ssh-proxy/internal/interfaces/http.go", "injectVaultSecretRequest", "proto/proxy/v1/proxy_control.proto", "InjectVaultSecretRequest", nil,
		map[string]string{"context": whyContext}},
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "injectVaultSecretRequest", "proto/proxy/v1/proxy_control.proto", "InjectVaultSecretRequest", nil,
		map[string]string{"context": whyContext}},
	// ADR-0133: the Broker's grant of one operator paste; no text crosses it.
	{"services/proxy/rdp-vnc-proxy/internal/interfaces/http.go", "authorizePasteRequest", "proto/proxy/v1/proxy_control.proto", "AuthorizePasteRequest", nil,
		map[string]string{"context": whyContext}},
	// ADR-0097: the Gateway/Broker proof DTOs are intentionally narrower than the full Authentication RPC.
	{"services/access/session-broker/internal/interfaces/http.go", "secretStepUpRequest", "proto/authentication/v1/action_step_up.proto", "StartMFAActionStepUpRequest",
		map[string]string{"callerId": "verified actor identity, flattened by the Gateway", "actorRoles": "verified roles are flattened for Broker authorization"},
		map[string]string{"context": "the Broker reconstructs RequestContext from the verified caller and mTLS identity", "session_id": "derived from the route and stored session", "account_id": "derived from the stored session", "protocol": "derived from the stored session", "action": "fixed to secret:inject by the Broker"}},
	{"services/access/session-broker/internal/interfaces/http.go", "secretInjectionRequest", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpRequest",
		map[string]string{"callerId": "verified actor identity, flattened by the Gateway", "actorRoles": "verified roles are flattened for Broker authorization"},
		map[string]string{"context": "the Broker reconstructs RequestContext from the verified caller and mTLS identity", "session_id": "derived from the route and stored session", "account_id": "derived from the stored session", "protocol": "derived from the stored session", "action": "fixed to secret:inject by the Broker"}},
	{"services/access/api-gateway/internal/interfaces/http.go", "secretInjectionProofRequest", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpRequest", nil,
		map[string]string{"context": "the Gateway derives actor context from the verified bearer token", "session_id": "derived from the route", "account_id": "derived from the stored session in Broker", "protocol": "derived from the stored session in Broker", "action": "fixed to secret:inject by the Broker"}},
	{"services/access/api-gateway/internal/interfaces/http.go", "secretInjectionBrokerRequest", "proto/authentication/v1/action_step_up.proto", "VerifyMFAActionStepUpRequest",
		map[string]string{"callerId": "verified actor identity, flattened by the Gateway", "actorRoles": "verified roles are flattened for Broker authorization"},
		map[string]string{"context": "the Broker reconstructs RequestContext from the verified caller and mTLS identity", "session_id": "derived from the route and stored session", "account_id": "derived from the stored session", "protocol": "derived from the stored session", "action": "fixed to secret:inject by the Broker"}},
	{"services/access/api-gateway/internal/interfaces/http_audit.go", "gatewayAuditEventRequest", "proto/audit/v1/audit.proto", "EmitEventRequest",
		map[string]string{"actor_id": whyActor}, map[string]string{"context": whyContext, "signature": whySignature, "request_id": whyNoResend}},
}

// notMirrored are internal JSON structs with no message in proto/, each with its reason.
var notMirrored = map[string]string{
	"command-recorder/typedEntry":                "what is sealed in the store for a statement or its outcome (ADR-0237); never on the wire",
	"session-broker/takeoverControlRequestBody":  "ADR-0206 private mTLS Broker-to-Proxy control request; its HTTP/JSON shape is documented with the takeover control contract, no Protobuf RPC added",
	"session-broker/prepareTakeoverRequestBody":  "ADR-0206 private mTLS Broker-to-Proxy preparation request; the proxy ticket remains server-side and no Protobuf RPC is added",
	"session-broker/revokeTakeoverResponseBody":  "ADR-0206 private mTLS Proxy revocation acknowledgement consumed only by the Session Broker",
	"session-broker/prepareTakeoverResponseBody": "ADR-0206 private mTLS Proxy preparation response; one-use proxy capability is retained server-side",
	"rdp-vnc-proxy/takeoverEndedRequest":         "ADR-0206 private mTLS Proxy-to-Broker closure callback; Broker records the terminal state and audit event",
	"rdp-vnc-proxy/revokeTakeoverRequest":        "ADR-0206 private mTLS Broker-to-Proxy revocation request; no Protobuf RPC added",
	"rdp-vnc-proxy/prepareTakeoverRequest":       "ADR-0206 private mTLS Broker-to-Proxy preparation request; no Protobuf RPC added",
	"rdp-vnc-proxy/activateTakeoverRequest":      "ADR-0206 private mTLS Broker-to-Proxy activation request; no Protobuf RPC added",
	"session-broker/takeoverStepUpBody":          "ADR-0206 private Gateway-to-Broker identity envelope; callerId and actorRoles are injected from verified JWT, not user-controlled JSON",
	"session-broker/takeoverRequestBody":         "ADR-0206 private Gateway-to-Broker request envelope; callerId and actorRoles are injected from verified identity and MFA proof remains action-bound",
	"session-broker/takeoverDecisionBody":        "ADR-0206 private requester-consent envelope; callerId is injected from verified JWT",
	"session-broker/takeoverStepUpResponse":      "ADR-0206 private Broker-to-Gateway MFA action challenge; no Protobuf RPC added for this HTTP-only security action",
	"session-broker/takeoverResponse":            "ADR-0206 internal HTTP projection of the signed takeover request; public JSON contract is in docs/api/rest/openapi.yaml",
	"session-broker/shadowNotificationAckBody":   "ADR-0205 private Gateway-to-Broker identity envelope; callerId is injected from verified JWT, not user-controlled JSON",
	"session-broker/shadowEndedBody":             "ADR-0205 private mTLS-only Proxy closure callback; Broker computes duration and persists signed audit outbox, no public API or Protobuf RPC",
	"rdp-vnc-proxy/shadowEndedRequest":           "ADR-0205 private RDP/VNC Proxy-to-Broker mTLS closure callback; contains session/request/reason only, never duration",
	"api-gateway/brokerShadowAttachTicket":       "ADR-0205 internal Broker-to-Gateway mTLS response; Gateway retains proxy_ticket and proxy_endpoint server-side and exposes only the one-shot application ticket",
	"session-broker/establishShadowRequestBody":  "ADR-0205 internal HTTP/JSON adapter to the RDP/VNC Proxy mTLS endpoint; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"session-broker/establishShadowResponseBody": "ADR-0205 proxy-only one-use capability returned to the Broker over mTLS and retained server-side by Gateway; not a public API or Protobuf response",
	"session-broker/revokeShadowRequestBody":     "ADR-0205 internal HTTP/JSON revocation adapter to the RDP/VNC Proxy mTLS endpoint; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"session-broker/renewShadowRequestBody":      "ADR-0205 internal HTTP/JSON lease-renewal adapter to the RDP/VNC Proxy mTLS endpoint; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"session-broker/renewShadowResponseBody":     "ADR-0205 internal HTTP/JSON lease-renewal acknowledgement from the RDP/VNC Proxy over mTLS; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"rdp-vnc-proxy/renewShadowRequest":           "ADR-0205 private mTLS-only Proxy lease-renewal request; contains the opaque lease and absolute observation deadline, no public API or Protobuf RPC",
	"rdp-vnc-proxy/renewShadowResponse":          "ADR-0205 private mTLS-only Proxy lease-renewal acknowledgement; exposes only the resulting lease expiry, no public API or Protobuf RPC",
	"session-broker/shadowAttachTicketResponse":  "ADR-0205 internal Broker-to-Gateway mTLS response carrying proxy_ticket, proxy_endpoint and request_id; Gateway retains them server-side and exposes only the one-shot application ticket",
	"session-broker/attestRequestBody": "the heads of the session metadata (ADR-0116), described in docs/api/internal/audit-service.md, not in proto/; " +
		"client and server agree field for field across real processes (TestPostgresFlow_AChangeOfASessionMovesItsHeadInTheAuditService)",
	"audit-service/attestRequest":                            "idem — the Audit Service's side",
	"api-gateway/approvalHierarchyAccessRequest":             "Authorization CheckAccess HTTP/JSON request; the authorization service contract is documented in docs/api/grpc/README.md §8 and has no Protobuf message",
	"api-gateway/directoryUsersAccessRequest":                "ADR-0214 Gateway-to-Authorization CheckAccess HTTP/JSON request; same documented authorization contract in docs/api/grpc/README.md §8, no Protobuf message",
	"api-gateway/directoryUsersAccessResponse":               "ADR-0214 Gateway-to-Authorization CheckAccess HTTP/JSON response; bounded decision DTO for the documented HTTP contract, no Protobuf message",
	"api-gateway/directoryUserUpstream":                      "ADR-0214 Gateway-to-Authentication batch profile response; allowlisted id/display_name projection over the dedicated mTLS HTTP route, not a Protobuf RPC",
	"authentication/resolveUserProfile":                      "ADR-0214 Authentication batch profile HTTP response; allowlisted id/display_name projection, deliberately separate from UserAuthorizationContext and not a Protobuf RPC",
	"api-gateway/approvalHierarchyAccessResponse":            "Authorization CheckAccess HTTP/JSON response; the authorization service contract is documented in docs/api/grpc/README.md §8 and has no Protobuf message",
	"api-gateway/activityReportUpstreamRequest":              "requête HTTP/JSON interne du relevé d'activité (ADR-0160) vers l'Audit Service, décrite dans docs/api/internal/audit-service.md ; actor_id vient du jeton vérifié ; pas de RPC Protobuf ajouté",
	"api-gateway/userAccountUpstream":                        "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; lu strictement par la Gateway, jamais une empreinte de mot de passe",
	"api-gateway/userActivationUpstream":                     "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; porte le code d'activation, une fois",
	"api-gateway/accountsPageUpstream":                       "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; lu strictement par la Gateway",
	"api-gateway/accountCreationUpstream":                    "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; actor_user_id vient du jeton vérifié",
	"api-gateway/accountChangeUpstream":                      "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; actor_user_id vient du jeton vérifié",
	"authentication/accountCreateRequest":                    "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; actor_user_id vient de la Gateway",
	"authentication/accountChangeRequest":                    "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; actor_user_id vient de la Gateway",
	"authentication/accountCodeResponse":                     "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; porte le code d'activation, une fois",
	"authentication/accountResponse":                         "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; jamais une empreinte de mot de passe",
	"authentication/accountSearchResponse":                   "corps HTTP/JSON interne de l'administration des comptes (ADR-0229), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté",
	"authorization/createdPolicy":                            "la politique à créer dans le corps policy-proof (ADR-0232), décrite dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté",
	"authorization/policyProofRequest":                       "corps HTTP/JSON interne du second facteur d'un retrait de politique (ADR-0231), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; actor_user_id vient de la Gateway",
	"authorization/policyProofChallenge":                     "corps HTTP/JSON interne du second facteur d'un retrait de politique (ADR-0231), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté",
	"authentication/createdPolicy":                           "la politique à créer dans le corps policy-proof (ADR-0232), décrite dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté",
	"authentication/claims":                                  "the claims of the token this service signs and alone reads (second_factor: ADR-0236); never a message between services",
	"authentication/policyProofRequest":                      "corps HTTP/JSON interne du second facteur d'un retrait de politique (ADR-0231), décrit dans docs/api/grpc/README.md § 27 ; pas de RPC Protobuf ajouté ; ouvert au seul certificat authorization",
	"api-gateway/myActivityUpstreamRequest":                  "requête HTTP/JSON interne de l'activité d'un utilisateur (ADR-0163) vers l'Audit Service, décrite dans docs/api/internal/audit-service.md ; actor_id et login_name viennent du jeton vérifié ; pas de RPC Protobuf ajouté",
	"api-gateway/myActivityUpstream":                         "réponse HTTP/JSON interne de l'activité d'un utilisateur (ADR-0163), lue strictement par la Gateway (champs inconnus refusés) ; décrite dans docs/api/internal/audit-service.md",
	"api-gateway/myActivityUpstreamEvent":                    "un événement de la réponse HTTP/JSON interne de l'activité (ADR-0163), six champs, lu strictement ; décrit dans docs/api/internal/audit-service.md",
	"api-gateway/terminateBatchJSON":                         "réponse de la terminaison groupée (ADR-0224), HTTP/JSON seulement, décrite dans docs/api/grpc/README.md ; pas de RPC Protobuf ajouté",
	"api-gateway/terminateBatchResultJSON":                   "résultat par session, dans la réponse de la terminaison groupée (ADR-0224), HTTP/JSON seulement, décrite dans docs/api/grpc/README.md ; pas de RPC Protobuf ajouté",
	"session-broker/terminateBatchRequest":                   "requête interne, identité tirée du jeton par la Gateway, de la terminaison groupée (ADR-0224), HTTP/JSON seulement, décrite dans docs/api/grpc/README.md ; pas de RPC Protobuf ajouté",
	"session-broker/terminateBatchResponse":                  "réponse de la terminaison groupée (ADR-0224), HTTP/JSON seulement, décrite dans docs/api/grpc/README.md ; pas de RPC Protobuf ajouté",
	"session-broker/terminateBatchResult":                    "résultat par session, dans la réponse de la terminaison groupée (ADR-0224), HTTP/JSON seulement, décrite dans docs/api/grpc/README.md ; pas de RPC Protobuf ajouté",
	"api-gateway/auditJournalSearchRequest":                  "requête HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; reader_id vient du jeton vérifié ; pas de RPC Protobuf ajouté",
	"api-gateway/auditJournalEventRequest":                   "requête HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; reader_id vient du jeton vérifié ; pas de RPC Protobuf ajouté",
	"api-gateway/auditJournalPageUpstream":                   "réponse HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; lue strictement par la Gateway (champs inconnus refusés)",
	"api-gateway/auditJournalEventUpstream":                  "un événement de la réponse HTTP/JSON interne du journal d'audit (ADR-0212), liste blanche de version 2 (ADR-0224), lu strictement ; décrit dans docs/api/internal/audit-service.md",
	"api-gateway/auditJournalDetailUpstream":                 "réponse HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; lue strictement par la Gateway (champs inconnus refusés)",
	"api-gateway/myProfileUpstream":                          "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté ; lue strictement par la Gateway",
	"api-gateway/myProfileUpstreamMFA":                       "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté",
	"api-gateway/myProfileUpstreamKey":                       "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté",
	"api-gateway/myDevicesUpstream":                          "réponse HTTP/JSON interne des moyens de connexion d'un utilisateur (ADR-0175), décrite dans docs/api/grpc/README.md § 21 ; pas de RPC Protobuf ajouté ; lue strictement par la Gateway",
	"api-gateway/myDeviceUpstreamRecord":                     "réponse HTTP/JSON interne des moyens de connexion d'un utilisateur (ADR-0175), décrite dans docs/api/grpc/README.md § 21 ; pas de RPC Protobuf ajouté",
	"api-gateway/myRecoveryCodesUpstream":                    "réponse HTTP/JSON interne des moyens de connexion (ADR-0177 : nombre de codes de récupération restants), décrite dans docs/api/grpc/README.md § 21 ; jamais un code",
	"api-gateway/recoveryProofUpstream":                      "réponse HTTP/JSON interne de la preuve qui précède la génération des codes de récupération (ADR-0177), décrite dans docs/api/grpc/README.md § 23 ; pas de RPC Protobuf ajouté ; lue strictement par la Gateway",
	"authentication/userRecoveryCodes":                       "réponse HTTP/JSON interne des moyens de connexion (ADR-0177 : nombre de codes de récupération restants), décrite dans docs/api/grpc/README.md § 21 ; jamais un code",
	"authentication/recoveryProofResponse":                   "réponse HTTP/JSON interne de la preuve qui précède la génération des codes de récupération (ADR-0177), décrite dans docs/api/grpc/README.md § 23 ; pas de RPC Protobuf ajouté",
	"authentication/userDevicesResponse":                     "réponse HTTP/JSON interne des moyens de connexion d'un utilisateur (ADR-0175), décrite dans docs/api/grpc/README.md § 21 ; pas de RPC Protobuf ajouté ; un compte inconnu ou désactivé n'en porte que exists et active",
	"authentication/userDeviceRecord":                        "réponse HTTP/JSON interne des moyens de connexion d'un utilisateur (ADR-0175), décrite dans docs/api/grpc/README.md § 21 ; pas de RPC Protobuf ajouté ; ni identifiant ni clé publique d'une clé",
	"authentication/userProfileResponse":                     "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté ; un compte inconnu ou désactivé n'en porte que exists et active",
	"authentication/userProfileMFAState":                     "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté ; ni secret, ni identifiant de clé",
	"authentication/userProfileKeyState":                     "réponse HTTP/JSON interne du profil d'un utilisateur (ADR-0163), décrite dans docs/api/grpc/README.md § 20 ; pas de RPC Protobuf ajouté",
	"command-recorder/recordRequest":                         "a batch of CommandEntry with the id that names it (ADR-0245); the Protobuf streams entries and has no message for a batch",
	"ssh-proxy/recordRequest":                                "a batch of CommandEntry with the id that names it (ADR-0245); the Protobuf streams entries and has no message for a batch",
	"kubernetes-proxy/recordRequest":                         "a batch of CommandEntry with the id that names it (ADR-0245); the Protobuf streams entries and has no message for a batch",
	"database-proxy/recordRequest":                           "a batch of CommandEntry with the id that names it (ADR-0245); the Protobuf streams entries and has no message for a batch",
	"api-gateway/workflowManagerResponse":                    "HTTP wrapper for a nullable manager relation; the Protobuf ManagerRelation represents absence with an empty manager_user_id",
	"workflow-service/authorizationCheckAccessRequest":       "Authorization CheckAccess HTTP/JSON request; the authorization service contract is documented in docs/api/grpc/README.md §8 and has no Protobuf message",
	"workflow-service/authorizationCheckAccessResponse":      "Authorization CheckAccess HTTP/JSON response; the authorization service contract is documented in docs/api/grpc/README.md §8 and has no Protobuf message",
	"workflow-service/managerResponse":                       "HTTP wrapper for a nullable manager relation; the Protobuf ManagerRelation represents absence with an empty manager_user_id",
	"audit-service/recordingCheckpointRequest":               "ADR-0218 private mTLS recording-checkpoint ingestion DTO; contract documented in docs/architecture/recording-checkpoint-v1.md, no Protobuf RPC added",
	"audit-service/recordingCheckpointResponse":              "ADR-0218 private mTLS recording-checkpoint receipt DTO; contract documented in docs/architecture/recording-checkpoint-v1.md, no Protobuf RPC added",
	"command-recorder/recordingCheckpointRequest":            "ADR-0218 Command Recorder to Audit Service checkpoint request; exact mTLS HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md",
	"command-recorder/recordingCheckpointResponse":           "ADR-0218 Audit Service checkpoint receipt consumed by Command Recorder; exact mTLS HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md",
	"video-recorder/videoCheckpointRequest":                  "ADR-0218 Video Recorder manifest checkpoint request; exact mTLS HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md",
	"video-recorder/videoCheckpointResponse":                 "ADR-0218 Audit Service checkpoint receipt consumed by Video Recorder; exact mTLS HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md",
	"audit-service/headResponse":                             "idem",
	"audit-service/sessionAlertResponse":                     "projection HTTP/JSON interne des alertes (ADR-0117/0122), contrat décrit dans docs/api/internal/audit-service.md ; pas de RPC Protobuf ajouté",
	"audit-service/sessionAlertPageResponse":                 "enveloppe de pagination HTTP/JSON interne des alertes (ADR-0117/0122), contrat décrit dans docs/api/internal/audit-service.md ; pas de RPC Protobuf ajouté",
	"audit-service/sessionAlertAcknowledgementRequest":       "private HTTP/JSON request for acknowledgement; actor_id is supplied only by the mTLS-authorized Gateway from its verified bearer-token context (ADR-0136)",
	"audit-service/sessionAlertAcknowledgementResponse":      "private HTTP/JSON acknowledgement response DTO, documented in docs/api/internal/audit-service.md; no Protobuf RPC added",
	"audit-service/activityReportRequest":                    "requête HTTP/JSON interne du relevé d'activité (ADR-0160), décrite dans docs/api/internal/audit-service.md ; actor_id n'est accepté que de la Gateway, qui le tire du jeton vérifié ; pas de RPC Protobuf ajouté",
	"audit-service/myActivityRequest":                        "requête HTTP/JSON interne de l'activité d'un utilisateur (ADR-0163), décrite dans docs/api/internal/audit-service.md ; actor_id et login_name viennent du jeton vérifié par la Gateway, seule appelante ; pas de RPC Protobuf ajouté",
	"audit-service/journalSearchRequest":                     "requête HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; reader_id vient du jeton vérifié par la Gateway, seule appelante ; pas de RPC Protobuf ajouté",
	"audit-service/journalEventRequest":                      "requête HTTP/JSON interne du journal d'audit (ADR-0212), décrite dans docs/api/internal/audit-service.md ; reader_id vient du jeton vérifié par la Gateway, seule appelante ; pas de RPC Protobuf ajouté",
	"audit-service/SessionAlertSummary":                      "résumé HTTP/JSON interne des alertes (ADR-0117/0122), contrat décrit dans docs/api/internal/audit-service.md ; pas de RPC Protobuf ajouté",
	"session-broker/headResponseBody":                        "idem — the Broker’s reading of the head; agreement proved by TestPostgresFlow_ARolledBackSessionIsRefusedByTheBroker",
	"authorization/checkAccessRequest":                       "the Authorization contract is described in docs/api/grpc/README.md §8, not yet in proto/",
	"authorization/checkAccessResponse":                      "idem",
	"authorization/capabilitiesRequest":                      "the Admin UI's capabilities (ADR-0131), described in docs/api/grpc/README.md §8, not yet in proto/",
	"api-gateway/capabilitiesRequestBody":                    "idem — the Gateway's client of it (ADR-0131)",
	"password-vault/capabilitiesRequestBody":                 "idem — the Vault's client of it, exact questions for an operator's catalogue (ADR-0161)",
	"api-gateway/sessionAlertAccessRequest":                  "Gateway's end-user ABAC check for the session alert projection (ADR-0117/0122), same Authorization check-access HTTP/JSON contract documented in docs/api/grpc/README.md §8",
	"api-gateway/sessionAlertAccessResponse":                 "idem — Gateway's bounded decode of Authorization check-access decision",
	"api-gateway/publicSessionAlert":                         "allowlisted public Gateway DTO for the internal Audit Service alert projection (ADR-0117/0122), deliberately narrower than any future internal fields",
	"api-gateway/publicSessionAlertPage":                     "bounded public pagination envelope for the Gateway alert projection, no Protobuf RPC added",
	"api-gateway/publicSessionAlertSummary":                  "allowlisted public summary DTO for the Gateway alert projection, no Protobuf RPC added",
	"api-gateway/publicSessionAlertAcknowledgement":          "allowlisted public acknowledgement response DTO for the Gateway facade (ADR-0117/0122/0136), no Protobuf RPC added",
	"api-gateway/sessionAlertAcknowledgementRequestBody":     "strict public request DTO: expected_revision only; the user identity is not accepted from the public client",
	"api-gateway/internalSessionAlertAcknowledgementRequest": "private Gateway-to-Audit Service HTTP/JSON DTO; actor_id is reconstructed from the verified bearer token and emitter comes from the Gateway mTLS certificate (ADR-0136)",
	"agent-control/checkAccessRequest":                       "idem — Agent Control's client of it (ADR-0250)",
	"agent-control/checkAccessResponse":                      "idem",
	"host-telemetry/checkAccessRequest":                      "idem — Host Telemetry's client of it (ADR-0251)",
	"host-telemetry/checkAccessResponse":                     "idem",
	"session-broker/checkAccessRequestBody":                  "idem — the Broker's client of it",
	"session-broker/shadowPolicyResponseBody":                "ADR-0205 strict response projection for the Broker-only Password Vault runtime Shadow policy route; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"session-broker/checkAccessResponseBody":                 "idem",
	"password-vault/shadowPolicyRuntimeResponse":             "ADR-0205 Session Broker-only runtime Shadow policy response; documented in docs/api/rest/session-shadow-internal.md and OpenAPI, no Protobuf RPC added",
	"password-vault/checkAccessRequestBody":                  "idem — the Vault's client of it",
	"password-vault/checkAccessResponseBody":                 "idem",
	"command-recorder/checkAccessRequestBody":                "idem — the Recorder's client of it",
	"command-recorder/checkAccessResponseBody":               "idem",
	"video-recorder/checkAccessRequestBody":                  "idem — the Video Recorder's client of it",
	"video-recorder/checkAccessResponseBody":                 "idem",
	// Not routes between services: formats of a third party, or of a file.
	"authentication/idClaims":                              "the claims of an OIDC identity token: the provider's format (ADR-0035)",
	"audit-service/anchorLine":                             "a line of the anchor file (ADR-0028), not a message",
	"audit-service/archiveLine":                            "a line of an archive file (ADR-0032), not a message",
	"api-gateway/scimProviderUpstream":                     "un fournisseur de la réponse HTTP/JSON interne de GET /auth/v1/internal/scim-status (ADR-0244), lue strictement ; décrite dans docs/api/grpc/README.md, « SCIM »",
	"api-gateway/accountSCIMUpstream":                      "ce que le fournisseur d'un compte annonce de son titulaire (ADR-0244), lu strictement avec le compte",
	"authentication/scimStatusResponse":                    "corps HTTP/JSON interne de GET /auth/v1/internal/scim-status (ADR-0244), décrit dans docs/api/grpc/README.md, « SCIM » ; pas de RPC Protobuf ajouté",
	"authentication/scimProviderResponse":                  "un fournisseur de scimStatusResponse (ADR-0244)",
	"authentication/accountSCIM":                           "ce que le fournisseur d'un compte annonce de son titulaire (ADR-0244), dans le compte lu avec ?scim=true",
	"authentication/SCIMConfig":                            "the scim member of an entry of IDENTITY_PROVIDERS_FILE (ADR-0244): a configuration file, not a message",
	"authentication/scimGroup":                             "corps SCIM d'un groupe (ADR-0244), décrit par la RFC 7643 et dans docs/api/rest/openapi.yaml ; pas de RPC Protobuf ajouté",
	"authentication/scimMember":                            "membre d'un groupe SCIM (ADR-0244), dans scimGroup",
	"authentication/scimOperation":                         "une opération d'un PATCH SCIM (ADR-0244, RFC 7644 §3.5.2), lue et jamais rendue",
	"authentication/scimTokenResponse":                     "corps HTTP/JSON interne des secrets SCIM (ADR-0244), rendu à openbastion-cli seul et décrit dans docs/api/grpc/README.md, « SCIM » ; pas de RPC Protobuf ajouté ; porte le secret une fois, à sa création",
	"authentication/SAMLEntryConfig":                       "an entry of IDENTITY_PROVIDERS_FILE (ADR-0243): a configuration file, not a message",
	"authentication/OIDCEntryConfig":                       "an entry of IDENTITY_PROVIDERS_FILE (ADR-0076): a configuration file, not a message",
	"authentication/DirectoryEntryConfig":                  "idem",
	"session-broker/secretInjectionOutcomeUnknownBody":     "HTTP error response DTO for the proxy client; carries the explicit outcome_unknown status and operation ID",
	"session-broker/secretInjectionOutcomeUnknownResponse": "Broker REST response DTO; an HTTP-facing status not represented by the empty gRPC success response",
	"rdp-vnc-proxy/establishShadowRequest":                 "ADR-0205 Session Broker-to-Proxy mTLS HTTP/JSON request for a one-use read-only observer ticket; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"rdp-vnc-proxy/establishShadowResponse":                "ADR-0205 Proxy-only capability response returned to Session Broker over mTLS; never returned to the browser or Gateway public API",
	"rdp-vnc-proxy/revokeShadowRequest":                    "ADR-0205 Session Broker-to-Proxy mTLS HTTP/JSON revocation request; documented in docs/api/rest/session-shadow-internal.md, no Protobuf RPC added",
	"rdp-vnc-proxy/revokeShadowResponse":                   "ADR-0205 bounded revocation count response for the internal Proxy mTLS route",
	"rdp-vnc-proxy/secretInjectionOutcomeUnknownResponse":  "proxy HTTP error response DTO; an HTTP-facing status not represented by the empty gRPC success response",
	"ssh-proxy/secretInjectionOutcomeUnknownResponse":      "proxy HTTP error response DTO; an HTTP-facing status not represented by the empty gRPC success response",
}

var protoMessage = regexp.MustCompile(`(?ms)^message (\w+) \{(.*?)^\}`)

// A field is a scalar/message type or a map<key, value>: the map's < and , would otherwise hide it.
var protoField = regexp.MustCompile(`(?m)^\s+(?:(?:repeated|optional)\s+)?(?:map<[^>]+>|[\w.]+)\s+(\w+)\s*=\s*\d+`)

func protoFields(t *testing.T, root, file, message string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range protoMessage.FindAllStringSubmatch(string(b), -1) {
		if m[1] == message {
			var out []string
			for _, f := range protoField.FindAllStringSubmatch(m[2], -1) {
				out = append(out, f[1])
			}
			return out
		}
	}
	t.Fatalf("%s has no message %s", file, message)
	return nil
}

// goJSONFields maps every struct of a Go file to the names its json tags give.
func goJSONFields(t *testing.T, root, file string) map[string][]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return true
		}
		for _, field := range st.Fields.List {
			if field.Tag == nil {
				continue
			}
			tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("json")
			if name := strings.Split(tag, ",")[0]; name != "" && name != "-" {
				out[ts.Name.Name] = append(out[ts.Name.Name], name)
			}
		}
		return true
	})
	return out
}

// whyKerberosRDP: Kerberos settings are set on RDP accounts only (ADR-0100); the Vault never hands
// them for an SSH account, and the SSH proxy has nothing to do with them.
const whyKerberosRDP = "Kerberos is for RDP accounts only (ADR-0100): the Vault never sets it on an SSH account"
const whyNative = "native database clients only (ADR-0139): this one opens no database"
const whyKubernetes = "only the Kubernetes Proxy opens a pod (ADR-0238)"
const whyDatabase = "only the Database Proxy opens a database (ADR-0237)"

// notForDatabases are the fields of EstablishSessionRequest a Database Proxy is not told.
var notForDatabases = map[string]string{
	"context": whyContext, "expires_at": whyExpiresAt, "account_id": "the Vault knows the account of the scope; the proxy has no use for its name",
	"target_host": "the target comes from the Vault, with the secret (ADR-0237)", "target_user": "idem",
	"break_glass":         "an emergency never opens a database (ADR-0237)",
	"clipboard_to_target": whyNoClipboard, "clipboard_from_target": whyNoClipboard, "screen_channel": whyNoScreen, "color_depth": whyNoScreen,
	"browser_sftp_upload_enabled": "SSH only (ADR-0202)", "browser_sftp_download_enabled": "SSH only (ADR-0202)",
	"ssh_tunnel_allowed": "SSH only (ADR-0204)", "ssh_tunnel_policy": "SSH only (ADR-0204)", "command_policy": "SSH only (ADR-0228)",
}

// notForPods are the fields of EstablishSessionRequest a Kubernetes Proxy is not told.
var notForPods = map[string]string{
	"context": whyContext, "expires_at": whyExpiresAt,
	"target_host": "the target comes from the Vault, with the token (ADR-0238)", "target_user": "idem",
	"break_glass":         "an emergency never opens a pod (ADR-0238)",
	"clipboard_to_target": whyNoClipboard, "clipboard_from_target": whyNoClipboard, "screen_channel": whyNoScreen, "color_depth": whyNoScreen,
	"browser_sftp_upload_enabled": "SSH only (ADR-0202)", "browser_sftp_download_enabled": "SSH only (ADR-0202)",
	"ssh_tunnel_allowed": "SSH only (ADR-0204)", "ssh_tunnel_policy": "SSH only (ADR-0204)",
	"native": whyDatabase,
}

// notForTargets are the fields the Broker tells neither a Database Proxy nor a Kubernetes Proxy: it asks
// both with one body.
func notForTargets() map[string]string {
	both := map[string]string{}
	for field, why := range notForDatabases {
		if notForPods[field] != "" {
			both[field] = why
		}
	}
	return both
}

const whyBrowserSFTP = "Browser SFTP is SSH-only (ADR-0202): RDP/VNC proxies do not accept browser SFTP grants"

func TestContract_EveryInternalRouteCarriesTheFieldsOfItsProtoMessage_OrSaysWhyNot(t *testing.T) {
	root := repoRoot(t)
	for _, p := range contractPairs {
		t.Run(p.goStruct+"→"+p.message, func(t *testing.T) {
			js, ok := goJSONFields(t, root, p.file)[p.goStruct]
			if !ok {
				t.Fatalf("%s has no struct %s", p.file, p.goStruct)
			}
			pf := protoFields(t, root, p.proto, p.message)
			inJSON, inProto := set(js), set(pf)
			for f := range inJSON {
				if !inProto[f] && p.jsonOnly[f] == "" {
					t.Errorf("%s.%s is not a field of %s.%s, and no reason is declared", p.goStruct, f, p.message, f)
				}
			}
			for f := range inProto {
				if !inJSON[f] && p.protoOnly[f] == "" {
					t.Errorf("%s.%s is not carried by %s, and no reason is declared", p.message, f, p.goStruct)
				}
			}
			// A declared divergence that is no longer one is a stale reason: it would hide the next drift.
			for f := range p.jsonOnly {
				if !inJSON[f] || inProto[f] {
					t.Errorf("declared JSON-only field %q is not, or no longer, JSON-only", f)
				}
			}
			for f := range p.protoOnly {
				if inJSON[f] || !inProto[f] {
					t.Errorf("declared proto-only field %q is not, or no longer, proto-only", f)
				}
			}
		})
	}
}

// anonymousAllowed are files whose anonymous snake_case shapes are not routes between services.
var anonymousAllowed = map[string]string{
	"services/recording-audit/host-telemetry/internal/infrastructure/postgres_store.go": "the snake_case map literals are the details of an alert, nested in EmitEventRequest.details (ADR-0251); the enclosing emitEventRequestBody is paired with the Audit Protobuf contract",
	"services/recording-audit/host-telemetry/internal/infrastructure/memory_store.go":   "idem",
	"services/access/session-broker/internal/interfaces/takeover_http.go":               "ADR-0206 strict HTTP response projections and the private callback DTO; named request DTOs are declared in notMirrored",
	"services/proxy/rdp-vnc-proxy/internal/interfaces/takeover_http.go":                 "ADR-0206 private mTLS response projections for one-use tickets and confirmed restoration; named request DTOs are declared in notMirrored",
	"services/access/api-gateway/internal/infrastructure/shadow_attach_redis.go":        "environment-variable translation map used by the Shadow Redis configuration loader; not a JSON body",
	"services/proxy/ssh-proxy/internal/interfaces/ssh_tunnel.go":                        "bounded, signed Audit Service detail maps for ADR-0204 tunnel open/close/refusal events; not a client JSON DTO",
	"services/access/workflow-service/internal/infrastructure/memory_approval.go":       "dynamic audit detail map stored in AuditOutboxEvent.Details; it is nested under EmitEventRequest.details, not a standalone request body",
	"services/access/session-broker/internal/infrastructure/shadow_store.go":            "ADR-0205 signed audit detail map nested inside durable ShadowAuditOutboxEvent.Details; not a standalone JSON request/response DTO",
	"services/access/workflow-service/internal/infrastructure/postgres_approval.go":     "dynamic audit detail map stored in AuditOutboxEvent.Details; it is nested under EmitEventRequest.details, not a standalone request body",
	"services/proxy/kubernetes-proxy/internal/interfaces/terminal.go":                   "the snake_case map literals are the pod's place nested in EmitEventRequest.details; the enclosing emitEventRequestBody is paired with the Audit Protobuf contract",
	"services/access/workflow-service/internal/interfaces/http.go":                      "the snake_case map literal is the strict allowlist of HTTP query parameter names, not a JSON body",
	"services/access/api-gateway/internal/interfaces/http_directory_users.go":           "the snake_case map literal is requested_count nested in EmitEventRequest.details; the enclosing gatewayAuditEventRequest is paired with the Audit Protobuf contract",
	"services/access/api-gateway/internal/interfaces/http_user_admin.go":                "the refusal words of the Authentication Service and the keys nested in EmitEventRequest.details (ADR-0229); every body is a named struct",
	"services/access/authentication/internal/infrastructure/oidc_provider.go":           "the OIDC provider's discovery document and token response (ADR-0035)",
	"services/access/authentication/internal/infrastructure/providers_file.go":          "the required fields of IDENTITY_PROVIDERS_FILE, named in its errors (ADR-0076): no body is built there",
	"services/proxy/rdp-vnc-proxy/internal/infrastructure/audit_client.go":              "protocol and account_id are keys in the nested audit details map, not standalone JSON request bodies; auditEventRequest is covered above",
	"services/proxy/rdp-vnc-proxy/internal/infrastructure/takeover_refusals.go":         "the closed list of input kinds, and the keys nested in EmitEventRequest.details of session.takeover_input_refused (ADR-0206); auditEventRequest is covered above",
	"services/access/api-gateway/internal/interfaces/takeover_attach.go":                "the keys nested in EmitEventRequest.details of session.takeover_input_refused (ADR-0206); the enclosing gatewayAuditEventRequest is paired with the Audit Protobuf contract",
	"services/recording-audit/audit-service/internal/interfaces/session_alert_reads.go": "the strict allowlist of accepted query parameter names for the HTTP/JSON alert-list route; the request is a URL query, not a JSON body",

	"services/recording-audit/audit-service/internal/interfaces/recording_checkpoints.go": "the inline strict verification request is a private mTLS DTO for ADR-0218, documented in docs/architecture/recording-checkpoint-v1.md; its named ingestion DTOs are declared separately in notMirrored",
	"services/recording-audit/command-recorder/internal/infrastructure/audit_client.go":   "the inline strict verification request is the private Command Recorder-to-Audit Service ADR-0218 HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md; named checkpoint DTOs are declared separately in notMirrored",
	"services/recording-audit/video-recorder/internal/infrastructure/http_clients.go":     "the inline strict verification request is the private Video Recorder-to-Audit Service ADR-0218 HTTP/JSON contract documented in docs/architecture/recording-checkpoint-v1.md; named checkpoint DTOs are declared separately in notMirrored",
	"services/recording-audit/video-recorder/internal/infrastructure/restore_adapters.go": "dynamic, secret-free audit details map nested under EmitEventRequest.details for ADR-0221 historical Transit DEK proof events; not a standalone JSON request/response DTO",
}

// anonymousJSON lists, in a Go file, the anonymous structs with snake_case json tags and the map
// literals with snake_case keys: the shapes the table cannot name, so that a body built that way
// would escape the check.
func anonymousJSON(t *testing.T, root, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(root, file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	named := map[*ast.StructType]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if ts, ok := n.(*ast.TypeSpec); ok {
			if st, ok := ts.Type.(*ast.StructType); ok {
				named[st] = true
			}
		}
		return true
	})
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.StructType:
			if named[x] {
				return true
			}
			for _, field := range x.Fields.List {
				if field.Tag != nil && strings.Contains(strings.Split(reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("json"), ",")[0], "_") {
					out = append(out, fmt.Sprintf("%s:%d anonymous struct", file, fset.Position(x.Pos()).Line))
					return true
				}
			}
		case *ast.CompositeLit:
			if _, ok := x.Type.(*ast.MapType); !ok {
				return true
			}
			for _, el := range x.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if lit, ok := kv.Key.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, "_") {
					out = append(out, fmt.Sprintf("%s:%d map literal", file, fset.Position(x.Pos()).Line))
					return true
				}
			}
		}
		return true
	})
	return out
}

func TestContract_NoInternalJSONStructEscapesTheTable(t *testing.T) {
	root := repoRoot(t)
	covered := map[string]bool{}
	for _, p := range contractPairs {
		covered[p.file+"#"+p.goStruct] = true
	}
	var files []string
	for _, pattern := range []string{"services/*/*/internal/interfaces/*.go", "services/*/*/internal/infrastructure/*.go"} {
		m, _ := filepath.Glob(filepath.Join(root, pattern))
		files = append(files, m...)
	}
	sort.Strings(files)
	var escaped []string
	for _, abs := range files {
		if strings.HasSuffix(abs, "_test.go") {
			continue
		}
		rel, _ := filepath.Rel(root, abs)
		service := strings.Split(rel, string(filepath.Separator))[2]
		if anonymousAllowed[rel] == "" {
			escaped = append(escaped, anonymousJSON(t, root, rel)...)
		}
		for name, fields := range goJSONFields(t, root, rel) {
			snake := false
			for _, f := range fields {
				snake = snake || strings.Contains(f, "_")
			}
			if !snake || covered[rel+"#"+name] || notMirrored[service+"/"+name] != "" {
				continue
			}
			escaped = append(escaped, rel+"#"+name)
		}
	}
	if len(escaped) > 0 {
		t.Fatalf("internal JSON structs with no contract pair and no declared reason (add them to contractPairs or notMirrored):\n%s", strings.Join(escaped, "\n"))
	}
}

func set(s []string) map[string]bool {
	m := map[string]bool{}
	for _, v := range s {
		m[v] = true
	}
	return m
}
