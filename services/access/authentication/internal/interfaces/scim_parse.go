package interfaces

// What a provider writes in SCIM (RFC 7644), read as the change it asks for. Four attributes are kept.
// The others are accepted and forgotten: a provider sends all it has, and refusing what is not kept
// would hold back the departure that comes with it.

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const maxSCIMOperations = 100

func scimAttributeName(name, schema string) string {
	return strings.TrimPrefix(strings.ToLower(name), strings.ToLower(schema)+":")
}

// setSCIM puts the attribute name of value raw in c.
func setSCIM(c *domain.SCIMPersonChange, name string, raw json.RawMessage) error {
	switch name = scimAttributeName(name, scimUserSchema); name {
	case "active":
		v, err := scimBool(raw)
		if err != nil {
			return err
		}
		c.Active = &v
	case "username":
		return scimString(&c.UserName, "userName", raw)
	case "externalid":
		return scimString(&c.ExternalID, "externalId", raw)
	case "displayname":
		return scimString(&c.DisplayName, "displayName", raw)
	default:
		root := name
		if i := strings.IndexAny(name, ".["); i >= 0 {
			root = name[:i]
		}
		switch root {
		case "active", "username", "externalid", "displayname": // it means something we would miss
			return &scimError{type_: "invalidPath", detail: "this attribute has no parts"}
		}
	}
	return nil
}

// scimBool reads a boolean, or the string Entra ID writes in its place.
func scimBool(raw json.RawMessage) (bool, error) {
	var b *bool
	if json.Unmarshal(raw, &b) == nil && b != nil {
		return *b, nil
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	switch strings.ToLower(s) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, &scimError{type_: "invalidValue", detail: "active is true or false"}
}

func scimString(into **string, name string, raw json.RawMessage) error {
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil && name != "displayName" {
		return &scimError{type_: "invalidValue", detail: name + " is a string"}
	}
	if s == nil {
		s = new(string)
	}
	*into = s
	return nil
}

// setAllSCIM gives set every attribute of the object raw.
func setAllSCIM(raw []byte, schema string, set func(name string, v json.RawMessage) error) error {
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil || all == nil {
		return &scimError{type_: "invalidSyntax", detail: "an object is expected"}
	}
	seen := map[string]bool{}
	for name, v := range all {
		// The same attribute twice under two cases: which one counts would be left to chance.
		if n := scimAttributeName(name, schema); seen[n] {
			return &scimError{type_: "invalidSyntax", detail: "an attribute is there twice"}
		} else {
			seen[n] = true
		}
		if err := set(name, v); err != nil {
			return err
		}
	}
	return nil
}

func parseSCIMUser(raw []byte) (c domain.SCIMPersonChange, err error) {
	err = setAllSCIM(raw, scimUserSchema, func(name string, v json.RawMessage) error { return setSCIM(&c, name, v) })
	return c, err
}

type scimOperation struct {
	Op    string          `json:"op"` // add, replace or remove, in lower case
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

// scimOperations reads a PatchOp: its operations, in order.
func scimOperations(raw []byte) ([]scimOperation, error) {
	var patch struct {
		Operations []scimOperation `json:"Operations"`
	}
	if json.Unmarshal(raw, &patch) != nil || len(patch.Operations) == 0 || len(patch.Operations) > maxSCIMOperations {
		return nil, &scimError{type_: "invalidSyntax", detail: "1 to 100 Operations are expected"}
	}
	for i := range patch.Operations {
		o := &patch.Operations[i]
		o.Op = strings.ToLower(o.Op)
		if o.Op != "add" && o.Op != "replace" && o.Op != "remove" {
			return nil, &scimError{type_: "invalidSyntax", detail: "op is add, replace or remove"}
		}
		if o.Op == "remove" && o.Path == "" {
			return nil, &scimError{type_: "noTarget", detail: "a remove has a path"}
		}
	}
	return patch.Operations, nil
}

// parseSCIMPatch reads the change of a person, the last word on an attribute counting.
func parseSCIMPatch(raw []byte) (c domain.SCIMPersonChange, err error) {
	ops, err := scimOperations(raw)
	if err != nil {
		return c, err
	}
	for _, o := range ops {
		switch {
		case o.Op == "remove": // displayName alone may be null
			err = setSCIM(&c, o.Path, json.RawMessage(`null`))
		case o.Path == "":
			err = setAllSCIM(o.Value, scimUserSchema, func(name string, v json.RawMessage) error { return setSCIM(&c, name, v) })
		default:
			err = setSCIM(&c, o.Path, o.Value)
		}
		if err != nil {
			return domain.SCIMPersonChange{}, err
		}
	}
	return c, nil
}

var scimFilter = regexp.MustCompile(`^\s*([A-Za-z0-9:.]+)\s+(?i:eq)\s+("(?:[^"\\]|\\.)*")\s*$`)

// parseSCIMFilter reads `attribute eq "value"`, the only filter there is; "" keeps everyone.
func parseSCIMFilter(raw, schema string) (f domain.SCIMFilter, err error) {
	if strings.TrimSpace(raw) == "" {
		return f, nil
	}
	refused := &scimError{type_: "invalidFilter", detail: `a filter is externalId, displayName or, of a user, userName, eq, and a value in quotes`}
	m := scimFilter.FindStringSubmatch(raw)
	var value string
	if m == nil || json.Unmarshal([]byte(m[2]), &value) != nil {
		return f, refused
	}
	if value == "" || strings.ContainsRune(value, 0) { // nobody has it, and "" would keep everyone
		return f, refused
	}
	switch name := scimAttributeName(m[1], schema); {
	case name == "username" && schema == scimUserSchema:
		f.UserName = value
	case name == "externalid":
		f.ExternalID = value
	case name == "displayname":
		f.DisplayName = value
	default:
		return f, refused
	}
	return f, nil
}
