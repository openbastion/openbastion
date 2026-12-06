package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ADR-0171: the Windows installation media kept between CI runs. iso.sh, run for real on files made
// for the test, under a pin of the test's own (ISO_PINS): a file is placed or kept only if it is
// exactly the pinned one.

type isoWorld struct {
	t                  *testing.T
	dir, cache, output string
	env                []string
	good               []byte
}

func newISOWorld(t *testing.T) *isoWorld {
	t.Helper()
	root := t.TempDir()
	w := &isoWorld{t: t, dir: filepath.Join(root, "windows"), cache: filepath.Join(root, "cache"), output: filepath.Join(root, "output"), good: []byte("the pinned installation media")}
	if err := os.MkdirAll(filepath.Join(w.dir, "storage"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(w.good)
	pins := filepath.Join(root, "iso.sha256")
	pinned := fmt.Sprintf("# a comment\n%s  %d  2022     win2022-eval.iso\n", hex.EncodeToString(sum[:]), len(w.good))
	if err := os.WriteFile(pins, []byte(pinned), 0o644); err != nil {
		t.Fatal(err)
	}
	w.env = append(os.Environ(), "ISO_SUDO=", "ISO_PINS="+pins, "ISO_CACHE="+w.cache, "GITHUB_OUTPUT="+w.output)
	return w
}

func (w *isoWorld) run(args ...string) string {
	w.t.Helper()
	cmd := exec.Command("bash", append([]string{filepath.Join(repoRoot(w.t), "test/integration/testdata/rdp/windows/iso.sh")}, args...)...)
	cmd.Env = w.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("iso.sh %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (w *isoWorld) write(path string, content []byte) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *isoWorld) outputs() string {
	raw, _ := os.ReadFile(w.output)
	return string(raw)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestWindowsISO_ThePinnedMediaGoesFromTheCacheToTheStorage_AndBack(t *testing.T) {
	w := newISOWorld(t)
	cached, stored := filepath.Join(w.cache, "win2022-eval.iso"), filepath.Join(w.dir, "storage", "win2022-eval.iso")
	w.write(cached, w.good)
	w.run("place", w.dir, "2022")
	if !exists(stored) || exists(cached) {
		t.Fatal("the pinned media was not placed in the storage")
	}
	w.run("keep", w.dir, "2022")
	if !exists(cached) || exists(stored) || !strings.Contains(w.outputs(), "kept=true") {
		t.Fatalf("the pinned media was not kept; outputs %q", w.outputs())
	}
}

// The attack: a cache entry that is not the pinned media — another file of the same size, or a
// truncated one — never reaches the virtual machine, and is dropped.
func TestWindowsISO_ACachedFileThatIsNotThePinnedOneIsNeverPlaced(t *testing.T) {
	for name, content := range map[string][]byte{
		"same size": []byte(strings.Repeat("x", len("the pinned installation media"))),
		"truncated": []byte("the pinned"),
	} {
		w := newISOWorld(t)
		cached := filepath.Join(w.cache, "win2022-eval.iso")
		w.write(cached, content)
		out := w.run("place", w.dir, "2022")
		if exists(filepath.Join(w.dir, "storage", "win2022-eval.iso")) {
			t.Fatalf("%s: a file that is not the pinned one was placed", name)
		}
		if exists(cached) || !strings.Contains(out, "::warning::") {
			t.Fatalf("%s: kept in the cache, or without a warning: %s", name, out)
		}
	}
}

// And the other way: a download that is not the pinned media is never put in the cache.
func TestWindowsISO_ADownloadThatIsNotThePinnedOneIsNeverKept(t *testing.T) {
	w := newISOWorld(t)
	stored := filepath.Join(w.dir, "storage", "win2022-eval.iso")
	w.write(stored, []byte("something Microsoft served instead"))
	out := w.run("keep", w.dir, "2022")
	if exists(filepath.Join(w.cache, "win2022-eval.iso")) || strings.Contains(w.outputs(), "kept=true") || !strings.Contains(out, "::warning::") {
		t.Fatalf("a download that is not the pinned one was kept: %s, outputs %q", out, w.outputs())
	}
}

func TestWindowsISO_OnlyAPinnedVersionHasAKey_AndNothingFails(t *testing.T) {
	w := newISOWorld(t)
	w.run("key", "2022")
	w.run("key", "2019")
	if got := w.outputs(); !strings.Contains(got, "key=windows-iso-2022-") || !strings.Contains(got, "key=\n") {
		t.Fatalf("outputs %q: want a key for 2022, none for 2019", got)
	}
	// Nothing in the cache, nothing in the storage, a version not kept: one more download, no failure.
	w.run("place", w.dir, "2022")
	w.run("place", w.dir, "2019")
	w.run("keep", w.dir, "2022")
	w.run("keep", w.dir, "2019")
}

// The real pin file names Windows Server 2022, with a 64-digit SHA-256 and a size.
func TestWindowsISO_TheRepositorysPinIsWellFormed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/iso.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if len(f) != 4 || len(f[0]) != 64 || strings.Trim(f[0], "0123456789abcdef") != "" || strings.Trim(f[1], "0123456789") != "" {
			t.Fatalf("malformed pin %q", line)
		}
		found = found || f[2] == "2022"
	}
	if !found {
		t.Fatal("Windows Server 2022 is not pinned")
	}
}
