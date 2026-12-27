$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\windows\Install-Support.ps1')
. (Join-Path $PSScriptRoot '..\windows\Installer-Tasks.ps1')
function Assert($Value, $Message) { if (-not $Value) { throw $Message } }
function Get-PermissionSddl([string]$Sddl) {
    # Windows may mark existing descendants auto-inherited when a parent ACL is
    # persisted. Compare every ACE, owner/group and protection flag, excluding only
    # that OS-managed marker (SE_DACL_AUTO_INHERITED), not permission contents.
    $descriptor = [Security.AccessControl.RawSecurityDescriptor]::new($Sddl)
    $descriptor.SetFlags($descriptor.ControlFlags -band
        (-bnot [Security.AccessControl.ControlFlags]::DiscretionaryAclAutoInherited))
    return $descriptor.GetSddlForm([Security.AccessControl.AccessControlSections]::All)
}
function Rejects([scriptblock]$Run) {
    $rejected = $false
    try { & $Run | Out-Null } catch { $rejected = $true }
    Assert $rejected 'Expected rejection'
}
Assert ((Get-PermissionSddl 'D:(A;;FA;;;SY)') -ceq (Get-PermissionSddl 'D:AI(A;;FA;;;SY)')) 'Auto-inheritance marker alone is permission-neutral'
Assert ((Get-PermissionSddl 'D:(A;;FA;;;SY)') -cne (Get-PermissionSddl 'D:(A;;FA;;;SY)(A;;FR;;;WD)')) 'Additional access must remain detectable'
Assert ((Get-PermissionSddl 'D:(A;;FA;;;SY)') -cne (Get-PermissionSddl 'D:P(A;;FA;;;SY)')) 'Inheritance protection must remain detectable'
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('filo-install-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $fixture | Out-Null
try {
    Assert ((Get-FiloInstallBind '' '') -eq '0.0.0.0') 'New public installations listen on all IPv4 interfaces'
    foreach ($address in @('0.0.0.0','127.0.0.1','100.64.1.2','100.127.255.255')) {
        Assert ((Get-FiloInstallBind $address '') -eq $address) 'Explicit supported public bind is admitted'
        Assert ((Get-FiloInstallBind '' $address) -eq $address) 'Reinstall preserves a supported existing bind'
    }
    Assert ((Get-FiloInstallBind '0.0.0.0' '100.64.1.2') -eq '0.0.0.0') 'Explicit wildcard choice overrides the installed bind'
    foreach ($address in @('0.0.0.00','127.1','100.064.1.2','100.64.999.1','192.168.1.2','::','localhost')) {
        Rejects { Get-FiloInstallBind $address '' }
    }
    $endpointState=Join-Path $fixture 'endpoint-state'
    New-Item -ItemType Directory -Path $endpointState | Out-Null
    $defaults=Get-FiloHelperEndpoints $endpointState
    Assert ($defaults.NativeUrl -eq 'ws://127.0.0.1:7436' -and $defaults.WorkerPort -eq 7437) 'Fresh install retains documented defaults'
    Write-FiloJson (Join-Path $endpointState 'launch.json') @{appServerUrl='ws://127.0.0.1:28436'}
    Rejects { Get-FiloHelperEndpoints $endpointState }
    foreach ($case in @(
        @{appServerUrl='ws://127.0.0.1:28435';bind='127.0.0.1';port=28437},
        @{appServerUrl='ws://127.0.0.1:28436';bind='0.0.0.0';port=28437},
        @{appServerUrl='ws://127.0.0.1:28436';bind='127.0.0.1';port=28436},
        @{appServerUrl='ws://127.0.0.1:28436';bind='127.0.0.1';port=65536},
        @{appServerUrl='ws://127.0.0.1:28436';bind='127.0.0.1';port='28437'}
    )) {
        Write-FiloJson (Join-Path $endpointState 'config.json') $case
        $before=[IO.File]::ReadAllBytes((Join-Path $endpointState 'config.json'))
        Rejects { Get-FiloHelperEndpoints $endpointState }
        Assert ([Convert]::ToBase64String($before) -eq [Convert]::ToBase64String([IO.File]::ReadAllBytes((Join-Path $endpointState 'config.json')))) 'Invalid endpoints remain untouched'
    }
    Write-FiloJson (Join-Path $endpointState 'config.json') @{appServerUrl='ws://127.0.0.1:28436';bind='127.0.0.1';port=28437}
    $custom=Get-FiloHelperEndpoints $endpointState
    Assert ($custom.NativeUrl -eq 'ws://127.0.0.1:28436' -and $custom.WorkerUrl -eq 'http://127.0.0.1:28437') 'Configured endpoints survive updates'
    $legacyLaunch=@{nodePath='C:\old-filo\tools\node.exe';codexPath='C:\original-runtime\codex.exe'}
    Write-FiloJson (Join-Path $endpointState 'launch.json') $legacyLaunch
    $beforeLaunch=[IO.File]::ReadAllText((Join-Path $endpointState 'launch.json'))
    $legacyEndpoints=Get-FiloHelperEndpoints $endpointState
    Assert ($legacyEndpoints.NativeUrl -eq 'ws://127.0.0.1:28436' -and $legacyEndpoints.WorkerPort -eq 28437) 'Legacy update uses recorded ports, not defaults'
    Assert ([IO.File]::ReadAllText((Join-Path $endpointState 'launch.json')) -ceq $beforeLaunch) 'Endpoint discovery never rewrites legacy state'
    foreach($invalid in @(@{}, @{nodePath='relative.exe';codexPath='C:\native\codex.exe'},
        @{nodePath='C:\old\node.exe'}, @{nodePath='C:\old\node.exe';codexPath='C:\native\codex.exe';appServerUrl=''})) {
        Write-FiloJson (Join-Path $endpointState 'launch.json') $invalid
        Rejects { Get-FiloHelperEndpoints $endpointState }
    }
    $sid = 'S-1-5-21-1-2-3-1001'
    $profile = Join-Path $fixture 'user'
    $shared = Join-Path $fixture ('agents\' + $sid)
    $legacy = Join-Path $profile 'AppData\Local\FiloStandalone'
    Assert ((Get-FiloWorkerState $fixture $profile $sid '') -eq $shared) 'New worker state must avoid virtualized AppData'
    Assert ((Get-FiloWorkerState $fixture $profile $sid (Join-Path $shared 'token')) -eq $shared) 'Preserve shared state on update'
    Assert ((Get-FiloWorkerState $fixture $profile $sid (Join-Path $legacy 'token')) -eq $shared) 'Old AppData state is never adopted'
    Assert ((Get-FiloWorkerState $fixture $profile $sid (Join-Path $fixture 'other-user\token')) -eq $shared) 'Worker path derives only from the selected account'
    Rejects { Get-FiloWorkerState $fixture $profile '..\escape' '' }
    $tokenPath = Join-Path $fixture 'token'
    New-FiloToken $tokenPath
    $token = [IO.File]::ReadAllText($tokenPath)
    Assert ($token -match '^[0-9a-f]{64}$') 'Strong token format'
    New-FiloToken $tokenPath
    Assert ([IO.File]::ReadAllText($tokenPath) -eq $token) 'Update must preserve token'
    $tokenOutput=@(Show-FiloAccessToken $tokenPath)
    Assert ($tokenOutput.Count -eq 1 -and $tokenOutput[0] -ceq ('Access token: '+$token)) 'Non-interactive redirected output includes the installed public token once'
    $savedSshConnection=$env:SSH_CONNECTION
    try {
        $env:SSH_CONNECTION='fixture remote connection'
        $remoteOutput=@(Show-FiloAccessToken $tokenPath)
        Assert ($remoteOutput.Count -eq 1 -and $remoteOutput[0] -ceq $tokenOutput[0]) 'SSH installation prints the same installed token'
    } finally { $env:SSH_CONNECTION=$savedSshConnection }
    [IO.File]::WriteAllText($tokenPath,'broken')
    $malformedOutput=[Collections.Generic.List[string]]::new()
    Rejects { Show-FiloAccessToken $tokenPath | ForEach-Object { $malformedOutput.Add([string]$_) } }
    Assert ($malformedOutput.Count -eq 0) 'Malformed token is never displayed'
    Rejects { New-FiloToken $tokenPath }
    Assert ([IO.File]::ReadAllText($tokenPath) -eq 'broken') 'Invalid prior token must remain unchanged'
    # Cover inherited host permissions and the protected state used by production.
    $privateState = Join-Path $fixture 'private-state'
    Protect-FiloDirectory $privateState ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value)
    New-FiloToken (Join-Path $privateState 'token')
    foreach ($directory in @($fixture, $privateState)) {
        $protectedToken = Join-Path $directory 'token'
        $tokenAcl = (Get-Acl -LiteralPath $protectedToken).Sddl
        Grant-FiloDirectoryRead $directory $sid
        Grant-FiloDirectoryRead $directory $sid
        $grants = @((Get-Acl -LiteralPath $directory).GetAccessRules($true,$false,[Security.Principal.SecurityIdentifier]) |
            Where-Object { $_.IdentityReference.Value -eq $sid })
        Assert ($grants.Count -eq 1) 'Directory-read migration must be idempotent'
        Assert ($grants[0].InheritanceFlags -eq 'None') 'Traversal grant must not propagate to private descendants'
        Assert ($grants[0].FileSystemRights -eq 'ReadAndExecute, Synchronize') 'Selected user receives read/execute only'
        $tokenAclAfter = (Get-Acl -LiteralPath $protectedToken).Sddl
        Assert ((Get-PermissionSddl $tokenAclAfter) -ceq (Get-PermissionSddl $tokenAcl)) "Existing token permissions must stay unchanged. Before: $tokenAcl; after: $tokenAclAfter"
    }
    $config = Join-Path $fixture 'config.json'
    Write-FiloJson $config @{first=1}
    Write-FiloJson $config @{second=2}
    Assert ((Get-Content -LiteralPath $config -Raw | ConvertFrom-Json).second -eq 2) 'Atomic replacement'
    foreach ($code in @(5,32,33,1175,1176,1177)) {
        $failure=[IO.IOException]::new('replace failure', (0x80070000 -bor $code))
        $wrapped=[Exception]::new('invocation failed', $failure)
        Assert ((Test-FiloRetryableReplaceError $wrapped) -eq ($code -in @(32,33,1175))) "Unsafe retry classification: $code"
    }
    # Exercise contention both while reading and while swapping. Release
    # inside the first backoff so the test cannot race a timer.
    foreach ($share in @('None','Read')) {
        & {
            $lock = [IO.File]::Open($config,'Open','Read',$share)
            function Start-Sleep([int]$Milliseconds) {
                Assert ($Milliseconds -gt 0) 'A busy file must not trigger a tight loop'
                $lock.Dispose()
            }
            try { Write-FiloJson $config @{retry=$share} } finally { $lock.Dispose() }
            Assert ((Get-Content -LiteralPath $config -Raw | ConvertFrom-Json).retry -eq $share) 'Transient lock must resolve in one run'
        }
    }
    & {
        $lock = [IO.File]::Open($config,'Open','Read','Read')
        function Start-Sleep([int]$Milliseconds) {
            $lock.Dispose()
            [IO.File]::WriteAllText($config,'concurrent edit')
        }
        try { Rejects { Write-FiloJson $config @{unsafe=1} } } finally { $lock.Dispose() }
        Assert ([IO.File]::ReadAllText($config) -ceq 'concurrent edit') 'Retry overwrote an outside edit'
    }
    & {
        $lock = [IO.File]::Open($config,'Open','Read','Read')
        $sleeps = [Collections.Generic.List[int]]::new()
        function Start-Sleep([int]$Milliseconds) {
            $sleeps.Add($Milliseconds)
            if ($sleeps.Count -gt 12) { throw 'Unbounded retry' }
        }
        try { Rejects { Write-FiloJson $config @{unsafe=2} } } finally { $lock.Dispose() }
        Assert ($sleeps.Count -gt 0 -and $sleeps.Count -le 12) 'Permanent contention must have a finite retry budget'
        Assert ([IO.File]::ReadAllText($config) -ceq 'concurrent edit') 'Busy original was not preserved'
    }
    & {
        $lock = [IO.File]::Open($config,'Open','Read','Read')
        function Start-Sleep([int]$Milliseconds) { $lock.Dispose() }
        try { Set-FiloComponentBytes $config ([Text.Encoding]::UTF8.GetBytes('component')) } finally { $lock.Dispose() }
        Assert ([IO.File]::ReadAllText($config) -ceq 'component') 'Component without a backup failed to recover'
    }
    & {
        $stage = Join-Path $fixture 'staged'
        [IO.File]::WriteAllText($stage,'staged')
        $lock = [IO.File]::Open($config,'Open','Read','None')
        function Start-Sleep([int]$Milliseconds) {
            $lock.Dispose()
            [IO.File]::WriteAllText($stage,'edited')
        }
        try { Rejects { Set-FiloFileReplacement $stage $config } } finally { $lock.Dispose() }
        Assert ([IO.File]::ReadAllText($config) -ceq 'component') 'Retry accepted a changed staging file'
    }
    Assert (@(Get-ChildItem -LiteralPath $fixture -Filter '*.tmp').Count -eq 0) 'No partial files'
    Rejects { Assert-FiloPrivatePath (Join-Path $fixture '..\escape') $fixture }
    Rejects { Assert-FiloPrivatePath ($fixture + '-sibling') $fixture }
    Assert ((Assert-FiloPrivatePath (Join-Path $fixture 'child') $fixture) -eq (Join-Path $fixture 'child')) 'Contained path'
    $bundle = Join-Path $fixture 'bundle'
    New-Item -ItemType Directory -Path $bundle | Out-Null
    $files = @()
    foreach ($relative in @('tools\filo.exe','scripts\system-service.ps1',
        'scripts\windows\Desktop-Identity.ps1','scripts\windows\Claude-Identity.ps1','scripts\windows\Claude-Components.ps1',
        'scripts\windows\Component-Files.ps1','scripts\windows\Provider-Identity.ps1','scripts\windows\Provider-Patch.ps1','scripts\windows\Provider-Service.ps1',
        'scripts\windows\Provider-Components.ps1','internal\nativeplugins\deepseek.mjs','internal\nativeplugins\opencode.mjs',
        'internal\nativeplugins\session-pipe.mjs',
        'scripts\resolve-desktop-runtime.ps1','scripts\windows\Desktop-Runtime.ps1',
        'scripts\windows\Host-Lifecycle.ps1',
        'scripts\windows\Installer-Tasks.ps1','scripts\windows\Install-Layout.ps1','scripts\windows\Install-Transaction.ps1',
        'scripts\windows\Uninstall-Transaction.ps1','scripts\windows\Service-State.ps1','scripts\windows\Install-UI.ps1',
        'scripts\windows\Run-Standalone.ps1','scripts\windows\Worker-Update.ps1','tools\nssm.exe','tools\FiloBackground.exe','tools\filo-codex-shim.exe',
        'scripts\windows\Source-Selection.ps1','internal\claude\mod\.claude-plugin\plugin.json',
        'internal\claude\mod\hooks\hooks.json','internal\claude\mod\hooks\register.js','internal\claude\mod\hooks\desktop.mjs','internal\claude\mod\hooks\steering.mjs','internal\claude\mod\hooks\desktop-tools.mjs')) {
        $file = Join-Path $bundle $relative
        New-Item -ItemType Directory -Path (Split-Path -Parent $file) -Force | Out-Null
        [IO.File]::WriteAllText($file,'fixture - never executed')
        $files += @{path=$relative;sha256=(Get-FileHash -LiteralPath $file).Hash}
    }
    $manifestPath = Join-Path $bundle 'manifest.json'
    $manifest = @{revision=('a' * 40);files=$files}
    Write-FiloJson $manifestPath $manifest
    Assert ((Get-FiloBundle $bundle).revision -eq ('a' * 40)) 'Complete verified package'
    [IO.File]::WriteAllText((Join-Path $bundle 'tools\filo.exe'),'tampered')
    Rejects { Get-FiloBundle $bundle }
    [IO.File]::WriteAllText((Join-Path $bundle 'tools\filo.exe'),'fixture - never executed')
    $manifest.files = $files + $files[0]
    Write-FiloJson $manifestPath $manifest
    Rejects { Get-FiloBundle $bundle }
    $manifest.files = @(@{path='..\token';sha256=('a' * 64)})
    Write-FiloJson $manifestPath $manifest
    Rejects { Get-FiloBundle $bundle }
    $manifest.files = @(@{path='tools\filo.exe:stream';sha256=('a' * 64)})
    Write-FiloJson $manifestPath $manifest
    Rejects { Get-FiloBundle $bundle }
    $manifest.files = @($files[0])
    Write-FiloJson $manifestPath $manifest
    Rejects { Get-FiloBundle $bundle }
} finally {
    $safe = Assert-FiloPrivatePath $fixture ([IO.Path]::GetTempPath())
    Remove-Item -LiteralPath $safe -Recurse -Force
}
Write-Output 'PASS: installer token, atomic file, containment and bundle-integrity checks'
