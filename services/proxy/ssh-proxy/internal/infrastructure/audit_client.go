package infrastructure

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

const (
	auditDetailProtocol       = "protocol"
	auditDetailAccountID      = "account_id"
	auditDetailBytes          = "bytes"
	auditDetailSHA256         = "sha256" // salted (ADR-0133 §4): SHA-256(salt || text)
	auditDetailTransferSHA256 = "sha256" // raw SHA-256 of transferred bytes (ADR-0202)
	auditDetailSalt           = "salt"
	auditDetailInjectionID    = "injection_id"
	auditDetailTransferID     = "transfer_id"
	auditDetailDirection      = "direction"
	auditDetailPath           = "path"
	auditDetailStatus         = "status"
	auditDetailDurationMS     = "duration_ms"
	auditDetailReason         = "reason"
)

type AuditHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client

	requestIDs proxycore.RequestIDSupport
}

// KnowsRequestIDs asks the Audit Service whether an event may be sent it again however the first attempt
// failed (ADR-0247). One that does not answer is taken at its last word.
func (c *AuditHTTPClient) KnowsRequestIDs(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/healthz", nil)
	if err != nil {
		return false
	}
	if resp, err := orDefault(c.Client).Do(req); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			c.requestIDs.Learn(resp.Header)
		}
	}
	return c.requestIDs.Known()
}

func (c *AuditHTTPClient) EmitEvent(ctx context.Context, action, resourceType, resourceID string, success bool) error {
	return c.emit(ctx, emitEventRequestBody{Action: action, ResourceType: resourceType, ResourceID: resourceID, Success: success})
}

// EmitEventWithDetails records a user-attributed event with bounded, content-free metadata.
// SSH tunnel events use this path because the human actor comes from the Broker's pending ticket.
func (c *AuditHTTPClient) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	if ctx == nil || actorID == "" || len(actorID) > 256 || action == "" || len(action) > 128 || resourceType == "" || resourceID == "" || len(resourceID) > 128 || len(details) > 16 {
		return fmt.Errorf("invalid attributed audit event")
	}
	for key, value := range details {
		if key == "" || len(key) > 64 || value == "" || len(value) > 256 || strings.ContainsAny(key+value, "\x00\r\n") {
			return fmt.Errorf("invalid attributed audit detail")
		}
	}
	return c.emit(ctx, emitEventRequestBody{ActorID: actorID, Action: action, ResourceType: resourceType, ResourceID: resourceID, Details: details, Success: success})
}

// AuditTargetRefused writes session.target_refused: the proxy did not connect to the target's
// address (ADR-0222). The actor is the Broker's, empty when it named none.
func (c *AuditHTTPClient) AuditTargetRefused(ctx context.Context, actorID, sessionID string, details map[string]string) error {
	return c.emit(ctx, emitEventRequestBody{ActorID: actorID, Action: "session.target_refused", ResourceType: "session", ResourceID: sessionID, Details: details})
}

// AuditTargetPolicy writes proxy.target_policy_loaded: the exceptions and denials in force.
func (c *AuditHTTPClient) AuditTargetPolicy(ctx context.Context, details map[string]string) error {
	return c.emit(ctx, emitEventRequestBody{Action: "proxy.target_policy_loaded", ResourceType: "service", ResourceID: "ssh-proxy", Details: details, Success: true})
}

// emit returns a *proxycore.RecordFailure when the event was sent and not acknowledged.
func (c *AuditHTTPClient) emit(ctx context.Context, body emitEventRequestBody) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/emit-event", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return proxycore.RecordNotAnswered(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &proxycore.RecordFailure{Err: fmt.Errorf("emit-event: status %d", resp.StatusCode), Refused: resp.StatusCode < 500}
	}
	return nil
}

// RecordBrowserSFTPTransfer sends content-free transfer metadata to the Audit Service.
// Intent is acknowledged before the proxy forwards OPEN; result is acknowledged before
// CLOSE is acknowledged to the browser. An audit failure therefore stops the channel.
func (c *AuditHTTPClient) RecordBrowserSFTPTransfer(ctx context.Context, event sshcodec.BrowserSFTPTransferEvent) error {
	if ctx == nil || event.SessionID == "" || len(event.SessionID) > 128 ||
		len(event.OperationID) != 32 || event.Path == "" || len(event.Path) > sshcodec.MaxBrowserSFTPPathBytes ||
		(event.Direction != "upload" && event.Direction != "download") {
		return fmt.Errorf("invalid browser SFTP transfer audit event")
	}
	if _, err := hex.DecodeString(event.OperationID); err != nil {
		return fmt.Errorf("invalid browser SFTP transfer identifier")
	}
	details := map[string]string{
		auditDetailTransferID: event.OperationID,
		auditDetailDirection:  event.Direction,
		auditDetailPath:       event.Path,
	}
	action, success := "", false
	switch event.Phase {
	case "intent":
		if event.Status != "" || event.Bytes != 0 || event.SHA256 != "" {
			return fmt.Errorf("invalid browser SFTP transfer intent")
		}
		action, success = "session.sftp_transfer_started", true
	case "result":
		if event.Bytes < 0 || event.Bytes > 100<<20 || event.DurationMS < 0 {
			return fmt.Errorf("invalid browser SFTP transfer result bounds")
		}
		if event.Status == "complete" {
			if len(event.SHA256) != 64 {
				return fmt.Errorf("completed browser SFTP transfer requires SHA-256")
			}
			if _, err := hex.DecodeString(event.SHA256); err != nil {
				return fmt.Errorf("invalid browser SFTP transfer SHA-256")
			}
		} else if event.SHA256 != "" {
			return fmt.Errorf("incomplete browser SFTP transfer must not claim a full-file SHA-256")
		}
		details[auditDetailStatus] = event.Status
		if event.Reason != "" {
			if len(event.Reason) > 128 || strings.ContainsAny(event.Reason, "\x00\r\n") {
				return fmt.Errorf("invalid browser SFTP transfer reason")
			}
			details[auditDetailReason] = event.Reason
		}
		details[auditDetailBytes] = strconv.FormatInt(event.Bytes, 10)
		if event.SHA256 != "" {
			details[auditDetailTransferSHA256] = event.SHA256
		}
		details[auditDetailDurationMS] = strconv.FormatInt(event.DurationMS, 10)
		switch event.Status {
		case "complete":
			action, success = "session.sftp_transfer_completed", true
		case "failed":
			action = "session.sftp_transfer_failed"
		case "incomplete":
			action = "session.sftp_transfer_incomplete"
		default:
			return fmt.Errorf("invalid browser SFTP transfer status")
		}
	default:
		return fmt.Errorf("invalid browser SFTP transfer phase")
	}
	return c.emit(ctx, emitEventRequestBody{Action: action, ResourceType: "session", ResourceID: event.SessionID, Details: details, Success: success, RequestID: event.RequestID})
}

// The body of the Audit Service's emit-event, with the field names of AuditIngestion's message
// (test/integration/contract_test.go holds them to it, ADR-0050).
type emitEventRequestBody struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
	RequestID    string            `json:"request_id,omitempty"`
}

// AuditSecretInput writes only the safe evidence required by ADR-0097. The
// secret bytes are not accepted by this method or serialized into the event.
func (c *AuditHTTPClient) AuditSecretInput(ctx context.Context, evidence proxycore.SecretInputEvidence) error {
	action := "session.secret_injection_started"
	if len(evidence.InjectionID) != 32 {
		return proxycore.ErrSecretInjectionInvalid
	}
	details := map[string]string{auditDetailProtocol: evidence.Protocol, auditDetailAccountID: evidence.AccountID, auditDetailInjectionID: evidence.InjectionID}
	if evidence.Source == proxycore.SecretInputOperator {
		action = "session.secret_paste_started"
		details[auditDetailBytes] = strconv.Itoa(evidence.Length)
		details[auditDetailSHA256] = evidence.SHA256
		details[auditDetailSalt] = evidence.Salt
	} else if evidence.Source != proxycore.SecretInputVault {
		return proxycore.ErrSecretInjectionInvalid
	}
	body, err := json.Marshal(emitEventRequestBody{Action: action, ResourceType: "session", ResourceID: evidence.SessionID, Details: details, Success: true})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	return nil
}

// AuditSecretInputResult records the outcome after target typing. The pre-event
// remains durable even if this second audit write fails, making the operation
// distinguishable from an injection that was never attempted.
func (c *AuditHTTPClient) AuditSecretInputResult(ctx context.Context, evidence proxycore.SecretInputEvidence, success bool) error {
	action := "session.secret_injected"
	if !success {
		action = "session.secret_injection_failed"
	}
	if len(evidence.InjectionID) != 32 {
		return proxycore.ErrSecretInjectionInvalid
	}
	details := map[string]string{auditDetailProtocol: evidence.Protocol, auditDetailAccountID: evidence.AccountID, auditDetailInjectionID: evidence.InjectionID}
	if evidence.Source == proxycore.SecretInputOperator {
		action = "session.secret_pasted"
		if !success {
			action = "session.secret_paste_failed"
		}
		details[auditDetailBytes] = strconv.Itoa(evidence.Length)
		details[auditDetailSHA256] = evidence.SHA256
		details[auditDetailSalt] = evidence.Salt
	} else if evidence.Source != proxycore.SecretInputVault {
		return proxycore.ErrSecretInjectionInvalid
	}
	body, err := json.Marshal(emitEventRequestBody{Action: action, ResourceType: "session", ResourceID: evidence.SessionID, Details: details, Success: success})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	return nil
}

var _ proxycore.SecretInputAuditor = (*AuditHTTPClient)(nil)
var _ sshcodec.BrowserSFTPTransferAuditor = (*AuditHTTPClient)(nil)
