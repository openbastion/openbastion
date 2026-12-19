package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ADR-0173: a cloned Windows restarts Remote Desktop Services at its start (run-setup.ps1), then
// writes rdp-ready.txt. Restart-Service stops TermService with the services that depend on it,
// UmRdpService among them, then starts them again; Windows has refused UmRdpService's start on a
// 2022 clone (PR #461, run 48634477665, at its first run and at its rerun), and that error, under
// $ErrorActionPreference = 'Stop', ended the script before rdp-ready.txt while TermService served
// RDP. The restart is a function of the script, run here by PowerShell against stand-ins for the
// service cmdlets: TermService must run or the script stops; UmRdpService is tried again and said.

// restartFunction is Restart-RemoteDesktop as run-setup.ps1 defines it: from its first line to the
// closing brace at the start of a line.
func restartFunction(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(text, "function Restart-RemoteDesktop {")
	if start < 0 {
		t.Fatal("run-setup.ps1 defines no Restart-RemoteDesktop: the restart is not the tested one")
	}
	end := strings.Index(text[start:], "\n}\n")
	if end < 0 {
		t.Fatal("Restart-RemoteDesktop has no closing brace at the start of a line")
	}
	if !strings.Contains(text[start+end:], "\nRestart-RemoteDesktop\n") {
		t.Fatal("run-setup.ps1 does not call Restart-RemoteDesktop: the tested restart would not run")
	}
	return text[start : start+end+2]
}

// runRestart runs the function under 'Stop', as run-setup.ps1 does, against stand-ins: the restart
// fails on UmRdpService when restartFails; each service has the states its Get-Service gives, one
// per call, the last one kept; Start-Service on UmRdpService fails umStartFailures times.
func runRestart(t *testing.T, function, scenario string) (string, error) {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		// The GitHub runners have PowerShell: there, its absence is a failure, not a skip.
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: the restart of run-setup.ps1 would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := `$ErrorActionPreference = 'Stop'
$script:said = @()
function Say($text) { $script:said += $text }
function Start-Sleep { param([int]$Seconds) }
$script:calls = @{ TermService = 0; UmRdpService = 0 }
function Get-Service {
  [CmdletBinding()] param([string]$Name)
  $states = $script:states[$Name]
  if (-not $states) { Write-Error "Cannot find any service with service name '$Name'."; return }
  $i = [Math]::Min($script:calls[$Name], $states.Count - 1)
  $script:calls[$Name]++
  [pscustomobject]@{ Name = $Name; Status = $states[$i] }
}
function Restart-Service {
  [CmdletBinding()] param([string]$Name, [switch]$Force)
  $script:said += "Restart-Service $Name"
  if ($script:restartFails) { Write-Error "Failed to start service 'Remote Desktop Services UserMode Port Redirector (UmRdpService)'." }
}
function Start-Service {
  [CmdletBinding()] param([string]$Name)
  $script:said += "Start-Service $Name"
  if ($Name -eq 'UmRdpService' -and $script:umStartFailures -gt 0) {
    $script:umStartFailures--
    Write-Error "Failed to start service 'Remote Desktop Services UserMode Port Redirector (UmRdpService)'."
  }
}
` + scenario + "\n" + function + `
try { Restart-RemoteDesktop; 'RETURNED' } catch { "THREW: $_" }
$script:said | ForEach-Object { "SAID: $_" }
`
	file := filepath.Join(t.TempDir(), "restart.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	return string(out), err
}

func TestWindowsRunSetup_ARefusedPortRedirectorDoesNotStopAReadyClone(t *testing.T) {
	function := restartFunction(t)
	for _, c := range []struct {
		name, scenario string
		um             string // UmRdpService's last state, as the log says it
	}{
		{"restarted at once", `$script:restartFails = $false
$script:umStartFailures = 0
$script:states = @{ TermService = @('Running'); UmRdpService = @('Running') }`, "Running"},
		// The CI's case: the restart said UmRdpService failed; started again, it runs.
		{"redirector refused, then started", `$script:restartFails = $true
$script:umStartFailures = 0
$script:states = @{ TermService = @('Running'); UmRdpService = @('Stopped', 'Running') }`, "Running"},
		// Refused for the whole minute: said, and the clone is ready all the same.
		{"redirector refused for good", `$script:restartFails = $true
$script:umStartFailures = 100
$script:states = @{ TermService = @('Running'); UmRdpService = @('Stopped') }`, "Stopped"},
		// TermService still starting when the restart returns: waited for.
		{"TermService start pending", `$script:restartFails = $true
$script:umStartFailures = 0
$script:states = @{ TermService = @('StartPending', 'StartPending', 'Running'); UmRdpService = @('Running') }`, "Running"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runRestart(t, function, c.scenario)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(out, "RETURNED") {
				t.Fatalf("the restart stopped the script while TermService runs: rdp-ready.txt would never come\n%s", out)
			}
			if !strings.Contains(out, "SAID: Restart-Service TermService") {
				t.Fatalf("Remote Desktop Services was not restarted: the pinned certificate would not be taken\n%s", out)
			}
			if !strings.Contains(out, "UmRdpService "+c.um) {
				t.Fatalf("the log does not say UmRdpService is %s\n%s", c.um, out)
			}
		})
	}
}

func TestWindowsRunSetup_ATermServiceThatDoesNotRunStopsTheScript(t *testing.T) {
	function := restartFunction(t)
	for _, c := range []struct{ name, scenario string }{
		{"restart refused, TermService stopped", `$script:restartFails = $true
$script:umStartFailures = 0
$script:states = @{ TermService = @('Stopped'); UmRdpService = @('Stopped') }`},
		{"restart quiet, TermService never runs", `$script:restartFails = $false
$script:umStartFailures = 0
$script:states = @{ TermService = @('StartPending'); UmRdpService = @('Running') }`},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runRestart(t, function, c.scenario)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(out, "THREW:") || strings.Contains(out, "RETURNED") {
				t.Fatalf("a clone whose Remote Desktop Services does not run went on to rdp-ready.txt\n%s", out)
			}
		})
	}
}

// stopInteractiveSessionsFunction is the session cleanup used by run-setup.ps1.
func stopInteractiveSessionsFunction(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(text, "function Stop-InteractiveRDPSessions {")
	if start < 0 {
		t.Fatal("run-setup.ps1 defines no Stop-InteractiveRDPSessions")
	}
	end := strings.Index(text[start:], "\n}\n")
	if end < 0 {
		t.Fatal("Stop-InteractiveRDPSessions has no closing brace")
	}
	if !strings.Contains(text[start+end:], "\nStop-InteractiveRDPSessions\n") {
		t.Fatal("run-setup.ps1 does not call Stop-InteractiveRDPSessions")
	}
	return text[start : start+end+2]
}

func TestWindowsRunSetup_DoesNotLogOffConnectingConsoleSession(t *testing.T) {
	function := stopInteractiveSessionsFunction(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: the session cleanup would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := "$ErrorActionPreference = 'Stop'\n" +
		"$script:loggedOff = @()\n" +
		"function Say($text) {}\n" +
		"function query { \"SESSIONNAME USERNAME ID STATE\" + [Environment]::NewLine + \"services 0 Disc\" + [Environment]::NewLine + \"console 2 Conn\" + [Environment]::NewLine + \"rdp-tcp#0 operator 1 Active\" + [Environment]::NewLine + \"rdp-tcp#1 former 3 Disc\" }\n" +
		"function logoff([int]$id) { $script:loggedOff += $id }\n" +
		function +
		"\nStop-InteractiveRDPSessions\n" +
		"\"LOGGEDOFF: $($script:loggedOff -join ',')\"\n"
	file := filepath.Join(t.TempDir(), "sessions.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "LOGGEDOFF: 1,3") {
		t.Fatalf("only authenticated Active/Disc sessions should be logged off; Conn and session 0 must remain untouched\n%s", out)
	}
}

// sayFunction is the logger used by run-setup.ps1. Its destination is read by the SYSTEM export
// task, so a transient Windows sharing violation must not stop the RDP readiness sequence.
func sayFunction(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(text, "function Say($text) {")
	if start < 0 {
		t.Fatal("run-setup.ps1 defines no Say logger")
	}
	end := strings.Index(text[start:], "\n}\n")
	if end < 0 {
		t.Fatal("Say logger has no closing brace")
	}
	return text[start : start+end+2]
}

func runSay(t *testing.T, function, scenario string) (string, error) {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: run-setup logging contention would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := "$ErrorActionPreference = 'Stop'\n$log = 'C:\\OEM\\rdp-events\\run-setup.log'\n" + scenario + "\n" + function + `
try { Say 'test message'; 'RETURNED' } catch { "THREW: $_" }
$script:attempts | ForEach-Object { "ATTEMPT: $_" }
$script:fallback | ForEach-Object { "FALLBACK: $_" }
`
	file := filepath.Join(t.TempDir(), "say.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	return string(out), err
}

func TestWindowsRunSetup_LoggerRetriesSharingViolation(t *testing.T) {
	scenario := `$script:attempts = 0
$script:fallback = @()
function Add-Content {
  param([string]$LiteralPath, [string]$Value, [string]$ErrorAction)
  $script:attempts++
  if ($script:attempts -le 3) { throw 'file is being used by another process' }
  $script:fallback += $Value
}
function Start-Sleep { param([int]$Milliseconds) }
`
	out, err := runSay(t, sayFunction(t), scenario)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "RETURNED") || strings.Contains(out, "THREW:") {
		t.Fatalf("a temporary sharing violation stopped run-setup.ps1\n%s", out)
	}
	if !strings.Contains(out, "ATTEMPT: 4") {
		t.Fatalf("the logger did not retry until the log became writable\n%s", out)
	}
}

func TestWindowsRunSetup_LoggerFailureDoesNotStopReadiness(t *testing.T) {
	scenario := `$script:attempts = 0
$script:fallback = @()
function Add-Content {
  param([string]$LiteralPath, [string]$Value, [string]$ErrorAction)
  $script:attempts++
  if ($LiteralPath -like '*rdp-events*') { throw 'file is being used by another process' }
  $script:fallback += $Value
}
function Start-Sleep { param([int]$Milliseconds) }
`
	out, err := runSay(t, sayFunction(t), scenario)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "RETURNED") || strings.Contains(out, "THREW:") {
		t.Fatalf("an unavailable diagnostic log stopped the RDP readiness sequence\n%s", out)
	}
	if !strings.Contains(out, "run-setup logging fallback:") || !strings.Contains(out, "FALLBACK:") {
		t.Fatalf("the logger did not preserve a fallback diagnostic outside rdp-events\n%s", out)
	}
}
