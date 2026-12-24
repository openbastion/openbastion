package interfaces

import (
	"encoding/json"
	"net/http"
	"strings"
)

// bodyWithIdentity reads the client's JSON object and puts in it the identity the token proves.
// A field of the client's that the service behind could read as one of these is removed first, not
// only the one spelled alike: encoding/json matches names whatever their case, and the last one
// wins, so a client's "actorroles" would otherwise be followed in place of the verified roles.
func bodyWithIdentity(w http.ResponseWriter, r *http.Request, verified map[string]any) (map[string]any, bool) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, false
	}
	if body == nil { // the body is null
		http.Error(w, "a JSON object is required", http.StatusBadRequest)
		return nil, false
	}
	for claimed := range body {
		for name := range verified {
			if sameField(claimed, name) {
				delete(body, claimed)
			}
		}
	}
	for name, value := range verified {
		body[name] = value
	}
	return body, true
}

var fieldSeparators = strings.NewReplacer("_", "", "-", "")

// sameField says whether a JSON decoder could take one name for the other. Go's folds the case the
// way EqualFold does; separators are ignored too, which only ever removes more.
func sameField(a, b string) bool {
	return strings.EqualFold(fieldSeparators.Replace(a), fieldSeparators.Replace(b))
}
