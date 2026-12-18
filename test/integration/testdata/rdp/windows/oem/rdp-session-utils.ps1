# Shared, bounded Windows session inspection for fresh installs and preinstalled clones.
# query.exe and logoff.exe are native processes: never invoke them synchronously from a
# scheduled task, because a stuck session service must not block RDP certificate activation.
function Write-RDPProcessDiagnostic {
  param([scriptblock]$Log, [string]$Message)
  if ($Log) {
    try { & $Log $Message } catch {}
  } else {
    Write-Warning $Message
  }
}

function Start-RDPNativeProcess {
  [CmdletBinding()]
  param(
    [Parameter(Mandatory = $true)][string]$FilePath,
    [string[]]$Arguments = @()
  )

  $startInfo = New-Object System.Diagnostics.ProcessStartInfo
  $startInfo.FileName = $FilePath
  # Callers use fixed, whitespace-free arguments: "session" or a numeric session ID.
  $startInfo.Arguments = [string]::Join(' ', $Arguments)
  $startInfo.UseShellExecute = $false
  $startInfo.CreateNoWindow = $true
  $startInfo.RedirectStandardOutput = $true
  $startInfo.RedirectStandardError = $true

  $process = New-Object System.Diagnostics.Process
  $process.StartInfo = $startInfo
  if (-not $process.Start()) {
    throw "Failed to start native process: $FilePath"
  }

  return [pscustomobject]@{
    Process = $process
    StdoutTask = $process.StandardOutput.ReadToEndAsync()
    StderrTask = $process.StandardError.ReadToEndAsync()
  }
}

function Invoke-BoundedRdpProcess {
  [CmdletBinding()]
  param(
    [Parameter(Mandatory = $true)][string]$FilePath,
    [string[]]$Arguments = @(),
    [int]$TimeoutMilliseconds = 10000,
    [string]$Operation = 'Windows command',
    [scriptblock]$Log
  )

  $result = [ordered]@{
    Succeeded = $false
    Output = ''
    ExitCode = $null
    TimedOut = $false
    Error = $null
  }
  $started = $null
  $process = $null
  try {
    $started = Start-RDPNativeProcess -FilePath $FilePath -Arguments $Arguments
    if ($null -eq $started -or $null -eq $started.Process) {
      throw "Native process launcher returned no process for $Operation"
    }
    $process = $started.Process
    if (-not $process.WaitForExit($TimeoutMilliseconds)) {
      $result.TimedOut = $true
      $result.Error = "timed out after $TimeoutMilliseconds ms"
      try {
        $process.Kill()
        [void]$process.WaitForExit(2000)
      } catch {}
      Write-RDPProcessDiagnostic -Log $Log -Message "$Operation timed out after $TimeoutMilliseconds ms; continuing without its result"
      return [pscustomobject]$result
    }

    $result.ExitCode = $process.ExitCode
    $result.Output = [string]$started.StdoutTask.GetAwaiter().GetResult()
    $detail = ([string]$started.StderrTask.GetAwaiter().GetResult()).Trim()
    if ($result.ExitCode -ne 0) {
      $result.Error = "$Operation exited with code $($result.ExitCode): $detail"
      Write-RDPProcessDiagnostic -Log $Log -Message $result.Error
      return [pscustomobject]$result
    }

    $result.Succeeded = $true
    return [pscustomobject]$result
  } catch {
    $result.Error = $_.Exception.Message
    Write-RDPProcessDiagnostic -Log $Log -Message "$Operation failed; continuing without its result: $($result.Error)"
    return [pscustomobject]$result
  } finally {
    if ($null -ne $process) {
      try { $process.Dispose() } catch {}
    }
  }
}

function Get-RDPSessionInfo {
  [CmdletBinding()]
  param(
    [switch]$IncludeConnecting,
    [int]$TimeoutMilliseconds = 10000,
    [scriptblock]$Log
  )
  $query = Join-Path $env:SystemRoot 'System32\query.exe'
  $result = Invoke-BoundedRdpProcess -FilePath $query -Arguments @('session') `
    -TimeoutMilliseconds $TimeoutMilliseconds -Operation 'query session' -Log $Log
  if (-not $result.Succeeded) {
    return [pscustomobject]@{ Succeeded = $false; SessionIds = [int[]]@(); Output = ''; Error = $result.Error }
  }

  $states = if ($IncludeConnecting) { 'Active|Disc|Conn' } else { 'Active|Disc' }
  $pattern = '\s(\d+)\s+(' + $states + ')(?:\s|$)'
  $ids = @($result.Output -split "`r?`n" | ForEach-Object {
    if ($_ -match $pattern) { [int]$Matches[1] }
  } | Where-Object { $_ -ge 1 -and $_ -lt 65536 } | Sort-Object -Unique)
  return [pscustomobject]@{ Succeeded = $true; SessionIds = [int[]]$ids; Output = $result.Output; Error = $null }
}

function Stop-RDPSessions {
  [CmdletBinding()]
  param(
    [switch]$IncludeConnecting,
    [int]$QueryTimeoutMilliseconds = 10000,
    [int]$LogoffTimeoutMilliseconds = 5000,
    [scriptblock]$Log
  )
  $sessions = Get-RDPSessionInfo -IncludeConnecting:$IncludeConnecting `
    -TimeoutMilliseconds $QueryTimeoutMilliseconds -Log $Log
  if (-not $sessions.Succeeded) { return $sessions }

  $logoff = Join-Path $env:SystemRoot 'System32\logoff.exe'
  $failures = @()
  foreach ($id in $sessions.SessionIds) {
    $result = Invoke-BoundedRdpProcess -FilePath $logoff -Arguments @([string]$id) `
      -TimeoutMilliseconds $LogoffTimeoutMilliseconds -Operation "logoff session $id" -Log $Log
    if (-not $result.Succeeded) { $failures += $id }
  }
  $errorMessage = $null
  if ($failures.Count -gt 0) {
    $errorMessage = "logoff failed or timed out for session(s): $($failures -join ', ')"
  }
  return [pscustomobject]@{
    Succeeded = ($failures.Count -eq 0)
    SessionIds = $sessions.SessionIds
    Output = $sessions.Output
    Error = $errorMessage
  }
}
