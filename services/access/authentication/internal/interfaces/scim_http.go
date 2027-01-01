package interfaces

// SCIM 2.0 (ADR-0244), for the API Gateway alone: what an identity provider needs to announce its
// persons and their groups, and no more. The secret of the request names the provider, and nothing else does.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	scimContentType = "application/scim+json"
	scimUserSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"

	maxSCIMBody      = 64 << 10
	defaultSCIMCount = 100
	maxSCIMCount     = 200

	scimHeldRetrySeconds = "600" // an administrator does not answer at once
)

// scimRoutes adds the SCIM routes to mux.
func (s *HTTPServer) scimRoutes(mux *http.ServeMux) {
	const base = "/auth/v1/scim/v2/"
	mux.HandleFunc("GET "+base+"Users", s.scim(s.handleSCIMList))
	mux.HandleFunc("POST "+base+"Users", s.scim(s.handleSCIMCreate))
	mux.HandleFunc("GET "+base+"Users/{id}", s.scim(s.handleSCIMGet))
	mux.HandleFunc("PUT "+base+"Users/{id}", s.scim(s.handleSCIMReplace))
	mux.HandleFunc("PATCH "+base+"Users/{id}", s.scim(s.handleSCIMPatch))
	mux.HandleFunc("DELETE "+base+"Users/{id}", s.scim(s.handleSCIMDelete))
	mux.HandleFunc("GET "+base+"Groups", s.scim(s.handleSCIMGroups))
	mux.HandleFunc("POST "+base+"Groups", s.scim(s.handleSCIMCreateGroup))
	mux.HandleFunc("GET "+base+"Groups/{id}", s.scim(s.handleSCIMGroup))
	mux.HandleFunc("PUT "+base+"Groups/{id}", s.scim(s.handleSCIMReplaceGroup))
	mux.HandleFunc("PATCH "+base+"Groups/{id}", s.scim(s.handleSCIMPatchGroup))
	mux.HandleFunc("DELETE "+base+"Groups/{id}", s.scim(s.handleSCIMDeleteGroup))
	for name, body := range map[string]any{"ServiceProviderConfig": scimServiceProviderConfig, "ResourceTypes": scimList(2, 1, []any{scimUserResourceType, scimGroupResourceType}), "Schemas": scimList(2, 1, []any{scimUserSchemaBody, scimGroupSchemaBody})} {
		mux.HandleFunc("GET "+base+name, s.scim(func(w http.ResponseWriter, _ *http.Request, _ string) { writeSCIM(w, http.StatusOK, body) }))
	}
	mux.HandleFunc("GET /auth/v1/internal/scim-status", s.handleSCIMStatus)
	mux.HandleFunc("POST /auth/v1/scim-tokens", s.handleCreateSCIMToken)
	mux.HandleFunc("GET /auth/v1/scim-tokens", s.handleListSCIMTokens)
	mux.HandleFunc("POST /auth/v1/scim-tokens/revoke", s.handleRevokeSCIMToken)
	mux.HandleFunc("POST /auth/v1/scim-departures/confirm", s.handleConfirmSCIMDepartures)
}

// scim gives to do the provider whose secret the request carries.
func (s *HTTPServer) scim(do func(w http.ResponseWriter, r *http.Request, provider string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			secret = ""
		}
		provider, err := s.svc.AuthenticateSCIM(r.Context(), secret)
		if err != nil {
			writeSCIMError(w, err)
			return
		}
		do(w, r, provider)
	}
}

type scimUser struct {
	Schemas     []string `json:"schemas"`
	ID          string   `json:"id"`
	ExternalID  string   `json:"externalId"`
	UserName    string   `json:"userName"`
	DisplayName string   `json:"displayName,omitempty"`
	Active      bool     `json:"active"`
	Meta        scimMeta `json:"meta"`
}

type scimMeta struct {
	ResourceType string `json:"resourceType"`
	Created      string `json:"created,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	Location     string `json:"location"`
}

func scimUserBody(p domain.SCIMPerson) scimUser {
	return scimUser{Schemas: []string{scimUserSchema}, ID: p.ID, ExternalID: p.ExternalID, UserName: p.UserName, DisplayName: p.DisplayName, Active: p.Active,
		Meta: scimMeta{ResourceType: "User", Created: p.CreatedAt.UTC().Format(time.RFC3339Nano), LastModified: p.UpdatedAt.UTC().Format(time.RFC3339Nano), Location: "/scim/v2/Users/" + p.ID}}
}

// scimList is a page of a list, which begins at from.
func scimList(total, from int, page []any) map[string]any {
	return map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"}, "totalResults": total,
		"startIndex": from, "itemsPerPage": len(page), "Resources": page}
}

func (s *HTTPServer) handleSCIMList(w http.ResponseWriter, r *http.Request, provider string) {
	writeSCIMPage(w, r, scimUserSchema, func(f domain.SCIMFilter, offset, limit int) ([]domain.SCIMPerson, int, error) {
		return s.svc.Persons(r.Context(), provider, f, offset, limit)
	}, scimUserBody)
}

// writeSCIMPage answers the page of a list the request asks for.
func writeSCIMPage[T, B any](w http.ResponseWriter, r *http.Request, schema string, read func(domain.SCIMFilter, int, int) ([]T, int, error), body func(T) B) {
	q := r.URL.Query()
	filter, err := parseSCIMFilter(q.Get("filter"), schema)
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	from, count := 1, defaultSCIMCount
	for name, v := range map[string]*int{"startIndex": &from, "count": &count} {
		if raw := q.Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				writeSCIMError(w, &scimError{type_: "invalidValue", detail: name + " is not a number"})
				return
			}
			*v = n
		}
	}
	from, count = max(from, 1), min(max(count, 0), maxSCIMCount)
	all, total, err := read(filter, from-1, count)
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	page := make([]any, 0, len(all))
	for _, v := range all {
		page = append(page, body(v))
	}
	writeSCIM(w, http.StatusOK, scimList(total, from, page))
}

func (s *HTTPServer) handleSCIMCreate(w http.ResponseWriter, r *http.Request, provider string) {
	c, ok := readSCIM(w, r, parseSCIMUser)
	if !ok {
		return
	}
	p, err := s.svc.CreatePerson(r.Context(), provider, c)
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	w.Header().Set("Location", "/scim/v2/Users/"+p.ID)
	writeSCIM(w, http.StatusCreated, scimUserBody(p))
}

func (s *HTTPServer) handleSCIMGet(w http.ResponseWriter, r *http.Request, provider string) {
	p, err := s.svc.Person(r.Context(), provider, r.PathValue("id"))
	writeSCIMUser(w, p, err)
}

// handleSCIMReplace is a PUT. An attribute it leaves out stays as it is: one that forgets active does
// not make active somebody who is not.
func (s *HTTPServer) handleSCIMReplace(w http.ResponseWriter, r *http.Request, provider string) {
	s.changePerson(w, r, provider, parseSCIMUser)
}

func (s *HTTPServer) handleSCIMPatch(w http.ResponseWriter, r *http.Request, provider string) {
	s.changePerson(w, r, provider, parseSCIMPatch)
}

func (s *HTTPServer) changePerson(w http.ResponseWriter, r *http.Request, provider string, parse func([]byte) (domain.SCIMPersonChange, error)) {
	c, ok := readSCIM(w, r, parse)
	if !ok {
		return
	}
	p, err := s.svc.ChangePerson(r.Context(), provider, r.PathValue("id"), c)
	writeSCIMUser(w, p, err)
}

func (s *HTTPServer) handleSCIMDelete(w http.ResponseWriter, r *http.Request, provider string) {
	if err := s.svc.DeletePerson(r.Context(), provider, r.PathValue("id")); err != nil {
		writeSCIMError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readSCIM[C any](w http.ResponseWriter, r *http.Request, parse func([]byte) (C, error)) (c C, ok bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSCIMBody))
	if err != nil {
		writeSCIMError(w, &scimError{status: http.StatusRequestEntityTooLarge, detail: "the body is 64 KiB at most"})
		return c, false
	}
	if c, err = parse(raw); err != nil {
		writeSCIMError(w, err)
		return c, false
	}
	return c, true
}

func writeSCIMUser(w http.ResponseWriter, p domain.SCIMPerson, err error) {
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	writeSCIM(w, http.StatusOK, scimUserBody(p))
}

func writeSCIM(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", scimContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// scimError is a refusal the provider may read; its status is 400 when it has none.
type scimError struct {
	status        int
	type_, detail string // type_ is a scimType of RFC 7644 §3.12, or ""
}

func (e *scimError) Error() string { return e.detail }

func writeSCIMError(w http.ResponseWriter, err error) {
	var e *scimError
	var held *domain.SCIMHeldError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &held): // to be tried again (ADR-0244 §7)
		w.Header().Set("Retry-After", scimHeldRetrySeconds)
		e = &scimError{status: http.StatusServiceUnavailable, detail: "too many departures at once: an administrator of OpenBastion has to confirm them"}
	case errors.Is(err, application.ErrSCIMOff):
		e = &scimError{status: http.StatusNotFound, detail: "not found"}
	case errors.Is(err, application.ErrSCIMUnauthorized):
		w.Header().Set("WWW-Authenticate", "Bearer")
		e = &scimError{status: http.StatusUnauthorized, detail: "the secret is refused"}
	case errors.Is(err, application.ErrPersonNotFound):
		e = &scimError{status: http.StatusNotFound, detail: "no such user"}
	case errors.Is(err, application.ErrGroupNotFound):
		e = &scimError{status: http.StatusNotFound, detail: "no such group"}
	case errors.Is(err, application.ErrGroupTooBig):
		e = &scimError{type_: "tooMany", detail: err.Error()}
	case errors.Is(err, application.ErrPersonExists), errors.Is(err, application.ErrGroupExists):
		e = &scimError{status: http.StatusConflict, type_: "uniqueness", detail: err.Error()}
	case errors.Is(err, application.ErrInvalidSCIMValue):
		e = &scimError{type_: "invalidValue", detail: err.Error()}
	default:
		log.Printf("authentication: SCIM: %v", err)
		e = &scimError{status: http.StatusServiceUnavailable, detail: "try again later"} // the provider does
	}
	if e.status == 0 {
		e.status = http.StatusBadRequest
	}
	body := map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, "status": strconv.Itoa(e.status), "detail": e.detail}
	if e.type_ != "" {
		body["scimType"] = e.type_
	}
	writeSCIM(w, e.status, body)
}

// What this SCIM is, for a provider that asks (RFC 7643 §5 to §7).
var (
	scimServiceProviderConfig = map[string]any{
		"schemas":        []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":          map[string]any{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": maxSCIMCount},
		"changePassword": map[string]any{"supported": false},
		"sort":           map[string]any{"supported": false},
		"etag":           map[string]any{"supported": false},
		"authenticationSchemes": []any{map[string]any{"type": "oauthbearertoken", "name": "Bearer",
			"description": "The secret openbastion-cli scim create-token gave", "primary": true}},
		"meta": scimMeta{ResourceType: "ServiceProviderConfig", Location: "/scim/v2/ServiceProviderConfig"},
	}
	scimUserResourceType = map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"},
		"id":      "User", "name": "User", "endpoint": "/Users", "schema": scimUserSchema,
		"meta": scimMeta{ResourceType: "ResourceType", Location: "/scim/v2/ResourceTypes/User"},
	}
	scimUserSchemaBody = map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"},
		"id":      scimUserSchema, "name": "User", "description": "A person who may sign in",
		"attributes": []any{
			scimAttribute("userName", "string", true, false, "server"),
			scimAttribute("externalId", "string", true, true, "server"),
			scimAttribute("displayName", "string", false, false, "none"),
			scimAttribute("active", "boolean", false, false, "none"),
		},
		"meta": scimMeta{ResourceType: "Schema", Location: "/scim/v2/Schemas/" + scimUserSchema},
	}
)

var (
	scimGroupResourceType = map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"},
		"id":      "Group", "name": "Group", "endpoint": "/Groups", "schema": scimGroupSchema,
		"meta": scimMeta{ResourceType: "ResourceType", Location: "/scim/v2/ResourceTypes/Group"},
	}
	scimGroupSchemaBody = map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"},
		"id":      scimGroupSchema, "name": "Group", "description": "A group: whoever leaves it loses the roles it alone was worth",
		"attributes": []any{
			scimAttribute("displayName", "string", true, false, "server"),
			scimAttribute("externalId", "string", false, true, "server"),
			map[string]any{"name": "members", "type": "complex", "multiValued": true, "required": false, "caseExact": true,
				"mutability": "readWrite", "returned": "default", "uniqueness": "none",
				"subAttributes": []any{scimAttribute("value", "string", true, true, "none")}},
		},
		"meta": scimMeta{ResourceType: "Schema", Location: "/scim/v2/Schemas/" + scimGroupSchema},
	}
)

func scimAttribute(name, kind string, required, caseExact bool, uniqueness string) map[string]any {
	return map[string]any{"name": name, "type": kind, "multiValued": false, "required": required, "caseExact": caseExact,
		"mutability": "readWrite", "returned": "default", "uniqueness": uniqueness}
}

// -- the secrets, for openbastion-cli alone --------------------------------------------------------

type scimTokenResponse struct {
	ID        string     `json:"id"`
	Provider  string     `json:"provider"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
	Secret    string     `json:"secret,omitempty"` // when it is created, once
}

func scimTokenBody(t domain.SCIMToken) scimTokenResponse {
	return scimTokenResponse{ID: t.ID, Provider: t.Provider, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, RevokedAt: t.RevokedAt}
}

func (s *HTTPServer) handleCreateSCIMToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Days     int    `json:"days"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	secret, t, err := s.svc.CreateSCIMToken(r.Context(), caller(r), req.Provider, req.Days)
	if err != nil {
		scimTokenError(w, err)
		return
	}
	log.Printf("authentication: the SCIM secret %s of %q was created, until %s", t.ID, t.Provider, t.ExpiresAt.UTC().Format(time.RFC3339))
	out := scimTokenBody(t)
	out.Secret = secret
	writeUserAdmin(w, out)
}

func (s *HTTPServer) handleListSCIMTokens(w http.ResponseWriter, r *http.Request) {
	all, err := s.svc.SCIMTokens(r.Context())
	if err != nil {
		scimTokenError(w, err)
		return
	}
	out := make([]scimTokenResponse, 0, len(all))
	for _, t := range all {
		out = append(out, scimTokenBody(t))
	}
	writeUserAdmin(w, map[string]any{"tokens": out})
}

func (s *HTTPServer) handleRevokeSCIMToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	if err := s.svc.RevokeSCIMToken(r.Context(), caller(r), req.ID); err != nil {
		scimTokenError(w, err)
		return
	}
	log.Printf("authentication: a SCIM secret was revoked by an administrator")
	w.WriteHeader(http.StatusNoContent)
}

func scimTokenError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, application.ErrSCIMOff):
		http.Error(w, "this provider does not declare scim in IDENTITY_PROVIDERS_FILE", http.StatusNotFound)
	case errors.Is(err, application.ErrSCIMTokenNotFound):
		http.Error(w, "no such secret in force", http.StatusNotFound)
	case errors.Is(err, application.ErrInvalidSCIMToken):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, application.ErrTooManySCIMTokens):
		http.Error(w, "this provider has "+strconv.Itoa(application.MaxSCIMTokens)+" secrets in force: revoke one first", http.StatusConflict)
	default:
		log.Printf("authentication: SCIM: an administrator's change failed: %v", err)
		http.Error(w, "this cannot be changed now: nothing was done", http.StatusServiceUnavailable)
	}
}

// handleConfirmSCIMDepartures lifts the guard of ADR-0244 §7.
func (s *HTTPServer) handleConfirmSCIMDepartures(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Hours    *int   `json:"hours"`
	}
	if !decodePost(w, r, &req) {
		return
	}
	if req.Hours == nil {
		http.Error(w, "hours is required", http.StatusBadRequest)
		return
	}
	until, err := s.svc.ConfirmSCIMDepartures(r.Context(), caller(r), req.Provider, *req.Hours)
	switch {
	case err == nil:
		log.Printf("authentication: the departures of %q are confirmed by an administrator, until %s", req.Provider, until.Format(time.RFC3339))
		writeUserAdmin(w, map[string]any{"provider": req.Provider, "until": until})
	case errors.Is(err, application.ErrInvalidSCIMValue):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		scimTokenError(w, err)
	}
}
