package integration_test

// ADR-0051: every image the project pulls from a registry is pinned by its digest — in the
// Dockerfiles, the Compose files and the CI workflow — so that a tag moved upstream changes
// nothing until the repository says so. The images Compose builds from this repository
// (openbastion*) are not pulled, and are the only exception.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var pinned = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// imageRefs returns, for each file, the image references it pulls.
func imageRefs(t *testing.T, root string) map[string][]string {
	t.Helper()
	refs := map[string][]string{}
	add := func(file, ref string) {
		if ref = strings.Trim(strings.TrimSpace(ref), `"'`); ref != "" {
			refs[file] = append(refs[file], ref)
		}
	}
	var files []string
	for _, pattern := range []string{"deploy/*/Dockerfile*", "deploy/*/docker-compose*.yml", ".github/workflows/*.yml", "test/integration/testdata/*/*/Dockerfile*"} {
		m, _ := filepath.Glob(filepath.Join(root, pattern))
		files = append(files, m...)
	}
	if len(files) == 0 {
		t.Fatal("no Dockerfile, Compose file nor workflow found")
	}
	for _, abs := range files {
		rel, _ := filepath.Rel(root, abs)
		b, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		stages := map[string]bool{}
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if strings.HasPrefix(filepath.Base(rel), "Dockerfile") && len(fields) >= 2 && strings.EqualFold(fields[0], "FROM") {
				ref := fields[1]
				for _, f := range fields[1:] {
					if !strings.HasPrefix(f, "--") {
						ref = f
						break
					}
				}
				if !stages[strings.ToLower(ref)] { // FROM <an earlier stage> pulls nothing
					add(rel, ref)
				}
				if len(fields) >= 4 && strings.EqualFold(fields[len(fields)-2], "AS") {
					stages[strings.ToLower(fields[len(fields)-1])] = true
				}
				continue
			}
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "image:") {
				add(rel, strings.SplitN(strings.TrimPrefix(trimmed, "image:"), "#", 2)[0])
			}
		}
	}
	return refs
}

// workflowImageInputIsDigestPinned accepts dynamic service image references only when a
// prerequisite job validates their immutable digests before the service job can start. A
// GitHub Actions expression alone is not proof of immutability.
func workflowImageInputIsDigestPinned(root, file, ref string) bool {
	base := filepath.Base(file)
	if base != "windows-rdp.yml" && base != "windows-rdp-runtime-pilot.yml" && base != "windows-rdp-runtime-shadow.yml" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return false
	}
	content := string(b)
	if base == "windows-rdp.yml" {
		// The canonical RDP workflow uses a five-entry service matrix plus dedicated
		// Kerberos and RDSH runtime-profile jobs. Service containers start before job
		// steps, so every image must be immutable and validated against runtime-image.ref.
		if ref == "${{ needs.validate.outputs.rdsh_image }}" {
			return strings.Contains(content, "rdsh_image: ${{ steps.image_refs.outputs.rdsh_image }}") &&
				strings.Contains(content, "  rdsh-runtime:\n    needs: validate") &&
				strings.Contains(content, "image: ${{ needs.validate.outputs.rdsh_image }}") &&
				strings.Contains(content, "RDSH_IMAGE: ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:") &&
				strings.Contains(content, `check-windows-runtime-image-ref.sh "$ref_file" "$RDSH_IMAGE" rdsh "$GITHUB_SHA"`) &&
				strings.Contains(content, `echo "rdsh_image=$RDSH_IMAGE" >> "$GITHUB_OUTPUT"`)
		}
		if ref == "${{ needs.validate.outputs.kerberos_image }}" {
			return strings.Contains(content, "jobs:\n  validate:") &&
				strings.Contains(content, "    outputs:\n      kerberos_image: ${{ steps.image_refs.outputs.kerberos_image }}") &&
				strings.Contains(content, "  kerberos-runtime:\n    needs: validate") &&
				strings.Contains(content, "KERBEROS_IMAGE: ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:") &&
				strings.Contains(content, `check-windows-runtime-image-ref.sh "$ref_file" "$KERBEROS_IMAGE" kerberos "$GITHUB_SHA"`) &&
				strings.Contains(content, `echo "kerberos_image=$KERBEROS_IMAGE" >> "$GITHUB_OUTPUT"`)
		}
		if ref != "${{ matrix.image }}" ||
			!strings.Contains(content, "jobs:\n  validate:") ||
			!strings.Contains(content, "  windows-runtime:\n    needs: validate") ||
			!strings.Contains(content, "        image: ${{ matrix.image }}") ||
			!strings.Contains(content, "check-windows-runtime-image-ref.sh") {
			return false
		}
		imagePattern := regexp.MustCompile(`(?m)^\s+image: (ghcr\.io/openbastion/iso-windows/windows-server-(2019|2022)@sha256:[0-9a-f]{64})$`)
		images := imagePattern.FindAllStringSubmatch(content, -1)
		if len(images) != 5 {
			return false
		}
		versions := map[string]int{}
		for _, match := range images {
			versions[match[2]]++
		}
		return versions["2019"] == 1 && versions["2022"] == 4 &&
			strings.Contains(content, "keyboard: fr-FR") && strings.Contains(content, "session: console") &&
			strings.Contains(content, "logoff-exclude-console") && !strings.Contains(content, "windows-extended:")
	}
	if base == "windows-rdp-runtime-pilot.yml" {
		if ref != "${{ inputs.image_ref }}" {
			return false
		}
		const digestPattern = `^ghcr\.io/openbastion/iso-windows/windows-server-2022@sha256:[0-9a-f]{64}$`
		return strings.Contains(content, "jobs:\n  validate:") &&
			strings.Contains(content, "  pilot:\n    needs: validate") &&
			strings.Contains(content, "IMAGE_REF: ${{ inputs.image_ref }}") &&
			strings.Contains(content, `if [[ ! "$IMAGE_REF" =~ `+digestPattern+` ]]`)
	}

	// The shadow workflow uses a two-entry matrix, but no service container can start
	// until the validate job has checked both immutable references against the ref file.
	if ref != "${{ matrix.image }}" ||
		!strings.Contains(content, "jobs:\n  validate:") ||
		!strings.Contains(content, "  pilot:\n    needs: validate") ||
		!strings.Contains(content, "check-windows-runtime-image-ref.sh") {
		return false
	}
	const image2019 = `image: ghcr.io/openbastion/iso-windows/windows-server-2019@sha256:[0-9a-f]{64}`
	const image2022 = `image: ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:[0-9a-f]{64}`
	return regexp.MustCompile(image2019).MatchString(content) && regexp.MustCompile(image2022).MatchString(content)
}

func TestImages_EveryPulledImageIsPinnedByItsDigest(t *testing.T) {
	root := repoRoot(t)
	total := 0
	for file, refs := range imageRefs(t, root) {
		for _, ref := range refs {
			if strings.HasPrefix(ref, "openbastion") && !strings.Contains(ref, "/") {
				continue // built by Compose from this repository, never pulled
			}
			total++
			if !pinned.MatchString(ref) && !workflowImageInputIsDigestPinned(root, file, ref) {
				t.Errorf("%s pulls %q, which is not pinned by a digest (name:tag@sha256:<64 hex>) or validated before service startup", file, ref)
			}
		}
	}
	if total == 0 {
		t.Fatal("no pulled image found: the scan is broken")
	}
}

func TestWindowsRDPWorkflowArtifactsExcludePerRunSecrets(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), ".github/workflows/windows-rdp.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(content)
	if strings.Contains(workflow, `cp -r "$RUNNER_TEMP/windows/shared/."`) {
		t.Fatal("Windows RDP artifacts must not recursively copy shared/run, which contains per-run credentials")
	}
	if !strings.Contains(workflow, `find "$RUNNER_TEMP/windows/shared" -mindepth 1 -maxdepth 1 -type f`) ||
		!strings.Contains(workflow, `windows/shared/rdp-events/.`) {
		t.Fatal("legacy Windows diagnostics must copy root-level files and rdp-events only, excluding shared/run")
	}
}

func TestWindowsKerberosRuntimeWorkflowConsumesAndCleansPerRunSecrets(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), ".github/workflows/windows-rdp.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(content)
	for _, required := range []string{
		"kerberos-runtime:\n    needs: validate",
		"foreach ($file in (Get-ChildItem test/integration/testdata/rdp/windows/oem/*.ps1)) {",
		"Verify the guest consumed its per-run secrets",
		`docker exec "$WINDOWS_SERVICE_ID" sh -c 'test -d /shared/run && find /shared/run -mindepth 1 -maxdepth 1 -print -quit | grep -q .'`,
		`"$RUNNER_TEMP/windows/kerberos-auth"`,
		`rm -rf "$RUNNER_TEMP/windows/shared/run"`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("Kerberos runtime workflow must include %q", required)
		}
	}
}

func TestWindowsRunSetupUsesDomainOperatorForKerberosClones(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	for _, required := range []string{
		`if (Test-Path -LiteralPath 'C:\OEM\domain') {`,
		`Import-Module ActiveDirectory -ErrorAction Stop`,
		`New-ADUser -Name 'operator' -SamAccountName 'operator'`,
		`Set-ADAccountPassword -Identity 'operator' -Reset`,
		`-KerberosEncryptionType AES128, AES256`,
		`Add-ADGroupMember -Identity $requiredGroup -Members 'operator'`,
		`Set-LocalUser -Name 'operator' -Password`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("Kerberos clone run setup must include %q", required)
		}
	}
}

func TestWindowsFreeRDPDiagnosticsDoNotBreakPipe(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), ".github/workflows/windows-rdp.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(content)
	if !strings.Contains(workflow, `grep -E -i "error|fail|connect|mcs|gcc|nego|nla|credssp|exit status" | sed -n '1,80p'`) {
		t.Fatal("FreeRDP diagnostics must consume the complete log instead of piping grep into head (SIGPIPE under pipefail)")
	}
}

func TestWindowsRunSetupDoesNotUseSmartQuotesInPowerShellStrings(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(string(content), '\u2019') || strings.ContainsRune(string(content), '\u2018') {
		t.Fatal("run-setup.ps1 must not use smart quotes, which PowerShell treats as string delimiters")
	}
}
