package workbench

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeRequest_TakesTheContractAndNothingElse(t *testing.T) {
	for _, good := range []string{
		`{"type":"query","id":"a-1_B","text":"SELECT 1"}`,
		`{"type":"query","id":"a","text":"SELECT 1","timeoutSeconds":900}`,
		`{"type":"cancel","id":"a"}`,
		`{"type":"explore","id":"a","what":"schemas"}`,
		`{"type":"explore","id":"a","what":"relations","schema":"public"}`,
		`{"type":"explore","id":"a","what":"columns","schema":"public","relation":"a'b"}`,
	} {
		if _, err := DecodeRequest([]byte(good)); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for name, bad := range map[string]string{
		"nothing":                     ``,
		"not an object":               `[]`,
		"two objects":                 `{"type":"cancel","id":"a"}{"type":"cancel","id":"a"}`,
		"an unknown type":             `{"type":"connect","id":"a"}`,
		"a target":                    `{"type":"query","id":"a","text":"SELECT 1","target":"db:5432"}`,
		"a database":                  `{"type":"query","id":"a","text":"SELECT 1","database":"other"}`,
		"a field twice":               `{"type":"query","id":"a","text":"SELECT 1","text":"DROP TABLE x"}`,
		"no id":                       `{"type":"cancel"}`,
		"an id that is not a word":    `{"type":"cancel","id":"a b"}`,
		"a long id":                   `{"type":"cancel","id":"` + strings.Repeat("a", 65) + `"}`,
		"no text":                     `{"type":"query","id":"a"}`,
		"a negative timeout":          `{"type":"query","id":"a","text":"SELECT 1","timeoutSeconds":-1}`,
		"a timeout too long":          `{"type":"query","id":"a","text":"SELECT 1","timeoutSeconds":901}`,
		"a query that explores":       `{"type":"query","id":"a","text":"SELECT 1","what":"schemas"}`,
		"a cancel with a text":        `{"type":"cancel","id":"a","text":"SELECT 1"}`,
		"an explorer with a text":     `{"type":"explore","id":"a","what":"schemas","text":"SELECT 1"}`,
		"an unknown exploration":      `{"type":"explore","id":"a","what":"roles"}`,
		"a schema for the schemas":    `{"type":"explore","id":"a","what":"schemas","schema":"public"}`,
		"no schema for the relations": `{"type":"explore","id":"a","what":"relations"}`,
		"no relation for the columns": `{"type":"explore","id":"a","what":"columns","schema":"public"}`,
		"a long name":                 `{"type":"explore","id":"a","what":"relations","schema":"` + strings.Repeat("a", 64) + `"}`,
		"not UTF-8":                   "{\"type\":\"query\",\"id\":\"a\",\"text\":\"\xff\"}",
	} {
		if _, err := DecodeRequest([]byte(bad)); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// The longest statement fits in a request, whatever it is made of.
func TestBounds_TheLongestStatementFits(t *testing.T) {
	data, err := json.Marshal(Request{Type: TypeQuery, ID: strings.Repeat("a", 64), Text: strings.Repeat("\x01", MaxStatementBytes), TimeoutSeconds: 900})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := DecodeRequest(data); err != nil || len(r.Text) != MaxStatementBytes {
		t.Fatalf("%d bytes: %v", len(data), err)
	}
}

func FuzzDecodeRequest(f *testing.F) {
	f.Add([]byte(`{"type":"query","id":"a","text":"SELECT 1"}`))
	f.Add([]byte(`{"type":"explore","id":"a","what":"columns","schema":"s","relation":"r"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := DecodeRequest(data)
		if err != nil {
			return
		}
		again, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if second, err := DecodeRequest(again); err != nil || second != r {
			t.Fatalf("%q is not read again: %v", again, err)
		}
	})
}
