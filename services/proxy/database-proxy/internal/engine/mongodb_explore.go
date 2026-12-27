package engine

import (
	"bytes"
	"encoding/json"

	"github.com/openbastion/openbastion/pkg/workbench"
)

// Explore writes the reads of the explorer (ADR-0237 §6). An account sees the collections it has a right
// on, and no other.
func (c *mongoDB) Explore(r workbench.Request) string {
	switch r.What {
	case workbench.ExploreCollections:
		return `{"listCollections":1,"nameOnly":true,"authorizedCollections":true}`
	case workbench.ExploreCollectionIndexes:
		return `{"listIndexes":` + jsonString(r.Collection) + `}`
	}
	return ""
}

// jsonString writes s as JSON, and leaves the characters of HTML as they are: the text is recorded.
func jsonString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return string(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}
