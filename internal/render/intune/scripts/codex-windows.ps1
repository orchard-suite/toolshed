# From 0.149.0 on, Codex on Windows reads no managed config from a
# person's profile, so the one above goes. It reads two files for the
# whole machine. requirements.toml outranks a person's own config, and
# takes only some settings: the model provider and its definition go
# there. config.toml takes every setting, as a default that a person's
# own config can change.
$MachineDir = [IO.Path]::Combine($env:ProgramData, 'OpenAI', 'Codex')
$MachineFiles = @(
  @{ Name = 'requirements.toml'; Text = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__REQUIRED__')) },
  @{ Name = 'config.toml'; Text = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__DEFAULTS__')) }
)
$Blocked = @()
foreach ($M in $MachineFiles) {
  $File = Join-Path $MachineDir $M.Name
  $WantFile = if ($M.Text) { "$Mark`n$($M.Text)" } else { '' }
  $Found = if (Test-Path -LiteralPath $File) { [IO.File]::ReadAllText($File) } else { $null }
  if ($null -ne $Found -and -not $Found.StartsWith($Mark, [StringComparison]::Ordinal)) {
    if ($WantFile) { $Blocked += "$File is there and not Toolshed's, so it is left as it is" }
  } elseif ($WantFile -and $Found -cne $WantFile) {
    $Wrong += "Codex $($M.Name) $(if ($null -eq $Found) { 'missing' } else { 'differs' })"
    if ($Mode -eq 'fix') {
      New-Item -Force -ItemType Directory -Path $MachineDir | Out-Null
      [IO.File]::WriteAllText($File, $WantFile, $Utf8)
    }
  } elseif (-not $WantFile -and $null -ne $Found) {
    $Wrong += "Codex $($M.Name) no longer wanted"
    if ($Mode -eq 'fix') { Remove-Item -Force -LiteralPath $File }
  }
}
# A machine's policy can send Codex to another requirements file.
$Elsewhere = (Get-ItemProperty -Path 'HKLM:\SOFTWARE\Policies\OpenAI\Codex' -Name RequirementsPath -ErrorAction SilentlyContinue).RequirementsPath
if ($MachineFiles[0].Text -and $Elsewhere -and $Elsewhere -ne (Join-Path $MachineDir 'requirements.toml')) {
  $Blocked += "the machine's policy has Codex read $Elsewhere, not the requirements.toml written here"
}
# Someone has to settle these, so the fix fails and says why where Intune
# keeps it. The rest is written by now.
if ($Blocked) {
  $Wrong += $Blocked
  if ($Mode -eq 'fix') {
    Write-Output "toolshed: $($Wrong -join '; ')"
    [Console]::Error.WriteLine("toolshed: $($Blocked -join '; ')")
    exit 1
  }
}

