# What one run of a cloned Windows needs, given at its start (ADR-0173). The base image holds no
# secret: rdp-setup.ps1 ran there in base mode (C:\OEM\base), without a certificate, and left this
# script as a task that runs as SYSTEM at every start. prepare.sh, in clone mode, writes to the share
# (the container's /shared, \\host.lan\Data) what it made for this run alone: the RDP certificate
# and its password, the user's password, and the colour depth. This script takes them, removes them from the share,
# sets them, and does what rdp-ready.ps1 does at the end of a fresh installation: the pinned
# certificate on RDP-Tcp, Remote Desktop Services restarted, then rdp-ready.txt. A console profile
# uses a one-time, per-run AutoAdminLogon after that restart, then removes its password at logon.
# Until then the target presents the base image's own certificate, which no run pins: a clone
# that did not take this run's certificate is never taken for ready.
$ErrorActionPreference = 'Stop'
if (Test-Path -LiteralPath 'C:\OEM\base') {
  Write-Output 'run-setup: base image build in progress; per-run setup is deferred until clone startup'
  exit 0
}
. 'C:\OEM\rdp-session-utils.ps1'
$events = 'C:\OEM\rdp-events'
New-Item -ItemType Directory -Force $events | Out-Null
# The setup log is published as a closed snapshot into rdp-events, which the export loop copies
# to the share every 30 s; the CI keeps the share when a job fails.
# On Windows Server 2019 (#414, run 47701428927) the pinned certificate was presented, and then
# rdp-ready.txt never came, for 67 minutes; the setup log identifies where startup stopped.
# Keep the actively-written log outside rdp-events: the independent event exporter copies every
# file in that directory to SMB while this startup task is appending. Publish only a closed snapshot.
$log = 'C:\OEM\run-setup.log'
$fallbackLog = 'C:\OEM\run-setup-fallback.log'
$publishedLog = Join-Path $events 'run-setup.log'
$publishedFallbackLog = Join-Path $events 'run-setup-fallback.log'
function Write-RunSetupLogLine {
  param([Parameter(Mandatory = $true)][string]$Path, [Parameter(Mandatory = $true)][string]$Value)
  $stream = $null
  $writer = $null
  try {
    # Readers (the diagnostics exporter) may coexist with this writer.
    $stream = [System.IO.File]::Open($Path, [System.IO.FileMode]::Append, [System.IO.FileAccess]::Write, [System.IO.FileShare]::ReadWrite)
    $writer = New-Object -TypeName System.IO.StreamWriter -ArgumentList @($stream, [System.Text.Encoding]::UTF8)
    $writer.WriteLine($Value)
    $writer.Flush()
  } finally {
    if ($writer) { $writer.Dispose() } elseif ($stream) { $stream.Dispose() }
  }
}
function Say($text) {
  $line = "$(Get-Date -Format o) $text"
  for ($attempt = 0; $attempt -lt 5; $attempt++) {
    try {
      Write-RunSetupLogLine -Path $log -Value $line
      return
    } catch {
      if ($attempt -eq 4) {
        $fallbackLine = "$(Get-Date -Format o) logging failed after 5 attempts: $($_.Exception.Message); original message: $text"
        try {
          # Keep fallback diagnostics outside rdp-events while the primary log is unavailable.
          Write-RunSetupLogLine -Path $fallbackLog -Value $fallbackLine
        } catch {
          Write-Output "run-setup logging fallback failed: $($_.Exception.Message)"
        }
        return
      }
      Start-Sleep -Milliseconds 100
    }
  }
}
function Publish-RunSetupLog {
  foreach ($source in @(
    @{ Path = $log; Published = $publishedLog; Staged = 'C:\OEM\run-setup.log.publish' },
    @{ Path = $fallbackLog; Published = $publishedFallbackLog; Staged = 'C:\OEM\run-setup-fallback.log.publish' }
  )) {
    if (-not (Test-Path -LiteralPath $source.Path)) { continue }
    try {
      # Stage outside the exported directory, then atomically publish a complete, closed snapshot.
      Copy-Item -LiteralPath $source.Path -Destination $source.Staged -Force -ErrorAction Stop
      Move-Item -LiteralPath $source.Staged -Destination $source.Published -Force -ErrorAction Stop
    } catch {
      Remove-Item -LiteralPath $source.Staged -Force -ErrorAction SilentlyContinue
      Write-Output "run-setup log publish failed (non-fatal): $($_.Exception.Message)"
    }
  }
}

# A console profile must log on with this run's password, not a credential baked into the image.
# The first boot configures one AutoAdminLogon and reboots. This startup task runs again on the
# second boot, waits for the operator's console desktop, clears the Winlogon password, and only then
# publishes rdp-ready.txt. Notepad is the existing per-logon desktop sentinel configured by rdp-setup.
function Wait-ForConsoleDesktop {
  [CmdletBinding()]
  param([int]$TimeoutSeconds = 600, [int]$PollIntervalSeconds = 2)
  if ($TimeoutSeconds -lt 1 -or $PollIntervalSeconds -lt 0) { throw 'invalid console-session readiness timeout' }
  $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
  do {
    $sessionInfo = Get-RDPSessionInfo -IncludeConnecting -TimeoutMilliseconds 10000 -Log { param($message) Say $message }
    if ($sessionInfo.Succeeded) {
      $consoleIds = @($sessionInfo.Output -split "`r?`n" | ForEach-Object {
        if ($_ -match '^session=(\d+) station=Console state=(Active|Connected)$') { [int]$Matches[1] }
      })
      foreach ($id in $consoleIds) {
        $notepad = @(Get-Process -Name notepad -ErrorAction SilentlyContinue | Where-Object { $_.SessionId -eq $id })
        if ($notepad.Count -gt 0) { return [int]$id }
      }
    } else {
      Say "console-session inspection not ready: $($sessionInfo.Error)"
    }
    if ([DateTime]::UtcNow -ge $deadline) { break }
    if ($PollIntervalSeconds -gt 0) { Start-Sleep -Seconds $PollIntervalSeconds }
  } while ($true)
  throw "the operator console session did not reach its desktop (Notepad) within $TimeoutSeconds seconds"
}

function Disable-ConsoleAutoLogon {
  $winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
  Set-ItemProperty $winlogon -Name AutoAdminLogon -Value '0' -ErrorAction Stop
  Remove-ItemProperty $winlogon -Name DefaultPassword -ErrorAction SilentlyContinue
  Remove-ItemProperty $winlogon -Name AutoLogonCount -ErrorAction SilentlyContinue
}

function Complete-ConsoleSession {
  $script:step = 'waiting for the operator console desktop'
  $sessionId = Wait-ForConsoleDesktop -TimeoutSeconds 600 -PollIntervalSeconds 2
  Say "operator console desktop is ready in session $sessionId"

  $script:step = 'removing the one-time Winlogon credential'
  Disable-ConsoleAutoLogon
  $winlogon = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' -ErrorAction Stop
  if ([string]$winlogon.AutoAdminLogon -ne '0' -or $null -ne $winlogon.DefaultPassword) {
    throw 'the one-time Winlogon credential was not removed after console logon'
  }

  $script:step = 'verifying the pinned RDP listener after console logon'
  $expected = (Get-Content 'C:\OEM\rdp-run-thumbprint' -Raw -ErrorAction Stop).Trim().ToUpperInvariant()
  if ($expected -notmatch '^[0-9A-F]{40}$') { throw 'the per-run RDP certificate thumbprint is invalid' }
  $listener = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'" -ErrorAction Stop
  $actual = ([string]$listener.SSLCertificateSHA1Hash -replace '\s', '').ToUpperInvariant()
  if ($actual -ne $expected) { throw "RDP-Tcp certificate changed during console logon: expected $expected, found $actual" }
  if (-not (Get-Item -LiteralPath "Cert:\LocalMachine\My\$expected" -ErrorAction Stop).HasPrivateKey) {
    throw 'the pinned RDP certificate has no accessible private key after console logon'
  }
  if ((Get-Service TermService -ErrorAction Stop).Status -ne 'Running') { throw 'TermService is not running after console logon' }
  if (@(Get-NetTCPConnection -LocalPort 3389 -State Listen -ErrorAction SilentlyContinue).Count -eq 0) {
    throw 'the RDP listener on TCP 3389 is not listening after console logon'
  }

  $script:step = 'disabling the completed startup task'
  Disable-ScheduledTask -TaskName 'OpenBastionRunSetup' -ErrorAction Stop | Out-Null
  Remove-Item -LiteralPath $consolePendingPath -Force -ErrorAction Stop
  Say 'console session ready; one-time Winlogon credential removed; RDP listener verified'
  Publish-RunSetupLog
  "ready $(Get-Date -Format o)" | Out-File (Join-Path $events 'rdp-ready.txt') -Encoding utf8
}
# What the base image's own run left must not say anything of this one. The second boot of a
# console profile deliberately keeps the first boot's log and pending marker.
$consolePendingPath = 'C:\OEM\rdp-console-pending'
$consolePending = Test-Path -LiteralPath $consolePendingPath
if (-not $consolePending) {
  Remove-Item (Join-Path $events 'rdp-ready.txt'), (Join-Path $events 'base-done.txt'), $publishedLog, $publishedFallbackLog, $log, $fallbackLog -Force -ErrorAction SilentlyContinue
}
Say 'run-setup.ps1 started'
# An error stops the script ($ErrorActionPreference): said in the log, with the step, before it ends.
$step = 'looking for the run material on the share'
trap {
  $failure = $_
  Say "stopped while $step : $failure"
  Publish-RunSetupLog
  exit 1
}

if ($consolePending) {
  $step = 'completing the one-time console logon'
  Complete-ConsoleSession
  exit 0
}

# The share comes up some seconds after Windows: looked for, under both names, for ten minutes.
$shares = @('\\host.lan\Data')
$run = $null
for ($i = 0; $i -lt 120 -and -not $run; $i++) {
  $gateway = (Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue | Select-Object -First 1).NextHop
  if ($gateway -and $shares -notcontains "\\$gateway\Data") { $shares += "\\$gateway\Data" }
  foreach ($share in $shares) {
    if (Test-Path (Join-Path $share 'run\rdp.pfx') -ErrorAction SilentlyContinue) { $run = Join-Path $share 'run'; break }
  }
  if (-not $run) { Start-Sleep -Seconds 5 }
}
if (-not $run) { Say 'no run material on the share: this clone stays unready'; exit 1 }
Say "run material found at $run"

$step = 'copying the run material'
$local = 'C:\OEM\run'
New-Item -ItemType Directory -Force $local | Out-Null
Copy-Item (Join-Path $run '*') $local -Force
Remove-Item (Join-Path $run '*') -Force -ErrorAction SilentlyContinue

try {
  $step = "setting the user's password"
  # The user's password of this run: the base image's was random and thrown away.
  $password = (Get-Content (Join-Path $local 'operator-password') -Raw).Trim()
  $sessionFile = Join-Path $local 'session'
  $session = if (Test-Path -LiteralPath $sessionFile) { (Get-Content $sessionFile -Raw).Trim() } else { 'none' }
  if ($session -notin @('none', 'console')) { throw "unsupported session profile: $session" }
  if (Test-Path -LiteralPath 'C:\OEM\domain') {
    # A domain controller has no local SAM accounts: Set-LocalUser returns STATUS_NOT_SUPPORTED.
    # The per-run RDP operator must therefore be a domain account with AES keys, just like krbop.
    $step = 'setting the per-run domain operator credential'
    Import-Module ActiveDirectory -ErrorAction Stop
    $domainInfo = $null
    for ($attempt = 0; $attempt -lt 120; $attempt++) {
      try { $domainInfo = Get-ADDomain -ErrorAction Stop; break }
      catch {
        if ($attempt -eq 119) { throw 'Active Directory did not become ready for the operator account within 10 minutes' }
        Start-Sleep -Seconds 5
      }
    }
    $secureOperatorPassword = ConvertTo-SecureString $password -AsPlainText -Force
    $operator = Get-ADUser -Identity 'operator' -ErrorAction SilentlyContinue
    if ($null -eq $operator) {
      New-ADUser -Name 'operator' -SamAccountName 'operator' -UserPrincipalName "operator@$($domainInfo.DNSRoot)" `
        -AccountPassword $secureOperatorPassword -Enabled $true -PasswordNeverExpires $true `
        -KerberosEncryptionType AES128, AES256 -ErrorAction Stop
    } else {
      Set-ADAccountPassword -Identity 'operator' -Reset -NewPassword $secureOperatorPassword -ErrorAction Stop
      Set-ADUser -Identity 'operator' -KerberosEncryptionType AES128, AES256 -ErrorAction Stop
      Set-ADAccountControl -Identity 'operator' -PasswordNeverExpires $true -ErrorAction Stop
      Enable-ADAccount -Identity 'operator' -ErrorAction Stop
    }
    foreach ($requiredGroup in @('Administrators', 'Remote Desktop Users')) {
      $members = @(Get-ADGroupMember -Identity $requiredGroup -ErrorAction Stop | Select-Object -ExpandProperty SamAccountName)
      if ($members -notcontains 'operator') {
        Add-ADGroupMember -Identity $requiredGroup -Members 'operator' -ErrorAction Stop
      }
    }
    $memberships = @(Get-ADPrincipalGroupMembership -Identity 'operator' -ErrorAction Stop | Select-Object -ExpandProperty Name)
    foreach ($requiredGroup in @('Administrators', 'Remote Desktop Users')) {
      if ($memberships -notcontains $requiredGroup) { throw "operator is missing required RDP logon group: $requiredGroup" }
    }
    Say "per-run domain operator credential configured; RDP groups: $($memberships -join ', ')"

    $step = 'setting the per-run Kerberos test-user credential'
    & 'C:\OEM\kerberos-clone-setup.ps1' -PasswordFile (Join-Path $local 'kerberos-password')
    Say 'per-run Kerberos test-user credential configured and consumed'
  } else {
    Set-LocalUser -Name 'operator' -Password (ConvertTo-SecureString $password -AsPlainText -Force)
  }

  $step = 'importing the certificate'
  $pfxPassword = ConvertTo-SecureString (Get-Content (Join-Path $local 'rdp.pfx.pass') -Raw).Trim() -AsPlainText -Force
  $cert = Import-PfxCertificate -FilePath (Join-Path $local 'rdp.pfx') -CertStoreLocation Cert:\LocalMachine\My -Password $pfxPassword
  # Remote Desktop Services runs as NETWORK SERVICE: it must read the private key (as rdp-setup.ps1).
  $rsa = [System.Security.Cryptography.X509Certificates.RSACertificateExtensions]::GetRSAPrivateKey($cert)
  if ($rsa -is [System.Security.Cryptography.RSACng]) { $key = $rsa.Key.UniqueName } else { $key = $rsa.CspKeyContainerInfo.UniqueKeyContainerName }
  foreach ($path in @("$env:ProgramData\Microsoft\Crypto\Keys\$key", "$env:ProgramData\Microsoft\Crypto\RSA\MachineKeys\$key")) {
    if (Test-Path $path) { icacls $path /grant '*S-1-5-20:R' | Out-Null }
  }

  # The colour depth of this run (prepare.sh DEPTH, ADR-0086): the base image is Windows as
  # installed, 16 bpp; 32 is allowed by the same policy rdp-setup.ps1 sets on an installation, set
  # here before Remote Desktop Services restarts. What the machine says goes to the event export.
  $step = 'setting the colour depth'
  $depthFile = Join-Path $local 'color-depth'
  if ((Get-Content $depthFile -Raw -ErrorAction SilentlyContinue) -eq '32') {
    $policy = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services'
    New-Item -Path $policy -Force | Out-Null
    Set-ItemProperty $policy -Name ColorDepth -Value 5 -Type DWord   # 5: 32 bpp
    "Policy set to 32 bpp (run-setup.ps1)" | Out-File (Join-Path $events 'color-depth.txt') -Append -Encoding utf8
    Say 'colour depth: 32 bpp allowed by policy'
  }
} finally {
  Remove-Item $local -Recurse -Force -ErrorAction SilentlyContinue
}

Say 'password, certificate and colour depth set'

# A Connected RDP-Tcp session is still negotiating, not an authenticated interactive user.
# The console station is different: dockur's auto-logon leaves the operator session Connected
# while the lock screen is shown, and it must be logged off for SESSION=none. The shared helper
# includes that console session but leaves a pending Connected RDP-Tcp transport alone. TermService
# is restarted below to clear any remaining pending transports.
function Stop-InteractiveRDPSessions {
  $result = Stop-RDPSessions -Log { param($message) Say $message }
  if (-not $result.Succeeded) {
    Say "interactive session cleanup incomplete; continuing because the TermService restart clears pending sessions: $($result.Error)"
    return
  }
  Say "interactive sessions logged off: $($result.SessionIds -join ', ')"
}

function Set-AndVerifyRDPListenerCertificate {
  param([Parameter(Mandatory = $true)][string]$Thumbprint)
  $storedCertificate = Get-Item -LiteralPath "Cert:\LocalMachine\My\$Thumbprint" -ErrorAction Stop
  if (-not $storedCertificate.HasPrivateKey) {
    throw "the RDP certificate $Thumbprint has no accessible private key"
  }
  $settings = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'"
  if (-not $settings) { throw 'the RDP-Tcp listener settings could not be found' }
  Set-CimInstance -InputObject $settings -Property @{ SSLCertificateSHA1Hash = $Thumbprint } -ErrorAction Stop | Out-Null
  $settings = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'"
  $boundThumbprint = ([string]$settings.SSLCertificateSHA1Hash) -replace '\s', ''
  if ($boundThumbprint -ne $Thumbprint) {
    throw "RDP-Tcp certificate binding mismatch: expected $Thumbprint, found $boundThumbprint"
  }
}

# No authenticated interactive session remains when the target says it is ready.
$step = 'putting the certificate on RDP-Tcp'
Set-AndVerifyRDPListenerCertificate -Thumbprint $cert.Thumbprint
Say "certificate $($cert.Thumbprint) verified on RDP-Tcp"

# Session enumeration and logoff are bounded best-effort operations. The listener certificate is
# already configured; restarting TermService below also clears pending/connecting transports.
$step = 'inspecting the interactive sessions'
if ($session -eq 'console') {
  $sessionInfo = Get-RDPSessionInfo -IncludeConnecting
  if ($sessionInfo.Succeeded) { $sessionInfo.Output | Out-File 'C:\OEM\rdp-sessions.log' -Encoding utf8 }
  else { "query session unavailable: $($sessionInfo.Error)" | Out-File 'C:\OEM\rdp-sessions.log' -Encoding utf8 }
} else {
  Stop-InteractiveRDPSessions
}

$step = 'restarting Remote Desktop Services'
# Restart-Service stops TermService with the services that depend on it, then starts TermService,
# then them. Windows has refused to start one of them, UmRdpService (the port redirector), on a 2022
# clone (PR #461, run 48634477665, first run and rerun): under 'Stop' that error ended this script
# before rdp-ready.txt while TermService served RDP. rdp-ready.ps1, on a fresh installation, runs the
# same restart without 'Stop', and goes on. What serves RDP, and takes the pinned certificate, is
# TermService: it must run within a minute, or the script stops. The redirector, which carries
# drives, printers and ports, none of which a test redirects, is started again for a minute and its
# state said. A clone is still taken for ready only once it presents this run's certificate
# (windows_wait_test.go). windows_run_setup_test.go runs this function against stand-ins.
function Restart-RemoteDesktop {
  try { Restart-Service TermService -Force } catch { Say "the restart said: $_" }
  $term = (Get-Service TermService).Status
  for ($i = 0; $i -lt 12 -and $term -ne 'Running'; $i++) {
    if ($term -eq 'Stopped') { try { Start-Service TermService } catch { Say "TermService did not start: $_" } }
    Start-Sleep -Seconds 5
    $term = (Get-Service TermService).Status
  }
  if ($term -ne 'Running') { throw "Remote Desktop Services is $term a minute after its restart" }
  $um = (Get-Service UmRdpService -ErrorAction SilentlyContinue).Status
  for ($i = 0; $i -lt 12 -and $um -and $um -ne 'Running'; $i++) {
    if ($um -eq 'Stopped') { try { Start-Service UmRdpService } catch { Say "UmRdpService did not start: $_" } }
    Start-Sleep -Seconds 5
    $um = (Get-Service UmRdpService -ErrorAction SilentlyContinue).Status
  }
  Say "Remote Desktop Services restarted: TermService $term, UmRdpService $um"
}
Restart-RemoteDesktop
$step = 'verifying the RDP listener'
$listenerReady = $false
for ($attempt = 0; $attempt -lt 12; $attempt++) {
  $listeners = @(Get-NetTCPConnection -LocalPort 3389 -State Listen -ErrorAction SilentlyContinue)
  if ($listeners.Count -gt 0) { $listenerReady = $true; break }
  Start-Sleep -Seconds 5
}
if (-not $listenerReady) { throw 'the RDP listener on TCP 3389 did not become ready after the service restart' }
$termStatus = (Get-Service TermService -ErrorAction Stop).Status
if ($termStatus -ne 'Running') { throw "TermService is $termStatus after the restart" }
Say "listener verified: TCP 3389 listening; TermService $termStatus"

if ($session -eq 'console') {
  $step = 'preparing the one-time operator console logon'
  $winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
  Set-Content -Path 'C:\OEM\rdp-run-thumbprint' -Value $cert.Thumbprint -Encoding ascii -NoNewline
  New-Item -ItemType File -Path $consolePendingPath -Force | Out-Null
  Set-ItemProperty $winlogon -Name DefaultUserName -Value 'operator' -ErrorAction Stop
  Set-ItemProperty $winlogon -Name DefaultDomainName -Value '.' -ErrorAction Stop
  Set-ItemProperty $winlogon -Name DefaultPassword -Value $password -ErrorAction Stop
  New-ItemProperty -Path $winlogon -Name AutoLogonCount -Value 1 -PropertyType DWord -Force -ErrorAction Stop | Out-Null
  Set-ItemProperty $winlogon -Name AutoAdminLogon -Value '1' -ErrorAction Stop
  Say 'one-time AutoAdminLogon configured for this run; rebooting to create the console session'
  Publish-RunSetupLog
  & "$env:SystemRoot\System32\shutdown.exe" /r /t 5 /f
  if ($LASTEXITCODE -ne 0) { throw "Windows refused the console-session reboot (shutdown exit $LASTEXITCODE)" }
  exit 0
}

$step = 'disabling the completed startup task'
Disable-ScheduledTask -TaskName 'OpenBastionRunSetup' -ErrorAction Stop | Out-Null
$step = 'publishing setup diagnostics'
Say 'ready'
Publish-RunSetupLog
# The readiness marker is written only after the listener and certificate binding checks pass.
"ready $(Get-Date -Format o)" | Out-File (Join-Path $events 'rdp-ready.txt') -Encoding utf8
