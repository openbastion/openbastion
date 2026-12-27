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
		`{"type":"explore","id":"a","what":"keys"}`,
		`{"type":"explore","id":"a","what":"keys","prefix":"user:*","cursor":"18446744073709551615"}`,
		`{"type":"explore","id":"a","what":"key_type","key":"\"\\x00\""}`,
		`{"type":"explore","id":"a","what":"key_expiry","key":"k"}`,
		`{"type":"explore","id":"a","what":"key_value","key":"k","kind":"stream","cursor":"1700000000000-3"}`,
		`{"type":"explore","id":"a","what":"collections"}`,
		`{"type":"explore","id":"a","what":"collection_indexes","collection":"` + strings.Repeat("a", 255) + `"}`,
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
		"keys of a schema":            `{"type":"explore","id":"a","what":"keys","schema":"public"}`,
		"a key for the keys":          `{"type":"explore","id":"a","what":"keys","key":"k"}`,
		"a prefix for the schemas":    `{"type":"explore","id":"a","what":"schemas","prefix":"k"}`,
		"a cursor for the columns":    `{"type":"explore","id":"a","what":"columns","schema":"public","relation":"r","cursor":"1"}`,
		"no key for its type":         `{"type":"explore","id":"a","what":"key_type"}`,
		"a cursor for a type":         `{"type":"explore","id":"a","what":"key_type","key":"k","cursor":"1"}`,
		"no type for a value":         `{"type":"explore","id":"a","what":"key_value","key":"k"}`,
		"an unknown type of key":      `{"type":"explore","id":"a","what":"key_value","key":"k","kind":"module"}`,
		"a prefix for a value":        `{"type":"explore","id":"a","what":"key_value","key":"k","kind":"set","prefix":"a"}`,
		"a cursor with a command":     `{"type":"explore","id":"a","what":"keys","cursor":"0 MATCH x"}`,
		"a cursor of three":           `{"type":"explore","id":"a","what":"keys","cursor":"1-2-3"}`,
		"half a cursor":               `{"type":"explore","id":"a","what":"keys","cursor":"1-"}`,
		"a long cursor":               `{"type":"explore","id":"a","what":"keys","cursor":"` + strings.Repeat("1", 21) + `"}`,
		"a long key":                  `{"type":"explore","id":"a","what":"key_type","key":"` + strings.Repeat("a", 4097) + `"}`,
		"a long prefix":               `{"type":"explore","id":"a","what":"keys","prefix":"` + strings.Repeat("a", 4097) + `"}`,
		"a query with a key":          `{"type":"query","id":"a","text":"GET k","key":"k"}`,
		"a cancel with a cursor":      `{"type":"cancel","id":"a","cursor":"1"}`,
		"a collection for them all":   `{"type":"explore","id":"a","what":"collections","collection":"o"}`,
		"no collection for its own":   `{"type":"explore","id":"a","what":"collection_indexes"}`,
		"a long collection":           `{"type":"explore","id":"a","what":"collection_indexes","collection":"` + strings.Repeat("a", 256) + `"}`,
		"a schema for a collection":   `{"type":"explore","id":"a","what":"collection_indexes","collection":"o","schema":"s"}`,
		"a key for a collection":      `{"type":"explore","id":"a","what":"collection_indexes","collection":"o","key":"k"}`,
		"a collection for the keys":   `{"type":"explore","id":"a","what":"keys","collection":"o"}`,
		"a collection for schemas":    `{"type":"explore","id":"a","what":"schemas","collection":"o"}`,
		"a query with a collection":   `{"type":"query","id":"a","text":"x","collection":"o"}`,
		"a cancel with a collection":  `{"type":"cancel","id":"a","collection":"o"}`,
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
