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

func scimAttributeName(name string) string {
	name = strings.ToLower(name)
	return strings.TrimPrefix(name, strings.ToLower(scimUserSchema)+":")
}

// setSCIM puts the attribute name of value raw in c.
func setSCIM(c *domain.SCIMPersonChange, name string, raw json.RawMessage) error {
	switch name = scimAttributeName(name); name {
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

// setAllSCIM puts every attribute of the object raw in c.
func setAllSCIM(c *domain.SCIMPersonChange, raw []byte) error {
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil || all == nil {
		return &scimError{type_: "invalidSyntax", detail: "an object is expected"}
	}
	seen := map[string]bool{}
	for name, v := range all {
		// The same attribute twice under two cases: which one counts would be left to chance.
		if n := scimAttributeName(name); seen[n] {
			return &scimError{type_: "invalidSyntax", detail: "an attribute is there twice"}
		} else {
			seen[n] = true
		}
		if err := setSCIM(c, name, v); err != nil {
			return err
		}
	}
	return nil
}

func parseSCIMUser(raw []byte) (c domain.SCIMPersonChange, err error) {
	return c, setAllSCIM(&c, raw)
}

// parseSCIMPatch reads a PatchOp: its operations in order, the last word on an attribute counting.
func parseSCIMPatch(raw []byte) (c domain.SCIMPersonChange, err error) {
	var patch struct {
		Operations []struct {
			Op    string          `json:"op"`
			Path  string          `json:"path"`
			Value json.RawMessage `json:"value"`
		} `json:"Operations"`
	}
	if json.Unmarshal(raw, &patch) != nil || len(patch.Operations) == 0 || len(patch.Operations) > maxSCIMOperations {
		return c, &scimError{type_: "invalidSyntax", detail: "1 to 100 Operations are expected"}
	}
	for _, o := range patch.Operations {
		switch op := strings.ToLower(o.Op); {
		case op == "remove" && o.Path == "":
			err = &scimError{type_: "noTarget", detail: "a remove has a path"}
		case op == "remove": // displayName alone may be null
			err = setSCIM(&c, o.Path, json.RawMessage(`null`))
		case op != "add" && op != "replace":
			err = &scimError{type_: "invalidSyntax", detail: "op is add, replace or remove"}
		case o.Path == "":
			err = setAllSCIM(&c, o.Value)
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
func parseSCIMFilter(raw string) (f domain.SCIMFilter, err error) {
	if strings.TrimSpace(raw) == "" {
		return f, nil
	}
	refused := &scimError{type_: "invalidFilter", detail: `a filter is userName, externalId or displayName, eq, and a value in quotes`}
	m := scimFilter.FindStringSubmatch(raw)
	var value string
	if m == nil || json.Unmarshal([]byte(m[2]), &value) != nil {
		return f, refused
	}
	if value == "" || strings.ContainsRune(value, 0) { // nobody has it, and "" would keep everyone
		return f, refused
	}
	switch scimAttributeName(m[1]) {
	case "username":
		f.UserName = value
	case "externalid":
		f.ExternalID = value
	case "displayname":
		f.DisplayName = value
	default:
		return f, refused
	}
	return f, nil
}
