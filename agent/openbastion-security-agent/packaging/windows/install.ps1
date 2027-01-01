# Installs the OpenBastion Security Agent on Windows, updates it, or removes it (ADR-0251). In PowerShell, as an
# administrator:
#   .\install.ps1              installs or updates; an enrolled agent stays enrolled
#   .\install.ps1 -Uninstall   removes it, and keeps its key
#   .\install.ps1 -Purge       removes everything: the agent must be enrolled again
param([switch]$Uninstall, [switch]$Purge)
$ErrorActionPreference = 'Stop'

$name = 'openbastion-security-agent'
$programDir = Join-Path $env:ProgramFiles 'OpenBastion Security Agent'
$program = Join-Path $programDir 'openbastion-security-agent.exe'
$dir = Join-Path $env:ProgramData 'OpenBastion Security Agent'
$logs = Join-Path $dir 'log'
$state = Join-Path $dir 'state'
$readers = 'S-1-5-32-573' # Event Log Readers, in every language

$me = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run it as an administrator.' }

function Invoke-Checked([string]$Command, [string[]]$Arguments) {
    $said = & $Command @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Command $($Arguments -join ' '): $said" }
}
# Disabled meanwhile: after a failure Windows may be about to start it again, in the middle of this.
function Stop-Agent {
    if (-not (Get-Service $name -ErrorAction SilentlyContinue)) { return }
    Set-Service $name -StartupType Disabled
    $end = (Get-Date).AddSeconds(30)
    while ((Get-Service $name).Status -ne 'Stopped') {
        if ((Get-Date) -gt $end) { throw 'The agent does not stop.' }
        Stop-Service $name -NoWait -ErrorAction SilentlyContinue -WarningAction SilentlyContinue
        Start-Sleep -Milliseconds 500
    }
}

if ($Uninstall -or $Purge) {
    Stop-Agent
    if (Get-Service $name -ErrorAction SilentlyContinue) {
        Remove-LocalGroupMember -SID $readers -Member "NT SERVICE\$name" -ErrorAction SilentlyContinue
        Invoke-Checked sc.exe @('delete', $name)
    }
    if (Test-Path $programDir) { Remove-Item -Recurse -Force $programDir }
    if ($Purge) {
        if (Test-Path $dir) { Remove-Item -Recurse -Force $dir }
        'The Security Agent is removed, with its key. Revoke this host in OpenBastion.'
    } else {
        "The Security Agent is removed. $dir still holds its key: -Purge removes it."
    }
    return
}

# Any account may make a directory in ProgramData. One that somebody else made would stay theirs.
$system = 'S-1-5-18'; $administrators = 'S-1-5-32-544'
if (Test-Path $dir) {
    $owner = (Get-Acl $dir).GetOwner([Security.Principal.SecurityIdentifier]).Value
    if ($owner -notin $system, $administrators) { throw "$dir belongs to $owner, not to the administrators. Look at it, then remove it." }
}

Stop-Agent
New-Item -ItemType Directory -Force $programDir | Out-Null
Copy-Item (Join-Path $PSScriptRoot 'openbastion-security-agent.exe') $program -Force

# An account of its own, that Windows makes with the service and that has no password.
$command = '"{0}" run --log-file "{1}"' -f $program, (Join-Path $logs 'agent.log')
if (-not (Get-Service $name -ErrorAction SilentlyContinue)) {
    New-Service -Name $name -BinaryPathName $command -DisplayName 'OpenBastion Security Agent' -StartupType Automatic `
        -Description 'Tells OpenBastion who enters this host. It only observes.' | Out-Null
}
$service = Get-CimInstance Win32_Service -Filter "Name='$name'"
$changed = Invoke-CimMethod $service -MethodName Change -Arguments @{ StartName = "NT SERVICE\$name"; PathName = $command; StartMode = 'Automatic' }
if ($changed.ReturnValue -ne 0) { throw "The service could not be set: $($changed.ReturnValue)" }
# Started again when it fails, and with no privilege but the one every account has.
Invoke-Checked sc.exe @('failure', $name, 'reset=', '86400', 'actions=', 'restart/5000/restart/5000/restart/30000')
Invoke-Checked sc.exe @('failureflag', $name, '1')
Invoke-Checked sc.exe @('sidtype', $name, 'unrestricted')
Invoke-Checked sc.exe @('privs', $name, 'SeChangeNotifyPrivilege')

# The logs of Windows are for administrators, and for the members of that group, who only read them.
if (-not (Get-LocalGroupMember -SID $readers -ErrorAction SilentlyContinue | Where-Object { $_.Name -eq "NT SERVICE\$name" })) {
    Add-LocalGroupMember -SID $readers -Member "NT SERVICE\$name"
}

# The agent reads its directory and writes its state and its journal alone; no other account sees them.
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-Checked icacls.exe @($dir, '/setowner', "*$administrators", '/Q')
Invoke-Checked icacls.exe @($dir, '/inheritance:r', '/grant:r', "*${system}:(OI)(CI)F", "*${administrators}:(OI)(CI)F", "NT SERVICE\${name}:(OI)(CI)RX", '/Q')
foreach ($own in $logs, $state) {
    New-Item -ItemType Directory -Force $own | Out-Null
    Invoke-Checked icacls.exe @($own, '/grant', "NT SERVICE\${name}:(OI)(CI)M", '/Q')
}

# What Windows does not record, nobody reads. Said and not changed: that policy belongs to this host, or to its
# domain. The file of auditpol has numbers where its other answers are in the language of the system.
$policy = Join-Path $dir 'audit.csv'
Invoke-Checked auditpol.exe @('/backup', "/file:$policy")
$lines = Get-Content $policy
Remove-Item $policy
foreach ($needed in @(
        @('0CCE9215-69AE-11D9-BED3-505054503030', 3, 'who enters this host'),
        @('0CCE9235-69AE-11D9-BED3-505054503030', 1, 'the changes of its accounts'),
        @('0CCE9237-69AE-11D9-BED3-505054503030', 1, 'the changes of its groups'))) {
    $line = $lines | Where-Object { $_ -match "\{$($needed[0])\}" } | Select-Object -First 1
    $set = if ($line -match ',(\d)\s*$') { [int]$Matches[1] } else { 0 }
    if (($set -band $needed[1]) -ne $needed[1]) {
        $both = if ($needed[1] -eq 3) { ' /failure:enable' } else { '' }
        "WARNING: Windows does not record all of $($needed[2]). To have it: auditpol /set /subcategory:`"{$($needed[0])}`" /success:enable$both"
    }
}

$version = & $program version --short
if (Test-Path (Join-Path $dir 'agent.json')) {
    Start-Service $name
    "Updated to $version, and restarted."
    return
}
@"
Installed: $version. Now, as an administrator:
  1. & "$program" enroll        and paste the enrolment
  2. Start-Service $name
"@
