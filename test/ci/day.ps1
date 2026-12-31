param([int]$Hours = 24, [int]$Workers = 0, [switch]$NoTla)

Add-Type -Namespace Atoll -Name Power -MemberDefinition '[DllImport("kernel32.dll")] public static extern uint SetThreadExecutionState(uint flags);'
$bash = Join-Path (Split-Path (Split-Path (Get-Command git -ErrorAction Stop).Source)) 'bin\bash.exe'
if (-not (Test-Path $bash)) { Write-Error "Git Bash is not at $bash"; exit 2 }
$env:HOURS = $Hours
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
