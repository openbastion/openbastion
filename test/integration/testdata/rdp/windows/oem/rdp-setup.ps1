# The RDP target of the Windows interop test (ADR-0071): RDP on, Network Level Authentication
# required, the certificate the test pinned, and a window to type into at each logon. Run once by
# install.bat, at the end of the installation: until it has run, the target does not present the
# pinned certificate, which is how the test knows the installation is over.
$ErrorActionPreference = 'Stop'
. 'C:\OEM\rdp-session-utils.ps1'

# Base mode (ADR-0173, prepare.sh with WINDOWS_IMAGE=base): the image the CI clones, with no secret.
# No certificate is imported here; run-setup.ps1 takes each run's at every start.
$base = Test-Path 'C:\OEM\base'

if (-not $base) {
$password = ConvertTo-SecureString (Get-Content 'C:\OEM\rdp.pfx.pass' -Raw).Trim() -AsPlainText -Force
$cert = Import-PfxCertificate -FilePath 'C:\OEM\rdp.pfx' -CertStoreLocation Cert:\LocalMachine\My -Password $password
Remove-Item 'C:\OEM\rdp.pfx', 'C:\OEM\rdp.pfx.pass' -Force

# Remote Desktop Services runs as NETWORK SERVICE: it must read the private key, CNG or CSP alike.
$rsa = [System.Security.Cryptography.X509Certificates.RSACertificateExtensions]::GetRSAPrivateKey($cert)
if ($rsa -is [System.Security.Cryptography.RSACng]) { $key = $rsa.Key.UniqueName } else { $key = $rsa.CspKeyContainerInfo.UniqueKeyContainerName }
foreach ($path in @("$env:ProgramData\Microsoft\Crypto\Keys\$key", "$env:ProgramData\Microsoft\Crypto\RSA\MachineKeys\$key")) {
  if (Test-Path $path) { icacls $path /grant '*S-1-5-20:R' | Out-Null }
}
}


$rdp = 'HKLM:\SYSTEM\CurrentControlSet\Control\Terminal Server'
Set-ItemProperty $rdp -Name fDenyTSConnections -Value 0
Set-ItemProperty "$rdp\WinStations\RDP-Tcp" -Name UserAuthentication -Value 1   # NLA: CredSSP before any session
Set-ItemProperty "$rdp\WinStations\RDP-Tcp" -Name SecurityLayer -Value 2        # TLS
Get-NetFirewallRule -Name 'RemoteDesktop-UserMode-In-TCP' | Enable-NetFirewallRule

# Colour depth (ADR-0086): left as Windows installs it, unless prepare.sh was given 32. To a client without the graphics pipeline,
# this Windows offers 16 bpp (RDP-Tcp\ColorDepth 3, fInheritColorDepth 0, measured in CI runs #29
# and #30), which the client decodes: the test runs the real case. What the machine says goes to
# the event export, as evidence of the depth the run was made at.
try {
  $depth = 'C:\OEM\rdp-events'
  New-Item -ItemType Directory -Force $depth | Out-Null
  & {
    'RDP-Tcp:'; Get-ItemProperty "$rdp\WinStations\RDP-Tcp" | Select-Object ColorDepth, fInheritColorDepth | Format-List | Out-String
    'Policy:'; Get-ItemProperty 'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services' -ErrorAction SilentlyContinue | Select-Object ColorDepth | Format-List | Out-String
    'Win32_TSClientSetting:'; Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSClientSetting -Filter "TerminalName='RDP-tcp'" | Select-Object ColorDepth, ColorDepthPolicy | Format-List | Out-String
  } 2>&1 | Out-File (Join-Path $depth 'color-depth.txt') -Encoding utf8
  # prepare.sh DIR 32: 32 bpp allowed by the policy "Limit maximum color depth", which alone was
  # enough in CI run #30 (the WMI method SetColorDepthPolicy is refused there).
  if ((Get-Content 'C:\OEM\color-depth' -Raw -ErrorAction SilentlyContinue) -eq '32') {
    $policy = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services'
    New-Item -Path $policy -Force | Out-Null
    Set-ItemProperty $policy -Name ColorDepth -Value 5 -Type DWord   # 5: 32 bpp
    "Policy set to 32 bpp" | Out-File (Join-Path $depth 'color-depth.txt') -Append -Encoding utf8
  }
} catch {
  Write-Output "rdp-setup: colour depth not recorded: $_"
}

# The user's keyboard layout (prepare.sh KEYBOARD, ADR-0088): the operator sends physical keys,
# which the target reads with this layout. This script runs in the user's first session, where
# Set-WinUserLanguageList applies. What the machine ends up with goes to the event export.
try {
  $keyboard = (Get-Content 'C:\OEM\keyboard' -Raw -ErrorAction SilentlyContinue)
  if ($keyboard -eq 'fr-FR') {
    Set-WinUserLanguageList -LanguageList fr-FR -Force
  }
  New-Item -ItemType Directory -Force 'C:\OEM\rdp-events' | Out-Null
  "asked: $keyboard" | Out-File 'C:\OEM\rdp-events\keyboard.txt' -Encoding utf8
  Get-WinUserLanguageList | Format-List | Out-String | Out-File 'C:\OEM\rdp-events\keyboard.txt' -Append -Encoding utf8
} catch {
  Write-Output "rdp-setup: keyboard layout not set: $_"
}

# Something the test can type into and see: Notepad, at every logon.
Set-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run' -Name OpenBastionNotepad -Value 'notepad.exe'
# The video scene of the measurement (ADR-0090, lot A), asked through the share: see rdp-video.ps1.
# Through wscript, which starts it with no window: a console shown even for an instant takes the
# keyboard from Notepad.
Set-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run' -Name OpenBastionVideo -Value 'wscript.exe //B //Nologo C:\OEM\rdp-video.vbs'

# Ready, in a known state (ADR-0071, CI runs #39 to #42): dockur logs the user on at the console to
# run this script, and a test that came while that session was there found Windows' logon screen in
# some runs and the desktop in others. A server's common case is no interactive session: a task
# running as SYSTEM, once this script is over, logs every session off, turns dockur's autologon
# off, then the pinned certificate is bound before bounded session cleanup and the service restart.
# The certificate plus rdp-ready marker is the test's sign that startup is complete.
# prepare.sh DIR DEPTH console keeps that session, to validate taking it over by RDP.
if ($base) {
  $roleRequired = (Test-Path 'C:\OEM\domain') -or (Test-Path 'C:\OEM\rdsh')
  # The base image's end: no session, no autologon, and the password of the installation gone from
  # wherever Setup left it (Winlogon, the answer files of Panther). It was random and is never used
  # again: run-setup.ps1 sets each run's. base-done.txt tells the builder it may shut Windows down.
  $baseReady = @'
. 'C:\OEM\rdp-session-utils.ps1'
$roleRequired = (Test-Path 'C:\OEM\domain') -or (Test-Path 'C:\OEM\rdsh')
if ($roleRequired) {
  $deadline = [DateTime]::UtcNow.AddMinutes(40)
  $roleMarker = 'C:\OEM\base-role-ready.txt'
  while (-not (Test-Path -LiteralPath $roleMarker)) {
    if ([DateTime]::UtcNow -ge $deadline) { throw 'the Windows role did not reach readiness within 40 minutes' }
    Start-Sleep -Seconds 5
  }
} else {
  Start-Sleep -Seconds 30
}
$winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Set-ItemProperty $winlogon -Name AutoAdminLogon -Value '0'
Remove-ItemProperty $winlogon -Name DefaultPassword -ErrorAction SilentlyContinue
Remove-Item 'C:\Windows\Panther\unattend*.xml', 'C:\Windows\Panther\Unattend\*', 'C:\Windows\System32\Sysprep\unattend*.xml', 'C:\unattend*.xml' -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath 'C:\OEM\base' -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force 'C:\OEM\rdp-events' | Out-Null
function Write-BaseSessionCleanupLog {
  param([string]$Message)
  "$(Get-Date -Format o) $Message" | Add-Content -Path 'C:\OEM\rdp-events\base-session-cleanup.log' -Encoding utf8
}
$sessionResult = Stop-RDPSessions -IncludeConnecting -Log { param($message) Write-BaseSessionCleanupLog $message }
if (-not $sessionResult.Succeeded) {
  Write-BaseSessionCleanupLog "session cleanup incomplete; continuing because Windows shutdown closes remaining sessions: $($sessionResult.Error)"
}
$ids = $sessionResult.SessionIds
"base $(Get-Date -Format o), logged off: $($ids -join ', '), cleanup succeeded: $($sessionResult.Succeeded)" | Out-File 'C:\OEM\rdp-events\base-done.txt' -Encoding utf8
Unregister-ScheduledTask -TaskName 'OpenBastionBaseRoleReady' -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName 'OpenBastionBaseReady' -Confirm:$false -ErrorAction SilentlyContinue
'@
  Set-Content 'C:\OEM\base-ready.ps1' $baseReady
  $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\run-setup.ps1'
  Register-ScheduledTask -TaskName 'OpenBastionRunSetup' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
  $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\base-ready.ps1'
  if ($roleRequired) {
    $roleReady = @'
$ErrorActionPreference = 'Stop'
if (Test-Path 'C:\OEM\domain') {
  . 'C:\OEM\rdp-session-utils.ps1'
  $bootTime = (Get-CimInstance -ClassName Win32_OperatingSystem -ErrorAction Stop).LastBootUpTime
  & 'C:\OEM\kerberos-ready.ps1'
  Wait-RDPMachinePolicy -Since $bootTime -TimeoutSeconds 600
}
if (Test-Path 'C:\OEM\rdsh') { & 'C:\OEM\rdsh-ready.ps1' }
"ready $(Get-Date -Format o)" | Out-File 'C:\OEM\base-role-ready.txt' -Encoding utf8
'@
    Set-Content 'C:\OEM\base-role-ready.ps1' $roleReady
    $roleAction = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\base-role-ready.ps1'
    Register-ScheduledTask -TaskName 'OpenBastionBaseRoleReady' -Action $roleAction -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
    Register-ScheduledTask -TaskName 'OpenBastionBaseReady' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
  } else {
    Register-ScheduledTask -TaskName 'OpenBastionBaseReady' -Action $action -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
    Start-ScheduledTask -TaskName 'OpenBastionBaseReady'
  }
  Write-Output 'rdp-setup: base image; each run sets its certificate and password at start (run-setup.ps1)'
} else {
$ready = @"
. 'C:\OEM\rdp-session-utils.ps1'
Start-Sleep -Seconds 20
# ADR-0100, increment 4: on the domain controller, the domain's part first (kerberos-ready.ps1).
if (Test-Path 'C:\OEM\domain') {
  & 'C:\OEM\kerberos-ready.ps1'
  # AD promotion reboots Windows. The RDP listener must not be declared ready while the
  # synchronous machine Group Policy pass is still holding Winlogon at its startup screen.
  # Event 8000 (IsMachine=1, ErrorCode=0) is the authoritative completion signal for this boot.
  `$bootTime = (Get-CimInstance -ClassName Win32_OperatingSystem).LastBootUpTime
  Wait-RDPMachinePolicy -Since `$bootTime -TimeoutSeconds 600
}
# ADR-0099, increment 2: on the session host, how it licenses (rdsh-ready.ps1).
if (Test-Path 'C:\OEM\rdsh') { & 'C:\OEM\rdsh-ready.ps1' }
`$keepConsole = ((Get-Content 'C:\OEM\session' -Raw -ErrorAction SilentlyContinue) -eq 'console')
if (-not `$keepConsole) {
  Set-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon' -Name AutoAdminLogon -Value '0'
}
# Bind the run certificate before optional session inspection: a stalled query must never leave
# the listener serving the base/self-signed certificate. The bounded cleanup follows the binding.
`$ts = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'"
Set-CimInstance -InputObject `$ts -Property @{ SSLCertificateSHA1Hash = '$($cert.Thumbprint)' }
`$ids = @()
if (-not `$keepConsole) {
  `$sessionInfo = Stop-RDPSessions -IncludeConnecting
  `$ids = `$sessionInfo.SessionIds
  if (-not `$sessionInfo.Succeeded) { Write-Output "session cleanup incomplete; TermService restart will clear remaining sessions: `$(`$sessionInfo.Error)" }
} else {
  `$sessionInfo = Get-RDPSessionInfo -IncludeConnecting
}
if (`$sessionInfo.Succeeded) { `$sessionInfo.Output | Out-File 'C:\OEM\rdp-sessions.log' -Encoding utf8 }
else { "query session unavailable: `$(`$sessionInfo.Error)" | Out-File 'C:\OEM\rdp-sessions.log' -Encoding utf8 }

Restart-Service TermService -Force
"logged off: `$(`$ids -join ', ')" | Out-File 'C:\OEM\rdp-ready.log' -Encoding utf8
# The restart is over: said in rdp-events, which the SYSTEM loop copies to the share within 30 s.
# The pinned certificate alone came too early: it takes effect before the restart, and a test that
# started on it saw its first screen cut, then every connection refused while the service restarted
# (CI of PRs #144, #155 and #157).
New-Item -ItemType Directory -Force 'C:\OEM\rdp-events' | Out-Null
"ready `$(Get-Date -Format o)" | Out-File 'C:\OEM\rdp-events\rdp-ready.txt' -Encoding utf8
"@
Set-Content 'C:\OEM\rdp-ready.ps1' $ready
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\rdp-ready.ps1'
if ((Test-Path 'C:\OEM\domain') -or (Test-Path 'C:\OEM\rdsh')) {
  # ADR-0100, increment 4, and ADR-0099, increment 2 (the session host's roles): the promotion restarts Windows; the readiness task runs at the next start,
  # once, with the domain up (kerberos-ready.ps1 removes the task); the promotion itself is this
  # script's very last step.
  Register-ScheduledTask -TaskName 'OpenBastionRdpReady' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
} else {
  Register-ScheduledTask -TaskName 'OpenBastionRdpReady' -Action $action -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
  Start-ScheduledTask -TaskName 'OpenBastionRdpReady'
}
Write-Output "rdp-setup: done; certificate $($cert.Thumbprint) once every session is logged off"
}

# What Windows says about each RDP connection, for the CI (ADR-0071): every 30 s, the RDP logs as
# text and XML (the text drops the event data, where the error codes are), copied to the share
# dockur exports (the container's /shared, \\host.lan\Data). A loop that sleeps, not a repeating
# trigger: the clock of the machine jumps by hours during installation, and a trigger set before
# the jump may never fire. The share is a guest one, which Windows Server refuses by default:
# allowed for this test machine only. A failure here is written down and leaves the target as it is.
try {
  Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\LanmanWorkstation\Parameters' -Name AllowInsecureGuestAuth -Value 1 -Type DWord
  $export = @'
. 'C:\OEM\rdp-session-utils.ps1'
$out = 'C:\OEM\rdp-events'
New-Item -ItemType Directory -Force $out | Out-Null
$logs = 'Microsoft-Windows-RemoteDesktopServices-RdpCoreTS/Operational',
        'Microsoft-Windows-RemoteDesktopServices-RdpCoreTS/Admin',
        'Microsoft-Windows-TerminalServices-RemoteConnectionManager/Operational',
        'Microsoft-Windows-TerminalServices-RemoteConnectionManager/Admin',
        'Microsoft-Windows-TerminalServices-LocalSessionManager/Operational',
        'Microsoft-Windows-GroupPolicy/Operational',
        'Microsoft-Windows-User Profile Service/Operational'
$system = "/q:*[System[Provider[@Name='TermDD' or @Name='Schannel' or @Name='Microsoft-Windows-TerminalServices-RemoteConnectionManager']]]"
$security = "/q:*[System[(EventID=4624 or EventID=4625 or EventID=4768 or EventID=4769 or EventID=4771 or EventID=4776)]]"
while ($true) {
  foreach ($log in $logs) {
    $base = Join-Path $out ($log -replace '[/ ]', '_')
    wevtutil qe $log /c:400 /rd:true /f:text 2>&1 | Out-File "$base.txt" -Encoding utf8
    wevtutil qe $log /c:400 /rd:true /f:xml 2>&1 | Out-File "$base.xml" -Encoding utf8
  }
  wevtutil qe System $system /c:400 /rd:true /f:text 2>&1 | Out-File (Join-Path $out 'System-rdp.txt') -Encoding utf8
  wevtutil qe System $system /c:400 /rd:true /f:xml 2>&1 | Out-File (Join-Path $out 'System-rdp.xml') -Encoding utf8
  # The Kerberos interop target is also its own domain controller. Capture the GPO/profile
  # stages and only the authentication-related Security events; never dump the whole Security log.
  wevtutil qe Security $security /c:400 /rd:true /f:text 2>&1 | Out-File (Join-Path $out 'Security-logon.txt') -Encoding utf8
  wevtutil qe Security $security /c:400 /rd:true /f:xml 2>&1 | Out-File (Join-Path $out 'Security-logon.xml') -Encoding utf8
  # What the keyboard test saved from Notepad (ADR-0088): the text the target read from the keys.
  # Where Notepad saves depends on how it was started (PR #97: not in Documents), so the file is
  # looked for, the latest written taken, and where it was found written down. Desktop\Shared is the
  # share itself, which holds the copy made here (PR #119): never the source.
  $kbd = @(@(Get-ChildItem 'C:\Users' -Filter 'kbd.txt' -Recurse -Depth 8 -Force -ErrorAction SilentlyContinue) +
         @(Get-Item 'C:\Windows\System32\kbd.txt', 'C:\Windows\kbd.txt', 'C:\kbd.txt' -ErrorAction SilentlyContinue) |
         Where-Object { $_.FullName -notlike '*\Desktop\Shared\*' } | Sort-Object LastWriteTime -Descending)
  if ($kbd.Count -gt 0) {
    Copy-Item $kbd[0].FullName (Join-Path $out 'kbd.txt') -Force -ErrorAction SilentlyContinue
    $kbd.FullName -join "`n" | Out-File (Join-Path $out 'kbd-where.txt') -Encoding utf8
  }
  $shares = @('\\host.lan\Data')
  $gateway = (Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue | Select-Object -First 1).NextHop
  if ($gateway) { $shares += "\\$gateway\Data" }
  $errors = @()
  foreach ($share in $shares) {
    try { Copy-Item (Join-Path $out '*') $share -Force -ErrorAction Stop; $errors = @(); break } catch { $errors += "$share : $_" }
  }
  "$(Get-Date -Format o) shares $($shares -join ', ') errors $($errors -join ' | ')" | Out-File (Join-Path $out 'export-status.txt') -Encoding utf8
  # The logoff test and protocol-isolation cleanup (ADR-0071 §3): the runner asks by a file on the
  # share, and Windows itself logs off sessions. A logoff-exclude-console marker preserves the
  # operator's console session during the console takeover profile; no key is needed (PR #101).
  foreach ($share in $shares) {
    if (Test-Path (Join-Path $share 'logoff-request') -ErrorAction SilentlyContinue) {
      $request = (Get-Content (Join-Path $share 'logoff-request') -Raw).Trim()
      $excludeConsole = Test-Path (Join-Path $share 'logoff-exclude-console') -ErrorAction SilentlyContinue
      $sessionResult = Stop-RDPSessions -ExcludeConsole:$excludeConsole
      $ids = $sessionResult.SessionIds
      if (-not $sessionResult.Succeeded) {
        $message = "$(Get-Date -Format o) logoff incomplete: $($sessionResult.Error); request: $request"
        $message | Out-File (Join-Path $out 'logoff-error.txt') -Encoding utf8
        Copy-Item (Join-Path $out 'logoff-error.txt') (Join-Path $share 'logoff-error.txt') -Force -ErrorAction SilentlyContinue
      } else {
        Remove-Item (Join-Path $out 'logoff-error.txt') -Force -ErrorAction SilentlyContinue
        Remove-Item (Join-Path $share 'logoff-error.txt') -Force -ErrorAction SilentlyContinue
        Remove-Item (Join-Path $share 'logoff-request') -Force -ErrorAction SilentlyContinue
        "$(Get-Date -Format o) logged off: $($ids -join ', '); request: $request; WTS confirmed session removal" | Out-File (Join-Path $out 'logoff-done.txt') -Encoding utf8
      }
      break
    }
  }
  Start-Sleep -Seconds 30
}
'@
  Set-Content 'C:\OEM\export-rdp-events.ps1' $export
  $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\export-rdp-events.ps1'
  $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero)
  Register-ScheduledTask -TaskName 'OpenBastionRdpEvents' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
  Start-ScheduledTask -TaskName 'OpenBastionRdpEvents'
  Write-Output 'rdp-setup: RDP events exported every 30 s'
} catch {
  Write-Output "rdp-setup: no RDP event export: $_"
}

# No automatic update of Microsoft Edge on the test machine (CI instability "B", found by the guest
# pulse below in run 44925111235): MicrosoftEdgeUpdate woke about 25 minutes after the start, its
# installer took a core, the kernel (System) then took both, and the whole guest froze — RDP, the
# share, the pulse and the console's clock alike. Windows Server 2019 has no Edge, and every loss was
# on 2022. Turning off its services, its scheduled tasks and its policy was not enough: on 24 December
# 2026 the updater ran a minute after that, while the base image was still being built, then 2 to 4
# minutes after the start of its clones. What starts it is not established, so the program itself is
# refused: Windows runs systray.exe, which does nothing here, in the place of any MicrosoftEdgeUpdate.exe,
# whoever asks. The registry keeps that in the image and through an update of the updater. The CI reads
# the pulse (check-windows-edge-update.sh). A failure here is written down and leaves the target as it is.
# windows_edge_update_test.go runs this function against stand-ins.
function Disable-EdgeUpdate {
  # First the refusal, then what already runs: nothing can start again in between.
  $refused = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\MicrosoftEdgeUpdate.exe'
  New-Item -Path $refused -Force -ErrorAction Stop | Out-Null
  Set-ItemProperty $refused -Name Debugger -Value 'C:\Windows\System32\systray.exe' -Type String -ErrorAction Stop
  $policy = 'HKLM:\SOFTWARE\Policies\Microsoft\EdgeUpdate'
  New-Item -Path $policy -Force | Out-Null
  Set-ItemProperty $policy -Name UpdateDefault -Value 0 -Type DWord               # no update of any Edge application
  Set-ItemProperty $policy -Name AutoUpdateCheckPeriodMinutes -Value 0 -Type DWord # no check
  $services = @(Get-Service -Name 'edgeupdate', 'edgeupdatem', 'MicrosoftEdgeElevationService' -ErrorAction SilentlyContinue)
  foreach ($service in $services) {
    Stop-Service $service.Name -Force -ErrorAction SilentlyContinue
    Set-Service $service.Name -StartupType Disabled -ErrorAction SilentlyContinue
  }
  $tasks = @(Get-ScheduledTask -TaskName 'MicrosoftEdgeUpdate*' -ErrorAction SilentlyContinue)
  foreach ($task in $tasks) { Disable-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -ErrorAction SilentlyContinue | Out-Null }
  # The updater, and the installer it started, which has another name (setup.exe) under its folder.
  $running = @(Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -eq 'MicrosoftEdgeUpdate' -or $_.Path -like '*\Microsoft\EdgeUpdate\*' })
  foreach ($process in $running) { Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue }
  "Edge update off: program refused; stopped $(($running | ForEach-Object { $_.ProcessName }) -join ', '); services $(($services | ForEach-Object { $_.Name }) -join ', '); tasks $(($tasks | ForEach-Object { $_.TaskName }) -join ', ')"
}
try {
  $edge = Disable-EdgeUpdate
  New-Item -ItemType Directory -Force 'C:\OEM\rdp-events' | Out-Null
  $edge | Out-File 'C:\OEM\rdp-events\edge-update.txt' -Encoding utf8
  Write-Output "rdp-setup: $edge"
} catch {
  Write-Output "rdp-setup: Microsoft Edge update not turned off: $_"
}

# The guest's pulse, for CI instability "B" (the target lost: RDP silent, then every connection
# refused, one vCPU at 100 %). In the runs of 19 and 20 November, the export loop above stopped
# writing to the share 30 s to 2 min before RDP fell silent, so neither the share nor that loop can
# say what happened. Every 5 s, its own task writes one line to COM1, which QEMU sends to the
# container's output (-serial mon:stdio; guest-state.sh reads it with docker logs), and to
# rdp-events\guest-pulse.txt: the processes that used a core in the interval (% of one core), the
# state of TermService, the connections on 3389, the sessions, free memory and the age of the
# export loop's last copy. It reads; it changes nothing. A failure here is written down and leaves
# the target as it is.
try {
  $pulse = @'
. 'C:\OEM\rdp-session-utils.ps1'
$out = 'C:\OEM\rdp-events'
New-Item -ItemType Directory -Force $out | Out-Null
$file = Join-Path $out 'guest-pulse.txt'
try { [System.Diagnostics.Process]::GetCurrentProcess().PriorityClass = 'High' } catch {}
$port = $null
try { $port = New-Object System.IO.Ports.SerialPort 'COM1', 115200, 'None', 8, 'One'; $port.WriteTimeout = 1000; $port.Open() }
catch { "$(Get-Date -Format o) no COM1: $_" | Add-Content $file; $port = $null }
$last = @{}; $lastAt = Get-Date; $n = 0
while ($true) {
  $now = Get-Date; $dt = ($now - $lastAt).TotalSeconds; $lastAt = $now
  $cur = @{}; $busy = @()
  foreach ($p in Get-Process -ErrorAction SilentlyContinue) {
    try { $cpu = $p.TotalProcessorTime.TotalSeconds } catch { continue }
    $cur[$p.Id] = $cpu
    if ($dt -gt 0 -and $last.ContainsKey($p.Id)) {
      $pct = 100 * ($cpu - $last[$p.Id]) / $dt
      if ($pct -ge 5) { $busy += [pscustomobject]@{ Name = "$($p.ProcessName)#$($p.Id)/s$($p.SessionId)"; Pct = $pct; Path = $p.Path } }
    }
  }
  $last = $cur
  $sorted = @($busy | Sort-Object Pct -Descending)
  $top = ($sorted | Select-Object -First 6 | ForEach-Object { '{0}={1:N0}%' -f $_.Name, $_.Pct }) -join ' '
  # The busiest program's path: "setup" alone did not say whose installer it was (run 44925111235).
  $topPath = if ($sorted.Count -gt 0 -and $sorted[0].Path) { $sorted[0].Path } else { '' }
  $service = (Get-Service TermService -ErrorAction SilentlyContinue).Status
  $tcp = (@(Get-NetTCPConnection -LocalPort 3389 -ErrorAction SilentlyContinue) | Group-Object State | ForEach-Object { "$($_.Name):$($_.Count)" }) -join ','
  $free = '?'
  try { $free = [math]::Round((Get-CimInstance Win32_OperatingSystem -ErrorAction Stop).FreePhysicalMemory / 1024) } catch {}
  $sessionInfo = Get-RDPSessionInfo -IncludeConnecting -TimeoutMilliseconds 3000
  $sessions = if ($sessionInfo.Succeeded) { (($sessionInfo.Output -split "`r?`n" | Select-Object -Skip 1 | ForEach-Object { ($_ -replace '\s+', ' ').Trim() } | Where-Object { $_ }) -join '; ') } else { 'query-timeout-or-error' }
  # Record clipboard-host state alongside WTS session state when Monitor Ready is missing.
  $clipProcesses = @(Get-Process rdpclip -ErrorAction SilentlyContinue | ForEach-Object { "$($_.Id)/s$($_.SessionId)" }) -join ','
  $clipPolicy = 'unset'
  try {
    $policy = Get-ItemProperty 'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services' -Name fDisableClip -ErrorAction Stop
    $clipPolicy = [string]$policy.fDisableClip
  } catch {}
  $export = (Get-Item (Join-Path $out 'export-status.txt') -ErrorAction SilentlyContinue).LastWriteTime
  $age = if ($export) { "$([int]($now - $export).TotalSeconds)s" } else { 'none' }
  $line = "OBPULSE $($now.ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')) cpu[$top] top-path[$topPath] TermService=$service 3389[$tcp] freeMB=$free sessions[$sessions] rdpclip[$clipProcesses] fDisableClip[$clipPolicy] export-age=$age"
  if ($port) { try { $port.WriteLine($line) } catch {} }
  Add-Content $file $line -ErrorAction SilentlyContinue
  # The file keeps the last 200 lines, about 17 minutes.
  if ((++$n % 50) -eq 0) { $keep = Get-Content $file -Tail 200 -ErrorAction SilentlyContinue; if ($keep) { Set-Content $file $keep } }
  Start-Sleep -Seconds 5
}
'@
  Set-Content 'C:\OEM\guest-pulse.ps1' $pulse
  $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\guest-pulse.ps1'
  # Priority 4, normal: the default 7 runs below every program it is meant to watch.
  $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -Priority 4
  Register-ScheduledTask -TaskName 'OpenBastionGuestPulse' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
  Start-ScheduledTask -TaskName 'OpenBastionGuestPulse'
  Write-Output 'rdp-setup: guest pulse every 5 s on COM1'
} catch {
  Write-Output "rdp-setup: no guest pulse: $_"
}

# ADR-0100, increment 4: the promotion to domain controller restarts Windows, so it comes last.
if (Test-Path 'C:\OEM\domain') { & 'C:\OEM\kerberos-dc.ps1' }

# ADR-0099, increment 2: the session host's roles restart Windows, so they come last too.
if (Test-Path 'C:\OEM\rdsh') { & 'C:\OEM\rdsh-setup.ps1' }
