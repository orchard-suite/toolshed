# What lets the keeper keep this machine's tools. It runs as each person
# and asks Toolshed itself; this script places the helper Claude Code
# starts with, a copy of the keeper.
$Keeper = Join-Path $Bin '__KEEPER__.exe'
$HelperName = [IO.Path]::GetFileNameWithoutExtension('__HELPER__')
$Helper = Join-Path $Bin "$HelperName.exe"
$same = (Test-Path $Keeper) -and (Test-Path $Helper) -and (Get-FileHash $Keeper).Hash -eq (Get-FileHash $Helper).Hash
if ((Test-Path $Keeper) -and -not $same) {
  if ($Fix) {
    try { Set-Exe $Keeper $Helper $HelperName; Write-Output "toolshed: $HelperName placed" }
    catch { $script:Lacks += $HelperName; Say-Failed "$HelperName failed: $($_.Exception.Message)" }
  } else { $script:Lacks += $HelperName }
}

# Once the keeper has kept this person's tools, this script takes over
# what the packs installed, and below it removes what it does not list.
$person = (Get-CimInstance Win32_ComputerSystem).UserName
if ('__ALONE__' -eq 'yes' -and $person) {
  $personSid = (New-Object Security.Principal.NTAccount $person).Translate([Security.Principal.SecurityIdentifier]).Value
  $personDir = (Get-CimInstance Win32_UserProfile | Where-Object SID -eq $personSid).LocalPath
  if (Test-Path -LiteralPath ([IO.Path]::Combine($personDir, 'AppData', 'Local', 'tender', 'toolshed', 'kept.json'))) {
    foreach ($m in Get-ChildItem -File -Path (Join-Path $env:ProgramData 'Toolshed\packs\*\*') -ErrorAction SilentlyContinue) {
      if ($m.Directory.Name -eq $Pack -or $wantTools.ContainsKey($m.Name)) { continue }
      if ($Fix) { Move-Item -Force -LiteralPath $m.FullName -Destination (Join-Path $State $m.Name) } else { $script:Lacks += "remove $($m.Name)" }
    }
  }
}
