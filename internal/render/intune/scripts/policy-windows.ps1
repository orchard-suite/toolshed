# Toolshed: keeps the harnesses' managed settings on the machine: Claude
# Code's in the machine's policy, and Codex's managed config in each
# person's profile, where Codex reads it on Windows. Runs as SYSTEM, as
# detection (exit 1 when anything differs) and as remediation. Rendered
# by `toolshed intune`; a change made here is replaced on its next apply.
$ErrorActionPreference = 'Stop'
$Mode = '__MODE__'
$Want = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__SETTINGS__'))
# Codex's managed config, or empty: then a config this script wrote is
# removed, and one anyone else wrote is left alone.
$Codex = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__CODEX__'))
$Mark = '# Written by Toolshed from the estate''s shed file. A change made here is replaced.'
$Key = 'HKLM:\SOFTWARE\Policies\ClaudeCode'
$Wrong = @()

# On a machine Tender keeps, the settings also name the helper Claude Code
# starts with, but only once it is there and answers: Claude Code does not
# start while its settings name a helper that is missing.
$Helper = '__HELPER__'
if ($Helper -and (Test-Path -LiteralPath $Helper)) {
  $said = & { $ErrorActionPreference = 'Continue'; & $Helper 2>$null }
  if ($LASTEXITCODE -eq 0 -and $said) { $Want = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__STARTED__')) }
}

$Have = (Get-ItemProperty -Path $Key -Name Settings -ErrorAction SilentlyContinue).Settings
if ($Have -cne $Want) {
  # Whether the value is gone or holds something else: a report shows
  # which.
  $Wrong += if ($null -eq $Have) { 'Claude Code policy missing' } else { "Claude Code policy differs: holds $("$Have".Length) characters, wants $($Want.Length)" }
  if ($Mode -eq 'fix') {
    New-Item -Force -Path $Key | Out-Null
    Set-ItemProperty -Path $Key -Name Settings -Value $Want -Type String
  }
}

$Utf8 = New-Object Text.UTF8Encoding $false
$WantCodex = if ($Codex) { "$Mark`n$Codex" } else { '' }
$Profiles = Get-CimInstance Win32_UserProfile | Where-Object { -not $_.Special -and $_.LocalPath -and (Test-Path -LiteralPath $_.LocalPath) }
foreach ($P in $Profiles) {
  $Dir = Join-Path $P.LocalPath '.codex'
  $File = Join-Path $Dir 'managed_config.toml'
  $Found = if (Test-Path -LiteralPath $File) { [IO.File]::ReadAllText($File) } else { $null }
  $Ours = $null -ne $Found -and $Found.StartsWith($Mark)
  if ($WantCodex -and $Found -cne $WantCodex) {
    $Wrong += "Codex config for $(Split-Path -Leaf $P.LocalPath) $(if ($null -eq $Found) { 'missing' } else { 'differs' })"
    if ($Mode -eq 'fix') {
      New-Item -Force -ItemType Directory -Path $Dir | Out-Null
      [IO.File]::WriteAllText($File, $WantCodex, $Utf8)
    }
  } elseif (-not $WantCodex -and $Ours) {
    $Wrong += "Codex config for $(Split-Path -Leaf $P.LocalPath) no longer wanted"
    if ($Mode -eq 'fix') { Remove-Item -Force -LiteralPath $File }
  }
}

#KEEP
if (-not $Wrong) { Write-Output 'toolshed: managed settings current'; exit 0 }
if ($Mode -ne 'fix') { Write-Output "toolshed: $($Wrong -join '; ')"; exit 1 }
Write-Output "toolshed: managed settings written; they were: $($Wrong -join '; ')"
exit 0
