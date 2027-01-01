package internal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/agentlink"
)

func TestAllowList(t *testing.T) {
	list, err := ParseAllowList("# the site\n10.20.0.0/16:22, 3389 # both\n\n192.0.2.7:5432\n[fd00:20::/32]:22\n")
	if err != nil {
		t.Fatal(err)
	}
	for to, want := range map[string]bool{
		"10.20.3.4:22": true, "10.20.3.4:3389": true, "10.20.3.4:23": false, "10.21.0.1:22": false,
		"192.0.2.7:5432": true, "192.0.2.8:5432": false, "[fd00:20::1]:22": true, "[fd00:21::1]:22": false,
	} {
		if got := list.Permits(netip.MustParseAddrPort(to)) == nil; got != want {
			t.Errorf("%s: %t", to, got)
		}
	}
	if (AllowList{}).Permits(netip.MustParseAddrPort("10.20.3.4:22")) == nil {
		t.Error("an empty list permits something")
	}
	for _, bad := range []string{"10.20.0.0/16", "10.20.0.0/16:", "10.20.0.0/16:0", "10.20.0.0/16:70000", "10.20.0.0/16:22-80", "10.20.1.0/16:22",
		"db.site.example:22", "fd00::/8:22", "[10.0.0.0/8]:22", "[fe80::1%eth0]:22", "[::ffff:10.0.0.0/104]:22", "*:22", "10.20.0.0/16:22 10.30.0.0/16:22"} {
		if list, err := ParseAllowList("10.0.0.0/8:22\n" + bad); err == nil || len(list.entries) != 0 {
			t.Errorf("%q: read as %v", bad, list)
		}
	}
}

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
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := agentlink.SelfSigned(key)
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

func TestLoad_RefusesAKeyOthersCanRead(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "enroll") {
		t.Errorf("an empty directory: %v", err)
	}
	if err := writeFile(filepath.Join(dir, configFile), []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, keyFile), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" { // where a mode says nothing: the group of the ordinary users
		if out, err := exec.Command("icacls", filepath.Join(dir, keyFile), "/grant", "*S-1-5-32-545:R").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "can be read by others") {
		t.Errorf("a key everybody can read: %v", err)
	}
}

func TestWants(t *testing.T) {
	for _, tc := range []struct {
		waiting   map[string]int
		instances int
		want      bool
	}{
		{map[string]int{}, 1, true}, {map[string]int{"a": 4}, 1, false}, {map[string]int{"a": 3}, 1, true},
		{map[string]int{"a": 4}, 2, true}, {map[string]int{"a": 4, "b": 4}, 2, false}, {map[string]int{"a": 4, "b": 4}, 1, false},
	} {
		if got := (&Agent{waiting: tc.waiting, instances: tc.instances}).wants(); got != tc.want {
			t.Errorf("%v of %d instances: %t", tc.waiting, tc.instances, got)
		}
	}
}
