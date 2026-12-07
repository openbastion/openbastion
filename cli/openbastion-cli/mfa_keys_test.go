package main

import (
	"strings"
	"testing"
)

// ADR-0176: mfa keys says each key's kind; what the service did not say is a security key, and a
// kind it does not know is not echoed to the terminal.
func TestPrintKeys_EachKeySaysItsKind(t *testing.T) {
	var out strings.Builder
	raw := `{"keys":[{"keyId":"a","name":"Téléphone","kind":"passkey","createdAt":"2026-12-01T00:00:00Z","lastUsedAt":"2026-12-02T00:00:00Z"},
		{"keyId":"b","name":"","createdAt":"2026-12-01T00:00:00Z"},
		{"keyId":"c","name":"x","kind":"\u001b[31mred","createdAt":"2026-12-01T00:00:00Z"}]}`
	if err := printKeys([]byte(raw), "root", &out); err != nil {
		t.Fatal(err)
	}
	want := `a  passkey  name "Téléphone"  enrolled 2026-12-01T00:00:00Z  last used 2026-12-02T00:00:00Z
b  security-key  name ""  enrolled 2026-12-01T00:00:00Z  last used never
c  unknown  name "x"  enrolled 2026-12-01T00:00:00Z  last used never
`
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
