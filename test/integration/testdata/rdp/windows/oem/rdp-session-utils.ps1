# Windows Terminal Services session management. WTS APIs avoid localized/interactive
# WTS APIs avoid localized command output and work from SYSTEM scheduled tasks.
$wtsSource = @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Threading.Tasks;

public static class OpenBastionWTS {
    public enum ConnectState {
        Active = 0, Connected = 1, ConnectQuery = 2, Shadow = 3,
        Disconnected = 4, Idle = 5, Listen = 6, Reset = 7, Down = 8, Init = 9
    }
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct SessionInfo {
        public int SessionID;
        [MarshalAs(UnmanagedType.LPWStr)] public string pWinStationName;
        public ConnectState State;
    }
    [DllImport("Wtsapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool WTSEnumerateSessions(IntPtr server, int reserved, int version, out IntPtr sessions, out int count);
    [DllImport("Wtsapi32.dll")]
    private static extern void WTSFreeMemory(IntPtr memory);
    [DllImport("Wtsapi32.dll", SetLastError = true)]
    private static extern bool WTSLogoffSession(IntPtr server, int sessionId, bool wait);

    public static object[] Enumerate() {
        IntPtr buffer = IntPtr.Zero;
        int count = 0;
        if (!WTSEnumerateSessions(IntPtr.Zero, 0, 1, out buffer, out count))
            throw new Win32Exception(Marshal.GetLastWin32Error(), "WTSEnumerateSessions failed");
        try {
            var result = new List<object>();
            int size = Marshal.SizeOf(typeof(SessionInfo));
            for (int i = 0; i < count; i++) {
                var item = (SessionInfo)Marshal.PtrToStructure(IntPtr.Add(buffer, i * size), typeof(SessionInfo));
                result.Add(new { SessionId = item.SessionID, StationName = item.pWinStationName ?? "", State = item.State.ToString() });
            }
            return result.ToArray();
        } finally { if (buffer != IntPtr.Zero) WTSFreeMemory(buffer); }
    }
    public static void Logoff(int sessionId) {
        if (!WTSLogoffSession(IntPtr.Zero, sessionId, false))
            throw new Win32Exception(Marshal.GetLastWin32Error(), "WTSLogoffSession failed for session " + sessionId);
    }
    // Keep thread-pool work entirely in compiled C#. A PowerShell scriptblock wrapped
    // in Func<T> can be invoked on a worker thread without a usable PowerShell runspace.
    public static Task<object[]> EnumerateAsync() {
        return Task.Run(() => Enumerate());
    }
    public static Task LogoffAsync(int sessionId) {
        return Task.Run(() => Logoff(sessionId));
    }
}
'@
if (-not ('OpenBastionWTS' -as [type])) { Add-Type -TypeDefinition $wtsSource -ErrorAction Stop }

function Write-RDPSessionDiagnostic {
  param([scriptblock]$Log, [string]$Message)
  if ($Log) { try { & $Log $Message } catch {} } else { Write-Warning $Message }
}

function Invoke-RDPNativeLogoff {
  param([int]$SessionId, [int]$TimeoutMilliseconds = 5000)
  $task = [OpenBastionWTS]::LogoffAsync($SessionId)
  if (-not $task.AsyncWaitHandle.WaitOne($TimeoutMilliseconds)) {
    throw "WTSLogoffSession timed out after $TimeoutMilliseconds ms for session $SessionId"
  }
  # GetAwaiter().GetResult() unwraps the original native/Win32 exception.
  $task.GetAwaiter().GetResult()
}

function Wait-RDPMachinePolicy {
  [CmdletBinding()]
  param(
    [datetime]$Since,
    [int]$TimeoutSeconds = 600,
    [int]$PollIntervalSeconds = 5,
    [scriptblock]$Log
  )
  if ($Since -eq [datetime]::MinValue -or $TimeoutSeconds -lt 1 -or $PollIntervalSeconds -lt 0) {
    throw 'invalid machine Group Policy readiness parameters'
  }
  $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
  do {
    $events = @(Get-WinEvent -FilterHashtable @{
      LogName = 'Microsoft-Windows-GroupPolicy/Operational'
      Id = 8000
      StartTime = $Since
    } -ErrorAction SilentlyContinue)
    foreach ($event in $events) {
      try {
        [xml]$record = $event.ToXml()
        $data = @{}
        foreach ($item in $record.SelectNodes("//*[local-name()='Data']")) {
          $data[$item.GetAttribute('Name')] = $item.InnerText
        }
        if ($data['IsMachine'] -eq '1' -and $data['ErrorCode'] -eq '0' -and $event.TimeCreated -ge $Since) {
          $message = "machine Group Policy completed successfully at $($event.TimeCreated.ToUniversalTime().ToString('o'))"
          if ($Log) { try { & $Log $message } catch {} }
          return $true
        }
      } catch {
        # Ignore malformed/unrelated event records; only a successful machine event is readiness.
      }
    }
    if ([DateTime]::UtcNow -ge $deadline) {
      throw "machine Group Policy did not complete successfully within $TimeoutSeconds seconds after boot"
    }
    if ($PollIntervalSeconds -gt 0) { Start-Sleep -Seconds $PollIntervalSeconds }
  } while ($true)
}

function Get-RDPLogoffSessionIds {
  [CmdletBinding()]
  param([object[]]$Sessions, [switch]$IncludeConnecting, [switch]$ExcludeConsole)
  $states = if ($IncludeConnecting) { @('Active','Connected','ConnectQuery','Shadow','Disconnected','Init') } else { @('Active','Disconnected') }
  # WTS reports an interactive console logon as Connected, not Active. A Connected RDP-Tcp
  # station is still negotiating and must not be logged off during the normal startup cleanup.
  # A console-profile journey can explicitly preserve that operator session while clearing the
  # disconnected RDP sessions created by protocol-isolation probes.
  $ids = @($Sessions | Where-Object {
    $_.SessionId -gt 0 -and (-not $ExcludeConsole -or $_.StationName -ne 'Console') -and (
      $states -contains $_.State -or
      (-not $IncludeConnecting -and $_.StationName -eq 'Console' -and $_.State -eq 'Connected')
    )
  } | ForEach-Object { [int]$_.SessionId } | Sort-Object -Unique)
  return [int[]]$ids
}

function Get-RDPSessionInfo {
  [CmdletBinding()]
  param([switch]$IncludeConnecting, [switch]$ExcludeConsole, [int]$TimeoutMilliseconds = 10000, [scriptblock]$Log)
  $result = [ordered]@{ Succeeded = $false; SessionIds = [int[]]@(); Output = ''; Error = $null }
  try {
    $task = [OpenBastionWTS]::EnumerateAsync()
    if (-not $task.AsyncWaitHandle.WaitOne($TimeoutMilliseconds)) { throw "WTSEnumerateSessions timed out after $TimeoutMilliseconds ms" }
    $sessions = $task.GetAwaiter().GetResult()
    $ids = Get-RDPLogoffSessionIds -Sessions $sessions -IncludeConnecting:$IncludeConnecting -ExcludeConsole:$ExcludeConsole
    $result.Succeeded = $true
    $result.SessionIds = [int[]]$ids
    $result.Output = ($sessions | ForEach-Object { "session=$($_.SessionId) station=$($_.StationName) state=$($_.State)" }) -join "`n"
  } catch {
    $result.Error = if ($task -and $task.IsFaulted) { $task.Exception.GetBaseException().Message } else { $_.Exception.GetBaseException().Message }
    Write-RDPSessionDiagnostic -Log $Log -Message "WTS session enumeration failed: $($result.Error)"
  }
  return [pscustomobject]$result
}

function Stop-RDPSessions {
  [CmdletBinding()]
  param([switch]$IncludeConnecting, [switch]$ExcludeConsole, [int]$QueryTimeoutMilliseconds = 10000,
        [int]$LogoffTimeoutMilliseconds = 5000,
        [int]$SessionRemovalTimeoutMilliseconds = 15000, [scriptblock]$Log)
  $sessionArgs = @{ IncludeConnecting = $IncludeConnecting; TimeoutMilliseconds = $QueryTimeoutMilliseconds; Log = $Log }
  if ($ExcludeConsole) { $sessionArgs.ExcludeConsole = $true }
  $sessions = Get-RDPSessionInfo @sessionArgs
  if (-not $sessions.Succeeded) { return $sessions }
  $failures = @()
  foreach ($id in $sessions.SessionIds) {
    try {
      Invoke-RDPNativeLogoff -SessionId $id -TimeoutMilliseconds $LogoffTimeoutMilliseconds
      # WTSLogoffSession(wait:false) is asynchronous. Confirm that Windows removed this session.
      $deadline = [DateTime]::UtcNow.AddMilliseconds($SessionRemovalTimeoutMilliseconds)
      do {
        Start-Sleep -Milliseconds 250
        $current = Get-RDPSessionInfo -IncludeConnecting -TimeoutMilliseconds $QueryTimeoutMilliseconds -Log $Log
        if (-not $current.Succeeded) { throw "could not verify session $id termination: $($current.Error)" }
        if ($current.SessionIds -notcontains $id) { break }
      } while ([DateTime]::UtcNow -lt $deadline)
      if ($current.SessionIds -contains $id) { throw "session $id remained present after logoff" }
    } catch {
      $failures += "$id ($($_.Exception.Message))"
      Write-RDPSessionDiagnostic -Log $Log -Message "logoff session $id failed: $($_.Exception.Message)"
    }
  }
  $errorMessage = if ($failures.Count) { "logoff failed or timed out: $($failures -join '; ')" } else { $null }
  return [pscustomobject]@{ Succeeded = ($failures.Count -eq 0); SessionIds = $sessions.SessionIds; Output = $sessions.Output; Error = $errorMessage }
}
