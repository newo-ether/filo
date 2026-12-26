# Prepare all native provider writes before a running gateway is interrupted.
# The receipt contains identifiers and digests only. Every destination is
# recomputed from a fixed layout under the selected user's profile.
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'Component-Files.ps1')
. (Join-Path $PSScriptRoot 'Provider-Patch.ps1')

function Add-FiloManagedFile {
    param($Plan,[string]$Slot,[string]$Path,$Bytes,[switch]$Key,[switch]$Enable,[switch]$Publish)
    $owned=$Plan.Owned.ContainsKey($Slot)
    if (-not ($owned -or $Enable -or $null -ne $Bytes)) { return }
    $existing=Read-FiloComponentBytes $Path
    $Plan.Snapshots[$Path]=$existing
    if ($owned) {
        if ($null -ne $existing -and (Get-FiloComponentHash $existing) -cne $Plan.Owned[$Slot]) {
            throw "Managed component has outside changes: $Slot. Preserved the current file."
        }
        $Plan.Owned.Remove($Slot)
    } elseif ($null -ne $existing) {
        # A previously enabled native integration remains user-owned.
        if ($Key -and $existing.Length -eq 32) { return }
        throw "Existing user file at the $Slot destination. Preserved the current file."
    }
    if ($Key) {
        $Plan.Secrets[$Path]=$true
        if ($Enable) {
            $Bytes=$existing
            if ($null -eq $Bytes) {
                $Bytes=[byte[]]::new(32)
                $rng=[Security.Cryptography.RandomNumberGenerator]::Create()
                try { $rng.GetBytes($Bytes) } finally { $rng.Dispose() }
            }
            if ($Bytes.Length -ne 32) { throw 'Invalid native key length' }
        }
    }
    if ($Publish) { $Plan.PublishLast.Add($Path) }
    if ($null -ne $Bytes) { $Plan.Files[$Slot]=Get-FiloComponentHash $Bytes }
    $Plan.Desired[$Path]=$Bytes
}

function Get-FiloProviderPayload {
    param([string]$Bundle,[string]$Name)
    $bytes=Read-FiloComponentBytes (Join-Path $Bundle "internal\nativeplugins\$Name.mjs")
    if (-not $bytes) { throw "Missing native plugin payload: $Name" }
    return ,$bytes
}

function New-FiloProviderPlan {
    param([string]$Bundle,[string]$Profile,[string]$Sid,[string[]]$Sources)
    $root=Join-Path $Profile 'AppData\Local\Filo\providers'
    $receipt=Join-Path $root '.filo-components.json'
    $wanted=@($Sources | Where-Object { $_ -cin @('agora-desktop','opencode','deepseek-harness','deepseek-desktop') } | Sort-Object -Unique)
    if (-not $wanted.Count -and -not (Test-Path -LiteralPath $receipt)) { return }
    if ($Sid -notmatch '^S-1-(5-21|12-1)-[0-9-]+$') { throw 'Invalid provider account' }
    $Profile=Assert-FiloComponentPath $Profile
    $plan=[pscustomobject]@{
        Root=$root; Sid=$Sid; Snapshots=@{}; Desired=[ordered]@{}; Secrets=@{}; Written=@{}
        Files=[ordered]@{}; Owned=@{}; PatchCreated=$false; PublishLast=[Collections.Generic.List[string]]::new()
        CreatedDirectories=[Collections.Generic.List[string]]::new(); RemovedDirectories=[Collections.Generic.List[object]]::new()
    }
    $bytes=Read-FiloComponentBytes $receipt 8192
    $plan.Snapshots[$receipt]=$bytes
    $previous=''
    $created=$false
    if ($null -ne $bytes) {
        $record=[Text.Encoding]::UTF8.GetString($bytes)|ConvertFrom-Json
        if ($record.schema -ne 1 -or $record.owner -cne 'filo-native-sessions' -or $record.sid -ne $Sid -or
            $record.build -cnotmatch '^([0-9a-f]{16})?$' -or $record.created -isnot [bool]) { throw 'Invalid native component receipt' }
        $previous=[string]$record.build
        $created=$record.created
        foreach ($field in $record.files.PSObject.Properties) {
            if ($field.Value -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid native component digest' }
            $plan.Owned[$field.Name]=[string]$field.Value
        }
    }

    Add-FiloManagedFile $plan 'agora-desktop' (Join-Path $Profile 'AppData\Local\AgoraDesktop\filo-remote.key') -Key -Enable:($wanted -contains 'agora-desktop')
    foreach ($source in @('opencode','deepseek-harness','deepseek-desktop')) {
        Add-FiloManagedFile $plan $source (Join-Path $root "$source.key") -Key -Enable:($wanted -contains $source)
    }
    if ($wanted -contains 'opencode' -or $plan.Owned.ContainsKey('terminal')) {
        $config=Get-FiloProviderDirectory $Profile $Sid 'XDG_CONFIG_HOME' '.config'
        $plugin=Join-Path $config 'opencode\plugins\filo-terminal'
        $pipe=$null; $tui=$null; $manifest=$null
        if ($wanted -contains 'opencode') {
            $pipe=Get-FiloProviderPayload $Bundle 'session-pipe'
            $tui=Get-FiloProviderPayload $Bundle 'opencode'
            $manifest=ConvertTo-FiloComponentBytes ([ordered]@{name='filo-terminal';type='module';version='1.0.0';exports=@{'./tui'='./tui.mjs'}})
        }
        Add-FiloManagedFile $plan 'terminalPipe' (Join-Path $plugin 'session-pipe.mjs') $pipe
        Add-FiloManagedFile $plan 'terminal' (Join-Path $plugin 'tui.mjs') $tui
        Add-FiloManagedFile $plan 'terminalPackage' (Join-Path $plugin 'package.json') $manifest -Publish
    }

    $harness=@($wanted|Where-Object { $_ -like 'deepseek-*' })
    $build=''
    if ($harness.Count) {
        # Cordis caches modules by URL. Version the plugin and its transport
        # together, including the selected profiles for hot enable and revoke.
        $module=Get-FiloProviderPayload $Bundle 'deepseek'
        $transport=Get-FiloProviderPayload $Bundle 'session-pipe'
        $stamp=(Get-FiloComponentHash $module)+(Get-FiloComponentHash $transport)+($harness -join ',')
        $build=(Get-FiloComponentHash ([Text.Encoding]::UTF8.GetBytes($stamp))).Substring(0,16)
        $import=[Text.Encoding]::UTF8.GetString($module).Replace('./session-pipe.mjs',"./session-pipe-$build.mjs")
        Add-FiloManagedFile $plan "transport$build" (Join-Path $root "session-pipe-$build.mjs") $transport
        Add-FiloManagedFile $plan "harness$build" (Join-Path $root "deepseek-$build.mjs") ([Text.Encoding]::UTF8.GetBytes($import))
    }
    if ($previous -or $build) {
        $dir=Get-FiloProviderDirectory $Profile $Sid 'DSH_HOME' '.dsh'
        Update-FiloHarnessPatch $plan (Join-Path $dir 'cordis.patch.yml') $previous $build $created
    }
    if ($previous -and $previous -ne $build) {
        Add-FiloManagedFile $plan "harness$previous" (Join-Path $root "deepseek-$previous.mjs") $null
        Add-FiloManagedFile $plan "transport$previous" (Join-Path $root "session-pipe-$previous.mjs") $null
    }
    if ($plan.Owned.Count) { throw 'Unexpected entries in the native component receipt' }
    $plan.Desired[$receipt]=if ($plan.Files.Count) {
        ,(ConvertTo-FiloComponentBytes ([ordered]@{schema=1;owner='filo-native-sessions';sid=$Sid;files=$plan.Files;build=$build;created=$plan.PatchCreated}))
    } else { $null }
    return $plan
}

function Install-FiloProviderComponents {
    param($Plan)
    if (-not $Plan) { return }
    foreach ($path in $Plan.Snapshots.Keys) {
        if (-not (Test-FiloComponentBytes (Read-FiloComponentBytes $path) $Plan.Snapshots[$path])) {
            throw 'Native profile changed during preflight. Kept the current files.'
        }
    }
    try {
        foreach ($path in $Plan.Desired.Keys) {
            $next=$Plan.Desired[$path]
            if (Test-FiloComponentBytes $Plan.Snapshots[$path] $next) { continue }
            if ($null -ne $next) { New-FiloComponentDirectory $Plan (Split-Path -Parent $path) }
            Write-FiloComponentBytes $Plan $path $next
        }
    } catch {
        Restore-FiloComponentFiles $Plan $Plan.PublishLast
        throw
    }
}
