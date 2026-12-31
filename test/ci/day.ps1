param([int]$Hours = 24, [int]$Minutes = 0, [int]$Workers = 0, [switch]$NoTla)

Add-Type -Namespace Atoll -Name Power -MemberDefinition '[DllImport("kernel32.dll")] public static extern uint SetThreadExecutionState(uint flags);'
$at = Split-Path (Get-Command git -ErrorAction Stop).Source
while ($at -and -not (Test-Path (Join-Path $at 'bin\bash.exe'))) { $at = Split-Path $at }
if (-not $at) { Write-Error 'Git Bash is not beside git'; exit 2 }
$bash = Join-Path $at 'bin\bash.exe'
$env:MINUTES = if ($Minutes -gt 0) { $Minutes } else { $Hours * 60 }
if ($Workers -gt 0) { $env:WORKERS = $Workers } else { Remove-Item Env:WORKERS -ErrorAction SilentlyContinue }
$env:TLA = if ($NoTla) { '0' } else { '1' }
Push-Location (Join-Path $PSScriptRoot '..\..')
try {
    [void][Atoll.Power]::SetThreadExecutionState([uint32]'0x80000001')
    & $bash test/ci/day.sh
    $code = $LASTEXITCODE
}
finally {
    [void][Atoll.Power]::SetThreadExecutionState([uint32]'0x80000000')
    Pop-Location
}
exit $code
