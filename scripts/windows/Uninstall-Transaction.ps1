. (Join-Path $PSScriptRoot 'Install-Layout.ps1')
. (Join-Path $PSScriptRoot 'Claude-Components.ps1')
. (Join-Path $PSScriptRoot 'Provider-Components.ps1')
. (Join-Path $PSScriptRoot 'Install-UI.ps1')

function Invoke-FiloUninstall {
    param([string]$Bundle,[string]$Root,[string]$State,[string]$Worker,[string]$Sid,[switch]$KeepSettings)
    $program=Get-FiloProgramRoot
    $accounts=@(Get-CimInstance Win32_UserProfile | Where-Object { -not $_.Special -and $_.LocalPath })
    $profiles=@($accounts | ForEach-Object LocalPath)
    $servicePlan=New-FiloServicePlan $Bundle $State $Sid '' @()
    $terminalPlan=New-FiloElevatedTerminalPlan $State $null @()
    $providers=@(foreach ($account in $accounts) {
        if ($account.PSObject.Properties['SID'] -and $account.SID -match '^S-1-(5-21|12-1)-') {
            New-FiloProviderPlan $Bundle $account.LocalPath $account.SID @()
        }
    })
    $componentPlan=$null
    if ($Worker -and (Test-Path -LiteralPath (Join-Path $Worker 'claude-components.json'))) {
        $receipt=Read-FiloComponentBytes (Join-Path $Worker 'claude-components.json') 8192
        $record=[Text.Encoding]::UTF8.GetString($receipt) | ConvertFrom-Json
        $componentPlan=New-FiloClaudeComponentPlan $Bundle $Worker ([string]$record.profile) $Sid @()
    }
    Write-FiloUiStep 1 2 'Stopping Filo services, tasks and removing integrations'
    Stop-FiloInstalledResources $Root $program $profiles
    Install-FiloProviderComponents $servicePlan
    if ($terminalPlan) { Install-FiloProviderComponents $terminalPlan }
    foreach ($provider in $providers) { Install-FiloProviderComponents $provider }
    if ($componentPlan) { Install-FiloClaudeComponents $componentPlan }
    foreach ($profile in $profiles) {
        $marker=Join-Path $profile '.claude\skills\filo-observer\.filo-owner.json'
        if (-not (Test-Path -LiteralPath $marker)) { continue }
        $record=Get-Content -LiteralPath $marker -Raw | ConvertFrom-Json
        $ownedWorker=Get-FiloWorkerState $Root $profile ([string]$record.sid) ''
        $orphan=New-FiloClaudeComponentPlan $Bundle $ownedWorker $profile ([string]$record.sid) @()
        Install-FiloClaudeComponents $orphan
    }
    Remove-FiloFirewallRules
    Update-FiloMachinePath $program -Remove
    Restore-FiloUserCodexCliPath $Sid $State
    Write-FiloUiOk 'Services, firewall rules, Mod components and PATH cleaned up'
    Write-FiloUiRail
    $targets=@($program)
    if ($KeepSettings) {
        Write-FiloUiStep 2 2 'Removing program files and keeping private settings'
    } else {
        Write-FiloUiStep 2 2 'Removing program and private data directories'
        $targets+=$Root
    }
    Remove-FiloLegacyDirectories $Root $profiles
    foreach ($directory in $targets) {
        if (Test-Path -LiteralPath $directory) {
            $safe=Assert-FiloPrivatePath $directory (Split-Path -Parent $directory)
            Remove-Item -LiteralPath $safe -Recurse -Force
        }
    }
    if ($KeepSettings) {
        Write-FiloUiOk 'Program removed. Private settings and pairing retained.'
        Write-Output 'Filo uninstalled: service, tasks, firewall, PATH and program removed. Private data retained.'
        return
    }
    Write-FiloUiOk 'Program and private data removed'
    Write-FiloUiCard -Title 'Uninstall Complete' -Tone ok -Rows @(
        [pscustomobject]@{ Label='Removed'; Value='service, tasks, firewall, PATH, program and private data' }
    )
    Write-Output 'Filo uninstalled: service, tasks, firewall, PATH, program and private data removed.'
}
