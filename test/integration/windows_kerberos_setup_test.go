package integration_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readWindowsOEM(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem", name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read OEM script %s: %v", name, err)
	}
	return strings.ReplaceAll(string(content), "\r\n", "\n")
}

func TestWindowsKerberosRuntime_KeepsCredentialsPerRun(t *testing.T) {
	prepare := mustReadWindowsFile(t, "test/integration/testdata/rdp/windows/prepare.sh")
	if !strings.Contains(prepare, `printf '%s' "$kerberos_auth" > shared/run/kerberos-password`) {
		t.Fatal("Kerberos clone does not place its fresh user password on the per-run share")
	}
	if !strings.Contains(prepare, `if [ "$image" != base ]; then`) {
		t.Fatal("Kerberos base-image creation must not generate a test-user password")
	}
	if !strings.Contains(prepare, `printf '%s' "$kerberos_auth" > oem/kerberos.pass`) {
		t.Fatal("legacy Kerberos installation no longer supplies its one-time account password")
	}

	cloneSetup := readWindowsOEM(t, "kerberos-clone-setup.ps1")
	for _, required := range []string{
		"Import-Module ActiveDirectory",
		"Get-ADDomain",
		`Get-ADUser -Filter "SamAccountName -eq 'krbop'" -ErrorAction Stop`,
		"Set-ADAccountPassword",
		"New-ADUser",
		"-PassThru",
		"Get-ADPrincipalGroupMembership -Identity $user",
		"Add-ADGroupMember -Identity $requiredGroup -Members $user",
		"AES128, AES256",
		"Administrators",
		"Remote Desktop Users",
		"Remove-Item -LiteralPath $PasswordFile",
	} {
		if !strings.Contains(cloneSetup, required) {
			t.Errorf("per-run Kerberos setup is missing %q", required)
		}
	}
	if strings.Contains(cloneSetup, "Get-ADUser -Identity 'krbop'") || strings.Contains(cloneSetup, "Get-ADPrincipalGroupMembership -Identity 'krbop'") {
		t.Fatal("Kerberos clone setup must query the optional user with a filter and retain the AD object for follow-up operations")
	}
	if strings.Contains(cloneSetup, "Write-Output $password") || strings.Contains(cloneSetup, "Write-Output $securePassword") {
		t.Fatal("per-run Kerberos credential must never be written to output")
	}

	runSetup := readWindowsOEM(t, "run-setup.ps1")
	if !strings.Contains(runSetup, `& 'C:\OEM\kerberos-clone-setup.ps1' -PasswordFile (Join-Path $local 'kerberos-password')`) {
		t.Fatal("runtime startup does not consume the per-run Kerberos credential before RDP readiness")
	}
}

func TestWindowsKerberosRuntime_ReadinessWaitIsBounded(t *testing.T) {
	workflow := mustReadWindowsFile(t, ".github/workflows/windows-rdp.yml")
	start := strings.Index(workflow, "- name: Wait for the cloned domain controller and pinned RDP certificate")
	if start < 0 {
		t.Fatal("Kerberos runtime workflow has no cloned-domain-controller readiness barrier")
	}
	end := strings.Index(workflow[start:], "      - name:")
	if end < 0 {
		t.Fatal("Kerberos runtime readiness step has no following step")
	}
	step := workflow[start : start+end]
	for _, required := range []string{"export RDP_WINDOWS_WAIT=20m", "-timeout=25m"} {
		if !strings.Contains(step, required) {
			t.Errorf("Kerberos runtime readiness must be bounded by %q", required)
		}
	}
}

func TestWindowsKerberosRuntime_BaseImageWaitsForDomainPromotion(t *testing.T) {
	rdpSetup := readWindowsOEM(t, "rdp-setup.ps1")
	for _, required := range []string{
		"OpenBastionBaseRoleReady",
		"New-ScheduledTaskTrigger -AtStartup",
		"base-role-ready.txt",
		"Wait-RDPMachinePolicy -Since $bootTime -TimeoutSeconds 600",
	} {
		if !strings.Contains(rdpSetup, required) {
			t.Errorf("base image does not wait for the Kerberos role to finish: missing %q", required)
		}
	}
	if !strings.Contains(rdpSetup, "the Windows role did not reach readiness within 40 minutes") {
		t.Fatal("base image builder has no bounded wait for specialized role readiness")
	}
	if !strings.Contains(rdpSetup, `Remove-Item -LiteralPath 'C:\OEM\base'`) {
		t.Fatal("base marker is not removed before the runtime clone starts")
	}
	runSetup := readWindowsOEM(t, "run-setup.ps1")
	if !strings.Contains(runSetup, `if (Test-Path -LiteralPath 'C:\OEM\base')`) {
		t.Fatal("base-image build startup must not wait for per-run share material")
	}
}

func mustReadWindowsFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot(t), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return strings.ReplaceAll(string(content), "\r\n", "\n")
}
