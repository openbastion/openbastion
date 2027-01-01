package interfaces

// Login with a SAML provider (ADR-0243), public. Unlike OIDC, the provider's answer is posted by the
// browser to this Gateway. It does not read it: the Authentication Service verifies it, and says
// which of our pages the browser goes back to and with what. The address is always one of the two
// below, never one from the answer or from the request.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

// maxSAMLForm bounds the form a provider has the browser post.
const maxSAMLForm = 256 << 10

var samlReturnPages = map[string]string{"admin-ui": "/ui/saml/callback", "user-portal": "/portal/saml/callback"}

var (
	samlProviderID = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	samlLoginCode  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

func (g *GatewayServer) handleSAMLInfo(w http.ResponseWriter, r *http.Request) {
	g.serveProviders(w, r, &g.samlInfo, "/auth/v1/saml", "providers")
}

// samlStep takes one from the login budget of the client's address, as each end of an OIDC login.
func (g *GatewayServer) samlStep(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	d := g.loginLimiter.Take(g.clientKey(r))
	if !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		http.Error(w, "too many login attempts", http.StatusTooManyRequests)
	}
	return d.Allowed
}

// samlUpstream posts body to the Authentication Service; nil when it has answered the client itself.
func (g *GatewayServer) samlUpstream(w http.ResponseWriter, r *http.Request, path string, body any) *http.Response {
	raw, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.authenticationURL+path, bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return nil
	}
	if rejectUpstreamError(w, resp) {
		resp.Body.Close()
		return nil
	}
	return resp
}

// forwardSAML decodes the client's body into in, a struct of the fields that may pass, and copies
// the answer.
func (g *GatewayServer) forwardSAML(w http.ResponseWriter, r *http.Request, path string, in any, application *string) {
	if !g.samlStep(w, r) {
		return
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(in); err != nil {
		http.Error(w, "the body is not JSON", http.StatusBadRequest)
		return
	}
	if !oidcApplication(*application) {
		http.Error(w, "unknown application", http.StatusBadRequest)
		return
	}
	resp := g.samlUpstream(w, r, path, in)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))
}

func (g *GatewayServer) handleSAMLStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider         string `json:"provider"`
		Application      string `json:"application,omitempty"`
		BrowserChallenge string `json:"browserChallenge"`
	}
	g.forwardSAML(w, r, "/auth/v1/saml/start", &in, &in.Application)
}

func (g *GatewayServer) handleSAMLFinish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code          string `json:"code"`
		Application   string `json:"application,omitempty"`
		BrowserSecret string `json:"browserSecret"`
	}
	g.forwardSAML(w, r, "/auth/v1/saml/finish", &in, &in.Application)
}

// handleSAMLResponse is the assertion consumer service: a page of the provider has the browser post
// the answer here, from another site. It changes nothing and signs nobody in by itself: what it gives
// is a code of one minute, worth a token only in the tab that began the login.
func (g *GatewayServer) handleSAMLResponse(w http.ResponseWriter, r *http.Request) {
	if !g.samlStep(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if !samlProviderID.MatchString(provider) {
		http.Error(w, "no such identity provider", http.StatusNotFound)
		return
	}
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/x-www-form-urlencoded" {
		http.Error(w, "a form is expected", http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSAMLForm))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "the response is too big", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "the form cannot be read", http.StatusBadRequest)
		return
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil || len(form["SAMLResponse"]) != 1 || form.Get("SAMLResponse") == "" {
		http.Error(w, "one SAMLResponse is expected", http.StatusBadRequest)
		return
	}
	resp := g.samlUpstream(w, r, "/auth/v1/saml/response", map[string]string{"provider": provider, "response": form.Get("SAMLResponse")})
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	var answer struct{ Application, Code, Error string }
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&answer)
	page, known := samlReturnPages[answer.Application]
	q := url.Values{}
	switch {
	case err != nil || !known:
	case answer.Error == "refused" || answer.Error == "no_role" || answer.Error == "unavailable":
		q.Set("error", answer.Error)
	case answer.Error == "" && samlLoginCode.MatchString(answer.Code):
		q.Set("code", answer.Code)
	}
	if len(q) == 0 {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	// 303: the browser comes to our page with a GET, and leaves the answer behind.
	http.Redirect(w, r, page+"?"+q.Encode(), http.StatusSeeOther)
}
