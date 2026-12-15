# Toolshed: keeps one pack's command lines on this machine, and its Claude
# Code plugins and skills for the person signed in. Runs as SYSTEM, each
# day, as detection (exit 1 when anything is missing) and as remediation.
# Rendered by `toolshed intune`; a change made here is replaced on its
# next apply.
$ErrorActionPreference = 'Stop'
$Mode = '__MODE__'
$Pack = '__PACK__'
$Served = '__SERVED__'
$Bin = '__BIN__'
$Tools = @(__TOOLS__)     # 'name=version'
$Plugins = @(__PLUGINS__) # 'name@marketplace'
$Skills = @(__SKILLS__)   # 'name=version'
$Services = @(__SERVICES__) # 'name=its settings, base64'
# A tool's mark holds its version, and ' service' once it runs for every
# person: it reads %ProgramData%\<name>\<name>.yaml, and starts and stops
# with `<name> install --all-users` and `<name> uninstall --all-users`.
$ServiceSettings = @{}
foreach ($s in $Services) { $n, $b = $s -split '=', 2; $ServiceSettings[$n] = $b }
$Fix = $Mode -eq 'fix'
$State = Join-Path $env:ProgramData "Toolshed\packs\$Pack"
$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$script:Lacks = @()

function Get-Served($Tool, $Release, $File, $Into) {
  $out = Join-Path $Into $File
  Invoke-WebRequest -UseBasicParsing -Uri "$Served/$Tool/$Release/$File" -OutFile $out
  $sums = (Invoke-WebRequest -UseBasicParsing -Uri "$Served/$Tool/$Release/SHA256SUMS").Content
  if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
  $want = ($sums -split "`n" | Where-Object { $_ -match "\s\*?$([regex]::Escape($File))\s*$" } | Select-Object -First 1) -split '\s+' | Select-Object -First 1
  if (-not $want -or (Get-FileHash -Algorithm SHA256 $out).Hash -ne $want.ToUpper()) { throw "checksum differs for $File" }
  $out
}

# Command lines, for every user.
New-Item -ItemType Directory -Force $State, $Bin | Out-Null
$wantTools = @{}
foreach ($t in $Tools) {
  $name, $version = $t -split '=', 2
  $wantTools[$name] = $true
  $exe = Join-Path $Bin "$name.exe"
  $mark = Join-Path $State $name
  $have = "$(Get-Content -Raw $mark -ErrorAction SilentlyContinue)"
  $fresh = $false
  if (-not ((Test-Path $exe) -and ($have -replace ' service$', '') -eq $version)) {
    if (-not $Fix) { $script:Lacks += "$name $version"; continue }
    $tmp = New-Item -ItemType Directory (Join-Path $env:TEMP ([guid]::NewGuid()))
    try {
      $f = Get-Served $name $version "$name-windows-$Arch.exe" $tmp
      Copy-Item -Force $f $exe
      $fresh = $true
      Write-Output "toolshed: ${Pack}: $name $version installed"
    } catch { $script:Lacks += "$name $version"; Write-Output "toolshed: ${Pack}: $name $version failed: $($_.Exception.Message)" }
    finally { Remove-Item -Recurse -Force $tmp }
    if (-not $fresh) { continue }
  }
  $svc = ''
  $conf = Join-Path $env:ProgramData "$name\$name.yaml"
  if ($ServiceSettings.ContainsKey($name)) {
    $svc = ' service'
    $body = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($ServiceSettings[$name]))
    $onDisk = "$(Get-Content -Raw $conf -ErrorAction SilentlyContinue)"
    if ($fresh -or $have -ne "$version service" -or $onDisk -ne $body) {
      if (-not $Fix) { $script:Lacks += "$name for every person"; continue }
      New-Item -ItemType Directory -Force (Split-Path $conf) | Out-Null
      [IO.File]::WriteAllText($conf, $body)
      $started = $false
      try { & $exe install --all-users | Out-Null; $started = $LASTEXITCODE -eq 0 } catch { $started = $false }
      if ($started) { Write-Output "toolshed: ${Pack}: $name runs for every person" }
      else { $script:Lacks += "$name for every person"; Write-Output "toolshed: ${Pack}: $name failed to start for every person"; $svc = '' }
    }
  } elseif ($have -like '* service') {
    if (-not $Fix) { $script:Lacks += "stop $name"; continue }
    try { & $exe uninstall --all-users | Out-Null } catch {}
    Remove-Item -Force -ErrorAction SilentlyContinue $conf
    Write-Output "toolshed: ${Pack}: $name no longer runs for every person"
  }
  if ($Fix) { Set-Content -NoNewline -Path $mark -Value "$version$svc" }
}
foreach ($m in Get-ChildItem -File $State -ErrorAction SilentlyContinue) {
  if ($wantTools.ContainsKey($m.Name)) { continue }
  if (-not $Fix) { $script:Lacks += "remove $($m.Name)"; continue }
  $was = "$(Get-Content -Raw $m.FullName)"
  Remove-Item -Force $m.FullName
  $others = Get-ChildItem -File (Join-Path $env:ProgramData "Toolshed\packs\*\$($m.Name)") -ErrorAction SilentlyContinue
  if (-not $others) {
    $gone = Join-Path $Bin "$($m.Name).exe"
    if ($was -like '* service') {
      try { & $gone uninstall --all-users | Out-Null } catch {}
      Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $env:ProgramData "$($m.Name)\$($m.Name).yaml")
    }
    Remove-Item -Force -ErrorAction SilentlyContinue $gone
  }
  Write-Output "toolshed: ${Pack}: $($m.Name) removed"
}
if ($Tools.Count -gt 0) {
  $path = [Environment]::GetEnvironmentVariable('Path', 'Machine')
  if (($path -split ';') -notcontains $Bin) {
    if ($Fix) { [Environment]::SetEnvironmentVariable('Path', "$path;$Bin", 'Machine') } else { $script:Lacks += 'PATH' }
  }
}

# Plugins and skills, for the person signed in.
$user = (Get-CimInstance Win32_ComputerSystem).UserName
if (($Plugins.Count -gt 0 -or $Skills.Count -gt 0) -and $user) {
  $sid = (New-Object Security.Principal.NTAccount $user).Translate([Security.Principal.SecurityIdentifier]).Value
  $profileDir = (Get-CimInstance Win32_UserProfile | Where-Object SID -eq $sid).LocalPath
  $claude = Join-Path $profileDir '.claude'

  $installed = Join-Path $claude 'plugins\installed_plugins.json'
  $text = if (Test-Path $installed) { Get-Content -Raw $installed } else { '' }
  $missing = @($Plugins | Where-Object { $text -notmatch [regex]::Escape("`"$_`"") })
  if ($missing.Count -gt 0 -and (Test-Path $claude)) {
    if (-not $Fix) { $script:Lacks += $missing }
    else {
      # Claude Code installs a plugin as the person, so a one-time task
      # runs it in their session, then goes.
      $cmds = ($missing | ForEach-Object { "claude plugin marketplace update $($_.Split('@')[1]); claude plugin install $_" }) -join '; '
      $task = "Toolshed $Pack plugins"
      $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument "--headless powershell.exe -NoProfile -WindowStyle Hidden -Command `"$cmds`""
      Register-ScheduledTask -Force -TaskName $task -Action $action -Principal (New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive) | Out-Null
      Start-ScheduledTask -TaskName $task
      $until = (Get-Date).AddMinutes(5)
      while ((Get-ScheduledTask -TaskName $task).State -eq 'Running' -and (Get-Date) -lt $until) { Start-Sleep 5 }
      Unregister-ScheduledTask -TaskName $task -Confirm:$false
      Write-Output "toolshed: ${Pack}: plugins asked for: $($missing -join ' ')"
    }
  }

  $skillsDir = Join-Path $claude 'skills'
  $wantSkills = @{}
  foreach ($s in $Skills) {
    $name, $version = $s -split '=', 2
    $wantSkills[$name] = $true
    $dir = Join-Path $skillsDir $name
    $mark = Join-Path $dir '.toolshed'
    if ((Test-Path (Join-Path $dir 'SKILL.md')) -and (Get-Content $mark -ErrorAction SilentlyContinue) -eq "pack=$Pack version=$version") { continue }
    if (-not $Fix) { $script:Lacks += "skill $name $version"; continue }
    $tmp = New-Item -ItemType Directory (Join-Path $env:TEMP ([guid]::NewGuid()))
    try {
      $zip = Get-Served $name $version "$name.zip" $tmp
      Expand-Archive -Force $zip (Join-Path $tmp 'x')
      if (-not (Test-Path (Join-Path $tmp 'x\SKILL.md'))) { throw "$name.zip holds no SKILL.md" }
      if ((Test-Path $dir) -and -not (Test-Path $mark)) {
        $kept = Join-Path $claude 'skills-replaced'
        New-Item -ItemType Directory -Force $kept | Out-Null
        Move-Item $dir (Join-Path $kept "$name-$(Get-Date -Format yyyyMMddHHmmss)")
      }
      Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $dir
      New-Item -ItemType Directory -Force $skillsDir | Out-Null
      Move-Item (Join-Path $tmp 'x') $dir
      Set-Content -NoNewline -Path $mark -Value "pack=$Pack version=$version"
      Write-Output "toolshed: ${Pack}: skill $name $version installed"
    } catch { $script:Lacks += "skill $name $version"; Write-Output "toolshed: ${Pack}: skill $name failed: $($_.Exception.Message)" }
    finally { Remove-Item -Recurse -Force $tmp }
  }
  foreach ($mark in Get-ChildItem -Force (Join-Path $skillsDir '*\.toolshed') -ErrorAction SilentlyContinue) {
    $name = Split-Path -Leaf $mark.DirectoryName
    if ($wantSkills.ContainsKey($name) -or (Get-Content $mark.FullName) -notmatch "^pack=$([regex]::Escape($Pack)) ") { continue }
    if (-not $Fix) { $script:Lacks += "remove skill $name"; continue }
    Remove-Item -Recurse -Force $mark.DirectoryName
    Write-Output "toolshed: ${Pack}: skill $name removed"
  }
}

if ($script:Lacks.Count -gt 0) {
  Write-Output "toolshed: ${Pack}: lacks $($script:Lacks -join ', ')"
  exit 1
}
Write-Output "toolshed: ${Pack}: current"
exit 0
