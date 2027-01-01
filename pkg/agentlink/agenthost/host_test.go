package agenthost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceSID(t *testing.T) {
	// One that every Windows has, and that Microsoft documents.
	if got := serviceSID("TrustedInstaller"); got != "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464" {
		t.Error(got)
	}
}

func TestConfined(t *testing.T) {
	service := serviceSID("openbastion-agent")
	for sddl, want := range map[string]string{
		"O:BAD:PAI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1200a9;;;" + service + ")": "",
		"O:BAD:(A;ID;FA;;;SY)(A;ID;FA;;;BA)":                               "",
		"O:S-1-5-21-1-2-3-1001D:(A;;FA;;;BA)(A;;FA;;;S-1-5-21-1-2-3-1001)": "",
		"O:BAD:(A;;FA;;;BA)(D;;FA;;;WD)":                                   "",
		"O:BAD:(A;ID;FA;;;BA)(A;ID;0x1200a9;;;BU)":                         "BU may open it",
		"O:BAD:(A;;FA;;;BA)(A;;FR;;;WD)":                                   "WD may open it",
		"O:BAD:(A;;FA;;;BA)(A;;FR;;;S-1-5-80-0)":                           "S-1-5-80-0 may open it",
		"O:BAD:(A;;FA;;;BA)(A;;FR;;;S-1-5-21-1-2-3-1002)":                  "1002 may open it",
		"O:S-1-5-21-1-2-3-1002D:(A;;FA;;;BA)":                              "belongs to",
		`O:BAD:(A;;FA;;;BA)(XA;;FR;;;WD;(Member_of {SID(BA)}))`:            "another kind",
		"O:BAD:NO_ACCESS_CONTROL":                                          "no access list",
		"O:BAD:":                                                           "no access list", "O:BA": "cannot be read", "D:(A;;FA;;;BA)": "cannot be read", "": "cannot be read",
	} {
		err := confined(sddl, service, "S-1-5-21-1-2-3-1001")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", sddl, err, want)
		}
	}
}

func TestLogFile_StartsAgainAndKeepsThePreviousOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	for _, line := range []string{"one\n", "two\n", "three\n", "four\n"} {
		l, err := OpenLog(path) // as after a restart
		if err != nil {
			t.Fatal(err)
		}
		l.max = 11
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		_ = l.file.Close()
	}
	now, _ := os.ReadFile(path)
	before, _ := os.ReadFile(path + ".1")
	if string(now) != "three\nfour\n" || string(before) != "one\ntwo\n" {
		t.Errorf("%q then %q", before, now)
	}
}
