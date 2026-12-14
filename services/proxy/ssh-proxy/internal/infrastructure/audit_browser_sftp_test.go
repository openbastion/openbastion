package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func TestAuditHTTPClientRecordsBrowserSFTPTransferMetadataOnly(t *testing.T) {
	var events []emitEventRequestBody
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			t.Fatalf("unexpected audit request: %s %s", r.Method, r.URL.Path)
		}
		var event emitEventRequestBody
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &AuditHTTPClient{BaseURL: server.URL, Client: server.Client()}
	operationID := strings.Repeat("a", 32)
	if err := client.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{
		SessionID: "session-1", OperationID: operationID, Phase: "intent", Direction: "upload", Path: "reports/monthly.csv",
	}); err != nil {
		t.Fatal(err)
	}
	content := []byte("private file contents must never enter audit")
	digest := sha256.Sum256(content)
	if err := client.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{
		SessionID: "session-1", OperationID: operationID, Phase: "result", Direction: "upload", Status: "complete",
		Path: "reports/monthly.csv", Bytes: int64(len(content)), SHA256: hex.EncodeToString(digest[:]), DurationMS: 17,
	}); err != nil {
		t.Fatal(err)
	}
	emptyDigest := sha256.Sum256(nil)
	if err := client.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{
		SessionID: "session-1", OperationID: strings.Repeat("c", 32), Phase: "result", Direction: "download", Status: "failed",
		Reason: "account_policy_denied", Path: "private.txt", Bytes: 0, SHA256: hex.EncodeToString(emptyDigest[:]),
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("audit events=%d, want 3", len(events))
	}
	if events[0].Action != "session.sftp_transfer_started" || !events[0].Success || events[0].ResourceType != "session" || events[0].ResourceID != "session-1" {
		t.Fatalf("unexpected intent event: %#v", events[0])
	}
	if events[0].Details[auditDetailTransferID] != operationID || events[0].Details[auditDetailDirection] != "upload" || events[0].Details[auditDetailPath] != "reports/monthly.csv" {
		t.Fatalf("unexpected intent details: %#v", events[0].Details)
	}
	result := events[1]
	if result.Action != "session.sftp_transfer_completed" || !result.Success || result.Details[auditDetailStatus] != "complete" || result.Details[auditDetailBytes] != strconv.Itoa(len(content)) || result.Details[auditDetailTransferSHA256] != hex.EncodeToString(digest[:]) || result.Details[auditDetailDurationMS] != "17" {
		t.Fatalf("unexpected result event: %#v", result)
	}
	denied := events[2]
	if denied.Action != "session.sftp_transfer_failed" || denied.Success || denied.Details[auditDetailReason] != "account_policy_denied" || denied.Details[auditDetailDirection] != "download" {
		t.Fatalf("unexpected denied-transfer event: %#v", denied)
	}
	encoded, _ := json.Marshal(events)
	if strings.Contains(string(encoded), string(content)) {
		t.Fatal("audit event contains file contents")
	}
}

func TestAuditHTTPClientRejectsPathThatAuditServiceCannotIndex(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	client := &AuditHTTPClient{BaseURL: server.URL, Client: server.Client()}
	err := client.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{
		SessionID: "session-1", OperationID: strings.Repeat("d", 32), Phase: "intent", Direction: "upload", Path: strings.Repeat("x", sshcodec.MaxBrowserSFTPPathBytes+1),
	})
	if err == nil || calls != 0 {
		t.Fatalf("oversized path must fail before audit I/O: err=%v calls=%d", err, calls)
	}
}

func TestAuditHTTPClientFailsClosedOnInvalidBrowserSFTPResult(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	client := &AuditHTTPClient{BaseURL: server.URL, Client: server.Client()}
	err := client.RecordBrowserSFTPTransfer(context.Background(), sshcodec.BrowserSFTPTransferEvent{
		SessionID: "session-1", OperationID: strings.Repeat("b", 32), Phase: "result", Direction: "download", Status: "complete", Path: "private.txt", Bytes: 5, SHA256: "not-a-hash",
	})
	if err == nil || calls != 0 {
		t.Fatalf("invalid result must fail before audit I/O: err=%v calls=%d", err, calls)
	}
}
