# What one run of a cloned Windows needs, given at its start (ADR-0173). The base image holds no
# secret: rdp-setup.ps1 ran there in base mode (C:\OEM\base), without a certificate, and left this
# script as a task that runs as SYSTEM at every start. prepare.sh, in clone mode, writes to the share
# (the container's /shared, \\host.lan\Data) what it made for this run alone: the RDP certificate
# and its password, the user's password, and the colour depth. This script takes them, removes them from the share,
# sets them, and does what rdp-ready.ps1 does at the end of a fresh installation: no session open,
# the pinned certificate on RDP-Tcp, Remote Desktop Services restarted, then rdp-ready.txt.
# Until then the target presents the base image's own certificate, which no run pins: a clone
# that did not take this run's certificate is never taken for ready.
$ErrorActionPreference = 'Stop'
$events = 'C:\OEM\rdp-events'
New-Item -ItemType Directory -Force $events | Out-Null
# This script's log is in rdp-events, which the export loop copies to the share every 30 s, and the
# CI keeps the share when a job fails: a clone that never said it was ready says where it stopped.
# On Windows Server 2019 (#414, run 47701428927) the pinned certificate was presented, and then
# rdp-ready.txt never came, for 67 minutes; the log, then in C:\OEM alone, said nothing to anyone.
$log = Join-Path $events 'run-setup.log'
function Say($text) {
  # The SYSTEM export task copies rdp-events to the share every 30 s. Windows may briefly deny
  # Add-Content while Copy-Item reads run-setup.log; diagnostics must never stop the RDP setup.
  $line = "$(Get-Date -Format o) $text"
  for ($attempt = 1; $attempt -le 20; $attempt++) {
    try {
      Add-Content -LiteralPath $log -Value $line -ErrorAction Stop
      return
    } catch {
      $failure = $_
      if ($attempt -eq 20) {
        # Keep a local fallback outside rdp-events, so the exporter cannot contend for this file.
        try {
          Add-Content -LiteralPath 'C:\OEM\run-setup-fallback.log' -Value "$line (rdp-events log unavailable: $failure)" -ErrorAction SilentlyContinue
        } catch { }
        Write-Output "run-setup logging fallback: $line"
        return
      }
      Start-Sleep -Milliseconds 250
    }
  }
}
# What the base image's own run left must not say anything of this one.
Remove-Item (Join-Path $events 'rdp-ready.txt'), (Join-Path $events 'base-done.txt'), $log -Force -ErrorAction SilentlyContinue
Say 'run-setup.ps1 started'
# An error stops the script ($ErrorActionPreference): said in the log, with the step, before it ends.
$step = 'looking for the run material on the share'
trap { Say "stopped while $step : $_"; exit 1 }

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
  Set-LocalUser -Name 'operator' -Password (ConvertTo-SecureString $password -AsPlainText -Force)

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

# A session in Conn is still negotiating a connection, not an authenticated interactive user.
# On Windows Server 2019, logging off the transient console Conn entry can stall this startup task
# before the listener receives the per-run certificate. TermService is restarted below, which
# clears pending transports; only Active and Disc user sessions must be logged off here.
function Stop-InteractiveRDPSessions {
  $output = query session
  $ids = @($output -split [Environment]::NewLine | ForEach-Object {
    if ($_ -match '\s(\d+)\s+(Active|Disc)') { [int]$Matches[1] }
  } | Where-Object { $_ -ge 1 -and $_ -lt 65536 })
  Say "interactive sessions to log off: $($ids -join ', ')"
  foreach ($id in $ids) {
    Say "logging off interactive session $id"
    logoff $id
  }
  Say "logged off: $($ids -join ', ')"
}

# No authenticated interactive session remains when the target says it is ready.
$step = 'logging the interactive sessions off'
Stop-InteractiveRDPSessions

Start-Sleep -Seconds 10
$step = 'putting the certificate on RDP-Tcp'
$ts = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'"
Set-CimInstance -InputObject $ts -Property @{ SSLCertificateSHA1Hash = $cert.Thumbprint }
Say "certificate $($cert.Thumbprint) on RDP-Tcp; restarting Remote Desktop Services"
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
$step = 'writing rdp-ready.txt'
# The restart is over: the export loop copies rdp-events to the share within 30 s.
"ready $(Get-Date -Format o)" | Out-File (Join-Path $events 'rdp-ready.txt') -Encoding utf8
Say 'ready'
