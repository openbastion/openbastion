# Per-run Kerberos credentials for a clone of the pre-promoted OpenBastion domain controller.
# The password arrives on shared/run for this job only; it is consumed before RDP readiness.
[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [string]$PasswordFile
)
$ErrorActionPreference = 'Stop'
if (-not (Test-Path -LiteralPath $PasswordFile -PathType Leaf)) {
  throw 'the per-run Kerberos credential is missing from the private run material'
}
try {
  Import-Module ActiveDirectory -ErrorAction Stop
  $domain = $null
  for ($attempt = 0; $attempt -lt 120; $attempt++) {
    try {
      $domain = Get-ADDomain -ErrorAction Stop
      break
    } catch {
      if ($attempt -eq 119) { throw 'Active Directory did not become ready within 10 minutes' }
      Start-Sleep -Seconds 5
    }
  }
  if ($domain.DNSRoot -ne 'openbastion.test') {
    throw "unexpected Kerberos domain: $($domain.DNSRoot)"
  }

  $password = (Get-Content -LiteralPath $PasswordFile -Raw -ErrorAction Stop).Trim()
  if ($password.Length -lt 16) { throw 'the per-run Kerberos credential is invalid' }
  $securePassword = ConvertTo-SecureString $password -AsPlainText -Force
  # Get-ADUser -Identity throws ADIdentityNotFoundException for a new clone even with
  # -ErrorAction SilentlyContinue under the startup task's Stop preference. A filter
  # returns an empty result for the expected first-run case instead of aborting setup.
  $user = Get-ADUser -Filter "SamAccountName -eq 'krbop'" -ErrorAction Stop | Select-Object -First 1
  if ($null -eq $user) {
    # Keep the AD object returned by creation: resolving the new account again by its SAM name
    # can race the directory's first read after New-ADUser on a freshly promoted clone.
    $user = New-ADUser -Name 'krbop' -SamAccountName 'krbop' -UserPrincipalName "krbop@$($domain.DNSRoot)" `
      -AccountPassword $securePassword -Enabled $true -PasswordNeverExpires $true `
      -KerberosEncryptionType AES128, AES256 -PassThru -ErrorAction Stop
  } else {
    Set-ADAccountPassword -Identity $user -Reset -NewPassword $securePassword -ErrorAction Stop
    Set-ADUser -Identity $user -KerberosEncryptionType AES128, AES256 -ErrorAction Stop
    Set-ADAccountControl -Identity $user -PasswordNeverExpires $true -ErrorAction Stop
    Enable-ADAccount -Identity $user -ErrorAction Stop
  }

  $memberships = @(Get-ADPrincipalGroupMembership -Identity $user -ErrorAction Stop | Select-Object -ExpandProperty Name)
  foreach ($requiredGroup in @('Administrators', 'Remote Desktop Users')) {
    if ($memberships -notcontains $requiredGroup) {
      Add-ADGroupMember -Identity $requiredGroup -Members $user -ErrorAction Stop
    }
  }
  $memberships = @(Get-ADPrincipalGroupMembership -Identity $user -ErrorAction Stop | Select-Object -ExpandProperty Name)
  foreach ($requiredGroup in @('Administrators', 'Remote Desktop Users')) {
    if ($memberships -notcontains $requiredGroup) {
      throw "krbop is missing required RDP logon group: $requiredGroup"
    }
  }
} finally {
  Remove-Item -LiteralPath $PasswordFile -Force -ErrorAction SilentlyContinue
}
