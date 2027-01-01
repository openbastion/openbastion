package interfaces

// The groups of SCIM (ADR-0244 b): what a provider writes of them, and what it reads.

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type scimGroup struct {
	Schemas     []string      `json:"schemas"`
	ID          string        `json:"id"`
	ExternalID  string        `json:"externalId,omitempty"`
	DisplayName string        `json:"displayName"`
	Members     *[]scimMember `json:"members,omitempty"` // nil: not asked for, or a list
	Meta        scimMeta      `json:"meta"`
}

type scimMember struct {
	Value string `json:"value"`
}

func scimGroupBody(g domain.SCIMGroup) scimGroup {
	out := scimGroup{Schemas: []string{scimGroupSchema}, ID: g.ID, ExternalID: g.ExternalID, DisplayName: g.DisplayName,
		Meta: scimMeta{ResourceType: "Group", Created: g.CreatedAt.UTC().Format(time.RFC3339Nano), LastModified: g.UpdatedAt.UTC().Format(time.RFC3339Nano), Location: "/scim/v2/Groups/" + g.ID}}
	if g.Members != nil {
		members := make([]scimMember, 0, len(g.Members))
		for _, id := range g.Members {
			members = append(members, scimMember{id})
		}
		out.Members = &members
	}
	return out
}

// handleSCIMGroups lists the groups without their members, which may be many: each is read by its id.
func (s *HTTPServer) handleSCIMGroups(w http.ResponseWriter, r *http.Request, provider string) {
	writeSCIMPage(w, r, scimGroupSchema, func(f domain.SCIMFilter, offset, limit int) ([]domain.SCIMGroup, int, error) {
		return s.svc.Groups(r.Context(), provider, f, offset, limit)
	}, scimGroupBody)
}

func (s *HTTPServer) handleSCIMCreateGroup(w http.ResponseWriter, r *http.Request, provider string) {
	c, ok := readSCIM(w, r, parseSCIMGroup)
	if !ok {
		return
	}
	g, err := s.svc.CreateGroup(r.Context(), provider, c)
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	w.Header().Set("Location", "/scim/v2/Groups/"+g.ID)
	writeSCIM(w, http.StatusCreated, scimGroupBody(g))
}

func (s *HTTPServer) handleSCIMGroup(w http.ResponseWriter, r *http.Request, provider string) {
	members := true
	for _, name := range strings.Split(r.URL.Query().Get("excludedAttributes"), ",") {
		members = members && scimAttributeName(strings.TrimSpace(name), scimGroupSchema) != "members"
	}
	s.writeGroup(w, r, provider, members)
}

func (s *HTTPServer) writeGroup(w http.ResponseWriter, r *http.Request, provider string, members bool) {
	g, err := s.svc.Group(r.Context(), provider, r.PathValue("id"), members)
	if err != nil {
		writeSCIMError(w, err)
		return
	}
	writeSCIM(w, http.StatusOK, scimGroupBody(g))
}

// handleSCIMReplaceGroup is a PUT. As for a person, what it leaves out stays as it is: a group whose
// members it does not say is not emptied.
func (s *HTTPServer) handleSCIMReplaceGroup(w http.ResponseWriter, r *http.Request, provider string) {
	if s.changeGroup(w, r, provider, parseSCIMGroup) {
		s.writeGroup(w, r, provider, true)
	}
}

// handleSCIMPatchGroup answers nothing: a provider would be sent every member for each that changes.
func (s *HTTPServer) handleSCIMPatchGroup(w http.ResponseWriter, r *http.Request, provider string) {
	if s.changeGroup(w, r, provider, parseSCIMGroupPatch) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *HTTPServer) changeGroup(w http.ResponseWriter, r *http.Request, provider string, parse func([]byte) (domain.SCIMGroupChange, error)) bool {
	c, ok := readSCIM(w, r, parse)
	if !ok {
		return false
	}
	if _, err := s.svc.ChangeGroup(r.Context(), provider, r.PathValue("id"), c); err != nil {
		writeSCIMError(w, err)
		return false
	}
	return true
}

func (s *HTTPServer) handleSCIMDeleteGroup(w http.ResponseWriter, r *http.Request, provider string) {
	if err := s.svc.DeleteGroup(r.Context(), provider, r.PathValue("id")); err != nil {
		writeSCIMError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseSCIMGroup(raw []byte) (c domain.SCIMGroupChange, err error) {
	err = setAllSCIM(raw, scimGroupSchema, func(name string, v json.RawMessage) error { return setSCIMGroup(&c, "replace", name, v) })
	return c, err
}

// parseSCIMGroupPatch reads the change of a group, each operation applied to what those before leave.
func parseSCIMGroupPatch(raw []byte) (c domain.SCIMGroupChange, err error) {
	ops, err := scimOperations(raw)
	if err != nil {
		return c, err
	}
	for _, o := range ops {
		if o.Path == "" {
			err = setAllSCIM(o.Value, scimGroupSchema, func(name string, v json.RawMessage) error { return setSCIMGroup(&c, o.Op, name, v) })
		} else {
			err = setSCIMGroup(&c, o.Op, o.Path, o.Value)
		}
		if err != nil {
			return domain.SCIMGroupChange{}, err
		}
	}
	return c, nil
}

// scimOneMember is `members[value eq "…"]`, how a provider names the one to remove.
var scimOneMember = regexp.MustCompile(`(?i)^members\[\s*value\s+eq\s+"([^"\\]*)"\s*\]$`)

// setSCIMGroup applies op, on the attribute name of value raw, to c.
func setSCIMGroup(c *domain.SCIMGroupChange, op, name string, raw json.RawMessage) error {
	// The identifier of the member keeps its case.
	path := name
	if i := len(scimGroupSchema) + 1; len(name) > i && strings.EqualFold(name[:i], scimGroupSchema+":") {
		path = name[i:]
	}
	if one := scimOneMember.FindStringSubmatch(path); one != nil {
		if op != "remove" {
			return &scimError{type_: "invalidPath", detail: "a member is added by its value, not by a filter"}
		}
		return setSCIMMembers(c, op, []string{one[1]})
	}
	switch name = strings.ToLower(path); name {
	case "displayname":
		if op == "remove" {
			raw = nil
		}
		var v *string
		if json.Unmarshal(raw, &v) != nil || v == nil {
			return &scimError{type_: "invalidValue", detail: "displayName is a string"}
		}
		c.DisplayName = v
	case "externalid":
		v := new(string)
		if op != "remove" {
			var said *string
			if json.Unmarshal(raw, &said) != nil {
				return &scimError{type_: "invalidValue", detail: "externalId is a string"}
			}
			if said != nil {
				v = said
			}
		}
		c.ExternalID = v
	case "members":
		if op == "remove" && (len(raw) == 0 || string(raw) == "null") { // all of them
			return setSCIMMembers(c, "replace", nil)
		}
		ids, err := scimMembers(raw)
		if err != nil {
			return err
		}
		return setSCIMMembers(c, op, ids)
	default:
		if root := name[:max(0, strings.IndexAny(name, ".["))]; root == "displayname" || root == "externalid" || root == "members" {
			return &scimError{type_: "invalidPath", detail: `of these attributes, only members[value eq "…"] has a part`}
		}
	}
	return nil
}

// scimMembers reads the identifiers of a list of members, or of one alone.
func scimMembers(raw json.RawMessage) ([]string, error) {
	var members []struct {
		Value *string `json:"value"`
	}
	if json.Unmarshal(raw, &members) != nil {
		members = members[:0]
		var one struct {
			Value *string `json:"value"`
		}
		if json.Unmarshal(raw, &one) != nil {
			return nil, &scimError{type_: "invalidValue", detail: "members is a list of values"}
		}
		members = append(members, one)
	}
	ids := make([]string, 0, len(members))
	for _, m := range members {
		if m.Value == nil {
			return nil, &scimError{type_: "invalidValue", detail: "a member has a value"}
		}
		ids = append(ids, *m.Value)
	}
	return ids, nil
}

func setSCIMMembers(c *domain.SCIMGroupChange, op string, ids []string) error {
	if c.Members == nil || op == "replace" {
		c.Members = &domain.SCIMMembersChange{Only: op == "replace", Member: map[string]bool{}}
	}
	for _, id := range ids {
		if strings.ContainsRune(id, 0) { // nobody's, and PostgreSQL refuses it
			return &scimError{type_: "invalidValue", detail: "a member's value is an identifier"}
		}
		c.Members.Member[id] = op != "remove"
	}
	return nil
}
