# Only a registered local dsh service with a private, attributable home
# may be selected. Do not execute client binaries or import their settings.
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'Component-Files.ps1')
. (Join-Path $PSScriptRoot 'Provider-Patch.ps1')

function Assert-FiloDshServicePath {
    param([string]$Path,[string]$Sid,[switch]$Directory)
    $full=Assert-FiloComponentPath $Path
    if ($Path.TrimEnd('\') -ine $full -or $full.Contains('%') -or $full.EndsWith('.') -or
        $full -match '\\[^\\]*[. ]\\' -or ([IO.DriveInfo]::new($full.Substring(0,3))).DriveType -ne 'Fixed') {
        throw 'Expected a canonical local DeepSeek service path'
    }
    $item=Get-Item -LiteralPath $full -Force -ErrorAction Stop
    if ($item.PSIsContainer -ne [bool]$Directory) { throw 'Unexpected DeepSeek service file type' }
    $acl=Get-Acl -LiteralPath $full -ErrorAction Stop
    $identities=@('S-1-5-18','S-1-5-32-544',$Sid)
    $owner=$acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
    if ($owner -notin $identities) { throw 'Unrecognized DeepSeek service owner' }
    $selected=$false
    foreach ($ace in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])) {
        if ($ace.AccessControlType -ne 'Allow') { continue }
        $principal=$ace.IdentityReference.Value
        if ($principal -eq $Sid -and ($ace.FileSystemRights -band [Security.AccessControl.FileSystemRights]::WriteData)) { $selected=$true }
        if ($principal -notin $identities -and ($Directory -or
            ($ace.FileSystemRights -band [Security.AccessControl.FileSystemRights]'Write,Delete,ChangePermissions,TakeOwnership'))) {
            throw 'The DeepSeek service path grants access to other accounts'
        }
    }
    if ($Directory -and -not $selected) { throw 'The selected account does not own this service profile' }
    return $full
}

function Resolve-FiloDshService {
    param($Service,$Parameters,[string]$Sid,[string]$Profile)
    if ($Sid -notmatch '^S-1-(5-21|12-1)-[0-9-]+$' -or $Service.ObjectName -ine 'LocalSystem' -or
        $Service.ImagePath.Trim('"') -notmatch '^[A-Za-z]:\\[^":]+\\nssm\.exe$' -or
        [IO.Path]::GetFileName($Parameters.Application) -ine 'node.exe') { throw 'Unknown DeepSeek service host' }
    $null=Assert-FiloDshServicePath $Parameters.Application $Sid
    $match=[regex]::Match($Parameters.AppParameters,'^\s*(?:"(?<entry>[A-Za-z]:\\[^"]+)"|(?<entry>[A-Za-z]:\\[^\s"]+))\s+(?:--profile\s+)?web(?:\s+.*)?$')
    if (-not $match.Success -or $Parameters.AppParameters -match '\s--(?:patch|from-default-profile|home|profile[=])') {
        throw 'Expected the native DeepSeek web service'
    }
    $entry=$match.Groups['entry'].Value
    if ($entry -notmatch '\\node_modules\\@deepseek-ai\\dsh\\lib\\bin\.js$') { throw 'Unknown dsh entry point' }
    $null=Assert-FiloDshServicePath $entry $Sid
    $package=Join-Path (Split-Path -Parent (Split-Path -Parent $entry)) 'package.json'
    $package=Assert-FiloDshServicePath $package $Sid
    $metadata=[Text.Encoding]::UTF8.GetString((Read-FiloComponentBytes $package)) | ConvertFrom-Json
    if ($metadata.name -cne '@deepseek-ai/dsh') { throw 'Expected the native DeepSeek Harness package' }
    $homes=@(foreach ($name in @('AppEnvironment','AppEnvironmentExtra')) {
        $property=$Parameters.PSObject.Properties[$name]
        if ($property) {
            foreach ($line in $property.Value) {
                if ($line -match '^DSH_HOME=(.*)$') { $matches[1] }
            }
        }
    })
    if ($homes.Count -ne 1) { throw 'A single explicit service DSH_HOME is required' }
    $directory=Assert-FiloDshServicePath $homes[0] $Sid -Directory
    if ($directory -ieq (Get-FiloProviderDirectory $Profile $Sid 'DSH_HOME' '.dsh')) {
        throw 'DeepSeek uses one shared session library. Select the user integration only.'
    }
    $patch=Join-Path $directory 'cordis.patch.yml'
    if (Test-Path -LiteralPath $patch) { $null=Assert-FiloDshServicePath $patch $Sid }
    return [pscustomobject]@{Home=$directory;Version=[string]$metadata.version;Sid=$Sid}
}

function Get-FiloDshService {
    param([string]$Sid,[string]$Profile)
    $key='HKLM:\SYSTEM\CurrentControlSet\Services\dsh'
    $service=Get-ItemProperty -LiteralPath $key -ErrorAction Stop
    $parameters=Get-ItemProperty -LiteralPath "$key\Parameters" -ErrorAction Stop
    return Resolve-FiloDshService $service $parameters $Sid $Profile
}

function Get-FiloDshServiceChoice {
    param([string]$Sid,[string]$Profile,[string]$Account)
    $location=Get-ItemPropertyValue -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$Sid" -Name ProfileImagePath -ErrorAction SilentlyContinue
    if (-not $location -or $location.TrimEnd('\') -ine $Profile.TrimEnd('\')) { return }
    try { $instance=Get-FiloDshService $Sid $Profile } catch { return }
    [pscustomobject]@{
        Id="deepseek-service:$Sid";Source='deepseek-service';Name="DeepSeek Harness (dsh, LocalSystem)";Supported=$true
        RuntimeState='discovered';Detail='Connect to the dsh service. Paired devices can run native actions as LocalSystem.'
        Profile=$Profile;Sid=$Sid;Account=$Account;Desktop=$null;CliCandidates=@();Version=$instance.Version
    }
}

# The encrypted gateway must be able to list the real owner's catalog.
# Keep a stopped native service stopped. The plugin will register on its next start.
function Test-FiloDshAttachment {
    param([string]$FiloPath,[string]$Url,[string]$TokenPath)
    $deadline=[DateTime]::UtcNow.AddSeconds(15)
    do {
        $instance=Get-Service -Name 'dsh' -ErrorAction SilentlyContinue
        if (-not $instance -or $instance.Status -eq 'Stopped') { return 'offline' }
        try {
            $response=& $FiloPath request -url $Url -token-file $TokenPath -timeout 3s -path '/v1/adapters/deepseek-service/sessions' 2>$null | Out-String
            if ($LASTEXITCODE -eq 0 -and ($response | ConvertFrom-Json).PSObject.Properties['sessions']) { return 'connected' }
        } catch { }
        Start-Sleep -Milliseconds 500
    } while ([DateTime]::UtcNow -lt $deadline)
    return 'unavailable'
}
