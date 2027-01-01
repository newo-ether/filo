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
$locales = 'en-US zh-Hans zh-Hant-HK ja-JP ko-KR de-AT es-MX fr-CA pl-PL pt-BR ru-RU vi-VN ar-EG'.Split(' ')
$bootstrap = Join-Path $PSScriptRoot '..\..\install.ps1'
$ast=[Management.Automation.Language.Parser]::ParseFile((Resolve-Path $bootstrap).Path,[ref]$null,[ref]$null)
foreach ($fn in $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -like 'Get-FiloBootstrap*'},$false)) {
    . ([scriptblock]::Create($fn.Extent.Text))
}
$FiloBootstrapMessages = Get-FiloBootstrapMessages
foreach ($row in $FiloMessages.PSObject.Properties) {
    if ($row.Value.Count -ne 13 -or @($row.Value | Where-Object { !$_ }).Count) { throw "Invalid translations: $($row.Name)" }
}
for ($i=0; $i -lt 13; $i++) {
    $FiloLanguage=Get-FiloLanguage $locales[$i]
    $FiloBootstrapLanguage=Get-FiloBootstrapLanguage $locales[$i]
    if ($FiloLanguage -ne $i -or $FiloBootstrapLanguage -ne $i) {throw "Locale mismatch $i"}
    foreach ($property in $FiloBootstrapMessages.PSObject.Properties) {
        if ((Get-FiloBootstrapText $property.Name) -cne (Get-FiloText $property.Name)) {throw 'Bootstrap catalog drift'}
    }
    foreach ($style in @($true,$false)) {
        $theme.Ansi=$style; $lines.Clear()
        Write-FiloUiCard -Title (Get-FiloText complete) -Rows @([pscustomobject]@{Label=(Get-FiloText tokenFile);Value='fixture'})
        if (!($lines -join "`n").Contains((Get-FiloText tokenFile))) {throw 'Missing translated label'}
    }
    if ((Get-FiloWidth (Limit-FiloText (Get-FiloText keys) 19)) -gt 19) { throw 'Translated label overflow' }
}
if ((Get-FiloLanguage 'zh_MO.UTF-8') -ne 2 -or (Get-FiloLanguage 'it-IT') -ne 0) {throw 'Locale fallback failed'}
'PASS: plain and ANSI banners, success/failure/info summaries, 13 locales and output stream isolation'
