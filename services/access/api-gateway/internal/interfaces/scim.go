package interfaces

// SCIM (ADR-0244), public: an identity provider announces here who left. The Gateway knows nothing of
// it: it bounds what comes, and passes the secret on to the Authentication Service, which alone can
// say whose it is. No other route is given that secret's right, and a user's token opens nothing here.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxSCIMBody       = 64 << 10
	maxSCIMAnswer     = 1 << 20
	scimContentType   = "application/scim+json"
	scimErrorTemplate = "urn:ietf:params:scim:api:messages:2.0:Error"
)

var scimID = regexp.MustCompile(`^(?:person|group)_[0-9a-f]{16}$`)

// scimRoutes are the only paths passed on; {id} is checked.
func (g *GatewayServer) scimRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/scim/", func(w http.ResponseWriter, r *http.Request) {
		if g.scimStep(w, r) {
			scimFailure(w, http.StatusNotFound, "not found")
		}
	})
	for _, route := range []string{"GET ServiceProviderConfig", "GET ResourceTypes", "GET Schemas", "GET Users", "POST Users",
		"GET Users/{id}", "PUT Users/{id}", "PATCH Users/{id}", "DELETE Users/{id}",
		"GET Groups", "POST Groups", "GET Groups/{id}", "PUT Groups/{id}", "PATCH Groups/{id}", "DELETE Groups/{id}"} {
		method, path, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" /scim/v2/"+path, g.handleSCIM)
	}
}

// scimStep takes one from the SCIM budget of the client's address.
func (g *GatewayServer) scimStep(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	d := g.scimLimiter.Take(g.clientKey(r))
	if !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		scimFailure(w, http.StatusTooManyRequests, "too many requests")
	}
	return d.Allowed
}

func scimFailure(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", scimContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"schemas": []string{scimErrorTemplate}, "status": strconv.Itoa(status), "detail": detail})
}

func (g *GatewayServer) handleSCIM(w http.ResponseWriter, r *http.Request) {
	if !g.scimStep(w, r) {
		return
	}
	path := "/auth/v1" + r.URL.Path
	if id := r.PathValue("id"); id != "" && !scimID.MatchString(id) {
		scimFailure(w, http.StatusNotFound, "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSCIMBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			scimFailure(w, http.StatusRequestEntityTooLarge, "the body is 64 KiB at most")
			return
		}
		scimFailure(w, http.StatusBadRequest, "the body cannot be read")
		return
	}
	q := url.Values{}
	for _, name := range []string{"filter", "startIndex", "count", "excludedAttributes"} {
		if v := r.URL.Query().Get(name); v != "" {
			q.Set(name, v)
		}
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, g.authenticationURL+path, bytes.NewReader(body))
	if err != nil {
		scimFailure(w, http.StatusBadRequest, "the request cannot be passed on")
		return
	}
	req.Header.Set("Content-Type", scimContentType)
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	resp, err := g.httpClient.Do(req)
	if err != nil {
		log.Printf("api-gateway: SCIM: the Authentication Service does not answer")
		scimFailure(w, http.StatusServiceUnavailable, "try again later")
		return
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxSCIMAnswer+1))
	// What does not speak SCIM is not the service's answer to the provider.
	if err != nil || len(answer) > maxSCIMAnswer || resp.StatusCode != http.StatusNoContent && resp.Header.Get("Content-Type") != scimContentType {
		scimFailure(w, http.StatusServiceUnavailable, "try again later")
		return
	}
	for _, h := range []string{"Content-Type", "Location", "Retry-After", "WWW-Authenticate"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}
