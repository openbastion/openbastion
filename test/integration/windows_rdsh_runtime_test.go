package integration_test

import (
	"strings"
	"testing"
)

func TestWindowsRDSHRuntime_BakesAndReportsTheLicensingRole(t *testing.T) {
	setup := readWindowsOEM(t, "rdsh-setup.ps1")
	for _, required := range []string{
		"Install-WindowsFeature RDS-RD-Server, RDS-Licensing -IncludeManagementTools",
		"New-ItemProperty $policy -Name LicensingMode -Value 2",
		"New-ItemProperty $policy -Name LicenseServers -Value $env:COMPUTERNAME",
		"Restart-Computer -Force",
	} {
		if !strings.Contains(setup, required) {
			t.Errorf("RDSH base setup is missing %q", required)
		}
	}

	setupFlow := readWindowsOEM(t, "rdp-setup.ps1")
	for _, required := range []string{
		"$roleRequired = (Test-Path 'C:\\OEM\\domain') -or (Test-Path 'C:\\OEM\\rdsh')",
		"if (Test-Path 'C:\\OEM\\rdsh') { & 'C:\\OEM\\rdsh-setup.ps1' }",
		"if (Test-Path 'C:\\OEM\\rdsh') { & 'C:\\OEM\\rdsh-ready.ps1' }",
	} {
		if !strings.Contains(setupFlow, required) {
			t.Errorf("RDSH base setup flow is missing %q", required)
		}
	}

	ready := readWindowsOEM(t, "rdsh-ready.ps1")
	for _, required := range []string{
		"Get-Service TermServLicensing",
		"license server:",
		"rdp-events\\rdsh-ready.log",
		"OpenBastionBaseRoleReady",
		"OpenBastionRdpReady",
		"-ErrorAction SilentlyContinue",
	} {
		if !strings.Contains(ready, required) {
			t.Errorf("RDSH readiness report is missing %q", required)
		}
	}

	compose := mustReadWindowsFile(t, "test/integration/testdata/rdp/windows/docker-compose.rdsh.yml")
	if !strings.Contains(compose, "restart: unless-stopped") {
		t.Fatal("RDSH image installation must restart dockur after the Windows role installation reboot")
	}
}

func TestWindowsRDSHRuntimeWorkflow_UsesProvenancePinnedImageAndBoundedReadiness(t *testing.T) {
	workflow := mustReadWindowsFile(t, ".github/workflows/windows-rdp.yml")
	if strings.Contains(workflow, "\n  rdsh:\n") {
		t.Fatal("the legacy RDSH installation job must be replaced by the preinstalled runtime service job")
	}
	for _, required := range []string{
		"rdsh_image: ${{ steps.image_refs.outputs.rdsh_image }}",
		`check-windows-runtime-image-ref.sh "$ref_file" "$RDSH_IMAGE" rdsh "$GITHUB_SHA"`,
		"rdsh-runtime:\n    needs: validate",
		"image: ${{ needs.validate.outputs.rdsh_image }}",
		"TZ: \"PST8PDT,M3.2.0/2,M11.1.0/2\"",
		"echo RDP_WINDOWS_RDSH=1 >> \"$RUNNER_TEMP/windows/test.env\"",
		"export RDP_WINDOWS_WAIT=20m",
		"-timeout=25m",
		"-run '^TestRDPWindowsRDSH$'",
		"name: windows-rdp-rdsh-runtime",
		`"$RUNNER_TEMP"/windows/dump/events/rdsh-ready.log`,
		"rm -rf \"$RUNNER_TEMP/windows/shared/run\"",
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("RDSH runtime workflow is missing %q", required)
		}
	}
}
