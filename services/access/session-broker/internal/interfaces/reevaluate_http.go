package interfaces

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const reevaluatePath = "/internal/v1/reevaluate-sessions"

// changeEmitter is the one service that may report each kind of change (ADR-0223 §4).
var changeEmitter = map[string]string{
	domain.ChangePolicy:  mtls.Authorization,
	domain.ChangeUser:    mtls.Authentication,
	domain.ChangeAccount: mtls.PasswordVault,
}

var (
	causeEventIDRE  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	changeSubjectRE = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,256}$`)
)

type reevaluateBody struct {
	Kind         string `json:"kind"`
	Subject      string `json:"subject"`
	CauseEventID string `json:"causeEventId"`
}

// handleReevaluateSessions takes a change of access from the service that made it: 202, whether it is
// new or repeated. The answer says nothing of the sessions.
func (s *HTTPServer) handleReevaluateSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body reevaluateBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&body) != nil || dec.Decode(&extra) != io.EOF {
		http.Error(w, "invalid reevaluation request", http.StatusBadRequest)
		return
	}
	emitter, known := changeEmitter[body.Kind]
	if !known || !causeEventIDRE.MatchString(body.CauseEventID) || !changeSubjectRE.MatchString(body.Subject) {
		http.Error(w, "invalid reevaluation request", http.StatusBadRequest)
		return
	}
	// Without mutual TLS (development only) nobody is named.
	if caller, named := mtls.CallerFrom(r.Context()); named && caller != emitter {
		log.Printf("session-broker: %s reported a change of kind %q, which is not its own: refused", caller, body.Kind)
		http.Error(w, "this service does not report this kind of change", http.StatusForbidden)
		return
	}
	if err := s.svc.RequestReevaluation(r.Context(), domain.AccessChange{Kind: body.Kind, Subject: body.Subject, EventID: body.CauseEventID}); err != nil {
		log.Printf("session-broker: recording a change of access failed: %v", err)
		http.Error(w, "the change could not be recorded", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
