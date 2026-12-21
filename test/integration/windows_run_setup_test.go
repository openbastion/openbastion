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
	if !strings.Contains(text[start+end:], "Stop-InteractiveRDPSessions") {
		t.Fatal("run-setup.ps1 does not call Stop-InteractiveRDPSessions")
	}
	return text[start : start+end+2]
}

func TestWindowsRunSetup_DelegatesSessionCleanupToBoundedHelper(t *testing.T) {
	function := stopInteractiveSessionsFunction(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: the session cleanup would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := "$ErrorActionPreference = 'Stop'\n" +
		"$script:said = @()\n" +
		"function Say($text) { $script:said += $text }\n" +
		"function Stop-RDPSessions { param([scriptblock]$Log) $script:helperCalled = $true; & $Log 'bounded helper invoked'; [pscustomobject]@{ Succeeded = $true; SessionIds = [int[]]@(1,3); Error = $null } }\n" +
		function +
		"\nStop-InteractiveRDPSessions\n" +
		"if (-not $script:helperCalled) { throw 'bounded session helper was not called' }\n" +
		"$script:said | ForEach-Object { \"SAID: $_\" }\n"
	file := filepath.Join(t.TempDir(), "sessions.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	output := string(out)
	if !strings.Contains(output, "SAID: bounded helper invoked") || !strings.Contains(output, "SAID: interactive sessions logged off: 1, 3") {
		t.Fatalf("run-setup should delegate session cleanup to the bounded helper and report its result\n%s", out)
	}
}

// setupFunction extracts a named top-level PowerShell function from run-setup.ps1. The CI runs
// these functions under PowerShell against stand-ins, without requiring a Windows guest.
func setupFunction(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	start := strings.Index(text, "function "+name)
	if start < 0 {
		t.Fatalf("run-setup.ps1 defines no %s", name)
	}
	open := strings.Index(text[start:], "{")
	if open < 0 {
		t.Fatalf("%s has no opening brace", name)
	}
	end := strings.Index(text[start+open:], "\n}\n")
	if end < 0 {
		t.Fatalf("%s has no closing brace at the start of a line", name)
	}
	return text[start : start+open+end+2]
}

func TestWindowsRunSetup_LogWriteFailureIsNonFatalAndConcurrentReadersAreAllowed(t *testing.T) {
	function := setupFunction(t, "Say")
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: run-setup logging would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	writer := setupFunction(t, "Write-RunSetupLogLine")
	script := `$ErrorActionPreference = 'Stop'
$log = Join-Path ([System.IO.Path]::GetTempPath()) 'openbastion-run-setup-lock-test.log'
$fallbackLog = Join-Path ([System.IO.Path]::GetTempPath()) 'openbastion-run-setup-lock-test-fallback.log'
Remove-Item $log, $fallbackLog -Force -ErrorAction SilentlyContinue
function Start-Sleep { param([int]$Milliseconds) }
` + writer + "\n" + function + `
$exclusive = [System.IO.File]::Open($log, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::None)
Say 'blocked writer must not abort setup'
$exclusive.Dispose()
Say 'writer recovered after lock released'
$reader = [System.IO.File]::Open($log, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
Say 'reader and writer coexist'
$reader.Dispose()
$content = Get-Content -Raw $log
if ($content -notmatch 'writer recovered after lock released' -or $content -notmatch 'reader and writer coexist') { throw "log contents incomplete: $content" }
$fallbackContent = Get-Content -Raw $fallbackLog
if ($fallbackContent -notmatch 'logging failed after 5 attempts') { throw "fallback diagnostic missing: $fallbackContent" }
'RETURNED'
Remove-Item $log, $fallbackLog -Force
`
	file := filepath.Join(t.TempDir(), "say.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "RETURNED") {
		t.Fatalf("log contention stopped the setup function\n%s", out)
	}
}

func TestWindowsRunSetup_VerifiesTheCertificateBoundToTheRDPListener(t *testing.T) {
	function := setupFunction(t, "Set-AndVerifyRDPListenerCertificate")
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: RDP listener certificate binding would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := `$ErrorActionPreference = 'Stop'
$script:hasPrivateKey = $true
$script:applyBinding = $true
$script:settings = [pscustomobject]@{ SSLCertificateSHA1Hash = '' }
function Get-Item {
  [CmdletBinding()] param([string]$LiteralPath)
  [pscustomobject]@{ HasPrivateKey = $script:hasPrivateKey }
}
function Get-CimInstance {
  [CmdletBinding()] param([string]$Namespace, [string]$ClassName, [string]$Filter)
  return $script:settings
}
function Set-CimInstance {
  [CmdletBinding()] param($InputObject, $Property)
  if ($script:applyBinding) { $script:settings.SSLCertificateSHA1Hash = $Property.SSLCertificateSHA1Hash }
  return $script:settings
}
` + function + `
$thumbprint = '0123456789ABCDEF0123456789ABCDEF01234567'
Set-AndVerifyRDPListenerCertificate -Thumbprint $thumbprint
if ($script:settings.SSLCertificateSHA1Hash -ne $thumbprint) { throw 'certificate was not bound' }
$script:applyBinding = $false
$script:settings.SSLCertificateSHA1Hash = 'FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF'
try { Set-AndVerifyRDPListenerCertificate -Thumbprint $thumbprint; throw 'mismatched binding was accepted' } catch { if ($_.Exception.Message -eq 'mismatched binding was accepted') { throw } }
$script:hasPrivateKey = $false
try { Set-AndVerifyRDPListenerCertificate -Thumbprint $thumbprint; throw 'certificate without private key was accepted' } catch { if ($_.Exception.Message -eq 'certificate without private key was accepted') { throw } }
'RETURNED'
`
	file := filepath.Join(t.TempDir(), "certificate.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "RETURNED") {
		t.Fatalf("certificate binding validation did not complete\n%s", out)
	}
}

func rdpSessionHelper(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/rdp-session-utils.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func runPowerShellScript(t *testing.T, name, script string) string {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: bounded Windows session commands would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func TestWindowsRDPSessionHelper_UsesWindowsTerminalServicesAPI(t *testing.T) {
	helper := rdpSessionHelper(t)
	for _, required := range []string{"WTSEnumerateSessions", "WTSLogoffSession", "WTSFreeMemory", "EnumerateAsync()", "LogoffAsync(int sessionId)", "Task.Run(() => Enumerate())", "Task.Run(() => Logoff(sessionId))", "LogoffTimeoutMilliseconds", "SessionRemovalTimeoutMilliseconds = 15000"} {
		if !strings.Contains(helper, required) {
			t.Fatalf("WTS session helper is missing %q", required)
		}
	}
	if strings.Contains(helper, "Func[object[]]") || strings.Contains(helper, "Task[object[]]]::Run") {
		t.Fatal("PowerShell delegates must not execute on .NET worker threads")
	}
	if strings.Contains(helper, "query.exe") || strings.Contains(helper, "logoff.exe") {
		t.Fatal("session lifecycle must use WTS APIs, not localized command-line tools")
	}
}

func TestWindowsRDPSessionHelper_EnumeratesAndLogsOffOnlyInteractiveSessions(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
function Get-RDPSessionInfo {
  param([switch]$IncludeConnecting, [int]$TimeoutMilliseconds, [scriptblock]$Log)
  if ($script:enumerationFails) { return [pscustomobject]@{ Succeeded=$false; SessionIds=[int[]]@(); Output=''; Error='WTS access denied' } }
  # WTSLogoffSession(wait:false) is asynchronous: keep both sessions visible for two
  # polls, then report that Windows has removed them.
  $ids = if ($script:enumerationCount -gt 2) { @() } else { @(1,3) }
  $script:enumerationCount++
  return [pscustomobject]@{ Succeeded=$true; SessionIds=[int[]]$ids; Output='WTS sessions'; Error=$null }
}
function Invoke-RDPNativeLogoff { param([int]$SessionId); $script:logoffIds += $SessionId }
# Replace only the native WTS operation while retaining Stop-RDPSessions orchestration.
$script:logoffIds = @(); $script:enumerationCount = 0; $script:enumerationFails = $false
# The helper dispatches the WTS operation through this wrapper for deterministic tests.
$result = Stop-RDPSessions -Log { param($message) }
if (-not $result.Succeeded) { throw "session cleanup failed: $($result.Error)" }
if (($result.SessionIds -join ',') -ne '1,3') { throw "unexpected enumerated sessions: $($result.SessionIds -join ',')" }
if (($script:logoffIds -join ',') -ne '1,3') { throw "unexpected sessions logged off: $($script:logoffIds -join ',')" }
'PASS: WTS sessions enumerated and delayed cleanup confirmed'
`
	out := runPowerShellScript(t, "rdp-wts-session.ps1", script)
	if !strings.Contains(out, "PASS: WTS sessions enumerated and delayed cleanup confirmed") {
		t.Fatalf("WTS session lifecycle did not complete\n%s", out)
	}
}

func TestWindowsRDPSessionHelper_WaitsForSuccessfulMachineGroupPolicy(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
$since = [datetime]'2026-12-20T12:00:00Z'
function New-PolicyEvent([datetime]$time, [string]$isMachine, [string]$errorCode) {
  $xml = "<Event><EventData><Data Name='IsMachine'>$isMachine</Data><Data Name='ErrorCode'>$errorCode</Data></EventData></Event>"
  $event = [pscustomobject]@{ TimeCreated=$time; Xml=$xml }
  $event | Add-Member -MemberType ScriptMethod -Name ToXml -Value { return $this.Xml }
  return $event
}
$script:events = @(
  (New-PolicyEvent ($since.AddSeconds(1)) '0' '0'),
  (New-PolicyEvent ($since.AddSeconds(2)) '1' '5'),
  (New-PolicyEvent ($since.AddSeconds(3)) '1' '0')
)
function Get-WinEvent {
  [CmdletBinding()] param([hashtable]$FilterHashtable)
  if ($FilterHashtable.LogName -ne 'Microsoft-Windows-GroupPolicy/Operational' -or $FilterHashtable.Id -ne 8000 -or $FilterHashtable.StartTime -ne $since) {
    throw 'machine policy event query did not use the boot-scoped Group Policy filter'
  }
  return $script:events
}
$result = Wait-RDPMachinePolicy -Since $since -TimeoutSeconds 1 -PollIntervalSeconds 0
if (-not $result) { throw 'machine policy readiness was not confirmed' }
'PASS: only a successful machine policy event satisfies readiness'
`
	out := runPowerShellScript(t, "rdp-machine-policy-ready.ps1", script)
	if !strings.Contains(out, "PASS: only a successful machine policy event satisfies readiness") {
		t.Fatalf("machine Group Policy readiness did not select the successful machine event\n%s", out)
	}
}

func TestWindowsRDPSessionHelper_LogsOffConnectedConsoleButNotPendingRDP(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
$sessions = @(
  [pscustomobject]@{ SessionId=0; StationName='Services'; State='Connected' },
  [pscustomobject]@{ SessionId=1; StationName='Console'; State='Connected' },
  [pscustomobject]@{ SessionId=2; StationName='RDP-Tcp#1'; State='Connected' },
  [pscustomobject]@{ SessionId=3; StationName='RDP-Tcp#2'; State='Disconnected' },
  [pscustomobject]@{ SessionId=4; StationName='RDP-Tcp#3'; State='Active' },
  [pscustomobject]@{ SessionId=5; StationName='RDP-Tcp'; State='Listen' }
)
$normal = Get-RDPLogoffSessionIds -Sessions $sessions
if (($normal -join ',') -ne '1,3,4') { throw "normal cleanup selected $($normal -join ','); want console plus active/disconnected sessions" }
$connecting = Get-RDPLogoffSessionIds -Sessions $sessions -IncludeConnecting
if (($connecting -join ',') -ne '1,2,3,4') { throw "base cleanup selected $($connecting -join ','); want all user sessions but not listener" }
'PASS: connected console is logged off; pending RDP transport is preserved'
`
	out := runPowerShellScript(t, "rdp-wts-console-session.ps1", script)
	if !strings.Contains(out, "PASS: connected console is logged off; pending RDP transport is preserved") {
		t.Fatalf("WTS session selection did not distinguish console from pending RDP\n%s", out)
	}
}

func TestWindowsRDPSessionHelper_FailsClosedWhenWTSEnumerationFails(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
function Get-RDPSessionInfo {
  return [pscustomobject]@{ Succeeded=$false; SessionIds=[int[]]@(); Output=''; Error='WTS access denied' }
}
$script:logoffCalled = $false
$result = Stop-RDPSessions -Log { param($message) }
if ($result.Succeeded) { throw 'WTS enumeration failure was reported as success' }
if ($result.Error -ne 'WTS access denied') { throw "diagnostic was lost: $($result.Error)" }
if ($result.SessionIds.Count -ne 0) { throw 'failed enumeration returned session IDs' }
'PASS: WTS enumeration failure fails closed with diagnostic'
`
	out := runPowerShellScript(t, "rdp-wts-failure.ps1", script)
	if !strings.Contains(out, "PASS: WTS enumeration failure fails closed with diagnostic") {
		t.Fatalf("WTS failure handling did not complete\n%s", out)
	}
}

func TestWindowsRunSetup_BindsCertificateBeforeBoundedSessionCleanup(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	bind := strings.Index(text, "\nSet-AndVerifyRDPListenerCertificate -Thumbprint $cert.Thumbprint")
	cleanupRelative := strings.Index(text[bind:], "Stop-InteractiveRDPSessions")
	cleanup := -1
	if cleanupRelative >= 0 {
		cleanup = bind + cleanupRelative
	}
	restart := strings.Index(text, "\nRestart-RemoteDesktop\n")
	if bind < 0 || cleanup < 0 || restart < 0 || !(bind < cleanup && cleanup < restart) {
		t.Fatalf("the clone must bind the run certificate before bounded session cleanup and restart (bind=%d cleanup=%d restart=%d)", bind, cleanup, restart)
	}
	if strings.Contains(text, "$output = query session") || strings.Contains(text, "logoff $id") {
		t.Fatal("run-setup.ps1 must use the shared bounded session helper, not synchronous native commands")
	}
}

func TestWindowsRDPSetup_BaseImageCleanupIsBoundedAndNonBlocking(t *testing.T) {
	setup, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/rdp-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(setup)
	start := strings.Index(text, "$baseReady = @'")
	if start < 0 {
		t.Fatal("base-ready task was not found")
	}
	end := strings.Index(text[start:], "\n'@")
	if end < 0 {
		t.Fatal("base-ready task has no closing here-string")
	}
	block := text[start : start+end]
	if strings.Contains(block, "throw \"base image session cleanup failed") {
		t.Fatal("a bounded best-effort session cleanup failure must not hold the image builder until its 60-minute timeout")
	}
	if !strings.Contains(block, "Stop-RDPSessions -IncludeConnecting -Log") || !strings.Contains(block, "base-session-cleanup.log") {
		t.Fatal("base image session cleanup must use the shared bounded helper and persist diagnostics")
	}
	if !strings.Contains(block, "cleanup succeeded: $($sessionResult.Succeeded)") {
		t.Fatal("base-done marker must report whether best-effort session cleanup succeeded")
	}
}

func TestWindowsRDPSetup_UsesTheSameBoundedSessionHelper(t *testing.T) {
	root := repoRoot(t)
	prepare, err := os.ReadFile(filepath.Join(root, "test/integration/testdata/rdp/windows/prepare.sh"))
	if err != nil {
		t.Fatal(err)
	}
	setup, err := os.ReadFile(filepath.Join(root, "test/integration/testdata/rdp/windows/oem/rdp-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepare), `cp "$here/oem/rdp-session-utils.ps1" oem/`) {
		t.Fatal("prepare.sh does not install the shared bounded session helper")
	}
	if strings.Contains(string(setup), "(query session)") || strings.Contains(string(setup), "= (query session") {
		t.Fatal("rdp-setup.ps1 still invokes query session synchronously")
	}
	if strings.Count(string(setup), `. 'C:\OEM\rdp-session-utils.ps1'`) < 5 {
		t.Fatal("the fresh-install, base-ready, event-export and guest-pulse tasks must load the shared helper")
	}
	text := string(setup)
	bind := strings.Index(text, "Set-CimInstance -InputObject `$ts -Property @{ SSLCertificateSHA1Hash = '$($cert.Thumbprint)' }")
	cleanup := strings.Index(text, "`$sessionInfo = Stop-RDPSessions -IncludeConnecting")
	if bind < 0 || cleanup < 0 || bind > cleanup {
		t.Fatal("the fresh-install path must bind its run certificate before optional bounded session cleanup")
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
	script := "$ErrorActionPreference = 'Stop'\n$log = 'C:\\OEM\\run-setup.log'\n$fallbackLog = 'C:\\OEM\\run-setup-fallback.log'\n" + scenario + "\n" + function + `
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
function Write-RunSetupLogLine {
  param([string]$Path, [string]$Value)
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
function Write-RunSetupLogLine {
  param([string]$Path, [string]$Value)
  if ($Path -like '*run-setup-fallback.log') {
    $script:fallback += "FALLBACK: $Path|$Value"
    return
  }
  $script:attempts++
  throw 'file is being used by another process'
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
	if !strings.Contains(out, "ATTEMPT: 5") {
		t.Fatalf("the logger did not exhaust its bounded retries before falling back\n%s", out)
	}
	if !strings.Contains(out, "FALLBACK: C:\\OEM\\run-setup-fallback.log|") {
		t.Fatalf("the logger did not preserve a fallback diagnostic outside rdp-events\n%s", out)
	}
}

func TestWindowsRunSetup_WaitsForTheConsoleDesktopNotAPendingRDPTransport(t *testing.T) {
	function := setupFunction(t, "Wait-ForConsoleDesktop")
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: console-session readiness would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := `$ErrorActionPreference = 'Stop'
$script:sessionCalls = 0
function Say($text) { $script:said += $text }
function Get-RDPSessionInfo {
  param([switch]$IncludeConnecting, [int]$TimeoutMilliseconds, [scriptblock]$Log)
  $script:sessionCalls++
  if ($script:sessionCalls -eq 1) {
    [pscustomobject]@{ Succeeded = $true; Output = 'session=1 station=RDP-Tcp#0 state=Active'; Error = $null }
  } else {
    [pscustomobject]@{ Succeeded = $true; Output = 'session=2 station=Console state=Connected'; Error = $null }
  }
}
function Get-Process {
  param([string]$Name, [string]$ErrorAction)
  if ($script:sessionCalls -eq 1) { return @([pscustomobject]@{ SessionId = 1; ProcessName = 'notepad' }) }
  return @([pscustomobject]@{ SessionId = 2; ProcessName = 'notepad' })
}
function Start-Sleep { param([int]$Seconds) }
` + function + `
$sessionId = Wait-ForConsoleDesktop -TimeoutSeconds 10 -PollIntervalSeconds 0
if ($sessionId -ne 2) { throw "wrong console session accepted: $sessionId" }
if ($script:sessionCalls -ne 2) { throw "expected to ignore the pending RDP transport, got $script:sessionCalls checks" }
'RETURNED'
`
	file := filepath.Join(t.TempDir(), "console-session.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "RETURNED") {
		t.Fatalf("console readiness accepted the wrong session or failed to find the console desktop: %v\n%s", err, out)
	}
}

func TestWindowsRunSetup_ConsoleAutoLogonCredentialIsRemovedAfterTheDesktopAppears(t *testing.T) {
	function := setupFunction(t, "Disable-ConsoleAutoLogon")
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: console AutoAdminLogon cleanup would go untested")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	script := `$ErrorActionPreference = 'Stop'
$script:set = @()
$script:remove = @()
function Set-ItemProperty {
  param([string]$Path, [string]$Name, [string]$Value, [string]$ErrorAction)
  $script:set += "$Name=$Value"
}
function Remove-ItemProperty {
  param([string]$Path, [string]$Name, [string]$ErrorAction)
  $script:remove += $Name
}
` + function + `
Disable-ConsoleAutoLogon
if ($script:set -notcontains 'AutoAdminLogon=0') { throw 'AutoAdminLogon was not disabled' }
if ($script:remove -notcontains 'DefaultPassword' -or $script:remove -notcontains 'AutoLogonCount') { throw 'the one-time password/count were not removed' }
'RETURNED'
`
	file := filepath.Join(t.TempDir(), "console-autologon.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "RETURNED") {
		t.Fatalf("console AutoAdminLogon cleanup did not remove the ephemeral credential: %v\n%s", err, out)
	}
}

func TestWindowsRunSetup_ConsoleModeUsesOneTimePerRunCredentialAndSecondBootReadiness(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, required := range []string{
		"$sessionFile = Join-Path $local 'session'",
		"Set-ItemProperty $winlogon -Name DefaultPassword -Value $password",
		"New-ItemProperty -Path $winlogon -Name AutoLogonCount -Value 1",
		"Set-ItemProperty $winlogon -Name AutoAdminLogon -Value '1'",
		"shutdown.exe\" /r /t 5 /f",
		"if ($consolePending) {",
		"Complete-ConsoleSession",
		"Disable-ConsoleAutoLogon",
		"Disable-ScheduledTask -TaskName 'OpenBastionRunSetup'",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("console runtime lifecycle is missing required transition %q", required)
		}
	}
	if strings.Contains(text, "Say \"one-time AutoAdminLogon configured for this run: $password\"") {
		t.Fatal("the per-run operator password must never be written to setup diagnostics")
	}
}

func TestWindowsRDPSessionHelper_CanPreserveTheConsoleWhileLoggingOffRDPProbeSessions(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
$sessions = @(
  [pscustomobject]@{ SessionId=1; StationName='Console'; State='Connected' },
  [pscustomobject]@{ SessionId=2; StationName='RDP-Tcp#0'; State='Disconnected' },
  [pscustomobject]@{ SessionId=3; StationName='RDP-Tcp#1'; State='Active' }
)
$all = @(Get-RDPLogoffSessionIds -Sessions $sessions -IncludeConnecting)
$preserved = @(Get-RDPLogoffSessionIds -Sessions $sessions -IncludeConnecting -ExcludeConsole)
if (($all -join ',') -ne '1,2,3') { throw "unexpected normal selection: $($all -join ',')" }
if (($preserved -join ',') -ne '2,3') { throw "console session was not preserved: $($preserved -join ',')" }
'PASS: console session preserved while RDP probe sessions are selected'
`
	out := runPowerShellScript(t, "rdp-wts-exclude-console.ps1", script)
	if !strings.Contains(out, "PASS: console session preserved while RDP probe sessions are selected") {
		t.Fatalf("console session exclusion did not preserve the operator session\n%s", out)
	}
}

func TestWindowsRunSetup_OEMPowerShellScriptsParseWithoutErrors(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("pwsh not found on a CI runner: OEM PowerShell syntax would go unvalidated")
		}
		t.Skip("pwsh not here (the CI runners have it)")
	}
	root := repoRoot(t)
	for _, relative := range []string{
		"test/integration/testdata/rdp/windows/oem/run-setup.ps1",
		"test/integration/testdata/rdp/windows/oem/rdp-setup.ps1",
		"test/integration/testdata/rdp/windows/oem/rdp-session-utils.ps1",
	} {
		path := filepath.Join(root, filepath.FromSlash(relative))
		script := `$tokens = $null
$errors = $null
[System.Management.Automation.Language.Parser]::ParseFile($args[0], [ref]$tokens, [ref]$errors) | Out-Null
if ($errors.Count -gt 0) {
  $errors | ForEach-Object { Write-Error $_.ToString() }
  exit 1
}
'PARSED'
`
		parserPath := filepath.Join(t.TempDir(), "parse-oem-script.ps1")
		if err := os.WriteFile(parserPath, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", parserPath, path).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "PARSED") {
			t.Fatalf("PowerShell parser rejected %s: %v\n%s", relative, err, out)
		}
	}
}
