<#
.SYNOPSIS
One-command Filo Windows installation, matching the Conch installer workflow.
.EXAMPLE
irm https://raw.githubusercontent.com/newo-ether/filo/main/install.ps1 | iex
.EXAMPLE
.\install.ps1 -Version v0.1.0 -Clients codex:<Windows-SID>
#>
[CmdletBinding()]
param(
    [ValidatePattern('^(latest|v[0-9]+\.[0-9]+\.[0-9]+)$')]
    [string]$Version = 'latest',
    [string[]]$Clients,
    [switch]$ListClients,
    [switch]$ValidateOnly,
    [switch]$Uninstall,
    [switch]$KeepSettings,
    [switch]$ReuseClients,
    [string]$Bind,
    [string]$CodexDaemonSocket,
    [ValidateRange(1024,65535)][int]$ClaudeBridgePort = 7438,
    [switch]$CopyClaudeMod,
    [string]$ClaudeModDirectory,
    [ValidateRange(1024,65535)][int]$Port = 7435
)
$installerOptions = @{}
foreach ($name in @('Clients','ListClients','ValidateOnly','Uninstall','KeepSettings','ReuseClients','Bind','Port','CodexDaemonSocket','ClaudeBridgePort','CopyClaudeMod','ClaudeModDirectory')) {
    if ($PSBoundParameters.ContainsKey($name)) { $installerOptions[$name] = $PSBoundParameters[$name] }
}
if ($KeepSettings -and -not $Uninstall) { throw 'KeepSettings requires Uninstall.' }
if ($ReuseClients -and ($Uninstall -or $ListClients -or $installerOptions.ContainsKey('Clients'))) {
    throw 'ReuseClients is only valid for an upgrade without an explicit client list.'
}
if ($installerOptions.ContainsKey('Clients') -and
    (-not $Clients -or @($Clients | Where-Object { [string]::IsNullOrWhiteSpace($_) }).Count)) {
    throw 'Clients must contain at least one non-empty client ID. Use -ListClients to discover IDs.'
}

function Assert-FiloDownloadUrl {
    param([uri]$Url)
    if ($Url.Scheme -ne 'https' -or $Url.Port -ne 443 -or $Url.UserInfo -or
        $Url.Host -notin @('api.github.com','github.com','objects.githubusercontent.com','release-assets.githubusercontent.com')) {
        throw 'The release download must stay on the official HTTPS GitHub endpoints.'
    }
}

function Get-FiloReleaseResponse {
    param([uri]$Url)
    Assert-FiloDownloadUrl $Url
    $request = [Net.HttpWebRequest]::Create($Url)
    $request.AllowAutoRedirect = $false
    $request.Timeout = 30000
    $request.ReadWriteTimeout = 30000
    $request.UserAgent = 'Filo-Installer'
    return $request.GetResponse()
}

function Get-FiloLatestReleaseTag {
    $latest = [uri]'https://github.com/newo-ether/filo/releases/latest'
    for ($attempt = 1; $attempt -le 3; $attempt++) {
        $response = $null
        try {
            $response = Get-FiloReleaseResponse $latest
            if ([int]$response.StatusCode -notin @(301,302,303,307,308) -or -not $response.Headers['Location']) {
                throw 'GitHub did not identify a published Filo release.'
            }
            $target = [uri]::new($latest, $response.Headers['Location'])
            Assert-FiloDownloadUrl $target
            if ($target.Host -ne 'github.com' -or $target.Query -or $target.Fragment -or
                $target.AbsolutePath -cnotmatch '^/newo-ether/filo/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$') {
                throw 'The latest release redirect has an invalid Filo version.'
            }
            return $Matches[1]
        } catch {
            if ($attempt -eq 3) { throw }
            Write-Warning "Release lookup interrupted; retry $attempt of 2. Installation has not started."
            Start-Sleep -Seconds 2
        } finally { if ($response) { $response.Dispose() } }
    }
}

function Receive-FiloReleaseFile {
    param([uri]$Url, [string]$Destination, [long]$MaximumBytes)
    $originalUrl = $Url
    for ($attempt = 1; $attempt -le 3; $attempt++) {
        try {
            $Url = $originalUrl
            $deadline = [DateTime]::UtcNow.AddMinutes(5)
            for ($redirects = 0; $redirects -le 5; $redirects++) {
                $response = $null
                try {
                    $response = Get-FiloReleaseResponse $Url
                    $status = [int]$response.StatusCode
                    if ($status -in @(301,302,303,307,308)) {
                        if ($redirects -eq 5 -or -not $response.Headers['Location']) { throw 'Too many release redirects.' }
                        $Url = [uri]::new($Url, $response.Headers['Location'])
                        continue
                    }
                    if ($status -ne 200 -or $response.ContentLength -gt $MaximumBytes) {
                        throw 'The release response is invalid or exceeds its download limit.'
                    }
                    $inputStream = $response.GetResponseStream()
                    $outputStream = [IO.File]::Open($Destination, 'Create', 'Write', 'None')
                    try {
                        $buffer = New-Object byte[] 65536
                        [long]$total = 0
                        while (($count = $inputStream.Read($buffer,0,$buffer.Length)) -gt 0) {
                            $total += $count
                            if ($total -gt $MaximumBytes -or [DateTime]::UtcNow -gt $deadline) {
                                throw 'Release download exceeded its size or time limit.'
                            }
                            $outputStream.Write($buffer,0,$count)
                        }
                        if ($total -eq 0 -or ($response.ContentLength -ge 0 -and $total -ne $response.ContentLength)) {
                            throw 'Release download is empty or incomplete.'
                        }
                    } finally { $outputStream.Dispose(); $inputStream.Dispose() }
                    return
                } finally { if ($response) { $response.Dispose() } }
            }
        } catch {
            if (Test-Path -LiteralPath $Destination) { Remove-Item -LiteralPath $Destination -Force }
            if ($attempt -eq 3) { throw }
            Write-Warning "Download interrupted; retry $attempt of 2. Installation has not started."
            Start-Sleep -Seconds 2
        }
    }
}

function Get-FiloReleaseHash {
    param([string]$Manifest, [string]$AssetName)
    $matches = @(Get-Content -LiteralPath $Manifest | Where-Object {
        $_ -match ('^([a-fA-F0-9]{64})\s+\*?' + [regex]::Escape($AssetName) + '$')
    })
    if ($matches.Count -ne 1) { throw 'The release checksum manifest must contain exactly one Windows bundle.' }
    return $matches[0].Substring(0,64)
}

function Expand-FiloRelease {
    param([string]$Archive, [string]$Destination)
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $base = [IO.Path]::GetFullPath($Destination).TrimEnd('\') + '\'
    $zip = [IO.Compression.ZipFile]::OpenRead($Archive)
    try {
        if ($zip.Entries.Count -eq 0 -or $zip.Entries.Count -gt 512) { throw 'Invalid release entry count.' }
        $seen = @{}
        $entries = @()
        $root = $null
        [long]$total = 0
        foreach ($entry in $zip.Entries) {
            $name = $entry.FullName.Replace('\','/')
            $parts = $name.TrimEnd('/').Split('/')
            if ($name.StartsWith('/') -or $name -match '[:*?<>|"]' -or
                $parts[0] -notmatch '^filo-windows-[0-9a-f]{40}$') { throw 'Unsafe release archive path.' }
            foreach ($part in $parts) {
                if (-not $part -or $part -in @('.','..') -or $part -match '[. ]$|[\x00-\x1f]' -or
                    $part -match '^(?i:con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)') { throw 'Unsafe release archive component.' }
            }
            if ($root -and $root -cne $parts[0]) { throw 'Release archive has multiple roots.' }
            $root = $parts[0]
            $path = [IO.Path]::GetFullPath((Join-Path $base $name))
            if (-not $path.StartsWith($base,[StringComparison]::OrdinalIgnoreCase) -or $seen.ContainsKey($path)) {
                throw 'Duplicate or escaping release archive path.'
            }
            $seen[$path] = $true
            $mode = ($entry.ExternalAttributes -shr 16) -band 0xF000
            if ($mode -eq 0xA000 -or ($entry.ExternalAttributes -band 0x400)) { throw 'Release archive links are not allowed.' }
            $total += $entry.Length
            if ($entry.Length -gt 64MB -or $total -gt 256MB) { throw 'Expanded release exceeds its size limit.' }
            $entries += [pscustomobject]@{Entry=$entry;Path=$path;Directory=$name.EndsWith('/')}
        }
        foreach ($item in $entries) {
            if ($item.Directory) { [IO.Directory]::CreateDirectory($item.Path) | Out-Null; continue }
            [IO.Directory]::CreateDirectory((Split-Path -Parent $item.Path)) | Out-Null
            $inputStream = $item.Entry.Open()
            $outputStream = [IO.File]::Open($item.Path,'CreateNew','Write','None')
            try {
                $buffer = New-Object byte[] 65536
                [long]$written = 0
                while (($count = $inputStream.Read($buffer,0,$buffer.Length)) -gt 0) {
                    $written += $count
                    if ($written -gt $item.Entry.Length) { throw 'Expanded entry size does not match the archive.' }
                    $outputStream.Write($buffer,0,$count)
                }
                if ($written -ne $item.Entry.Length) { throw 'Truncated release entry.' }
            } finally { $outputStream.Dispose(); $inputStream.Dispose() }
        }
        return Join-Path $Destination $root
    } finally { $zip.Dispose() }
}

function Assert-FiloReleaseContents {
    param([string]$Directory)
    $base = [IO.Path]::GetFullPath($Directory).TrimEnd('\') + '\'
    $manifestPath = Join-Path $base 'manifest.json'
    if ((Get-Item -LiteralPath $manifestPath).Length -gt 1MB) { throw 'Release manifest is too large.' }
    $manifest = Get-Content -Encoding UTF8 -LiteralPath $manifestPath -Raw | ConvertFrom-Json
    if ($manifest.revision -notmatch '^[0-9a-f]{40}$' -or
        (Split-Path -Leaf $Directory) -cne ('filo-windows-' + $manifest.revision)) { throw 'Release revision mismatch.' }
    $seen = @{}
    foreach ($file in $manifest.files) {
        if ($file.path -match '[:*?<>|"]' -or [IO.Path]::IsPathRooted($file.path) -or
            $file.sha256 -notmatch '^[a-fA-F0-9]{64}$') { throw 'Invalid release manifest entry.' }
        $path = [IO.Path]::GetFullPath((Join-Path $base $file.path))
        if (-not $path.StartsWith($base,[StringComparison]::OrdinalIgnoreCase) -or $seen.ContainsKey($path)) {
            throw 'Duplicate or escaping manifest path.'
        }
        $seen[$path] = $true
        if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ine $file.sha256) {
            throw "Release file checksum mismatch: $($file.path)"
        }
    }
    $actual = @(Get-ChildItem -LiteralPath $base -Recurse -File)
    if ($actual.Count -ne $seen.Count + 1) { throw 'Release contains unverified files.' }
    foreach ($required in @('Install-Filo.ps1','scripts\install.ps1','tools\filo.exe','tools\filo-codex-shim.exe','tools\nssm.exe','tools\FiloBackground.exe')) {
        if (-not $seen.ContainsKey((Join-Path $base $required))) { throw "Incomplete release: $required" }
    }
    return $manifest.revision
}

& {
    $ErrorActionPreference = 'Stop'
    # This child scope preserves the caller's preference in the irm | iex path.
    $ProgressPreference = 'SilentlyContinue'
    Set-StrictMode -Version 2
    $architecture = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    if ($env:OS -ne 'Windows_NT' -or $architecture -ne 'AMD64') {
        throw 'Filo currently supports Windows x64 with explicitly selected native sources.'
    }
    if ($ValidateOnly -and $Uninstall) { throw 'ValidateOnly cannot be combined with Uninstall.' }
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = ([Security.Principal.WindowsPrincipal]::new($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if (-not $admin -and -not ($ValidateOnly -or $ListClients)) {
        throw 'Open PowerShell as administrator, then run this command again. No changes were made.'
    }
    $previousSecurityProtocol = [Net.ServicePointManager]::SecurityProtocol
    $stage = Join-Path ([IO.Path]::GetTempPath()) ('Filo-Install-' + [guid]::NewGuid().ToString('N'))
    $stage = [IO.Path]::GetFullPath($stage)
    for ($part = Split-Path -Parent $stage; $part; $part = Split-Path -Parent $part) {
        if ((Get-Item -LiteralPath $part -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw 'The temporary installation path must not contain links.'
        }
    }
    New-Item -ItemType Directory -Path $stage | Out-Null
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        $acl = [Security.AccessControl.DirectorySecurity]::new()
        $acl.SetAccessRuleProtection($true,$false)
        foreach ($sid in @('S-1-5-18','S-1-5-32-544',$identity.User.Value) | Select-Object -Unique) {
            $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
                [Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
        }
        Set-Acl -LiteralPath $stage -AclObject $acl
        $redirected = $false
        try { $redirected = [Console]::IsOutputRedirected } catch { $redirected = $false }
        $hasVt = [bool]($Host.UI -and $Host.UI.PSObject.Properties['SupportsVirtualTerminal'] -and $Host.UI.SupportsVirtualTerminal)
        $ansi = (-not $redirected) -and ($hasVt -or [bool]$env:WT_SESSION -or [bool]$env:ConEmuANSI -or ([string]$env:TERM -match 'xterm|vt100|ansi'))
        $esc = [char]27
        if ($ansi) {
            $d = "$esc[90m"; $bc = "$esc[96m"; $bw = "$esc[1m$esc[97m"; $g = "$esc[92m"; $r = "$esc[0m"
            $tl = [char]0x256D; $bl = [char]0x2570; $hb = [string][char]0x2500; $vb = [char]0x2502
            $dm = [char]0x25C6; $dt = [char]0x25CF; $ok = [char]0x2713; $md = [char]0x00B7
            try { $Host.UI.RawUI.WindowTitle = 'Filo Installer' } catch { }
            Write-Host ''
            Write-Host ("  {0}{1}{2}{2} {3}{4} {5}Filo {0}{6}{7}" -f $d, $tl, $hb, $bc, $dm, $bw, ($hb * 37), $r)
            Write-Host ("  {0}{1}{2}  Agent Bridge {0}{3} Windows Installer (x64){2}" -f $d, $vb, $r, $md)
            Write-Host ("  {0}{1}{2}{3}" -f $d, $bl, ($hb * 47), $r)
            Write-Host ''
            Write-Host ("  {0}{1}{2} {3}[1/3]{2} {4}Finding the Windows release{2}" -f $bc, (([string][char]0x2501 * 2) + $d + ([string][char]0x2500 * 6)), $r, $d, $bw)
        } else {
            Write-Host ''
            Write-Host ('  +-- * Filo ' + ('-' * 37)) -ForegroundColor Cyan
            Write-Host '  |  Agent Bridge - Windows Installer (x64)'
            Write-Host ('  +' + ('-' * 47)) -ForegroundColor DarkGray
            Write-Host ''
            Write-Host '  ==------ [1/3] Finding the Windows release' -ForegroundColor Cyan
        }
        $tag = $Version
        if ($tag -eq 'latest') { $tag = Get-FiloLatestReleaseTag }
        $url = "https://github.com/newo-ether/filo/releases/download/$tag"
        $asset = 'filo-windows-amd64.zip'
        $checksums = Join-Path $stage 'checksums.txt'
        $archive = Join-Path $stage $asset
        if ($ansi) {
            Write-Host ("  {0}{1}{2}  {3}{4}{2} Release {5}" -f $d, $vb, $r, $g, $ok, $tag)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
            Write-Host ("  {0}{1}{2} {3}[2/3]{2} {4}Downloading and verifying {5}{2}" -f $bc, (([string][char]0x2501 * 5) + $d + ([string][char]0x2500 * 3)), $r, $d, $bw, $tag)
        } else {
            Write-Host "  |  + Release $tag" -ForegroundColor Green
            Write-Host '  |' -ForegroundColor DarkGray
            Write-Host "  =====--- [2/3] Downloading and verifying $tag" -ForegroundColor Cyan
        }
        Receive-FiloReleaseFile "$url/checksums.txt" $checksums 64KB
        $expected = Get-FiloReleaseHash $checksums $asset
        Receive-FiloReleaseFile "$url/$asset" $archive 64MB
        if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ine $expected) {
            throw 'Windows bundle SHA-256 mismatch. Installation has not started; run the installer again.'
        }
        $bundle = Expand-FiloRelease $archive (Join-Path $stage 'bundle')
        $revision = Assert-FiloReleaseContents $bundle
        if ($ansi) {
            Write-Host ("  {0}{1}{2}  {3}{4}{2} Verified source {5}" -f $d, $vb, $r, $g, $ok, $revision)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
            Write-Host ("  {0}{1}{2} {3}[3/3]{2} {4}Starting Filo installer{2}" -f $bc, (([string][char]0x2501 * 8) + $d + ([string][char]0x2500 * 0)), $r, $d, $bw)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
        } else {
            Write-Host "  |  + Verified source $revision" -ForegroundColor Green
            Write-Host '  |' -ForegroundColor DarkGray
            Write-Host '  ======== [3/3] Starting Filo installer' -ForegroundColor Cyan
            Write-Host '  |' -ForegroundColor DarkGray
        }
        $prevBanner = $env:FILO_BANNER_SHOWN
        $env:FILO_BANNER_SHOWN = '1'
        try {
            & (Join-Path $bundle 'Install-Filo.ps1') @installerOptions
        } finally {
            $env:FILO_BANNER_SHOWN = $prevBanner
        }
    } finally {
        [Net.ServicePointManager]::SecurityProtocol = $previousSecurityProtocol
        $temporaryRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\'
        if (-not $stage.StartsWith($temporaryRoot,[StringComparison]::OrdinalIgnoreCase) -or
            (Split-Path -Leaf $stage) -notmatch '^Filo-Install-[a-f0-9]{32}$') { throw 'Refusing cleanup outside the installer temporary directory.' }
        if (Test-Path -LiteralPath $stage) {
            $links = @(Get-ChildItem -LiteralPath $stage -Force -Recurse | Where-Object { $_.Attributes -band [IO.FileAttributes]::ReparsePoint })
            if ($links.Count -or ((Get-Item -LiteralPath $stage).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                Write-Warning 'Temporary directory contains links; automatic cleanup was skipped.'
            } else { Remove-Item -LiteralPath $stage -Recurse -Force }
        }
    }
}
