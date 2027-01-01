package agentlink

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
)

func TestReadEnrollment(t *testing.T) {
	const pem = "-----BEGIN CERTIFICATE-----\\nx\\n-----END CERTIFICATE-----\\n"
	for name, in := range map[string]string{
		"not JSON": `token-SECRET`, "no token": `{"server":"a:1","trustDomain":"t","authority":"` + pem + `"}`,
		"no authority": `{"server":"a:1","trustDomain":"t","token":"token-SECRET"}`, "no port": `{"server":"a","trustDomain":"t","token":"token-SECRET"}`,
	} {
		if _, err := ReadEnrollment([]byte(in)); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReadEnrollment_InTheShortLinesOfTheScreen(t *testing.T) {
	certificate, _, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	want := Enrollment{Server: "a:1", TrustDomain: "t", Token: "oba_x", Authority: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}))}
	whole, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	text := base64.StdEncoding.EncodeToString(whole)
	var lines []string
	for ; len(text) > 76; text = text[76:] {
		lines = append(lines, text[:76])
	}
	lines = append(lines, text)
	if got, err := ReadEnrollment([]byte(strings.Join(lines, "\r\n") + "\r\n")); err != nil || got != want {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := ReadEnrollment([]byte(strings.Join(lines[:len(lines)-1], "\n"))); err == nil {
		t.Fatal("a part of an enrolment is taken for one")
	}
}

func TestKey_IsReadBackAndNothingElseIs(t *testing.T) {
	made, text, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	read, err := ParseKey(text)
	if err != nil || KeyOf(read.Leaf) != KeyOf(made.Leaf) {
		t.Fatalf("another key came back: %v", err)
	}
	for _, bad := range []string{"", "x", "-----BEGIN PRIVATE KEY-----\neA==\n-----END PRIVATE KEY-----\n"} {
		if _, err := ParseKey([]byte(bad)); err == nil {
			t.Errorf("%q is read as a key", bad)
		}
	}
}
