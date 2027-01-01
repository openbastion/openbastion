package interfaces

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
)

const recogniseLoginPath = "/internal/v1/recognise-login"

var claimedSessionRE = regexp.MustCompile(`^session_[0-9a-f]{16}$`)

type recogniseLoginBody struct {
	SessionID string    `json:"session_id"`
	Site      string    `json:"site"`
	Addresses []string  `json:"addresses"`
	Account   string    `json:"account"`
	At        time.Time `json:"at"`
}

type recogniseLoginResponse struct {
	Recognised bool   `json:"recognised"`
	Reason     string `json:"reason,omitempty"` // why not
}

// handleRecogniseLogin tells Host Telemetry whether a login is the session its certificate names (ADR-0251
// (b)). The answer says nothing of the session: neither whose it is, nor which host it was for.
func (s *HTTPServer) handleRecogniseLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body recogniseLoginBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&body) != nil || dec.Decode(&extra) != io.EOF || !claimedSessionRE.MatchString(body.SessionID) ||
		len(body.Addresses) == 0 || len(body.Addresses) > 16 || body.Account == "" || body.At.IsZero() {
		http.Error(w, "invalid login", http.StatusBadRequest)
		return
	}
	why, err := s.svc.RecogniseLogin(r.Context(), application.HostLogin{SessionID: body.SessionID, Site: body.Site, Addresses: body.Addresses, Account: body.Account, At: body.At})
	if err != nil {
		log.Printf("session-broker: a login seen on a host could not be looked up: %v", err)
		http.Error(w, "the session could not be looked up", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(recogniseLoginResponse{Recognised: why == "", Reason: why})
}
