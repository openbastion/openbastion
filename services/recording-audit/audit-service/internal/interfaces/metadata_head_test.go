package interfaces_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/interfaces"
)

// Every refusal of an attestation is a 409 with the head; "attested" tells the one revision the chain
// holds exactly as given.
func TestAttestSessionMetadata_ARefusalSaysWhatWasAttested(t *testing.T) {
	srv := httptest.NewServer(interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore())).Routes())
	defer srv.Close()
	attest := func(revision int, digit string) (int, map[string]any) {
		t.Helper()
		resp, err := http.Post(srv.URL+"/audit/v1/session-metadata/attestations", "application/json",
			strings.NewReader(fmt.Sprintf(`{"session_id":"s","revision":%d,"metadata_sha256":"%s","key_id":"k1"}`, revision, strings.Repeat(digit, 64))))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}
	if code, _ := attest(1, "a"); code != http.StatusOK {
		t.Fatal(code)
	}
	if code, _ := attest(2, "b"); code != http.StatusOK {
		t.Fatal(code)
	}
	for name, c := range map[string]struct {
		revision int
		digit    string
		attested bool
	}{
		"attested before the head": {1, "a", true},
		"never attested":           {1, "c", false},
		"the head, altered":        {2, "c", false},
		"a jump":                   {4, "d", false},
	} {
		code, body := attest(c.revision, c.digit)
		head, _ := body["head"].(map[string]any)
		if code != http.StatusConflict || body["attested"] != c.attested || head["revision"] != float64(2) {
			t.Errorf("%s: %d %v", name, code, body)
		}
	}
}
