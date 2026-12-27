$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot '..\windows\Provider-Components.ps1')
. (Join-Path $PSScriptRoot '..\windows\Install-Layout.ps1')
function Assert($Value,$Message) { if (-not $Value) { throw $Message } }
function Rejects($Action) {
    try { & $Action | Out-Null } catch { return }
    throw 'Expected component preflight or install to reject a conflict'
}
$bundle=(Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
if ($sid -notmatch '^S-1-(5-21|12-1)-') { throw 'Run this fixture under an interactive Windows account' }
$base=Join-Path ([IO.Path]::GetTempPath()) ('filo-providers-'+[guid]::NewGuid().ToString('N'))
$profile=Join-Path $base ("User's "+[char]0x4e2d+[char]0x6587)
$local=Join-Path $profile 'AppData\Local'
$root=Join-Path $local 'Filo\providers'
$patch=Join-Path $profile '.dsh\cordis.patch.yml'
$plugin=Join-Path $profile '.config\opencode\plugins\filo-terminal'
$agora=Join-Path $local 'AgoraDesktop\filo-remote.key'
$receipt=Join-Path $root '.filo-components.json'
$all=@('opencode','agora-desktop','deepseek-desktop','deepseek-harness','antigravity-cli','antigravity-desktop','opencode-desktop')
# Do not consult a test runner's real user overrides.
function Get-ItemProperty { param($LiteralPath,$ErrorAction) }
function Plan([string[]]$Sources) { New-FiloProviderPlan $bundle $profile $sid $Sources }
function Reconcile([string[]]$Sources) { Install-FiloProviderComponents (Plan $Sources) }
function Snapshot([string]$Path) { return ,([IO.File]::ReadAllBytes($Path)) }
try {
    foreach ($directory in @($root,(Split-Path -Parent $patch))) {
        New-Item -ItemType Directory -Path $directory -Force|Out-Null
    }
    $other=Join-Path $root 'opencode-desktop.json'
    [IO.File]::WriteAllText($other,'private configuration')
    $native=Join-Path $local 'Filo\codex-desktop-shim.json'
    [IO.File]::WriteAllText($native,'live')
    $legacy=Join-Path $local 'Filo\obsolete'
    [IO.File]::WriteAllText($legacy,'legacy')
    $nl=[string][char]13+[char]10
    $user=(@('# comments','---','- insert:',"    - name: 'third-party'",'') -join $nl)
    [IO.File]::WriteAllText($patch,$user,[Text.UTF8Encoding]::new($true))
    $initial=Snapshot $patch
    $active=Plan $all
    Assert (-not (Test-Path -LiteralPath $receipt)) 'A plan never writes'
    Install-FiloProviderComponents $active
    $manifest=[IO.File]::ReadAllText($receipt)|ConvertFrom-Json
    $context=Join-Path $root ("deepseek-"+$manifest.build+".mjs")
    Assert ((Test-Path $context) -and (Test-Path (Join-Path $plugin 'package.json'))) 'Both plugins installed'
    Assert ([IO.File]::ReadAllText($context).Contains("./session-pipe-$($manifest.build).mjs")) 'Versioned transport for hot reload'
    Assert ([IO.File]::ReadAllText($patch).Contains(([uri]$context).AbsoluteUri.Replace("'","''"))) 'Safe path with spaces, quotes, and Unicode'
    Assert ([IO.File]::ReadAllText($patch).Contains("third-party")) 'Existing patch retained'
    Assert ($active.Secrets.Count -eq 4) 'Only chosen native client keys'
    foreach ($path in $active.Secrets.Keys) {
        Assert ((Snapshot $path).Length -eq 32 -and (Get-Acl -LiteralPath $path).AreAccessRulesProtected) 'Private per-client key'
    }
    Remove-FiloLegacyDirectories (Join-Path $base 'data') @($profile)
    Assert ((Test-Path $receipt) -and (Test-Path $native) -and -not (Test-Path $legacy)) 'Live owners and provider data survive every upgrade'
    $same=Plan $all
    Install-FiloProviderComponents $same
    Assert ($same.Written.Count -eq 0) 'Repeated selection is byte-stable'
    # One plugin and one unchanged user key even when both terminal types are selected.
    $service=Join-Path $base 'service'
    $terminal=Join-Path $service 'opencode-admin.key'
    $userKey=Join-Path $root 'opencode.key'
    $savedKey=Snapshot $userKey
    $admin=@('opencode-admin')
    $adminOnly=Plan $admin
    $selected=New-FiloElevatedTerminalPlan $service $adminOnly $admin
    Assert (-not (Test-Path $terminal)) 'Elevated preflight only'
    Install-FiloProviderComponents $selected
    Assert (Test-FiloComponentBytes (Snapshot $terminal) $savedKey) 'Uses the existing plugin registration'
    $both=Plan ($all+$admin)
    $second=New-FiloElevatedTerminalPlan $service $both ($all+$admin)
    Install-FiloProviderComponents $second
    Assert ($second.Written.Count -eq 0) 'Adding a regular source reuses the plugin key'
    Install-FiloProviderComponents (New-FiloElevatedTerminalPlan $service $same $all)
    Assert (-not (Test-Path $terminal) -and (Test-FiloComponentBytes (Snapshot $userKey) $savedKey)) 'Deselecting Admin preserves the live ordinary plugin'
    $key=Snapshot $agora
    $lost=Join-Path $plugin 'tui.mjs'
    Remove-Item -LiteralPath $lost
    Reconcile $all
    Assert ((Test-Path $lost) -and (Test-FiloComponentBytes $key (Snapshot $agora))) 'Repair replaces missing owned files without rotating keys'
    $stale=Plan @()
    [IO.File]::AppendAllText($patch,'# new content')
    Rejects { Install-FiloProviderComponents $stale }
    Assert ((Test-Path $agora) -and $stale.Written.Count -eq 0) 'Concurrent configuration edits fail before removal'
    $one=Plan @('deepseek-desktop')
    Install-FiloProviderComponents $one
    Assert (-not (Test-Path $agora) -and -not (Test-Path $lost) -and -not (Test-Path (Join-Path $root 'deepseek-harness.key'))) 'Revoke the old split key and unrelated integrations on upgrade'
    Assert ((Test-Path (Join-Path $root 'deepseek-desktop.key')) -and -not (Test-Path $context)) 'Unused plugin generation retired'
    Restore-FiloComponentFiles $one $one.PublishLast
    Assert ((Test-FiloComponentBytes $key (Snapshot $agora)) -and (Test-Path $context)) 'Exact rollback, including credentials'
    Reconcile @()
    Assert (-not (Test-Path $receipt) -and (Test-Path $other) -and -not (Test-Path $lost)) 'Deselect leaves unrelated data'
    Assert (Test-FiloComponentBytes (Snapshot $patch) ([byte[]]($initial+[Text.Encoding]::UTF8.GetBytes('# new content')))) 'BOM, line endings and later edits round trip'
    [IO.File]::WriteAllText($patch,'[]')
    Reconcile $all
    Reconcile @()
    Assert ([IO.File]::ReadAllText($patch) -ceq '[]') 'Empty list restored'
    Remove-Item -LiteralPath $patch
    [IO.File]::WriteAllBytes($agora,$key)
    Reconcile $all
    Reconcile @()
    Assert ((Test-FiloComponentBytes $key (Snapshot $agora)) -and -not (Test-Path $patch)) 'Preexisting opt-in remains user-owned'
    [IO.File]::WriteAllText($lost,'foreign')
    Rejects { Reconcile $all }
    Assert ([IO.File]::ReadAllText($lost) -ceq 'foreign') 'Never overwrite a foreign plugin'
    Remove-Item -LiteralPath $lost
    $failed=Plan $all
    $script:writer=${function:Set-FiloComponentBytes}
    function Set-FiloComponentBytes($Path,$Bytes,$PrivateSid) {
        if ($Path -eq $receipt) { throw 'Injected final commit failure' }
        & $script:writer $Path $Bytes $PrivateSid
    }
    Rejects { Install-FiloProviderComponents $failed }
    ${function:Set-FiloComponentBytes}=$script:writer
    Assert (-not (Test-Path $patch) -and -not (Test-Path $lost) -and -not (Test-Path $receipt) -and $failed.Written.Count -eq 0) 'Write failure unwinds all changes'
    Reconcile $all
    [IO.File]::AppendAllText($lost,'manual edit')
    Rejects { Reconcile @() }
    Assert ([IO.File]::ReadAllText($lost).EndsWith('manual edit')) 'Keep hand-edited files on uninstall'
    [IO.File]::WriteAllBytes($lost,$failed.Desired[$lost])
    Reconcile @()
    foreach ($bad in @('not a sequence','# Begin Filo native sessions')) {
        [IO.File]::WriteAllText($patch,$bad)
        Rejects { Reconcile $all }
        Assert ([IO.File]::ReadAllText($patch) -ceq $bad) 'No destructive YAML conversion'
    }
} finally {
    $resolved=[IO.Path]::GetFullPath($base)
    if ($resolved -eq $base -and (Split-Path -Parent $resolved) -eq [IO.Path]::GetTempPath().TrimEnd('\') -and (Split-Path -Leaf $resolved) -match '^filo-providers-[a-f0-9]{32}$') {
        if (Test-Path -LiteralPath $resolved) { Remove-Item -LiteralPath $resolved -Recurse -Force }
    }
}
