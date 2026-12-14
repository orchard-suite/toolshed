# Toolshed: keeps Claude Code's managed settings in the machine's policy.
# Runs as SYSTEM, as detection (exit 1 when they differ) and as
# remediation. Rendered by `toolshed intune`; a change made here is
# replaced on its next apply.
$ErrorActionPreference = 'Stop'
$Mode = '__MODE__'
$Want = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('__SETTINGS__'))
$Key = 'HKLM:\SOFTWARE\Policies\ClaudeCode'
$Have = (Get-ItemProperty -Path $Key -Name Settings -ErrorAction SilentlyContinue).Settings
if ($Have -eq $Want) { Write-Output 'toolshed: Claude Code policy current'; exit 0 }
if ($Mode -ne 'fix') { Write-Output 'toolshed: Claude Code policy differs'; exit 1 }
New-Item -Force -Path $Key | Out-Null
Set-ItemProperty -Path $Key -Name Settings -Value $Want -Type String
Write-Output 'toolshed: Claude Code policy written'
exit 0
