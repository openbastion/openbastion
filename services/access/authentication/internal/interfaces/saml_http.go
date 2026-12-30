package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// The four steps of a login with a SAML provider (ADR-0243), called by the Gateway alone.

// maxSAMLBody holds the 256 KiB the Gateway takes from a browser, and the JSON around it.
const maxSAMLBody = 260 << 10

func (s *HTTPServer) handleSAMLInfo(w http.ResponseWriter, r *http.Request) {
	p := s.svc.SAMLProviders()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(providersResponse{Enabled: len(p) > 0, Providers: p})
}

func (s *HTTPServer) handleSAMLStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider         string `json:"provider"`
		Application      string `json:"application"`
		BrowserChallenge string `json:"browserChallenge"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "the body is not a start", http.StatusBadRequest)
		return
	}
	u, err := s.svc.StartSAML(r.Context(), req.Provider, applicationOf(req.Application), req.BrowserChallenge)
	if err != nil {
		oidcError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"authorizationUrl": u})
}

// samlAnswer tells the Gateway where to send the browser: always a page of ours, with a code, or
// with why there is none — in one word of a fixed list, the only thing the person learns.
type samlAnswer struct {
	Application string `json:"application"`
	Code        string `json:"code,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (s *HTTPServer) handleSAMLResponse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Response string `json:"response"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxSAMLBody)).Decode(&req); err != nil {
		http.Error(w, "the body is not a response", http.StatusBadRequest)
		return
	}
	app, code, err := s.svc.AcceptSAML(r.Context(), req.Provider, req.Response)
	answer := samlAnswer{Application: app, Code: code}
	switch {
	case err == nil:
	case errors.Is(err, application.ErrOIDCOff), errors.Is(err, application.ErrUnknownProvider):
		http.Error(w, "no such identity provider", http.StatusNotFound)
		return
	case errors.Is(err, application.ErrNoRole):
		answer.Error = "no_role"
	case errors.Is(err, application.ErrOIDCRejected):
		answer.Error = "refused"
	default:
		answer.Error = "unavailable"
	}
	if err != nil {
		log.Printf("authentication: SAML login refused: %v", err)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *HTTPServer) handleSAMLFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code          string `json:"code"`
		Application   string `json:"application"`
		BrowserSecret string `json:"browserSecret"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "the body is not a callback", http.StatusBadRequest)
		return
	}
	token, ttl, err := s.svc.FinishSAML(r.Context(), req.Code, applicationOf(req.Application), req.BrowserSecret)
	if err != nil {
		oidcError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(loginResponse{AccessToken: token, ExpiresIn: int(ttl.Seconds())})
}
