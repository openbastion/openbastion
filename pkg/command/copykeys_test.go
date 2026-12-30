package command

// The keys of a mounted Secret, copied for services that refuse a key others can read (ADR-0241 §7).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secret lays files out as the kubelet does: each key is a link through ..data, readable by a group.
func secret(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	version := filepath.Join(dir, "..2026_12_30")
	if err := os.Mkdir(version, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..2026_12_30", filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(version, name), []byte(content), 0o440); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func run(args ...string) (string, error) {
	started := false
	root := NewServiceCommand("test-service", func() { started = true })
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	if started {
		panic("copying the keys started the service")
	}
	return out.String(), err
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

func TestCopyKeys_EachKeyIsItsOwnersAlone_AndSaidByNameOnly(t *testing.T) {
	from, to := secret(t, map[string]string{"session.key": "s3cret-one", "audit.key": "s3cret-two"}), t.TempDir()
	for range 2 { // an init container may run twice in the same pod
		out, err := run("copy-keys", "--from", from, "--to", to)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "audit.key, session.key") || strings.Contains(out, "s3cret") {
			t.Fatalf("said: %s", out)
		}
	}
	if got := names(t, to); got != "audit.key session.key" {
		t.Fatalf("%s", got)
	}
	for name, want := range map[string]string{"session.key": "s3cret-one", "audit.key": "s3cret-two"} {
		info, err := os.Lstat(filepath.Join(to, name))
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(to, name))
		if err != nil || string(content) != want || info.Mode() != 0o400 {
			t.Errorf("%s: %q, mode %v, %v", name, content, info.Mode(), err)
		}
	}
	// A key replaced in the Secret replaces the copy at the next start.
	if _, err := run("copy-keys", "--from", secret(t, map[string]string{"session.key": "newer"}), "--to", to); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(to, "session.key")); string(content) != "newer" {
		t.Fatalf("%q", content)
	}
}

func TestCopyKeys_NothingUsableToCopyIsAFailure_AndLeavesNothingBehind(t *testing.T) {
	withDir := secret(t, map[string]string{"a.key": "a"})
	if err := os.Mkdir(filepath.Join(withDir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ from, want string }{
		"an empty Secret":  {secret(t, nil), "holds no file"},
		"no Secret":        {filepath.Join(t.TempDir(), "absent"), "no such file"},
		"an empty key":     {secret(t, map[string]string{"empty.key": ""}), "must hold"},
		"an enormous file": {secret(t, map[string]string{"huge.key": strings.Repeat("x", maxKeyFile+1)}), "must hold"},
		"a directory":      {withDir, "is not a file"},
	} {
		t.Run(name, func(t *testing.T) {
			to := t.TempDir()
			if _, err := run("copy-keys", "--from", tt.from, "--to", to); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("%v, want %q", err, tt.want)
			}
			if got := names(t, to); strings.Contains(got, "copy-") {
				t.Fatalf("left behind: %s", got)
			}
		})
	}
	from := secret(t, map[string]string{"a.key": "a"})
	if _, err := run("copy-keys", "--from", from, "--to", filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("the destination does not exist, and nothing was said")
	}
	// A destination that cannot take the file: the part already written goes.
	to := t.TempDir()
	if err := os.MkdirAll(filepath.Join(to, "a.key", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := run("copy-keys", "--from", from, "--to", to); err == nil || names(t, to) != "a.key" {
		t.Fatalf("%v, left: %s", err, names(t, to))
	}
	for _, args := range [][]string{{"--from", from}, {"--to", to}} {
		if _, err := run(append([]string{"copy-keys"}, args...)...); err == nil {
			t.Errorf("%v was enough", args)
		}
	}
}
