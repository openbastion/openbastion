package integration_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ADR-0173: prepare.sh in base mode makes what goes into the image the CI clones; in clone mode,
// what one run gives a started image. Run for real: the image holds no secret, and each run's
// secrets go to the share alone, new at every run.

func prepareScript(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/prepare.sh")
}

func runPrepare(t *testing.T, image string, args ...string) (string, string, error) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not here (the CI runners have it)")
	}
	dir := filepath.Join(t.TempDir(), "windows")
	cmd := exec.Command("bash", append([]string{prepareScript(t), dir}, args...)...)
	cmd.Env = append(os.Environ(), "WINDOWS_IMAGE="+image)
	out, err := cmd.CombinedOutput()
	return dir, string(out), err
}

func envFile(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	env := map[string]string{}
	for s := bufio.NewScanner(f); s.Scan(); {
		if k, v, ok := strings.Cut(s.Text(), "="); ok {
			env[k] = v
		}
	}
	return env
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// No file of oem/, which goes into the image, holds a secret of the run that built it.
func requireNoSecretIn(t *testing.T, oem string, secrets ...string) {
	t.Helper()
	entries, err := os.ReadDir(oem)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Name() {
		case "rdp.pfx", "rdp.pfx.pass", "kerberos.pass":
			t.Fatalf("oem/%s goes into the image", e.Name())
		}
		content := readFile(t, filepath.Join(oem, e.Name()))
		for _, secret := range secrets {
			if secret != "" && strings.Contains(content, secret) {
				t.Fatalf("oem/%s holds a secret of this run", e.Name())
			}
		}
	}
}

func TestWindowsPrepare_TheBaseImageGetsNoSecret(t *testing.T) {
	for _, version := range []string{"2022", "2019"} {
		dir, out, err := runPrepare(t, "base", "16", "none", "en-US", version)
		if err != nil {
			t.Fatalf("%s: %v\n%s", version, err, out)
		}
		password := envFile(t, filepath.Join(dir, "compose.env"))["WINDOWS_PASSWORD"]
		if password == "" {
			t.Fatal("no installation password in compose.env")
		}
		requireNoSecretIn(t, filepath.Join(dir, "oem"), password)
		for _, name := range []string{"base", "run-setup.ps1"} {
			if _, err := os.Stat(filepath.Join(dir, "oem", name)); err != nil {
				t.Fatalf("%s: oem/%s missing: the image would not take each run's secrets", version, name)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "shared", "run")); err == nil {
			t.Fatalf("%s: shared/run made for a base: it would be on the share while the image is built", version)
		}
		if _, ok := envFile(t, filepath.Join(dir, "test.env"))["RDP_WINDOWS_CLONE"]; ok {
			t.Fatalf("%s: a base, which installs Windows, said to be a clone", version)
		}
	}
}

func TestWindowsPrepare_EachCloneGetsItsOwnSecrets_OnTheShareAlone(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range []struct{ depth, session, version string }{
		{"16", "none", "2022"}, {"32", "none", "2022"}, {"16", "none", "2019"}, {"16", "console", "2022"},
	} {
		dir, out, err := runPrepare(t, "clone", c.depth, c.session, "en-US", c.version)
		if err != nil {
			t.Fatalf("%v: %v\n%s", c, err, out)
		}
		run := filepath.Join(dir, "shared", "run")
		test := envFile(t, filepath.Join(dir, "test.env"))
		password := readFile(t, filepath.Join(run, "operator-password"))
		if password == "" || password != readFile(t, test["RDP_WINDOWS_AUTH_FILE"]) {
			t.Fatalf("%v: the share's password is not the one the test logs on with", c)
		}
		// A clone's wait is bounded once it presents the certificate (readyWatch); an installation's is not.
		if test["RDP_WINDOWS_CLONE"] != "1" {
			t.Fatalf("%v: test.env does not say the target is a clone", c)
		}
		if got := readFile(t, filepath.Join(run, "color-depth")); got != c.depth {
			t.Fatalf("%v: colour depth %q on the share", c, got)
		}
		if got := readFile(t, filepath.Join(run, "session")); got != c.session {
			t.Fatalf("%v: session profile %q on the share", c, got)
		}
		pfxPassword := readFile(t, filepath.Join(run, "rdp.pfx.pass"))
		pfx := readFile(t, filepath.Join(run, "rdp.pfx"))
		requireNoSecretIn(t, filepath.Join(dir, "oem"), password, pfxPassword)
		// New at every run: a password, a certificate or a pin seen twice is a secret that is not this run's.
		for _, secret := range []string{password, pfxPassword, pfx, test["RDP_WINDOWS_PIN"]} {
			if seen[secret] {
				t.Fatalf("%v: a secret of an earlier run came back", c)
			}
			seen[secret] = true
		}
	}
}

func TestWindowsPrepare_ATargetMadeWhileWindowsInstallsIsNeverCloned(t *testing.T) {
	for _, c := range []struct {
		image string
		args  []string
	}{
		{"base", []string{"32", "none", "en-US", "2022"}},
		{"base", []string{"16", "console", "en-US", "2022"}},
		{"clone", []string{"32", "console", "en-US", "2022"}},
		{"clone", []string{"16", "console", "fr-FR", "2022"}},
		{"clone", []string{"16", "none", "fr-FR", "2022"}},
		{"clone", []string{"16", "none", "en-US", "2022", "kerberos"}},
		{"base", []string{"16", "none", "en-US", "2022", "rdsh"}},
	} {
		_, out, err := runPrepare(t, c.image, c.args...)
		if err == nil || !strings.Contains(out, "WINDOWS_IMAGE="+c.image+" is for") {
			t.Fatalf("%s %v: %v, %s", c.image, c.args, err, out)
		}
	}
}
