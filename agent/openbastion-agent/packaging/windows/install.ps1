# Installs the OpenBastion agent on Windows, updates it, or removes it (ADR-0250). In PowerShell, as an
# administrator:
#   .\install.ps1              installs or updates; an enrolled agent stays enrolled
#   .\install.ps1 -Uninstall   removes it, and keeps its key and its list
#   .\install.ps1 -Purge       removes everything: the agent must be enrolled again
param([switch]$Uninstall, [switch]$Purge)
$ErrorActionPreference = 'Stop'

$name = 'openbastion-agent'
$programDir = Join-Path $env:ProgramFiles 'OpenBastion Agent'
$program = Join-Path $programDir 'openbastion-agent.exe'
$dir = Join-Path $env:ProgramData 'OpenBastion Agent'
$logs = Join-Path $dir 'log'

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
    if (Get-Service $name -ErrorAction SilentlyContinue) { Invoke-Checked sc.exe @('delete', $name) }
    if (Test-Path $programDir) { Remove-Item -Recurse -Force $programDir }
    if ($Purge) {
        if (Test-Path $dir) { Remove-Item -Recurse -Force $dir }
        'The agent is removed, with its key. Revoke it in OpenBastion.'
    } else {
        "The agent is removed. $dir still holds its key: -Purge removes it."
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
Copy-Item (Join-Path $PSScriptRoot 'openbastion-agent.exe') $program -Force

# An account of its own, that Windows makes with the service and that has no password.
$command = '"{0}" run --log-file "{1}"' -f $program, (Join-Path $logs 'agent.log')
if (-not (Get-Service $name -ErrorAction SilentlyContinue)) {
    New-Service -Name $name -BinaryPathName $command -DisplayName 'OpenBastion agent' -StartupType Automatic `
        -Description 'Opens the connections that OpenBastion asks for to the targets of this site.' | Out-Null
}
$service = Get-CimInstance Win32_Service -Filter "Name='$name'"
$changed = Invoke-CimMethod $service -MethodName Change -Arguments @{ StartName = "NT SERVICE\$name"; PathName = $command; StartMode = 'Automatic' }
if ($changed.ReturnValue -ne 0) { throw "The service could not be set: $($changed.ReturnValue)" }
# Started again when it fails, and with no privilege but the one every account has.
Invoke-Checked sc.exe @('failure', $name, 'reset=', '86400', 'actions=', 'restart/5000/restart/5000/restart/30000')
Invoke-Checked sc.exe @('failureflag', $name, '1')
Invoke-Checked sc.exe @('sidtype', $name, 'unrestricted')
Invoke-Checked sc.exe @('privs', $name, 'SeChangeNotifyPrivilege')

# The agent reads its directory and writes its journal alone; no other account sees either.
New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-Checked icacls.exe @($dir, '/setowner', "*$administrators", '/Q')
Invoke-Checked icacls.exe @($dir, '/inheritance:r', '/grant:r', "*${system}:(OI)(CI)F", "*${administrators}:(OI)(CI)F", "NT SERVICE\${name}:(OI)(CI)RX", '/Q')
New-Item -ItemType Directory -Force $logs | Out-Null
Invoke-Checked icacls.exe @($logs, '/grant', "NT SERVICE\${name}:(OI)(CI)M", '/Q')

$version = & $program version --short
if (Test-Path (Join-Path $dir 'agent.json')) {
    Start-Service $name
    "Updated to $version, and restarted."
    return
}
@"
Installed: $version. Now, as an administrator:
  1. & "$program" enroll        and paste the enrolment
  2. notepad "$dir\allowed-targets"     what this agent may reach; empty, nothing
  3. Start-Service $name
"@
