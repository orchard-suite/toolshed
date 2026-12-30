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
$Markets = @(__MARKETS__) # 'name=what claude plugin marketplace add takes'
# A tool's mark holds its version, and ' service' once it runs for every
# person: it reads %ProgramData%\<name>\<name>.yaml, and starts and stops
# with `<name> install --all-users` and `<name> uninstall --all-users`.
$ServiceSettings = @{}
foreach ($s in $Services) { $n, $b = $s -split '=', 2; $ServiceSettings[$n] = $b }
$Fix = $Mode -eq 'fix'
$State = Join-Path $env:ProgramData "Toolshed\packs\$Pack"
$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$script:Lacks = @()

# Say-Failed says what failed and why. Intune keeps a remediation's
# errors, not its output, so a fix says it there too.
function Say-Failed($What) {
  Write-Output "toolshed: ${Pack}: $What"
  if ($Fix) { [Console]::Error.WriteLine("toolshed: ${Pack}: $What") }
}

# A command line's set-aside copies are `.<name>.<guid>.old` in $Bin.
function Get-Aside($Tool) {
  @(Get-ChildItem -Force -File $Bin -Filter ".$Tool.*.old" -ErrorAction SilentlyContinue)
}

# Get-Placed is when the command line's file was put in place. Windows
# keeps reporting a program renamed while it runs under the name it was
# started from, so a run of an old build and a run of the current one
# both read as the placed file; only when each started tells them apart.
# Set-Exe stamps the file's creation time as it places it, since NTFS
# hands a file made under a name just renamed away the old file's
# creation time. A file placed before that stamp has its download's
# write time, which Copy-Item keeps, so the later of the two holds.
function Get-Placed($Tool) {
  $f = Get-Item -Force -LiteralPath (Join-Path $Bin "$Tool.exe") -ErrorAction SilentlyContinue
  if (-not $f) { return $null }
  @($f.CreationTimeUtc, $f.LastWriteTimeUtc) | Sort-Object | Select-Object -Last 1
}

# Get-Running is the ids of the processes that run an old build of a
# command line: its program is the placed file or a set-aside copy, and
# it started before the placed file was put in place. With -All it is
# every process that runs the command line, whenever it started.
function Get-Running($Tool, [switch]$All) {
  $exe = Join-Path $Bin "$Tool.exe"
  $dir = $Bin.TrimEnd('\', '/')
  $at = if ($All) { $null } else { Get-Placed $Tool }
  @(Get-CimInstance Win32_Process | Where-Object {
      $p = "$($_.ExecutablePath)"
      $ours = $p -and ($p -eq $exe -or ([IO.Path]::GetDirectoryName($p) -eq $dir -and [IO.Path]::GetFileName($p) -like ".$Tool.*.old"))
      $ours -and ($All -or -not $at -or ($_.CreationDate -and ([datetime]$_.CreationDate).ToUniversalTime() -lt $at))
    } | ForEach-Object { $_.ProcessId })
}

# Clear-Aside ends every run of an old build of a command line, or with
# -All every run of it, then deletes its set-aside copies. This script
# owns what it set aside: a run left behind holds its copy's file, and
# runs an old build beside the new one.
function Clear-Aside($Tool, [switch]$All) {
  foreach ($id in Get-Running $Tool -All:$All) {
    Stop-Process -Force -Id $id -ErrorAction SilentlyContinue
  }
  foreach ($f in Get-Aside $Tool) {
    for ($i = 0; $i -lt 10 -and (Test-Path -LiteralPath $f.FullName); $i++) {
      Remove-Item -Force -ErrorAction SilentlyContinue $f.FullName
      if (Test-Path -LiteralPath $f.FullName) { Start-Sleep -Milliseconds 500 }
    }
  }
}

# Set-Exe puts a new build of a command line in place. Windows refuses
# to write over a program while it runs, a service's above all, but lets
# it be renamed: the running copy is set aside, and put back if the new
# one cannot be placed. Once the new build is in place, every run of an
# old one ends and its copy goes; a run of the new build is left alone.
function Set-Exe($Source, $Placed, $Tool) {
  $aside = $null
  if (Test-Path -LiteralPath $Placed) {
    $aside = Join-Path $Bin ".$Tool.$([guid]::NewGuid().ToString('N')).old"
    Move-Item -Force -LiteralPath $Placed -Destination $aside
  }
  try { Copy-Item -Force $Source $Placed }
  catch {
    if ($aside) { Move-Item -Force -LiteralPath $aside -Destination $Placed }
    throw
  }
  (Get-Item -Force -LiteralPath $Placed).CreationTimeUtc = [datetime]::UtcNow
  Clear-Aside $Tool
}

function Get-Served($Tool, $Release, $File, $Into) {
  $out = Join-Path $Into $File
  Invoke-WebRequest -UseBasicParsing -Uri "$Served/$Tool/$Release/$File" -OutFile $out
  $sums = (Invoke-WebRequest -UseBasicParsing -Uri "$Served/$Tool/$Release/SHA256SUMS").Content
  if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
  $want = ($sums -split "`n" | Where-Object { $_ -match "\s\*?$([regex]::Escape($File))\s*$" } | Select-Object -First 1) -split '\s+' | Select-Object -First 1
  if (-not $want -or (Get-FileHash -Algorithm SHA256 $out).Hash -ne $want.ToUpper()) { throw "checksum differs for $File" }
  $out
}

# Find-Claude is the person's Claude Code command line: where its
# installer puts it, or on their own or the machine's PATH.
function Find-Claude($AccountSid, $ProfilePath) {
  $dirs = @([IO.Path]::Combine($ProfilePath, '.local', 'bin'))
  try { $dirs += "$((Get-Item "Registry::HKEY_USERS\$AccountSid\Environment").GetValue('Path', '', 'DoNotExpandEnvironmentNames'))" -split ';' } catch {}
  $dirs += "$([Environment]::GetEnvironmentVariable('Path', 'Machine'))" -split ';'
  $local = [IO.Path]::Combine($ProfilePath, 'AppData', 'Local')
  $roaming = [IO.Path]::Combine($ProfilePath, 'AppData', 'Roaming')
  foreach ($d in $dirs) {
    if (-not $d.Trim()) { continue }
    $d = [Environment]::ExpandEnvironmentVariables(($d -replace '%USERPROFILE%', $ProfilePath -replace '%LOCALAPPDATA%', $local -replace '%APPDATA%', $roaming))
    foreach ($n in 'claude.exe', 'claude.cmd') {
      $f = [IO.Path]::Combine($d, $n)
      if (Test-Path -LiteralPath $f -PathType Leaf) { return $f }
    }
  }
  $null
}

# PersonScript runs in the person's session, as them: it installs each
# plugin they lack, adding its marketplace when they do not have it, and
# updates an old Claude Code once when it cannot read a marketplace or
# finds the plugin missing from it. It
# answers one line per plugin, `installed <plugin>` or
# `failed <plugin>: <what Claude Code said>`, and `note <text>`.
$PersonScript = @'
$ErrorActionPreference = 'Continue'
$ask = [IO.File]::ReadAllText([IO.Path]::Combine($Here, 'ask.json')) | ConvertFrom-Json
$cli = $ask.claude
function Get-Said($Answer) {
  $line = (((@($Answer) | ForEach-Object { "$_" }) -join ' ') -replace '\s+', ' ').Trim()
  if ($line.Length -gt 400) { $line = $line.Substring(0, 400) }
  $line
}
function Add-Plugin($Plugin) {
  $mkt = ($Plugin -split '@', 2)[1]
  $said = & $cli plugin marketplace update $mkt 2>&1
  if ($LASTEXITCODE -ne 0) {
    $addr = @(@($ask.markets) | Where-Object { ($_ -split '=', 2)[0] -eq $mkt } | ForEach-Object { ($_ -split '=', 2)[1] })
    if ($addr.Count -eq 0) { return @{ Market = $true; Why = (Get-Said $said) } }
    $said = & $cli plugin marketplace add $addr[0] 2>&1
    if ($LASTEXITCODE -ne 0) { return @{ Market = $true; Why = (Get-Said $said) } }
  }
  $said = & $cli plugin install $Plugin 2>&1
  if ($LASTEXITCODE -ne 0) {
    # A marketplace cached before its plugins moved can lack the plugin.
    $why = Get-Said $said
    return @{ Market = ($why -match 'not found in marketplace'); Why = $why }
  }
  $null
}
$updated = $false
foreach ($p in @($ask.plugins)) {
  $failed = Add-Plugin $p
  if ($failed -and $failed.Market -and -not $updated) {
    $updated = $true
    $said = & $cli update 2>&1
    if ($LASTEXITCODE -eq 0) { 'note Claude Code updated' } else { "note Claude Code update failed: $(Get-Said $said)" }
    $failed = Add-Plugin $p
  }
  if ($failed) { "failed ${p}: $($failed.Why)" } else { "installed $p" }
}
'@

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
  if ($Fix) { Clear-Aside $name }
  $left = Get-Aside $name
  if ($left.Count -gt 0) {
    $script:Lacks += "$name old copies ($($left.Count))"
    if ($Fix) { Say-Failed "$name old copies could not be ended and deleted: $($left.Name -join ', ')" }
  }
  $old = Get-Running $name
  if ($old.Count -gt 0) {
    $script:Lacks += "$name old runs ($($old.Count))"
    if ($Fix) { Say-Failed "$name old runs could not be ended: $($old -join ', ')" }
  }
  if (-not ((Test-Path $exe) -and ($have -replace ' service$', '') -eq $version)) {
    if (-not $Fix) { $script:Lacks += "$name $version"; continue }
    $tmp = New-Item -ItemType Directory (Join-Path $env:TEMP ([guid]::NewGuid()))
    try {
      $f = Get-Served $name $version "$name-windows-$Arch.exe" $tmp
      Set-Exe $f $exe $name
      $fresh = $true
      Write-Output "toolshed: ${Pack}: $name $version installed"
    } catch { $script:Lacks += "$name $version"; Say-Failed "$name $version failed: $($_.Exception.Message)" }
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
      # Installing it again ends the copy that runs and starts this build.
      $why = ''
      try {
        $said = & $exe install --all-users 2>&1
        if ($LASTEXITCODE -ne 0) { $why = "exit $LASTEXITCODE`: $((@($said) | ForEach-Object { "$_" }) -join ' ')".Trim() }
      } catch { $why = $_.Exception.Message }
      if (-not $why) { Write-Output "toolshed: ${Pack}: $name runs for every person" }
      else { $script:Lacks += "$name for every person"; Say-Failed "$name failed to start for every person: $why"; $svc = '' }
    }
  } elseif ($have -like '* service') {
    if (-not $Fix) { $script:Lacks += "stop $name"; continue }
    try { & $exe uninstall --all-users | Out-Null } catch {}
    Remove-Item -Force -ErrorAction SilentlyContinue $conf
    Write-Output "toolshed: ${Pack}: $name no longer runs for every person"
  }
  if ($Fix) { Set-Content -NoNewline -Path $mark -Value "$version$svc" }
}
#KEEP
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
    Clear-Aside $m.Name -All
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

  $installed = [IO.Path]::Combine($claude, 'plugins', 'installed_plugins.json')
  $Reasons = [IO.Path]::Combine($env:ProgramData, 'Toolshed', 'plugins', $Pack)
  $text = if (Test-Path $installed) { "$(Get-Content -Raw $installed)" } else { '' }
  $missing = @($Plugins | Where-Object { $text -notmatch [regex]::Escape("`"$_`"") })
  $cli = if ($missing.Count -gt 0) { Find-Claude $sid $profileDir }
  if ($missing.Count -gt 0 -and -not $cli) {
    # Without Claude Code the plugins cannot be installed, and the machine
    # does not hold the pack.
    $script:Lacks += "Claude Code (not installed; plugins wait for it: $($missing -join ', '))"
    Say-Failed "Claude Code is not installed; plugins wait for it: $($missing -join ', ')"
  } elseif ($missing.Count -gt 0 -and -not $Fix) {
    foreach ($p in $missing) {
      $why = "$(Get-Content -Raw ([IO.Path]::Combine($Reasons, $p)) -ErrorAction SilentlyContinue)".Trim()
      $script:Lacks += if ($why) { "$p ($why)" } else { $p }
    }
  } elseif ($missing.Count -gt 0) {
    # Claude Code installs a plugin as the person, so a one-time task
    # runs it in their session, writes what it said where this script
    # reads it back, and marks when it is done.
    $askDir = [IO.Path]::Combine($profileDir, 'AppData', 'Local', 'Toolshed', 'plugins', $Pack)
    New-Item -ItemType Directory -Force $askDir, $Reasons | Out-Null
    $done = [IO.Path]::Combine($askDir, 'done')
    $log = [IO.Path]::Combine($askDir, 'plugins.log')
    Remove-Item -Force -ErrorAction SilentlyContinue $done, $log
    [IO.File]::WriteAllText([IO.Path]::Combine($askDir, 'plugins.ps1'), $PersonScript)
    [IO.File]::WriteAllText([IO.Path]::Combine($askDir, 'ask.json'), (@{ claude = $cli; plugins = $missing; markets = $Markets } | ConvertTo-Json))
    $launch = "`$Here = '$($askDir -replace "'", "''")'; & ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine(`$Here, 'plugins.ps1')))) *>&1 | Out-File -Encoding utf8 ([IO.Path]::Combine(`$Here, 'plugins.log')); [IO.File]::WriteAllText([IO.Path]::Combine(`$Here, 'done'), 'done')"
    $task = "Toolshed $Pack plugins"
    $action = New-ScheduledTaskAction -Execute 'conhost.exe' -Argument "--headless powershell.exe -NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand $([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($launch)))"
    $begun = (Get-Date).AddSeconds(-2)
    Register-ScheduledTask -Force -TaskName $task -Action $action -Principal (New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive) | Out-Null
    Start-ScheduledTask -TaskName $task
    # Wait for its answer, not its state: a task just started can still
    # read Ready. One that ran and ended without an answer is told apart
    # by its last run.
    $until = (Get-Date).AddMinutes(10)
    $ended = "the task in the person's session did not answer in 10 minutes"
    while ((Get-Date) -lt $until) {
      if (Test-Path $done) { $ended = ''; break }
      Start-Sleep -Seconds 1
      $info = Get-ScheduledTaskInfo -TaskName $task
      if ((Get-ScheduledTask -TaskName $task).State -ne 'Running' -and $info.LastRunTime -ge $begun -and -not (Test-Path $done)) {
        $ended = "the task in the person's session ended with result 0x{0:X8} and no answer" -f $info.LastTaskResult
        break
      }
    }
    Unregister-ScheduledTask -TaskName $task -Confirm:$false
    $why = @{}
    $stray = @()
    foreach ($line in $(if (Test-Path $log) { [IO.File]::ReadAllLines($log) })) {
      if ($line -match '^failed (\S+): (.*)$') { $why[$Matches[1]] = $Matches[2] }
      elseif ($line -match '^note (.*)$') { Write-Output "toolshed: ${Pack}: $($Matches[1])" }
      elseif ($line -notmatch '^installed ' -and $line.Trim()) { $stray += $line.Trim() }
    }
    $text = if (Test-Path $installed) { "$(Get-Content -Raw $installed)" } else { '' }
    foreach ($p in $missing) {
      $reason = [IO.Path]::Combine($Reasons, $p)
      if ($text -match [regex]::Escape("`"$p`"")) {
        Remove-Item -Force -ErrorAction SilentlyContinue $reason
        Write-Output "toolshed: ${Pack}: plugin $p installed"
        continue
      }
      $w = if ($why[$p]) { "Claude Code said: $($why[$p])" } elseif ($stray) { "Claude Code said: $($stray -join ' ')" } elseif ($ended) { $ended } else { 'Claude Code did not install it and said nothing' }
      Set-Content -NoNewline -Path $reason -Value $w
      $script:Lacks += "$p ($w)"
      [Console]::Error.WriteLine("toolshed: ${Pack}: plugin $p failed: $w")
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
    } catch { $script:Lacks += "skill $name $version"; Say-Failed "skill $name failed: $($_.Exception.Message)" }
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
  Say-Failed "lacks $($script:Lacks -join ', ')"
  exit 1
}
Write-Output "toolshed: ${Pack}: current"
exit 0
