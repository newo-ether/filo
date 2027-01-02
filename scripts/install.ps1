<#
.SYNOPSIS
Install Filo for explicitly selected native sources under one Windows account.
.DESCRIPTION
Uses the bundled Go service binary and the local service manager. The SYSTEM gateway
and ordinary-user auxiliaries never redirect desktop startup or control original
desktop processes.
#>
[CmdletBinding()]
param(
    [string]$BundleDirectory,
    [string[]]$Clients,
    [switch]$ListClients,
    [switch]$ValidateOnly,
    [switch]$Uninstall,
    [switch]$KeepSettings,
    [switch]$ReuseClients,
    [ValidateSet('ip','tailcat','both')][string]$Transport,
    [string]$Bind,
    [string]$CodexDaemonSocket,
    [ValidateRange(1024,65535)][int]$ClaudeBridgePort = 7438,
    [switch]$CopyClaudeMod,
    [string]$ClaudeModDirectory,
    [ValidateRange(1024,65535)][int]$Port = 7435
)
$ErrorActionPreference='Stop'
# Native remoting transports may serialize progress into a blocking stderr pipe.
$ProgressPreference='SilentlyContinue'
if ($KeepSettings -and -not $Uninstall) { throw 'KeepSettings requires Uninstall.' }
if ($ReuseClients -and ($Uninstall -or $ListClients -or $PSBoundParameters.ContainsKey('Clients'))) {
    throw 'ReuseClients is only valid for an upgrade without an explicit client list.'
}
if ($PSBoundParameters.ContainsKey('Clients') -and
    (-not $Clients -or @($Clients | Where-Object { [string]::IsNullOrWhiteSpace($_) }).Count)) {
    throw 'Clients must contain at least one non-empty client ID. Use -ListClients to discover IDs.'
}
if ($ValidateOnly -and $Uninstall) { throw 'ValidateOnly cannot be combined with Uninstall; no resources changed' }
if (-not $BundleDirectory) { $BundleDirectory=Split-Path -Parent $PSScriptRoot }
. (Join-Path $PSScriptRoot 'windows\Install-UI.ps1')
. (Join-Path $PSScriptRoot 'windows\Client-Selection.ps1')
. (Join-Path $PSScriptRoot 'windows\Install-Support.ps1')
. (Join-Path $PSScriptRoot 'windows\Source-Selection.ps1')
. (Join-Path $PSScriptRoot 'windows\Installer-Tasks.ps1')
. (Join-Path $PSScriptRoot 'windows\Worker-Update.ps1')
. (Join-Path $PSScriptRoot 'windows\Host-Lifecycle.ps1')
. (Join-Path $PSScriptRoot 'windows\Install-Transaction.ps1')
. (Join-Path $PSScriptRoot 'windows\Uninstall-Transaction.ps1')
if ($ListClients) { @(Get-FiloClients) | Select-Object Id,Name,Supported,Version,Detail; return }
if (-not $ValidateOnly -and $env:FILO_BANNER_SHOWN -ne '1') {
    try { $Host.UI.RawUI.WindowTitle = "Filo $(Get-FiloText install)" } catch { }
    $meta = 'Windows ' + $(if ($Uninstall) { Get-FiloText uninstall } else { Get-FiloText install }) + ' (x64)'
    Write-FiloUiBanner -Title 'Filo' -Subtitle (Get-FiloText bridge) -Meta $meta
}
if (-not (Test-Path -LiteralPath (Join-Path $BundleDirectory 'manifest.json'))) {
    throw 'Use a complete Filo Windows bundle. No services, tasks or native files were changed.'
}
$manifest=Get-FiloBundle $BundleDirectory
$root=Join-Path $env:ProgramData 'Filo'
$admin=Test-FiloInstallAdministrator
if (-not $ValidateOnly -and -not $admin) {
    throw 'Run the Filo installer as administrator; discovery and bundle/client validation do not need elevation'
}
$state=$null; $existing=$null
$wrapper=Join-Path (Join-Path $env:ProgramFiles 'Filo') 'bin\nssm.exe'
$mutex=$null; $ownsMutex=$false
if ($admin) {
    $mutex=[Threading.Mutex]::new($false,'Global\Filo.Install')
    try { $ownsMutex=$mutex.WaitOne(0) } catch [Threading.AbandonedMutexException] { $ownsMutex=$true }
    if (-not $ownsMutex) { $mutex.Dispose(); throw 'Another Filo installation is already running' }
}
try {
if ($admin) {
    # Read installed identity and endpoints only while holding the installation lock.
    $state=Assert-FiloPrivatePath (Join-Path $root 'service') $root
    $configPath=Join-Path $state 'config.json'
    $existing=if (Test-Path -LiteralPath $configPath) { Get-Content -Raw -LiteralPath $configPath | ConvertFrom-Json } else { $null }
    # Old configuration is not adopted; the transaction retains its public token.
    if ($existing -and (-not $existing.PSObject.Properties['layoutVersion'] -or $existing.layoutVersion -ne 1)) { $existing=$null }
}

if ($Uninstall) {
    if (-not $admin) { throw 'Run the Filo installer as administrator' }
    if (-not $existing) {
        Invoke-FiloUninstall -Bundle $BundleDirectory -Root $root -State $state -Worker '' -Sid '' -KeepSettings:$KeepSettings
        return
    }
    $profile=Get-ItemPropertyValue -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$($existing.desktopSid)" -Name ProfileImagePath
    $worker=Get-FiloWorkerState $root $profile $existing.desktopSid $existing.workerTokenPath
    Invoke-FiloUninstall -Bundle $BundleDirectory -Root $root -State $state -Worker $worker -Sid $existing.desktopSid -KeepSettings:$KeepSettings
    return
}

if ($ReuseClients -and -not $existing) { throw 'ReuseClients requires an existing installation.' }
$detected=@(if (-not $ReuseClients) { Get-FiloClients })
$saved=@(if ($existing) { Get-FiloSavedClients $existing })
# An installed integration may be temporarily offline. Keep it available in an
# explicit selection too, without adding a second copy of a detected client.
$detectedIds=@($detected | Where-Object { $_.PSObject.Properties['Id'] } | ForEach-Object { $_.Id })
$choices=$detected + @($saved | Where-Object { $_.Id -notin $detectedIds })
$selected=@(if ($Clients) { Resolve-FiloSelection $choices $Clients }
    elseif ($ReuseClients) { $saved }
    elseif ($existing) {
        if ([Console]::IsInputRedirected -or [Console]::IsOutputRedirected -or $ValidateOnly) { $saved }
        else {
            Select-FiloClients -Clients $choices -InitialIds @($saved.Id)
        }
    }
    else { Select-FiloClients $detected })
if (-not $selected.Count) { Write-Output (Get-FiloText cancelled); return }
foreach ($item in @($selected | Where-Object { $_.PSObject.Properties['Compatibility'] -and $_.Compatibility -ne 'compatible' })) {
    if ($FiloLanguage -and $item.Compatibility -in @('version-unknown','needs-upgrade')) {
        $reason = if ($item.Compatibility -eq 'version-unknown') { Get-FiloText unknownVersion } else { Get-FiloText upgradeNeeded }
        Write-Warning "$($item.Id): $reason. $(Get-FiloText mods). $($item.Detail)"
    } else { Write-Warning "$($item.Name): $($item.Detail)" }
}
$client=$selected[0]
$sources=@($selected | ForEach-Object {
    if ($_.PSObject.Properties['Source']) { [string]$_.Source }
    elseif ($_.PSObject.Properties['Id']) { Get-FiloClientSource $_ } else { 'codex-desktop' }
} | Select-Object -Unique)
# One OpenCode CLI choice, with two Windows transports under the same user.
# The ordinary token cannot open all administrator / SSH pipes.
if ($sources -contains 'opencode' -and $sources -notcontains 'opencode-admin') { $sources += 'opencode-admin' }
if ($ClaudeModDirectory) { throw 'ClaudeModDirectory is no longer supported. Selecting a Claude client installs its observer automatically in the user plugin directory.' }
if ($CopyClaudeMod -and -not @($sources | Where-Object { $_ -in @('claude-code','claude-desktop') }).Count) {
    throw 'CopyClaudeMod requires a selected Claude client; its observer is installed automatically'
}
if ($ValidateOnly -and -not $admin) {
    [pscustomobject]@{
        Client=$client.Name;Sources=$sources;Revision=$manifest.revision;SeparateCliRequired=$false
        Changed=$false;InstalledStateChecked=$false
        Detail='Bundle and client verified. Run validation as administrator to check the existing service configuration.'
    }
    return
}
if ($existing -and $existing.desktopSid -ne $client.Sid) { throw 'Installed Filo belongs to another account. Uninstall it before switching accounts.' }
$address=Get-FiloInstallBind $Bind $(if ($existing) { $existing.bind })
if (!$Transport -and $existing -and $existing.PSObject.Properties['transport']) { $Transport=$existing.transport }
if (!$Transport -and !$existing -and !$Clients -and !$ValidateOnly) {
    Write-Host (Get-FiloText transport)
    Write-Host "  1. $(Get-FiloText ipOnly)"
    Write-Host "  2. $(Get-FiloText tcOnly)"
    Write-Host "  3. $(Get-FiloText tcBoth)"
    $Transport = switch (Read-Host '[1]') {
        '' { 'ip' }
        '1' { 'ip' }
        '2' { 'tailcat' }
        '3' { 'both' }
        default { throw (Get-FiloText transport) }
    }
}
if (!$Transport) { $Transport='ip' }
if ($Transport -eq 'tailcat') { $address='127.0.0.1' }
if ($existing -and -not $PSBoundParameters.ContainsKey('Port')) { $Port=$existing.port }
$worker=Get-FiloWorkerState $root $client.Profile $client.Sid $(if ($existing) { $existing.workerTokenPath })
$sourceOptions=Get-FiloSourceOptions $worker $sources $CodexDaemonSocket $PSBoundParameters.ContainsKey('CodexDaemonSocket') `
    $ClaudeBridgePort $PSBoundParameters.ContainsKey('ClaudeBridgePort') $Port -IgnoreExisting:(-not $existing)
if ($ValidateOnly) {
    $provider=New-FiloProviderPlan $BundleDirectory $client.Profile $client.Sid $sourceOptions.Sources
    $null=New-FiloElevatedTerminalPlan $state $provider $sourceOptions.Sources
    $null=New-FiloServicePlan $BundleDirectory $state $client.Sid $client.Profile $sourceOptions.Sources
    [pscustomobject]@{Client=$client.Name;Sources=$sources;Revision=$manifest.revision;Bind=$address;Port=$Port;SeparateCliRequired=$false;Changed=$false;InstalledStateChecked=$true}
    return
}
if (-not $admin) { throw 'Run the Filo installer as administrator; discovery and validation do not need elevation' }
Invoke-FiloInstall -Bundle $BundleDirectory -Manifest $manifest -Root $root -State $state -Worker $worker -Client $client -Transport $Transport -Bind $address -Port $Port -SourceOptions $sourceOptions
} finally {
    if ($mutex) { if ($ownsMutex) { $mutex.ReleaseMutex() }; $mutex.Dispose() }
}
