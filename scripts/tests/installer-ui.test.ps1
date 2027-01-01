$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\windows\Install-UI.ps1')

# CI normally redirects stdout. Exercise the interactive format strings too.
$theme = Get-FiloUiTheme
function Get-FiloUiTheme { return $theme }
$lines = [Collections.Generic.List[string]]::new()
function Write-Host { param([string]$Object, [string]$ForegroundColor) $lines.Add($Object) }
foreach ($ansi in @($true, $false)) {
    $theme.Ansi = $ansi
    $theme.Bold = if ($ansi) { '<bold>' } else { '' }
    $theme.White = if ($ansi) { '<white>' } else { '' }
    $prefix = $theme.Bold + $theme.White
    $lines.Clear()
    Write-FiloUiBanner -Title 'Filo' -Subtitle 'Fixture' -Meta 'x64'
    if (-not ($lines -join "`n").Contains($prefix + 'Filo')) { throw 'Banner title or formatting missing' }
    foreach ($tone in @('ok','err','info')) {
        $lines.Clear()
        $title = "Result $tone"
        $rows = @([pscustomobject]@{ Label = 'Test'; Value = 'literal {9}' })
        $output = @(Write-FiloUiCard -Title $title -Tone $tone -Rows $rows -Footer @('Footer'))
        $rendered = $lines -join "`n"
        if ($output.Count -or -not $rendered.Contains($prefix + $title) -or
            -not $rendered.Contains('literal {9}') -or -not $rendered.Contains('Footer')) {
            throw "Unexpected card output for ANSI=$ansi tone=$tone"
        }
    }
}
'PASS: plain and ANSI banners, success/failure/info summaries and output stream isolation'
