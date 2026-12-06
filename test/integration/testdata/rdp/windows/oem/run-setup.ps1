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
$log = 'C:\OEM\run-setup.log'
function Say($text) { "$(Get-Date -Format o) $text" | Add-Content $log }

$events = 'C:\OEM\rdp-events'
New-Item -ItemType Directory -Force $events | Out-Null
# What the base image's own run left must not say anything of this one.
Remove-Item (Join-Path $events 'rdp-ready.txt'), (Join-Path $events 'base-done.txt') -Force -ErrorAction SilentlyContinue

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

$local = 'C:\OEM\run'
New-Item -ItemType Directory -Force $local | Out-Null
Copy-Item (Join-Path $run '*') $local -Force
Remove-Item (Join-Path $run '*') -Force -ErrorAction SilentlyContinue

try {
  # The user's password of this run: the base image's was random and thrown away.
  $password = (Get-Content (Join-Path $local 'operator-password') -Raw).Trim()
  Set-LocalUser -Name 'operator' -Password (ConvertTo-SecureString $password -AsPlainText -Force)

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

# No session open when the target says it is ready: a server's common case (rdp-ready.ps1).
$ids = (query session) -split "`n" | ForEach-Object { if ($_ -match '\s(\d+)\s+(Active|Disc|Conn)') { [int]$Matches[1] } } | Where-Object { $_ -ge 1 -and $_ -lt 65536 }
foreach ($id in $ids) { logoff $id }
Start-Sleep -Seconds 10
$ts = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-tcp'"
Set-CimInstance -InputObject $ts -Property @{ SSLCertificateSHA1Hash = $cert.Thumbprint }
Restart-Service TermService -Force
Say "certificate $($cert.Thumbprint) on RDP-Tcp, logged off: $($ids -join ', ')"
# The restart is over: the export loop copies rdp-events to the share within 30 s.
"ready $(Get-Date -Format o)" | Out-File (Join-Path $events 'rdp-ready.txt') -Encoding utf8
