$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\windows\Client-Selection.ps1')
function Assert($Condition, $Message) { if (-not $Condition) { throw $Message } }
function Rejects([scriptblock]$Run) {
    $rejected = $false
    try { & $Run | Out-Null } catch { $rejected = $true }
    Assert $rejected 'Expected rejection'
}
$clients = @(
    [pscustomobject]@{Id='codex:user1';Supported=$true},
    [pscustomobject]@{Id='claude-code:user1';Supported=$false}
)
Assert (@(Resolve-FiloSelection $clients @()).Count -eq 0) 'Empty selection must cancel'
Assert (@(Resolve-FiloSelection $clients @('codex')).Count -eq 1) 'Supported alias'
Assert (@(Resolve-FiloSelection $clients @('codex:user1'))[0].Id -eq 'codex:user1') 'Exact selection'
Rejects { Resolve-FiloSelection $clients @('missing') }
Rejects { Resolve-FiloSelection $clients @('claude-code') }
$ambiguous = $clients + [pscustomobject]@{Id='codex:user2';Supported=$true}
Rejects { Resolve-FiloSelection $ambiguous @('codex') }
Assert (@(Resolve-FiloSelection $ambiguous @('codex:user2'))[0].Id -eq 'codex:user2') 'Account disambiguation'
# Discovery uses a disposable profile and read-only operating-system boundaries.
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('filo-discovery-' + [guid]::NewGuid().ToString('N'))
try {
    New-Item -ItemType Directory -Path "$fixture\cli\AppData\Local\OpenAI\Codex\bin\one","$fixture\app\resources","$fixture\cli\.claude","$fixture\cli\.local\bin" -Force | Out-Null
    [IO.File]::WriteAllText("$fixture\cli\.local\bin\claude.exe", 'not executed')
    [IO.File]::WriteAllText("$fixture\cli\AppData\Local\OpenAI\Codex\bin\one\codex.exe", 'not executed')
    [IO.File]::WriteAllText("$fixture\app\resources\app.asar", 'not executed')
    [IO.File]::WriteAllText("$fixture\app\ChatGPT.exe", 'not executed')
    [IO.File]::WriteAllText("$fixture\AppxManifest.xml", '<Package><Applications><Application Executable="app/ChatGPT.exe" /></Applications></Package>')
    $currentSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    # Tests run both elevated and as an ordinary desktop user.
    $fixtureSid = if ($currentSid -match '^S-1-(5-21|12-1)-') { $currentSid } else { 'S-1-5-21-1-2-3-1001' }
    function Get-CimInstance {
        [pscustomobject]@{Loaded=$true;Special=$false;SID=$fixtureSid;LocalPath="$fixture\cli"}
        [pscustomobject]@{Loaded=$true;Special=$false;SID='S-1-5-80-1';LocalPath="$fixture\service"}
        [pscustomobject]@{Loaded=$false;Special=$false;SID='S-1-5-21-1-2-3-1002';LocalPath="$fixture\absent"}
    }
    function Get-AppxPackage {
        param([string]$User, [string]$Name, [string]$ErrorAction)
        Assert ($Name -eq 'OpenAI.Codex') 'Discover the original application'
        Assert (-not $User -or $User -eq $fixtureSid) 'Query only the selected account'
        [pscustomobject]@{Version=$fixtureVersion;InstallLocation=$fixture;PublisherId=$fixturePublisher}
    }
    $fixtureVersion='100.2.3.4'; $fixturePublisher='2p2nqsd0c76g0'
    function Get-FileHash { throw 'Discovery must not pin native content hashes' }
    function Get-FiloClaudeDesktopApplications {
        param([string]$UserSid, [string]$Profile)
        if ($UserSid -eq $fixtureSid) { [pscustomobject]@{Executable="$fixture\Claude.exe"} }
    }
    $found = @(Get-FiloClients)
    $local = "$fixture\cli\AppData\Local"
    New-Item -ItemType Directory -Path "$local\AgoraDesktop","$local\Filo\providers" -Force | Out-Null
    $markers = @("$local\AgoraDesktop\filo-remote.key","$local\Filo\providers\opencode.json","$local\Filo\providers\deepseek-harness.json")
    foreach ($marker in $markers) { [IO.File]::WriteAllText($marker,'fixture') }
    $expanded = @(Get-FiloClients)
    Assert ($expanded.Count -eq 7) 'Explicit provider markers extend discovery on the selected account'
    Assert (@(Resolve-FiloSelection $expanded @('agora-desktop,opencode,deepseek-harness')).Count -eq 3) 'Select all configured providers'
    foreach ($marker in $markers) { Remove-Item -LiteralPath $marker }
    Assert ($found.Count -eq 4) 'One source per installed native kind and account, not per process'
    Assert (@($found | Where-Object Source -eq 'codex-desktop').Count -eq 1) 'Future Codex versions are selectable'
    Assert (@($found | Where-Object Source -eq 'codex-cli').Count -eq 1) 'CLI live source is selectable without claiming Desktop'
    Assert (@($found | Where-Object Source -eq 'claude-code')[0].Detail -match 'Live native') 'Claude discovery discloses the live observer'
    $all=@(Resolve-FiloSelection $found @('codex-desktop','codex-cli','claude-code','claude-desktop'))
    Assert ($all.Count -eq 4) 'All four native sources may share one account'
    Assert (@(Resolve-FiloSelection $found @('codex-cli, codex-desktop')).Count -eq 2) 'Comma list from powershell -File is split'
    Assert (@($found | Where-Object Source -eq 'claude-desktop').Count -eq 1) 'Claude Desktop is independently selectable'
    Assert (@(Resolve-FiloSelection $found @('codex:' + $fixtureSid))[0].Source -eq 'codex-desktop') 'Legacy Desktop SID alias remains valid'
    # First launch has not created a data folder yet. Use the actual NSIS default path.
    [IO.Directory]::Delete("$local\AgoraDesktop")
    foreach ($app in @('Programs\Agora Desktop\AgoraDesktop.exe','Programs\antigravity\Antigravity.exe','agy\bin\agy.exe','Programs\ai.opencode.desktop\opencode-desktop.exe','Programs\DeepSeek Harness\DeepSeek Harness.exe','Programs\DeepSeek Harness\resources\runtime\cli\bin\dsh.cmd','..\Roaming\npm\opencode.cmd')) {
        $file=Join-Path $local $app
        [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($file))|Out-Null
        [IO.File]::WriteAllText($file,'native stub')
    }
    $detected=@(Get-FiloClients)
    Assert ($detected.Count -eq 10) 'Installed clients are selectable even before the first integration is configured'
    Assert (@(Resolve-FiloSelection $detected @('antigravity-cli,antigravity-desktop,opencode,opencode-desktop,deepseek-harness,deepseek-desktop,agora-desktop')).Count -eq 6) 'Separate only products with a distinct live terminal'
    $adminTerminal=@(Resolve-FiloSelection $detected @('opencode-admin'))
    Assert ($adminTerminal.Count -eq 1 -and $adminTerminal[0].Source -eq 'opencode') 'Legacy administrator alias selects one harness'
    Assert (@($detected | Where-Object Source -eq 'opencode-admin').Count -eq 0) 'No second administrator checkbox'
    Assert (@(Resolve-FiloSelection $detected @('opencode,opencode-admin')).Count -eq 1) 'Both aliases choose the same native terminal'
    $harness=@($detected | Where-Object { $_.Name -like 'DeepSeek*' })
    Assert ($harness.Count -eq 1 -and $harness[0].Name -match '^DeepSeek Harness \(') 'One native Harness entry regardless of launcher'
    Assert ($harness[0].Id -eq ('deepseek-harness:'+$fixtureSid)) 'Client ID matches the native product'
    $both=@(Resolve-FiloSelection $detected @("deepseek-harness:$fixtureSid","deepseek-desktop:$fixtureSid"))
    Assert ($both.Count -eq 1 -and $both[0].Source -eq 'deepseek-desktop') 'Old installer aliases resolve to one compatible full-session source'
    Rejects { Resolve-FiloSelection $detected @('deepseek-desktop:S-1-5-21-1-2-3-1002') }
    . (Join-Path $PSScriptRoot '..\windows\Source-Selection.ps1')
    function Get-ItemPropertyValue { param($LiteralPath,$Name,$ErrorAction) return "$fixture\cli" }
    $legacy=[pscustomobject]@{desktopSid=$fixtureSid;sources=@('deepseek-harness','deepseek-desktop','opencode')}
    $saved=@(Get-FiloSavedClients $legacy)
    Assert ($saved.Count -eq 2 -and $saved[0].Id -eq $harness[0].Id -and $saved[0].Source -eq 'deepseek-desktop') 'Saved split selections migrate once'
    Assert ($saved[0].Name -match '^DeepSeek Harness \(') 'Reinstallation keeps the same name'
    foreach ($selection in @('opencode-admin','opencode,opencode-admin','opencode')) {
        $saved=@(Get-FiloSavedClients ([pscustomobject]@{desktopSid=$fixtureSid;sources=$selection.Split(',')}))
        Assert ($saved.Count -eq 1 -and $saved[0].Source -eq 'opencode') 'Restore OpenCode once across legacy configurations'
    }
    Remove-Item Function:\Get-ItemPropertyValue
    $fixtureVersion='1.0.0.0'
    Assert (@(Get-FiloClients)[0].Supported) 'Versions are not admission criteria'
    [IO.File]::WriteAllText("$fixture\app\resources\app.asar", 'updated application content')
    Assert (@(Get-FiloClients)[0].Supported) 'Updating native content does not block discovery'
    $fixturePublisher='different-publisher'
    Assert (@(Get-FiloClients | Where-Object Source -eq 'codex-desktop').Count -eq 0) 'Wrong application identity cannot claim Desktop'
    Assert (@(Get-FiloClients | Where-Object Source -eq 'codex-cli').Count -eq 1) 'CLI-only remains available without Desktop'
    Assert ([IO.File]::ReadAllText("$fixture\cli\AppData\Local\OpenAI\Codex\bin\one\codex.exe") -eq 'not executed') 'Discovery preserves native files'
    $fixturePublisher='2p2nqsd0c76g0'
    Remove-Item -LiteralPath "$fixture\cli\AppData\Local\OpenAI\Codex\bin\one\codex.exe"
    Assert (@(Get-FiloClients)[0].Supported) 'Desktop-only installation does not require a prepared CLI cache'
    Assert (@(Get-FiloClients | Where-Object Source -eq 'codex-cli').Count -eq 0) 'A stale native directory alone is not an installed CLI'
    New-Item -ItemType Directory -Path "$fixture\cli\.codex\packages\standalone\current\bin" -Force | Out-Null
    [IO.File]::WriteAllText("$fixture\cli\.codex\packages\standalone\current\bin\codex.exe", 'not executed')
    Assert (@(Get-FiloClients | Where-Object Source -eq 'codex-cli').Count -eq 1) 'Official standalone CLI is discovered'
    Remove-Item -LiteralPath "$fixture\cli\.local\bin\claude.exe"
    Assert (@(Get-FiloClients | Where-Object Source -eq 'claude-code').Count -eq 0) 'Claude configuration alone is not an installed terminal'
    Assert (@(Get-FiloClients | Where-Object Source -eq 'claude-desktop').Count -eq 1) 'Desktop discovery does not require the Claude terminal'
} finally {
    $resolved = [IO.Path]::GetFullPath($fixture)
    if (-not $resolved.StartsWith([IO.Path]::GetFullPath([IO.Path]::GetTempPath()), [StringComparison]::OrdinalIgnoreCase)) { throw 'Unsafe fixture cleanup' }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
$versionFixture = Join-Path ([IO.Path]::GetTempPath()) ('filo-claude-version-' + [guid]::NewGuid().ToString('N'))
try {
    $package = Join-Path $versionFixture 'node_modules\@anthropic-ai\claude-code'
    New-Item -ItemType Directory -Path $package | Out-Null
    $cmd = Join-Path $versionFixture 'claude.cmd'
    Set-Content -LiteralPath $cmd -Value '@exit /b 9'
    foreach ($case in @(@('2.1.238','needs-upgrade'),@('2.1.287','compatible'),@('2.1.308-beta','compatible'))) {
        Set-Content -LiteralPath (Join-Path $package 'package.json') -Value ('{"version":"' + $case[0] + '"}')
        $result = Get-FiloClaudeCodeCompatibility @($cmd)
        Assert ($result.State -eq $case[1] -and $result.Label -match [regex]::Escape($result.Version)) ('Claude Code ' + $case[0] + ' is labelled ' + $case[1])
    }
    Remove-Item -LiteralPath (Join-Path $package 'package.json')
    Assert ((Get-FiloClaudeCodeCompatibility @($cmd)).State -eq 'version-unknown') 'Unreadable Claude Code version is labelled unknown'
} finally { Remove-Item -LiteralPath $versionFixture -Recurse -Force }
Write-Output 'PASS: native source discovery, same-account multiselect, Desktop aliases, version labels and read-only capability disclosure'
