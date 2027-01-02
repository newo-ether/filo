. (Join-Path $PSScriptRoot 'Install-Layout.ps1')
. (Join-Path $PSScriptRoot 'Source-Selection.ps1')
. (Join-Path $PSScriptRoot 'Claude-Components.ps1')
. (Join-Path $PSScriptRoot 'Provider-Components.ps1')
. (Join-Path $PSScriptRoot 'Install-UI.ps1')

# A decorative summary must neither trigger rollback nor mask the original failure.
function Write-FiloInstallSummary {
    param([string]$Title, [string]$Tone, [object[]]$Rows, [string[]]$Footer = @())
    try {
        Write-FiloUiCard -Title $Title -Tone $Tone -Rows $Rows -Footer $Footer
    } catch {
        Write-Warning "Could not render the Filo summary ($Title)." -WarningAction Continue
    }
}


# The launcher derives its own installed directory. It never runs a candidate.
function Remove-FiloRetiredImages {
    param([string]$Runtime)
    try {
        $launcher=Assert-FiloComponentPath (Join-Path $Runtime 'bin\FiloBackground.exe')
        $start=[Diagnostics.ProcessStartInfo]::new($launcher, '-RetireImages')
        $start.UseShellExecute=$false
        $start.CreateNoWindow=$true
        $process=[Diagnostics.Process]::Start($start)
        try {
            if (-not $process.WaitForExit(15000)) {
                $process.Kill()
                throw 'Image retirement timed out'
            }
            if ($process.ExitCode -ne 0) { throw 'Image retirement was deferred' }
        } finally { $process.Dispose() }
    } catch {
        Write-FiloUiWarn 'Retired executables will be checked again on the next successful installation.'
    }
}

function Invoke-FiloInstall {
    param([string]$Bundle,$Manifest,[string]$Root,[string]$State,[string]$Worker,$Client,[string]$Bind,[int]$Port,$SourceOptions,[string]$Transport="ip")
    if (-not $SourceOptions) {
        $sourceIds=if ($Client.PSObject.Properties['Sources']) { @($Client.Sources) } else { @('codex-desktop') }
        $SourceOptions=Get-FiloSourceOptions $Worker $sourceIds '' $false 7438 $false $Port
    }
    $hasDesktop=$SourceOptions.Sources -contains 'codex-desktop'
    $hasClaude=@($SourceOptions.Sources | Where-Object { $_ -in @('claude-code','claude-desktop') }).Count -gt 0
    $publicMode=if ($hasDesktop) { 'existing' } else { 'multi-source' }
    $mode=if ($hasDesktop) { 'standalone' } else { 'multi-source' }
    $program=Get-FiloProgramRoot
    $savedPath=Join-Path $State 'config.json'
    $saved=if (Test-Path -LiteralPath $savedPath) { Get-Content -LiteralPath $savedPath -Raw | ConvertFrom-Json } else { $null }
    $fresh=-not ($saved -and $saved.PSObject.Properties['layoutVersion'] -and $saved.layoutVersion -eq 1)
    if ((Test-FiloPathInside $Bundle $program) -or (Test-FiloPathInside $Bundle $Root) -or
        [IO.Path]::GetFullPath($Bundle).TrimEnd('\') -ieq $program.TrimEnd('\')) {
        throw 'Run installation from an extracted bundle outside the installed program and data directories'
    }
    # Complete integrity, component ownership and endpoint preflight before stopping.
    $safeState=Assert-FiloPrivatePath $State $Root
    if ((Split-Path -Parent $safeState).TrimEnd('\') -ine [IO.Path]::GetFullPath($Root).TrimEnd('\')) {
        throw 'Public Filo state must be a direct child of its data directory'
    }
    $publicTokenPath=Assert-FiloPrivatePath (Join-Path $safeState 'token') $Root
    # Validate existing credentials before interruption, without creating new ones.
    if (Test-Path -LiteralPath $publicTokenPath) { New-FiloToken $publicTokenPath }
    $endpoints=Get-FiloHelperEndpoints $Worker -IgnoreExisting:$fresh
    $nativeUrl=if ($hasDesktop) { $endpoints.NativeUrl } else { '' }
    if ($hasDesktop -and -not $nativeUrl) { $nativeUrl='ws://127.0.0.1:7436' }
    $componentPlan=New-FiloClaudeComponentPlan $Bundle $Worker $Client.Profile $Client.Sid $SourceOptions.Sources
    $servicePlan=New-FiloServicePlan $Bundle $safeState $Client.Sid $Client.Profile $SourceOptions.Sources
    $providerPlan=New-FiloProviderPlan $Bundle $Client.Profile $Client.Sid $SourceOptions.Sources
    $terminalPlan=New-FiloElevatedTerminalPlan $safeState $providerPlan $SourceOptions.Sources
    $profiles=@(Get-CimInstance Win32_UserProfile | Where-Object { -not $_.Special -and $_.LocalPath } | ForEach-Object LocalPath)
    $profiles=@($profiles + @($Client.Profile) | Select-Object -Unique)
    Write-FiloUiStep 1 4 (Get-FiloText stop)
    Stop-FiloInstalledResources $Root $program $profiles -Upgrade
    Remove-FiloFirewallRules
    Write-FiloUiOk (Get-FiloText stopped)
    Write-FiloUiRail
    if ($fresh) {
        # Remove managed native helper bytes before discarding their old receipts.
        foreach ($base in @($Root) + @(Get-FiloLegacyDirectories $Root $profiles)) {
            if (-not (Test-Path -LiteralPath $base)) { continue }
            foreach ($receipt in @(Get-ChildItem -LiteralPath $base -Filter 'claude-components.json' -File -Recurse -Force)) {
                $record=Get-Content -LiteralPath $receipt.FullName -Raw | ConvertFrom-Json
                Remove-FiloClaudeComponents $receipt.DirectoryName ([string]$record.sid)
            }
        }
        if (Test-Path -LiteralPath $Root) {
            $safe=Assert-FiloPrivatePath $Root (Split-Path -Parent $Root)
            # Keep the public credential in place even if cleanup or replacement
            # fails. No copy, regeneration or in-memory-only backup is needed.
            foreach ($entry in @(Get-ChildItem -LiteralPath $safe -Force)) {
                if ($entry.FullName -ieq $safeState) { continue }
                Remove-Item -LiteralPath $entry.FullName -Recurse -Force
            }
            if (Test-Path -LiteralPath $safeState) {
                foreach ($entry in @(Get-ChildItem -LiteralPath $safeState -Force)) {
                    if ($terminalPlan -and $terminalPlan.Snapshots.ContainsKey($entry.FullName)) { continue }
                    if ($entry.FullName -ieq $publicTokenPath -or ($servicePlan -and $entry.FullName -ieq $servicePlan.Root)) { continue }
                    Remove-Item -LiteralPath $entry.FullName -Recurse -Force
                }
            }
        }
        $componentPlan=New-FiloClaudeComponentPlan $Bundle $Worker $Client.Profile $Client.Sid $SourceOptions.Sources
    }
    Remove-FiloLegacyDirectories $Root $profiles
    try {
        Write-FiloUiStep 2 4 (Get-FiloText runtime)
        $runtime=Install-FiloRuntime $Bundle $Manifest $Root $Client.Sid
        $filo=Join-Path $runtime 'bin\filo.exe'
        $wrapper=Join-Path $runtime 'bin\nssm.exe'
        Grant-FiloDirectoryRead $Root $Client.Sid
        Grant-FiloDirectoryRead (Join-Path $Root 'agents') $Client.Sid
        Protect-FiloDirectory $State
        Protect-FiloDirectory $Worker $Client.Sid
        New-FiloToken (Join-Path $State 'token')
        New-FiloToken (Join-Path $Worker 'token')
        if ($hasClaude) { New-FiloToken (Join-Path $Worker 'claude-mod-token') }
        $launch=@{layoutVersion=1;runtimeDirectory=$runtime;revision=$Manifest.revision;
            desktopSid=$Client.Sid;workspaceDirectory=$Client.Profile;sources=@($SourceOptions.Sources)}
        $workerConfig=@{bind='127.0.0.1';port=$endpoints.WorkerPort;desktopSid=$Client.Sid;sources=@($SourceOptions.Sources)}
        $gatewayConfig=@{layoutVersion=1;transport=$Transport;bind=$Bind;port=$Port;desktopSid=$Client.Sid;sources=@($SourceOptions.Sources);
            workerUrl=$endpoints.WorkerUrl;workerTokenPath=(Join-Path $Worker 'token')}
        if ($hasDesktop) { $launch.appServerUrl=$nativeUrl; $workerConfig.appServerUrl=$nativeUrl }
        foreach ($record in @($launch,$workerConfig,$gatewayConfig)) {
            if ($SourceOptions.CodexDaemonSocket) { $record.codexDaemonSocket=$SourceOptions.CodexDaemonSocket }
            if ($hasClaude) { $record.claudeBridgePort=$SourceOptions.ClaudeBridgePort }
        }
        if ($hasClaude) {
            Write-FiloJson (Join-Path $Worker 'claude-mod.json') @{
                url=('http://127.0.0.1:' + $SourceOptions.ClaudeBridgePort + '/claude-mod/v1/')
                tokenFile=(Join-Path $Worker 'claude-mod-token')
            }
        }
        Install-FiloClaudeComponents $componentPlan $filo
        Install-FiloProviderComponents $providerPlan
        Install-FiloProviderComponents $servicePlan
        if ($terminalPlan) { Install-FiloProviderComponents $terminalPlan }
        if (-not $hasClaude -and (Test-Path -LiteralPath (Join-Path $Worker 'claude-mod.json'))) {
            Remove-Item -LiteralPath (Join-Path $Worker 'claude-mod.json') -Force
        }
        Write-FiloJson (Join-Path $Worker 'launch.json') $launch
        Write-FiloJson (Join-Path $Worker 'config.json') $workerConfig
        Write-FiloJson (Join-Path $State 'config.json') $gatewayConfig
        foreach ($name in @('gateway.stop','gateway.pid')) {
            $path=Join-Path $Worker $name
            if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
        }
        Update-FiloMachinePath $program
        if ($hasDesktop) {
            Set-FiloUserCodexCliPath $Client.Sid (Join-Path $runtime 'bin\filo-codex-shim.exe') $State
            Write-FiloUiOk (Get-FiloText shim)
        } else {
            Restore-FiloUserCodexCliPath $Client.Sid $State
        }
        Write-FiloUiOk "$(Get-FiloText location): $runtime"
        Write-FiloUiOk "$(Get-FiloText pathAdd): $(Join-Path $program 'bin')"
        Write-FiloUiRail
        Write-FiloUiStep 3 4 (Get-FiloText start)
        $taskOptions=New-FiloTaskOptions $Client.Sid
        if ($hasDesktop) {
            $hostAction=New-FiloTaskAction $runtime $Worker Host $Client.Profile
            Register-FiloUserTask 'Filo-Standalone-Host' $hostAction $Client.Sid $taskOptions
        }
        $gatewayAction=New-FiloTaskAction $runtime $Worker Gateway $Client.Profile
        Register-FiloUserTask 'Filo-User-Agent' $gatewayAction $Client.Sid $taskOptions
        if ($hasDesktop) { Start-ScheduledTask -TaskName 'Filo-Standalone-Host' }
        Start-ScheduledTask -TaskName 'Filo-User-Agent'
        Wait-FiloEndpoint $endpoints.WorkerUrl (Join-Path $Worker 'token') $mode -Seconds 45
        Write-FiloUiOk (Get-FiloText worker)
        & (Join-Path $runtime 'scripts\system-service.ps1') -Action Install -RuntimeDirectory $runtime -StateDirectory $State -FiloPath $filo -WrapperPath $wrapper | Out-Null
        Write-FiloUiOk (Get-FiloText gateway)
        if ($Bind -ne '127.0.0.1') {
            $firewallAddress=if ($Bind -eq '0.0.0.0') { 'Any' } else { $Bind }
            New-NetFirewallRule -Name 'Filo-Remote' -DisplayName 'Filo Remote' -Group 'Filo' -Direction Inbound `
                -Action Allow -Protocol TCP -LocalAddress $firewallAddress -LocalPort $Port -RemoteAddress '100.64.0.0/10' `
                -Program $filo -Profile Any | Out-Null
            Write-FiloUiOk "$(Get-FiloText firewall) $Port"
        }
        Write-FiloUiRail
        Write-FiloUiStep 4 4 (Get-FiloText verify)
        $probeBind=if ($Bind -eq '0.0.0.0') { '127.0.0.1' } else { $Bind }
        Wait-FiloEndpoint ("http://${probeBind}:$Port") (Join-Path $State 'token') $publicMode -FiloPath $filo
        if (-not (Test-Path -LiteralPath $filo -PathType Leaf)) { throw 'Fixed Filo entrypoint is missing' }
        Write-FiloUiOk (Get-FiloText endpointOk)
        if ($SourceOptions.Sources -contains 'deepseek-service') {
            $connection=Test-FiloDshAttachment $filo ("http://${probeBind}:$Port") (Join-Path $State 'token')
            switch ($connection) {
                'connected' { Write-FiloUiOk (Get-FiloText attached) }
                'offline'   { Write-FiloUiOk (Get-FiloText nextStart) }
                default     { Write-Warning 'DeepSeek Harness service is installed but has not registered with Filo. Check the native plugin status.' }
            }
        }
        Remove-FiloRetiredImages $runtime
        Write-FiloInstallSummary -Title (Get-FiloText complete) -Tone ok -Rows @(
            [pscustomobject]@{ Label=(Get-FiloText client);     Value=$Client.Name }
            [pscustomobject]@{ Label=(Get-FiloText endpoint);   Value="http://${Bind}:$Port" }
            [pscustomobject]@{ Label=(Get-FiloText sources);    Value=($SourceOptions.Sources -join ', ') }
            [pscustomobject]@{ Label=(Get-FiloText command);    Value="filo  ($filo)" }
            [pscustomobject]@{ Label=(Get-FiloText tokenFile); Value="$State\token" }
        ) -Footer @(
            "$(Get-FiloText path): filo",
            ((Get-FiloText uninstall) + ': & "C:\Program Files\Filo\Install-Filo.ps1" -Uninstall')
        )
        if ($FiloLanguage -and -not [Console]::IsOutputRedirected) {
            Write-Output "$(Get-FiloText complete): $($Client.Name)  http://${Bind}:$Port"
            Write-Output "$(Get-FiloText command): $filo. $(Get-FiloText tokenFile): $State\token. $(Get-FiloText sources): $($SourceOptions.Sources -join ', ')."
        } else {
            Write-Output "Filo installed for $($Client.Name): http://${Bind}:$Port"
            Write-Output "Command: $filo. Access token file: $State\token. Sources: $($SourceOptions.Sources -join ', ')."
        }
        Show-FiloAccessToken (Join-Path $State 'token')
    } catch {
        $failure=$_
        if ($terminalPlan -and $terminalPlan.Written.Count) {
            try { Restore-FiloComponentFiles $terminalPlan }
            catch { Write-FiloUiErr "OpenCode registration rollback: $($_.Exception.Message)" }
        }
        if ($servicePlan -and $servicePlan.Written.Count) {
            try { Restore-FiloComponentFiles $servicePlan $servicePlan.PublishLast }
            catch { Write-FiloUiErr "Service component rollback: $($_.Exception.Message)" }
        }
        if ($providerPlan -and $providerPlan.Written.Count) {
            try { Restore-FiloComponentFiles $providerPlan $providerPlan.PublishLast }
            catch { Write-FiloUiErr "Native component rollback: $($_.Exception.Message)" }
        }
        Write-FiloUiErr $failure.Exception.Message
        # An in-place replacement cannot roll back to a hash directory. Leave one
        # stopped installation and a precise nonzero error, never mixed versions.
        try { Stop-FiloInstalledResources $Root $program $profiles -Upgrade }
        catch {
            Write-FiloInstallSummary -Title (Get-FiloText failed) -Tone err -Rows @(
                [pscustomobject]@{ Label=(Get-FiloText error);   Value=$failure.Exception.Message }
                [pscustomobject]@{ Label=(Get-FiloText cleanup); Value=$_.Exception.Message }
            )
            throw "Filo installation failed: $($failure.Exception.Message). Cleanup also failed: $($_.Exception.Message)"
        }
        Write-FiloInstallSummary -Title (Get-FiloText failed) -Tone err -Rows @(
            [pscustomobject]@{ Label=(Get-FiloText error); Value=$failure.Exception.Message }
        ) -Footer @((Get-FiloText retryInstall))
        throw "Filo installation failed: $($failure.Exception.Message). Filo resources are stopped; rerun the complete installer after correcting the reported cause."
    }
}
