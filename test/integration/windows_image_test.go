package integration_test

import (
	"bytes"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

// ADR-0173: the Windows base image, packed by image.sh. Run for real on a storage made for the test:
// a sparse disk comes back whole and still sparse, the state files with it, the ISO and dockur's
// tmp/ never; unpack refuses a reference that is not pinned by its digest.

func imageScript(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/image.sh")
}

func runImage(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{imageScript(t)}, args...)...)
	cmd.Env = append(append(os.Environ(), "IMAGE_SUDO="), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestWindowsImage_TheDiskComesBackWholeAndSparse_WithoutTheISO(t *testing.T) {
	for _, tool := range []string{"zstd", "tar", "split"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not here (the CI runners have it)", tool)
		}
	}
	root := t.TempDir()
	storage, out, back := filepath.Join(root, "storage"), filepath.Join(root, "parts"), filepath.Join(root, "back")
	if err := os.MkdirAll(filepath.Join(storage, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A 64 MiB sparse disk with two written regions, as Windows leaves its own (40 GB, 9 written).
	disk, err := os.Create(filepath.Join(storage, "data.img"))
	if err != nil {
		t.Fatal(err)
	}
	written := [][2]int64{{4096, 1 << 20}, {40 << 20, 3 << 20}}
	for _, w := range written {
		// Random bytes: what zstd cannot shrink, so that the stream is cut in several parts.
		region := make([]byte, w[1])
		if _, err := rand.Read(region); err != nil {
			t.Fatal(err)
		}
		if _, err := disk.WriteAt(region, w[0]); err != nil {
			t.Fatal(err)
		}
	}
	if err := disk.Truncate(64 << 20); err != nil {
		t.Fatal(err)
	}
	disk.Close()
	for name, content := range map[string]string{"windows.base": "win2022-eval.iso", "windows.boot": "", "win2022-eval.iso": "the ISO", "tmp/scratch": "x"} {
		if err := os.WriteFile(filepath.Join(storage, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Small parts, so that the disk is cut in several and put back in their order.
	if msg, err := runImage(t, []string{"PART_SIZE=1m"}, "pack", storage, out); err != nil {
		t.Fatalf("pack: %v\n%s", err, msg)
	}
	parts, _ := filepath.Glob(filepath.Join(out, "disk.tar.zst.*"))
	dockerfile, _ := os.ReadFile(filepath.Join(out, "Dockerfile"))
	if len(parts) < 2 || !strings.HasPrefix(string(dockerfile), "FROM scratch\n") || strings.Count(string(dockerfile), "COPY ") != len(parts) {
		t.Fatalf("%d part(s), Dockerfile:\n%s", len(parts), dockerfile)
	}
	if msg, err := runImage(t, nil, "extract", out, back); err != nil {
		t.Fatalf("extract: %v\n%s", err, msg)
	}
	original, _ := os.ReadFile(filepath.Join(storage, "data.img"))
	restored, err := os.ReadFile(filepath.Join(back, "data.img"))
	if err != nil || !bytes.Equal(original, restored) {
		t.Fatalf("the disk did not come back whole: %v", err)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(back, "data.img"), &st); err != nil {
		t.Fatal(err)
	}
	if allocated := st.Blocks * 512; allocated > 16<<20 {
		t.Fatalf("the disk came back with %d bytes allocated: no longer sparse", allocated)
	}
	if b, _ := os.ReadFile(filepath.Join(back, "windows.base")); string(b) != "win2022-eval.iso" {
		t.Fatalf("dockur's state did not come back: %q", b)
	}
	for _, left := range []string{"win2022-eval.iso", "tmp"} {
		if _, err := os.Stat(filepath.Join(back, left)); err == nil {
			t.Fatalf("%s is in the image", left)
		}
	}
}

func TestWindowsImage_UnpackRefusesAReferenceNotPinnedByItsDigest(t *testing.T) {
	for _, ref := range []string{"ghcr.io/openbastion/iso-windows:2022", "ghcr.io/openbastion/iso-windows", "ghcr.io/openbastion/iso-windows:sha256"} {
		msg, err := runImage(t, nil, "unpack", ref, t.TempDir())
		if err == nil || !strings.Contains(msg, "not pinned by its digest") {
			t.Fatalf("%s: %v, %s", ref, err, msg)
		}
	}
}

// The pins the workflow reads (windows-rdp.yml, "Installed or cloned"): one line per version, the
// image of the repository's own package, by digest; a version at most once.
func TestWindowsImage_TheRepositorysPinsAreWellFormed(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/base-image.ref"))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`^(2022|2019) ghcr\.io/openbastion/iso-windows(/windows-server-(2019|2022))?@sha256:[0-9a-f]{64}$`)
	seen := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		match := line.FindStringSubmatch(l)
		if match == nil {
			t.Fatalf("not a version and an image pinned by its digest: %q", l)
		}
		version := strings.Fields(l)[0]
		// During the package cutover, existing digest pins may still use the legacy package.
		// A version-specific package must name the same Windows Server version as the pin.
		if packageVersion := match[3]; packageVersion != "" && packageVersion != version {
			t.Fatalf("Windows Server %s points at the Windows Server %s package", version, packageVersion)
		}
		if seen[version] {
			t.Fatalf("Windows Server %s pinned twice", version)
		}
		seen[version] = true
	}
}

func TestWindowsImage_BasePinsMatchRuntimeProvenance(t *testing.T) {
	base, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/base-image.ref"))
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/runtime-image.ref"))
	if err != nil {
		t.Fatal(err)
	}

	baseImages := make(map[string]string)
	for _, line := range strings.Split(string(base), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[0] == "2019" || fields[0] == "2022") {
			baseImages[fields[0]] = fields[1]
		}
	}
	if baseImages["2019"] == "" || baseImages["2022"] == "" {
		t.Fatalf("base-image.ref must retain both Windows Server pins: %#v", baseImages)
	}

	type runtimePin struct{ image, source string }
	runtimePins := make(map[string]runtimePin)
	imagePattern := regexp.MustCompile(`^ghcr\.io/openbastion/iso-windows/windows-server-(2019|2022)@sha256:[0-9a-f]{64}$`)
	commitPattern := regexp.MustCompile(`^[0-9a-f]{40}$`)
	profilePattern := regexp.MustCompile(`^(en-US|fr-FR|kerberos|rdsh)$`)
	for _, line := range strings.Split(string(runtime), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 || (fields[0] != "2019" && fields[0] != "2022") || !profilePattern.MatchString(fields[1]) {
			t.Fatalf("runtime-image.ref must contain version, keyboard profile, immutable image and source commit, got %q", line)
		}
		match := imagePattern.FindStringSubmatch(fields[2])
		if match == nil || match[1] != fields[0] {
			t.Fatalf("Windows Server %s runtime pin has an invalid or mismatched package: %q", fields[0], fields[2])
		}
		if !commitPattern.MatchString(fields[3]) {
			t.Fatalf("Windows Server %s (%s) runtime source must be a full Git commit SHA, got %q", fields[0], fields[1], fields[3])
		}
		key := fields[0] + "/" + fields[1]
		if _, exists := runtimePins[key]; exists {
			t.Fatalf("runtime-image.ref pins Windows Server %s profile %s more than once", fields[0], fields[1])
		}
		runtimePins[key] = runtimePin{image: fields[2], source: fields[3]}
	}
	for _, key := range []string{"2019/en-US", "2022/en-US", "2022/fr-FR"} {
		if _, ok := runtimePins[key]; !ok {
			t.Fatalf("runtime-image.ref is missing Windows Server profile %s", key)
		}
	}
	if _, ok := runtimePins["2022/kerberos"]; !ok {
		t.Fatal("runtime-image.ref is missing the Windows Server 2022 Kerberos profile")
	}
	if _, ok := runtimePins["2022/rdsh"]; !ok {
		t.Fatal("runtime-image.ref is missing the Windows Server 2022 RDSH profile")
	}
	if len(runtimePins) != 5 {
		t.Fatalf("runtime-image.ref must contain three generic profiles, one Kerberos profile and one RDSH profile, got %d records", len(runtimePins))
	}
	// The 2022 en-US runtime package is also the repository's base-image pin. The 2019
	// runtime package is a separately rebuilt service image; its provenance is the
	// full source SHA in runtime-image.ref, not the older VM base-image digest.
	if baseImages["2022"] != runtimePins["2022/en-US"].image {
		t.Fatalf("base-image.ref and runtime-image.ref must pin the same Windows Server 2022 en-US image: base=%q runtime=%q", baseImages["2022"], runtimePins["2022/en-US"].image)
	}
	if !strings.Contains(string(runtime), "Server 2019 en-US: built from OpenBastion commit "+runtimePins["2019/en-US"].source) {
		t.Fatalf("runtime-image.ref must document the Windows Server 2019 en-US source commit %s", runtimePins["2019/en-US"].source)
	}
	if !strings.Contains(string(runtime), "Server 2022 en-US: built from OpenBastion OEM bootstrap commit "+runtimePins["2022/en-US"].source) {
		t.Fatalf("runtime-image.ref must document the Windows Server 2022 en-US source commit %s", runtimePins["2022/en-US"].source)
	}
	if !strings.Contains(string(runtime), "Server 2022 fr-FR keyboard profile: built from OpenBastion commit "+runtimePins["2022/fr-FR"].source) {
		t.Fatalf("runtime-image.ref must document the Windows Server 2022 fr-FR source commit %s", runtimePins["2022/fr-FR"].source)
	}
	if !strings.Contains(string(runtime), "Server 2022 RDSH Session Host profile: built from OpenBastion commit "+runtimePins["2022/rdsh"].source) {
		t.Fatalf("runtime-image.ref must document the Windows Server 2022 RDSH source commit %s", runtimePins["2022/rdsh"].source)
	}
}
