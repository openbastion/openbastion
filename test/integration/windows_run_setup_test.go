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
	script := `$ErrorActionPreference = 'Stop'
$log = Join-Path ([System.IO.Path]::GetTempPath()) 'openbastion-run-setup-lock-test.log'
Remove-Item $log -Force -ErrorAction SilentlyContinue
function Start-Sleep { param([int]$Milliseconds) }
` + function + `
$exclusive = [System.IO.File]::Open($log, [System.IO.FileMode]::OpenOrCreate, [System.IO.FileAccess]::ReadWrite, [System.IO.FileShare]::None)
Say 'blocked writer must not abort setup'
$exclusive.Dispose()
Say 'writer recovered after lock released'
$reader = [System.IO.File]::Open($log, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
Say 'reader and writer coexist'
$reader.Dispose()
$content = Get-Content -Raw $log
if ($content -notmatch 'writer recovered after lock released' -or $content -notmatch 'reader and writer coexist') { throw "log contents incomplete: $content" }
'RETURNED'
Remove-Item $log -Force
`
	file := filepath.Join(t.TempDir(), "say.ps1")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "run-setup log write failed; continuing setup") {
		t.Fatalf("a locked diagnostics log should be reported without aborting setup\n%s", out)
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

func TestWindowsRDPSessionHelper_UsesDotNetProcessForNativeCommands(t *testing.T) {
	helper := rdpSessionHelper(t)
	if strings.Contains(helper, "Start-Process") {
		t.Fatal("the Windows PowerShell Start-Process cmdlet is unreliable in the scheduled guest task; use System.Diagnostics.Process")
	}
	for _, required := range []string{"System.Diagnostics.ProcessStartInfo", "System.Diagnostics.Process", "ReadToEndAsync"} {
		if !strings.Contains(helper, required) {
			t.Fatalf("bounded native process helper is missing %q", required)
		}
	}
}

func TestWindowsRDPSessionHelper_StartsAndCapturesNativeProcessOutput(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
` + rdpSessionHelper(t) + `
if ($env:OS -eq 'Windows_NT') {
  $filePath = Join-Path $env:SystemRoot 'System32\cmd.exe'
  $arguments = @('/c', 'echo', 'bounded-process-output')
} else {
  $filePath = '/bin/echo'
  $arguments = @('bounded-process-output')
}
$started = Start-RDPNativeProcess -FilePath $filePath -Arguments $arguments
try {
  if (-not $started.Process.WaitForExit(5000)) { $started.Process.Kill(); throw 'native process exceeded its deadline' }
  $output = [string]$started.StdoutTask.GetAwaiter().GetResult()
  $detail = [string]$started.StderrTask.GetAwaiter().GetResult()
  if ($output -notmatch 'bounded-process-output') { throw "stdout was not captured: $output" }
  if ($detail) { throw "unexpected stderr: $detail" }
} finally {
  $started.Process.Dispose()
}
'PASS: .NET native process output is captured asynchronously'
`
	out := runPowerShellScript(t, "rdp-native-process.ps1", script)
	if !strings.Contains(out, "PASS: .NET native process output is captured asynchronously") {
		t.Fatalf("native process capture did not complete\n%s", out)
	}
}

func TestWindowsRDPSessionHelper_StopsAStuckQueryWithinItsDeadline(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
$env:SystemRoot = [System.IO.Path]::GetTempPath()
$script:messages = @()
$script:process = [pscustomobject]@{ ExitCode = 0; TimedOut = $true; Killed = $false; WaitCalls = @() }
$script:process | Add-Member ScriptMethod WaitForExit { param([int]$milliseconds); $this.WaitCalls += $milliseconds; return -not $this.TimedOut }
$script:process | Add-Member ScriptMethod Kill { $this.Killed = $true }
` + rdpSessionHelper(t) + `
function Start-RDPNativeProcess {
  return [pscustomobject]@{
    Process = $script:process
    StdoutTask = [System.Threading.Tasks.Task[string]]::FromResult('')
    StderrTask = [System.Threading.Tasks.Task[string]]::FromResult('')
  }
}
$result = Stop-RDPSessions -QueryTimeoutMilliseconds 10000 -Log { param($message) $script:messages += $message }
if ($result.Succeeded) { throw 'a timed-out query was reported as successful' }
if (-not $script:process.Killed) { throw 'query.exe was not terminated after its deadline' }
if ($script:process.WaitCalls -notcontains 10000) { throw 'query.exe was not given the configured 10-second deadline' }
if (($script:messages -join ' ') -notmatch 'query session timed out') { throw 'the timeout was not recorded' }
if ($result.SessionIds.Count -ne 0) { throw 'a timed-out query returned session IDs' }
'PASS: query session timeout is bounded and non-fatal'
`
	out := runPowerShellScript(t, "rdp-session-timeout.ps1", script)
	if !strings.Contains(out, "PASS: query session timeout is bounded and non-fatal") {
		t.Fatalf("bounded query timeout did not complete\n%s", out)
	}
}

func TestWindowsRDPSessionHelper_DoesNotLogOffConnectingOrSystemSessions(t *testing.T) {
	script := `$ErrorActionPreference = 'Stop'
$env:SystemRoot = [System.IO.Path]::GetTempPath()
$script:logoffIds = @()
$script:queryOutput = @'
SESSIONNAME USERNAME ID STATE
services 0 Disc
console 2 Conn
rdp-tcp#0 operator 1 Active
rdp-tcp#1 former 3 Disc
'@
` + rdpSessionHelper(t) + `
function Start-RDPNativeProcess {
  param([string]$FilePath, [string[]]$Arguments)
  if ($FilePath -like '*query.exe') {
    $output = $script:queryOutput
  } elseif ($FilePath -like '*logoff.exe') {
    $script:logoffIds += [string]$Arguments[0]
    $output = ''
  } else { throw "unexpected executable: $FilePath" }
  $process = [pscustomobject]@{ ExitCode = 0 }
  $process | Add-Member ScriptMethod WaitForExit { param([int]$milliseconds); return $true }
  $process | Add-Member ScriptMethod Kill {}
  return [pscustomobject]@{
    Process = $process
    StdoutTask = [System.Threading.Tasks.Task[string]]::FromResult([string]$output)
    StderrTask = [System.Threading.Tasks.Task[string]]::FromResult('')
  }
}
$result = Stop-RDPSessions -Log { param($message) }
if (-not $result.Succeeded) { throw "session cleanup failed: $($result.Error)" }
if (($script:logoffIds -join ',') -ne '1,3') { throw "unexpected sessions logged off: $($script:logoffIds -join ',')" }
'PASS: only authenticated Active/Disc sessions are logged off'
`
	out := runPowerShellScript(t, "rdp-session-filter.ps1", script)
	if !strings.Contains(out, "PASS: only authenticated Active/Disc sessions are logged off") {
		t.Fatalf("session filtering did not complete\n%s", out)
	}
}

func TestWindowsRunSetup_BindsCertificateBeforeBoundedSessionCleanup(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "test/integration/testdata/rdp/windows/oem/run-setup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	bind := strings.Index(text, "\nSet-AndVerifyRDPListenerCertificate -Thumbprint $cert.Thumbprint")
	cleanup := strings.Index(text, "\nStop-InteractiveRDPSessions\n")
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
