<#
.SYNOPSIS
Run the PowerShell installer and lifecycle tests without Node.js.
.DESCRIPTION
Each fixture is self-contained: it stubs the Windows cmdlets it needs and dot-sources
the real delivery script under test. Fixtures run in a fresh non-interactive process
of the invoking PowerShell edition with the inherited module path removed.
On Windows PowerShell, also exercise the portable installer fixtures on PowerShell 7
when available. Invoke from pwsh directly to test only that edition.
.PARAMETER Only
Run only these fixtures, given by their base name without the .test.ps1 suffix.
.PARAMETER TimeoutSeconds
Per-fixture wall-clock limit.
#>
param(
    [string[]]$Only,
    [int]$TimeoutSeconds = 60
)
$ErrorActionPreference='Stop'
# Two fixtures are opt-in and never part of the default sweep: desktop-runtime needs an
# interactive desktop account, and installer-lifecycle registers a temporary real service,
# so it needs -FiloPath plus a service manager binary.
$names = @('build-source-identity','client-selection','source-selection','desktop-identity','claude-identity','claude-components','provider-components','dsh-service','hidden-runner','host-lifecycle',
    'installer-entry','installer-files','installer-ui','installer-layout','installer-locking','installer-task-stop','release-bootstrap',
    'installer-transaction','service-state','uninstall-transaction','worker-update')
if ($Only) { $names = @($names | Where-Object { $Only -contains $_ }) }
if (-not $names.Count) { throw 'No matching Filo installer fixture' }
$powershell = if ($PSEdition -eq 'Core') { Join-Path $PSHOME 'pwsh.exe' }
              else { Join-Path $PSHOME 'powershell.exe' }
Write-Host ('Test host: ' + $powershell + ' ' + $PSVersionTable.PSVersion)
$failures = [Collections.Generic.List[string]]::new()
foreach ($name in $names) {
    $path = Join-Path $PSScriptRoot ('tests\' + $name + '.test.ps1')
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        $failures.Add($name + ': missing fixture')
        Write-Host ('FAIL  ' + $name) -ForegroundColor Red
        continue
    }
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $powershell
    $start.Arguments = '-NoProfile -NonInteractive -File "' + $path + '"'
    $start.WorkingDirectory = $PSScriptRoot
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    foreach ($key in @($start.EnvironmentVariables.Keys)) {
        if ($key -ieq 'PSModulePath') { $start.EnvironmentVariables.Remove($key) }
    }
    $process = [Diagnostics.Process]::new()
    $process.StartInfo = $start
    $code = $null; $text = ''; $errors = ''
    try {
        if (-not $process.Start()) { throw 'Cannot start the test host for ' + $name }
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        if (-not $process.WaitForExit($TimeoutSeconds * 1000)) {
            $process.Kill()
            $failures.Add($name + ': timed out after ' + $TimeoutSeconds + ' seconds')
            Write-Host ('FAIL  ' + $name) -ForegroundColor Red
            continue
        }
        $code = $process.ExitCode
        $text = $stdout.GetAwaiter().GetResult()
        $errors = $stderr.GetAwaiter().GetResult()
    } finally { $process.Dispose() }
    if ($code -ne 0) {
        $failures.Add($name + ': exit ' + $code + [Environment]::NewLine + $text + $errors)
        Write-Host ('FAIL  ' + $name) -ForegroundColor Red
    } else {
        Write-Host ('ok    ' + $name)
    }
}
if ($failures.Count) {
    Write-Host ''
    foreach ($failure in $failures) { Write-Host $failure -ForegroundColor Red }
    throw ('Filo installer tests failed: ' + $failures.Count + ' of ' + $names.Count)
}
Write-Host ('Filo installer tests passed: ' + $names.Count)

if ($PSEdition -eq 'Desktop') {
    $portable = @($names | Where-Object { $_ -in @('client-selection','installer-entry','installer-files','installer-ui','installer-transaction','release-bootstrap') })
    if ($portable.Count) {
        $pwsh = Get-Command pwsh.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($pwsh) {
            # -File cannot bind a string array from a native command line. Only pass
            # fixture names from the closed list above, never raw command arguments.
            Push-Location -LiteralPath $PSScriptRoot
            try {
                & $pwsh.Source -NoProfile -NonInteractive -Command ('.\run-windows-tests.ps1 -TimeoutSeconds ' + $TimeoutSeconds + ' -Only ' + ($portable -join ','))
                if ($LASTEXITCODE -ne 0) { throw 'PowerShell 7 installer checks failed' }
            } finally { Pop-Location }
        } elseif ($env:GITHUB_ACTIONS -eq 'true') {
            throw 'PowerShell 7 is required for Windows installer CI'
        } else {
            Write-Host 'Skipped PowerShell 7 installer checks: pwsh.exe not found.'
        }
    }
}
