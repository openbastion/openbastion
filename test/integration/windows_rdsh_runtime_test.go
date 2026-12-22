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
