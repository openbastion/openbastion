package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// edgeUpdateFunction is Disable-EdgeUpdate as rdp-setup.ps1 defines and calls it.
func edgeUpdateFunction(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/rdp-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(text, "function Disable-EdgeUpdate {")
	if start < 0 {
		t.Fatal("rdp-setup.ps1 defines no Disable-EdgeUpdate")
	}
	end := strings.Index(text[start:], "\n}\n")
	if end < 0 {
		t.Fatal("Disable-EdgeUpdate has no closing brace at the start of a line")
	}
	if !strings.Contains(text[start+end:], "\n  $edge = Disable-EdgeUpdate\n") {
		t.Fatal("rdp-setup.ps1 does not call Disable-EdgeUpdate")
	}
	return text[start : start+end+2]
}

// The updater came back in every clone of the CI's Windows Server 2022 although its services, tasks
// and policy were off (24 December 2026). The program itself is refused, before what runs is stopped,
// and its installer, which has another name, is stopped with it; nothing else is.
func TestWindowsSetupRefusesTheEdgeUpdaterItself(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		// The GitHub runners have PowerShell: there, its absence is a failure, not a skip.
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: Disable-EdgeUpdate would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	standIns := `$ErrorActionPreference = 'Stop'
function New-Item { [CmdletBinding()] param([string]$Path, [switch]$Force) [Console]::WriteLine("key $Path") }
function Set-ItemProperty { [CmdletBinding()] param([Parameter(Position=0)][string]$Path, [string]$Name, $Value, [string]$Type) [Console]::WriteLine("set $Path $Name=$Value") }
function Get-Service { [CmdletBinding()] param([string[]]$Name) [pscustomobject]@{ Name = 'edgeupdate' } }
function Stop-Service { [CmdletBinding()] param([Parameter(Position=0)][string]$Name, [switch]$Force) [Console]::WriteLine("stop service $Name") }
function Set-Service { [CmdletBinding()] param([Parameter(Position=0)][string]$Name, [string]$StartupType) [Console]::WriteLine("service $Name $StartupType") }
function Get-ScheduledTask { [CmdletBinding()] param([string]$TaskName) [pscustomobject]@{ TaskName = 'MicrosoftEdgeUpdateTaskMachineUA'; TaskPath = '\' } }
function Disable-ScheduledTask { [CmdletBinding()] param([string]$TaskName, [string]$TaskPath) [Console]::WriteLine("task off $TaskName") }
function Get-Process { [CmdletBinding()] param()
  [pscustomobject]@{ Id = 11; ProcessName = 'MicrosoftEdgeUpdate'; Path = $null }
  [pscustomobject]@{ Id = 12; ProcessName = 'setup'; Path = 'C:\Program Files (x86)\Microsoft\EdgeUpdate\Install\{CF71322F}\setup.exe' }
  [pscustomobject]@{ Id = 13; ProcessName = 'setup'; Path = 'C:\Windows\setup.exe' }
  [pscustomobject]@{ Id = 14; ProcessName = 'TermService'; Path = $null }
}
function Stop-Process { [CmdletBinding()] param([int]$Id, [switch]$Force) [Console]::WriteLine("stop process $Id") }
`
	script := filepath.Join(t.TempDir(), "edge.ps1")
	if err := os.WriteFile(script, []byte(standIns+edgeUpdateFunction(t)+"\n[Console]::WriteLine((Disable-EdgeUpdate))\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script).CombinedOutput()
	out := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if err != nil {
		t.Fatalf("Disable-EdgeUpdate: %v\n%s", err, out)
	}
	refusal := `set HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\MicrosoftEdgeUpdate.exe Debugger=C:\Windows\System32\systray.exe`
	refused := strings.Index(out, refusal)
	if refused < 0 {
		t.Fatalf("the updater's program is not refused:\n%s", out)
	}
	for _, want := range []string{"stop service edgeupdate\n", "service edgeupdate Disabled\n", "task off MicrosoftEdgeUpdateTaskMachineUA\n", "stop process 11\n", "stop process 12\n"} {
		if at := strings.Index(out, want); at < refused {
			t.Errorf("%q is missing, or comes before the refusal:\n%s", strings.TrimSpace(want), out)
		}
	}
	for _, other := range []string{"stop process 13", "stop process 14"} {
		if strings.Contains(out, other) {
			t.Errorf("%q: not the updater's:\n%s", other, out)
		}
	}
	if !strings.Contains(out, "Edge update off: program refused; stopped MicrosoftEdgeUpdate, setup; services edgeupdate; tasks MicrosoftEdgeUpdateTaskMachineUA") {
		t.Errorf("edge-update.txt would not say what was done:\n%s", out)
	}
}
