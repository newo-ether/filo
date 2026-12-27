# Official skills-directory plugins load for this user in both terminal and Desktop Code.
# Only the exact Filo payload and private ownership receipt are managed here.
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'Component-Files.ps1')

function New-FiloClaudeComponentPlan {
    param([string]$Bundle, [string]$Worker, [string]$Profile, [string]$Sid, [string[]]$Sources)
    if ($Sid -notmatch '^S-1-(5-21|12-1)-[0-9-]+$') { throw 'Invalid Claude component account SID' }
    $workerPath = Assert-FiloComponentPath $Worker
    $profilePath = Assert-FiloComponentPath $Profile
    if (-not (Test-Path -LiteralPath $profilePath -PathType Container)) { throw 'Claude component user profile is unavailable' }
    $selected = @($Sources | Where-Object { $_ -cin @('claude-code', 'claude-desktop') } | Sort-Object -Unique)
    $root = Assert-FiloComponentPath (Join-Path $profilePath '.claude\skills\filo-observer')
    $receipt = Join-Path $workerPath 'claude-components.json'
    $marker = Join-Path $root '.filo-owner.json'
    $legacyFiles = @('.claude-plugin\plugin.json', 'hooks\hooks.json', 'hooks\register.js', 'filo-config.json')
    $legacyFiveFiles = @($legacyFiles + 'hooks\desktop.mjs')
    $legacySixFiles = @($legacyFiveFiles + 'hooks\steering.mjs')
    $relativeFiles = @($legacySixFiles + 'hooks\desktop-tools.mjs')
    $snapshots = @{}
    $snapshots[$receipt] = Read-FiloComponentBytes $receipt 8192
    $markerBytes = Read-FiloComponentBytes $marker 8192
    $owned = $null -ne $snapshots[$receipt] -or $null -ne $markerBytes
    $plan = [pscustomobject]@{ Worker=$workerPath; Profile=$profilePath; Sid=$Sid; Sources=$selected;
        Root=$root; Receipt=$receipt; Marker=$marker; Files=$relativeFiles; Owned=$owned;
        Snapshots=$snapshots; Payload=@{}; Written=@{}; CreatedDirectories=[Collections.Generic.List[string]]::new();
        RemovedDirectories=[Collections.Generic.List[object]]::new() }
    if (-not $selected.Count -and -not $owned) { return $plan }
    foreach ($relative in $relativeFiles) {
        $path = Join-Path $root $relative
        $snapshots[$path] = Read-FiloComponentBytes $path
    }
    $snapshots[$marker] = $markerBytes
    if ($owned) {
        $recordBytes=if ($null -ne $snapshots[$receipt]) { $snapshots[$receipt] } else { $markerBytes }
        $record = [Text.Encoding]::UTF8.GetString($recordBytes) | ConvertFrom-Json
        $workerMatches=$record.worker -ieq $workerPath
        if ($null -eq $snapshots[$receipt]) {
            # A prior uninstall may remove private state before its native helper.
            # Accept only a self-consistent marker for this account and a known
            # Filo worker path; every managed byte is still verified below.
            $workerMatches=$workerMatches -or $record.worker -ieq (Join-Path $profilePath 'AppData\Local\FiloStandalone') -or
                $record.worker -ieq (Join-Path $profilePath 'AppData\Local\Filo')
        }
        $recordFiles = switch (@($record.files).Count) {
            4 { $legacyFiles; break }
            5 { $legacyFiveFiles; break }
            6 { $legacySixFiles; break }
            7 { $relativeFiles; break }
            default { throw 'Unknown Claude component ownership receipt; existing files were preserved' }
        }
        if ($record.schema -ne 1 -or $record.owner -cne 'filo-claude-observer' -or $record.sid -cne $Sid -or
            $record.profile -ine $profilePath -or -not $workerMatches -or $record.pluginRoot -ine $root -or
            -not (Test-FiloComponentBytes $recordBytes $markerBytes) -or
            @($record.files).Count -ne $recordFiles.Count) { throw 'Claude component ownership receipt does not match; existing files were preserved' }
        # A six-file installation can already have the exact new registration pair.
        # Only reconcile on upgrade, after both ownership receipts have matched.
        $stagedPair = $false
        if ($selected.Count -and $recordFiles.Count -eq 6) {
            $moduleRoot = Join-Path (Assert-FiloComponentPath $Bundle) 'internal\claude\mod\hooks'
            $stagedPair = $true
            foreach ($name in @('register.js', 'desktop-tools.mjs')) {
                $installed = $snapshots[(Join-Path $root "hooks\$name")]
                $incoming = Read-FiloComponentBytes (Join-Path $moduleRoot $name)
                if ($null -eq $installed -or -not (Test-FiloComponentBytes $installed $incoming)) {
                    $stagedPair = $false
                }
            }
        }
        for ($i = 0; $i -lt $recordFiles.Count; $i++) {
            $bytes = $snapshots[(Join-Path $root $recordFiles[$i])]
            if ($record.files[$i].path -cne $recordFiles[$i] -or $null -eq $bytes -or
                ($record.files[$i].sha256 -cne (Get-FiloComponentHash $bytes) -and
                    -not ($stagedPair -and $recordFiles[$i] -ceq 'hooks\register.js'))) {
                throw 'A managed Claude component was changed; existing files were preserved'
            }
        }
        foreach ($unmanaged in @(@('hooks\desktop.mjs', 'hooks\steering.mjs', 'hooks\desktop-tools.mjs') | Where-Object { $_ -notin $recordFiles })) {
            if ($stagedPair -and $unmanaged -ceq 'hooks\desktop-tools.mjs') { continue }
            if ($null -ne $snapshots[(Join-Path $root $unmanaged)]) {
                throw 'An unmanaged Claude module already exists; existing files were preserved'
            }
        }
    } elseif (Test-Path -LiteralPath $root) {
        throw 'The Claude observer directory is not owned by Filo; existing files were preserved'
    }
    if ($selected.Count) {
        $source = Join-Path (Assert-FiloComponentPath $Bundle) 'internal\claude\mod'
        foreach ($relative in @($relativeFiles | Where-Object { $_ -ne 'filo-config.json' })) {
            $bytes = Read-FiloComponentBytes (Join-Path $source $relative)
            if ($null -eq $bytes) { throw 'Bundle is missing the Claude Mod payload' }
            $plan.Payload[$relative] = $bytes
        }
        $manifest = [Text.Encoding]::UTF8.GetString($plan.Payload[$relativeFiles[0]]) | ConvertFrom-Json
        if ($manifest.name -cne 'filo-observer' -or ($manifest.PSObject.Properties['defaultEnabled'] -and
            $manifest.defaultEnabled -eq $false)) { throw 'Invalid Filo Claude plugin manifest' }
    }
    return $plan
}
function Assert-FiloClaudeComponentSnapshot {
    param($Plan)
    foreach ($path in $Plan.Snapshots.Keys) {
        if (-not (Test-FiloComponentBytes (Read-FiloComponentBytes $path) $Plan.Snapshots[$path])) {
            throw 'Claude component changed after preflight; existing files were preserved'
        }
    }
    if (-not $Plan.Owned -and $Plan.Sources.Count -and (Test-Path -LiteralPath $Plan.Root)) {
        throw 'Claude observer directory appeared after preflight; existing files were preserved'
    }
}
function Remove-FiloClaudeComponentDirectories {
    param($Plan)
    foreach ($path in @((Join-Path $Plan.Root '.claude-plugin'), (Join-Path $Plan.Root 'hooks'), $Plan.Root)) {
        $null = Assert-FiloComponentPath $path
        if ((Test-Path -LiteralPath $path -PathType Container) -and
            -not @(Get-ChildItem -LiteralPath $path -Force).Count) {
            $acl = Get-Acl -LiteralPath $path
            Remove-Item -LiteralPath $path -Force
            $Plan.RemovedDirectories.Add([pscustomobject]@{Path=$path; Acl=$acl})
        }
    }
}
function Install-FiloClaudeComponents {
    param($Plan, [string]$FiloPath)
    if (-not $Plan.Sources.Count -and -not $Plan.Owned) { return }
    Assert-FiloClaudeComponentSnapshot $Plan
    if ($Plan.Sources.Count) {
        $configBytes = Read-FiloComponentBytes (Join-Path $Plan.Worker 'claude-mod.json') 8192
        if ($null -eq $configBytes) { throw 'Claude bridge configuration must be prepared before component installation' }
        $config = [Text.Encoding]::UTF8.GetString($configBytes) | ConvertFrom-Json
        if ($config.url -cnotmatch '^http://127\.0\.0\.1:([0-9]+)/claude-mod/v1/$' -or
            [int]$Matches[1] -lt 1024 -or [int]$Matches[1] -gt 65535 -or
            $config.tokenFile -ine (Join-Path $Plan.Worker 'claude-mod-token')) { throw 'Invalid private Claude bridge configuration' }
        if ($Plan.Sources -ccontains 'claude-desktop') {
            $exe = Assert-FiloComponentPath $FiloPath
            if ((Split-Path -Leaf $exe) -ine 'filo.exe' -or $exe -match '[\r\n]') { throw 'Invalid Claude permission helper' }
            $manifest = [Text.Encoding]::UTF8.GetString($Plan.Payload['hooks\hooks.json']) | ConvertFrom-Json
            # Use the trusted installed binary. The native command reads JSON on stdin.
            $permission = [ordered]@{
                type='command'; shell='powershell'; timeout=38
                command=("& '" + $exe.Replace("'", "''") + "' claude-permission")
            }
            $manifest | Add-Member -NotePropertyName hooks -NotePropertyValue ([ordered]@{
                PermissionRequest=@([ordered]@{matcher='^(Bash|PowerShell|Write|Edit)$';hooks=@($permission)})
            })
            $Plan.Payload['hooks\hooks.json'] = ConvertTo-FiloComponentBytes $manifest
        }
        # Copy only the token path. The secret remains under the selected user's worker ACL.
        $Plan.Payload['filo-config.json'] = ConvertTo-FiloComponentBytes ([ordered]@{
            url=$config.url; tokenFile=$config.tokenFile; sources=@($Plan.Sources)
        })
        New-FiloComponentDirectory $Plan $Plan.Root
        if (-not $Plan.Owned) { Protect-FiloDirectory $Plan.Root $Plan.Sid }
        foreach ($relative in $Plan.Files) {
            New-FiloComponentDirectory $Plan (Split-Path -Parent (Join-Path $Plan.Root $relative))
        }
        $fileRecords = @($Plan.Files | ForEach-Object {
            [ordered]@{path=$_; sha256=(Get-FiloComponentHash $Plan.Payload[$_])}
        })
        $recordBytes = ConvertTo-FiloComponentBytes ([ordered]@{
            schema=1; owner='filo-claude-observer'; sid=$Plan.Sid; profile=$Plan.Profile;
            worker=$Plan.Worker; pluginRoot=$Plan.Root; files=$fileRecords
        })
        # Publish the manifest last so a fresh session never discovers an incomplete new plugin.
        foreach ($relative in @('filo-config.json', 'hooks\hooks.json', 'hooks\desktop.mjs', 'hooks\steering.mjs', 'hooks\desktop-tools.mjs', 'hooks\register.js', '.claude-plugin\plugin.json')) {
            $path = Join-Path $Plan.Root $relative
            Write-FiloComponentBytes $Plan $path $Plan.Payload[$relative]
        }
        foreach ($path in @($Plan.Marker, $Plan.Receipt)) {
            Write-FiloComponentBytes $Plan $path $recordBytes
        }
    } else {
        # Disable future discovery first. Unknown files and unrelated native configuration stay intact.
        foreach ($path in @(@($Plan.Files | ForEach-Object { Join-Path $Plan.Root $_ }) + @($Plan.Marker, $Plan.Receipt))) {
            Write-FiloComponentBytes $Plan $path $null
        }
        Remove-FiloClaudeComponentDirectories $Plan
    }
}
function Remove-FiloClaudeComponents {
    param([string]$Worker, [string]$Sid)
    $receipt = Join-Path (Assert-FiloComponentPath $Worker) 'claude-components.json'
    $bytes = Read-FiloComponentBytes $receipt 8192
    if ($null -eq $bytes) { return }
    $record = [Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json
    $plan = New-FiloClaudeComponentPlan '' $Worker ([string]$record.profile) $Sid @()
    Install-FiloClaudeComponents $plan
}

function Restore-FiloClaudeComponents {
    param($Plan)
    Restore-FiloComponentFiles $Plan @((Join-Path $Plan.Root '.claude-plugin\plugin.json'))
}
