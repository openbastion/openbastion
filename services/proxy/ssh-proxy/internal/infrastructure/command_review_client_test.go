package infrastructure

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func TestCommandReviewClient(t *testing.T) {
	var status int
	var answer, asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.Path + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	ctx, c := context.Background(), &CommandReviewHTTPClient{BaseURL: srv.URL}
	request := func() error {
		return c.RequestCommandReview(ctx, sshcodec.CommandReview{ID: "r1", SessionID: "s1", Rule: 2, Program: "reboot", PolicySHA256: "ab", FirstSequence: 4, LastSequence: 5})
	}
	claim := func() error { _, err := c.ClaimCommandReview(ctx, "r1", "s1"); return err }
	cancel := func() error { return c.CancelCommandReview(ctx, "r1", "s1", "session_ended") }

	status, answer = http.StatusAccepted, `{"status":"pending"}`
	if err := request(); err != nil || asked != `POST /internal/v1/command-reviews {"review_id":"r1","session_id":"s1","rule":2,"program":"reboot","policy_sha256":"ab","first_sequence":4,"last_sequence":5}` {
		t.Errorf("request: %v %s", err, asked)
	}
	answer = `{"status":"granted"}`
	if request() == nil {
		t.Error("a review that is not pending is taken for a new one")
	}
	status = http.StatusOK
	if got, err := c.ClaimCommandReview(ctx, "r1", "s1"); err != nil || got != sshcodec.ReviewGranted || asked != `POST /internal/v1/command-reviews/r1/claim {"session_id":"s1"}` {
		t.Errorf("claim: %q %v %s", got, err, asked)
	}
	if request() == nil || cancel() == nil {
		t.Error("another status is taken for success")
	}
	answer = "not JSON"
	if claim() == nil {
		t.Error("an answer that cannot be read is taken for one")
	}
	status, answer = http.StatusNoContent, ""
	if err := cancel(); err != nil || asked != `POST /internal/v1/command-reviews/r1/cancel {"session_id":"s1","reason_code":"session_ended"}` {
		t.Errorf("cancel: %v %s", err, asked)
	}
	for code, final := range map[int]bool{400: true, 403: true, 404: true, 409: true, 408: false, 429: false, 500: false, 503: false} {
		status = code
		for name, call := range map[string]func() error{"request": request, "claim": claim, "cancel": cancel} {
			if err := call(); err == nil || errors.Is(err, sshcodec.ErrReviewRefused) != final {
				t.Errorf("%s, status %d: %v", name, code, err)
			}
		}
	}
	srv.Close()
	if err := claim(); err == nil || errors.Is(err, sshcodec.ErrReviewRefused) {
		t.Errorf("no Broker: %v", err)
	}
}

func TestSyncRecorder_SaysTheRankOfTheLastEntry(t *testing.T) {
	answer := `{"last_sequences":{"s1":7}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	var r proxycore.SequencedRecorder = &SyncRecorder{Sender: &CommandRecorderHTTPClient{BaseURL: srv.URL}}
	batch := []proxycore.CommandEntry{entryFor("ls")}
	if last, err := r.RecordSequencedBatch(context.Background(), batch); err != nil || last["s1"] != 7 {
		t.Errorf("%v %v", last, err)
	}
	answer = "" // a Command Recorder from before the ranks: recorded all the same
	if last, err := r.RecordSequencedBatch(context.Background(), batch); err != nil || len(last) != 0 {
		t.Errorf("%v %v", last, err)
	}
	if last, err := (&SyncRecorder{Sender: &classifiedSender{}}).RecordSequencedBatch(context.Background(), batch); err != nil || last != nil {
		t.Errorf("%v %v", last, err)
	}
}
