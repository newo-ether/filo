$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
# The negative fixtures below check English diagnostics. This process is isolated.
[Threading.Thread]::CurrentThread.CurrentUICulture = [Globalization.CultureInfo]::GetCultureInfo('en-US')
Set-StrictMode -Version 2
Add-Type -AssemblyName System.IO.Compression.FileSystem
$installer = Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) 'install.ps1'
$tokens = $null; $parseErrors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($installer,[ref]$tokens,[ref]$parseErrors)
if ($parseErrors.Count) { throw $parseErrors[0] }
foreach ($function in $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst]},$false)) {
    . ([scriptblock]::Create($function.Extent.Text))
}
function Assert-Throws {
    param([scriptblock]$Action,[string]$Pattern)
    try { & $Action } catch {
        if ($_.Exception.Message -notmatch $Pattern) { throw }
        return
    }
    throw "Expected rejection: $Pattern"
}
$root = Join-Path $env:TEMP ('Filo-Bootstrap-Test-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$revision = ('a' * 40) -join ''
$prefix = 'filo-windows-' + $revision
function New-TestArchive {
    param([string]$Name,[object[]]$Entries)
    $path = Join-Path $root ($Name + '.zip')
    $zip = [IO.Compression.ZipFile]::Open($path,'Create')
    try {
        foreach ($item in $Entries) {
            $entry = $zip.CreateEntry($item.Name)
            if ($item.PSObject.Properties['Attributes']) { $entry.ExternalAttributes = $item.Attributes }
            $writer = [IO.StreamWriter]::new($entry.Open())
            try { $writer.Write($item.Text) } finally { $writer.Dispose() }
        }
    } finally { $zip.Dispose() }
    return $path
}
try {
    foreach ($url in @('http://github.com/a','https://example.com/a','https://github.com:444/a',
        'https://user@github.com/a','https://github.com.evil.invalid/a')) {
        Assert-Throws { Assert-FiloDownloadUrl ([uri]$url) } 'official HTTPS'
    }
    foreach ($url in @('https://github.com/newo-ether/filo/releases/download/v0.1.0/a.zip',
        'https://release-assets.githubusercontent.com/a?signature=public-fixture')) { Assert-FiloDownloadUrl ([uri]$url) }
    # Exercise the production resolver with scripted HTTP responses, not a GitHub API.
    & {
        $script:lookupReplies = [Collections.Generic.Queue[object]]::new()
        $script:lookupCalls = 0
        $script:lookupDisposals = 0
        function Start-Sleep { param([int]$Seconds) }
        function Get-FiloReleaseResponse {
            param([uri]$Url)
            if ($Url.AbsoluteUri -cne 'https://github.com/newo-ether/filo/releases/latest') { throw 'Unexpected release lookup URL' }
            $script:lookupCalls++
            $reply = $script:lookupReplies.Dequeue()
            if ($reply -is [Exception]) { throw $reply }
            return $reply
        }
        function New-LookupResponse {
            param([int]$Status,[string]$Location)
            $reply = [pscustomobject]@{StatusCode=$Status;Headers=@{Location=$Location}}
            $reply | Add-Member ScriptMethod Dispose { $script:lookupDisposals++ }
            return $reply
        }
        foreach ($location in @('/newo-ether/filo/releases/tag/v0.2.3','https://github.com/newo-ether/filo/releases/tag/v0.2.3')) {
            $script:lookupReplies.Enqueue((New-LookupResponse 302 $location))
            if ((Get-FiloLatestReleaseTag) -cne 'v0.2.3') { throw 'Latest redirect resolution failed' }
        }
        $script:lookupReplies.Enqueue([Net.WebException]::new('Temporary network failure'))
        $script:lookupReplies.Enqueue((New-LookupResponse 302 '/newo-ether/filo/releases/tag/v0.2.3'))
        if ((Get-FiloLatestReleaseTag) -cne 'v0.2.3' -or $script:lookupCalls -ne 4 -or $script:lookupDisposals -ne 3) {
            throw 'Latest lookup did not retry or dispose responses'
        }
        foreach ($location in @('https://example.com/newo-ether/filo/releases/tag/v0.2.3',
            'https://github.com/other/filo/releases/tag/v0.2.3','/newo-ether/filo/releases/tag/v0.2.3-preview',
            '/newo-ether/filo/releases/tag/v0.2.3?asset=other','/newo-ether/filo/releases/tag/v0.2.3#other','')) {
            for ($n=0; $n -lt 3; $n++) { $script:lookupReplies.Enqueue((New-LookupResponse 302 $location)) }
            Assert-Throws { Get-FiloLatestReleaseTag } 'official HTTPS|invalid Filo version|published Filo release'
        }
        for ($n=0; $n -lt 3; $n++) { $script:lookupReplies.Enqueue((New-LookupResponse 200 '')) }
        Assert-Throws { Get-FiloLatestReleaseTag } 'published Filo release'
        if ($script:lookupReplies.Count -ne 0 -or $script:lookupDisposals -ne 24) { throw 'Lookup attempts or disposal count changed' }
    }

    $checksums = Join-Path $root 'checksums.txt'
    $hash = 'B' * 64
    Set-Content -LiteralPath $checksums -Value "$hash  filo-windows-amd64.zip"
    if ((Get-FiloReleaseHash $checksums 'filo-windows-amd64.zip') -ne $hash) { throw 'Hash parse failed' }
    Add-Content -LiteralPath $checksums -Value "$hash  filo-windows-amd64.zip"
    Assert-Throws { Get-FiloReleaseHash $checksums 'filo-windows-amd64.zip' } 'exactly one'
    Assert-Throws { Get-FiloReleaseHash $checksums 'missing.zip' } 'exactly one'

    $badNames = @("$prefix/../outside.ps1","$prefix/C:/outside.ps1","/$prefix/a",
        "$prefix/CON.txt","$prefix/trailing./a","$prefix/x/../../escape")
    $index = 0
    foreach ($name in $badNames) {
        $archive = New-TestArchive ('bad' + $index) @([pscustomobject]@{Name=$name;Text='untrusted'})
        $destination = Join-Path $root ('bad-output' + $index)
        Assert-Throws { Expand-FiloRelease $archive $destination } 'Unsafe'
        if (Test-Path -LiteralPath $destination) { throw 'Unsafe paths wrote files before rejection' }
        $index++
    }
    $duplicate = New-TestArchive 'duplicate' @(
        [pscustomobject]@{Name="$prefix/a.txt";Text='one'},
        [pscustomobject]@{Name="$prefix/A.txt";Text='two'})
    Assert-Throws { Expand-FiloRelease $duplicate (Join-Path $root 'duplicate-output') } 'Duplicate'
    $symlink = New-TestArchive 'symlink' @(
        [pscustomobject]@{Name="$prefix/link";Text='target';Attributes=([int]0xA000 -shl 16)})
    Assert-Throws { Expand-FiloRelease $symlink (Join-Path $root 'link-output') } 'links'
    $many = @(1..513 | ForEach-Object { [pscustomobject]@{Name="$prefix/$_.txt";Text='x'} })
    $overflow = New-TestArchive 'many' $many
    Assert-Throws { Expand-FiloRelease $overflow (Join-Path $root 'many-output') } 'entry count'

    # The actual outer script is executed with only the network function replaced.
    # The fixture bundle's installer records arguments; it cannot touch services.
    $payload = Join-Path $root $prefix
    New-Item -ItemType Directory -Path (Join-Path $payload 'scripts'),(Join-Path $payload 'tools') | Out-Null
    $capture = Join-Path $root 'forwarded.json'
    $entryText = 'param([string]$BundleDirectory,[string[]]$Clients,[switch]$ListClients,[switch]$ValidateOnly,[switch]$Uninstall,[switch]$ReuseClients,[switch]$KeepSettings,[string]$Transport,[string]$Bind,[int]$Port=7435)' +
        'if($BundleDirectory){throw ''Switch was converted to a positional directory''};' +
        '[pscustomobject]@{Clients=$Clients;ListClients=[bool]$ListClients;ValidateOnly=[bool]$ValidateOnly;Uninstall=[bool]$Uninstall;KeepSettings=[bool]$KeepSettings;ReuseClients=[bool]$ReuseClients;Transport=$Transport;Bind=$Bind;Port=$Port;ExplicitOptions=@($PSBoundParameters.Keys)}|ConvertTo-Json|Set-Content -LiteralPath ''' + $capture + ''''
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot '..\install-entry.ps1') -Destination (Join-Path $payload 'Install-Filo.ps1')
    [IO.File]::WriteAllText((Join-Path $payload 'scripts/install.ps1'),$entryText)
    foreach ($relative in @('tools/filo.exe','tools/filo-codex-shim.exe','tools/nssm.exe','tools/FiloBackground.exe')) {
        [IO.File]::WriteAllText((Join-Path $payload $relative),'not executable')
    }
    $files = @(Get-ChildItem -LiteralPath $payload -Recurse -File | ForEach-Object {
        $marker = '\' + [string]$prefix + '\'
        $offset = $_.FullName.IndexOf($marker,[StringComparison]::OrdinalIgnoreCase)
        if ($offset -lt 0) { throw 'Fixture file escaped the release directory' }
        $relative = $_.FullName.Substring($offset + $marker.Length)
        @{path=$relative;sha256=[string]((Get-FileHash -LiteralPath $_.FullName).Hash)}
    })
    $manifest = Join-Path $payload 'manifest.json'
    @{revision=$revision;files=$files} | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $manifest
    if ((Assert-FiloReleaseContents $payload) -ne $revision) { throw 'Valid manifest rejected' }
    [IO.File]::WriteAllText((Join-Path $payload 'extra.ps1'),'unverified')
    Assert-Throws { Assert-FiloReleaseContents $payload } 'unverified'
    Remove-Item -LiteralPath (Join-Path $payload 'extra.ps1')
    [IO.File]::WriteAllText((Join-Path $payload 'tools/filo.exe'),'corrupt')
    Assert-Throws { Assert-FiloReleaseContents $payload } 'checksum mismatch'
    [IO.File]::WriteAllText((Join-Path $payload 'tools/filo.exe'),'not executable')
    $goodZip = Join-Path $root 'good.zip'
    Compress-Archive -LiteralPath $payload -DestinationPath $goodZip
    $expanded = Expand-FiloRelease $goodZip (Join-Path $root 'expanded')
    Assert-FiloReleaseContents $expanded | Out-Null
    $goodHash = (Get-FileHash -LiteralPath $goodZip).Hash
    $global:FiloBootstrapStages = [Collections.Generic.List[string]]::new()
    $mock = @'
function Get-FiloReleaseResponse {
    param([uri]$Url)
    if ($Url.AbsoluteUri -cne 'https://github.com/newo-ether/filo/releases/latest') { throw 'Unexpected lookup URL' }
    $reply = [pscustomobject]@{StatusCode=302;Headers=@{Location='/newo-ether/filo/releases/tag/v0.1.0'}}
    $reply | Add-Member ScriptMethod Dispose {}
    return $reply
}
function Receive-FiloReleaseFile {
    param([uri]$Url,[string]$Destination,[long]$MaximumBytes)
    if ($ProgressPreference -ne 'SilentlyContinue') { throw 'Bootstrap progress can block native remoting' }
    if ($Url.Host -ne 'github.com' -or -not $Url.AbsolutePath.StartsWith('/newo-ether/filo/releases/download/v0.1.0/')) {
        throw 'Bootstrap did not pin all assets to the resolved release'
    }
    $global:FiloBootstrapStages.Add((Split-Path -Parent $Destination))
    if ($Url.AbsolutePath.EndsWith('/checksums.txt')) {
        '__HASH__  filo-windows-amd64.zip' | Set-Content -LiteralPath $Destination
    } else { Copy-Item -LiteralPath '__ZIP__' -Destination $Destination }
}
'@
    $mock = $mock.Replace('__HASH__',$goodHash).Replace('__ZIP__',$goodZip)
    $source = [IO.File]::ReadAllText($installer)
    $main = $source.LastIndexOf('& {')
    $testScript = $source.Insert($main,$mock + [Environment]::NewLine)
    $originalProtocol = [Net.ServicePointManager]::SecurityProtocol
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls11
        $callerProtocol = [Net.ServicePointManager]::SecurityProtocol
        & ([scriptblock]::Create($testScript)) -ValidateOnly -Clients 'codex:fixture' -Port 8888
        if ([Net.ServicePointManager]::SecurityProtocol -ne $callerProtocol) { throw 'Bootstrap changed the caller TLS configuration' }
    } finally { [Net.ServicePointManager]::SecurityProtocol = $originalProtocol }
    $received = Get-Content -LiteralPath $capture -Raw | ConvertFrom-Json
    if (-not $received.ValidateOnly -or $received.Clients[0] -ne 'codex:fixture' -or $received.Port -ne 8888) {
        throw 'Bootstrap did not forward explicit installer options'
    }
    & ([scriptblock]::Create($testScript)) -ValidateOnly -Transport both -Clients 'codex:fixture'
    if ((Get-Content -LiteralPath $capture -Raw | ConvertFrom-Json).Transport -cne 'both') { throw 'Transport option lost' }
    & ([scriptblock]::Create($testScript)) -ValidateOnly -ReuseClients
    $received=Get-Content -LiteralPath $capture -Raw | ConvertFrom-Json
    if (-not $received.ReuseClients -or $received.KeepSettings) { throw 'Upgrade must reuse sources without retaining uninstall flags' }
    Assert-Throws { & ([scriptblock]::Create($testScript)) -KeepSettings } 'requires Uninstall'
    Assert-Throws { & ([scriptblock]::Create($testScript)) -ReuseClients -Clients 'codex' } 'without an explicit client list'
    Remove-Item -LiteralPath $capture
    $badHashScript = $testScript.Replace($goodHash,('0' * 64))
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls11
        $callerProtocol = [Net.ServicePointManager]::SecurityProtocol
        Assert-Throws { & ([scriptblock]::Create($badHashScript)) -ValidateOnly -Clients 'codex:fixture' } 'SHA-256 mismatch'
        if ([Net.ServicePointManager]::SecurityProtocol -ne $callerProtocol) { throw 'Failed bootstrap changed the caller TLS configuration' }
    } finally { [Net.ServicePointManager]::SecurityProtocol = $originalProtocol }
    if (Test-Path -LiteralPath $capture) { throw 'Rejected download executed its installer' }
    foreach ($ids in @(@(),@(''),@(' '))) {
        Assert-Throws { & ([scriptblock]::Create($testScript)) -ValidateOnly -Clients $ids } 'non-empty client ID'
    }
    # Exercise the actual no-argument command-string path used by irm | iex.
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = ([Security.Principal.WindowsPrincipal]::new($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if ($admin) {
        & ([scriptblock]::Create($testScript)) -Uninstall -KeepSettings
        $received=Get-Content -LiteralPath $capture -Raw | ConvertFrom-Json
        if (-not $received.Uninstall -or -not $received.KeepSettings) { throw 'KeepSettings lost while forwarding uninstall' }
        $callerProgress = $ProgressPreference
        try {
            $ProgressPreference = 'Continue'
            $testScript | Invoke-Expression
            if ($ProgressPreference -ne 'Continue') { throw 'IEX bootstrap changed caller progress preference' }
        } finally { $ProgressPreference = $callerProgress }
        $received = Get-Content -LiteralPath $capture -Raw | ConvertFrom-Json
        if ($received.ValidateOnly -or $received.Port -ne 7435) { throw 'No-argument IEX did not use installer defaults' }
    } else {
        Assert-Throws { $testScript | Invoke-Expression } 'as administrator'
    }
    foreach ($stage in $global:FiloBootstrapStages | Select-Object -Unique) {
        if (Test-Path -LiteralPath $stage) { throw 'Bootstrap left a temporary download directory after completion/failure' }
    }
    Write-Host 'Release bootstrap verification passed: latest redirects, retries, pinned asset URLs, checksums, traversal, duplicates, links, manifest, forwarding, empty clients, IEX, TLS restoration and cleanup.'
} finally {
    Remove-Variable FiloBootstrapStages -Scope Global -ErrorAction SilentlyContinue
    $resolved = [IO.Path]::GetFullPath($root)
    $temp = [IO.Path]::GetFullPath($env:TEMP).TrimEnd('\') + '\'
    if (-not $resolved.StartsWith($temp,[StringComparison]::OrdinalIgnoreCase) -or
        (Split-Path -Leaf $resolved) -notmatch '^Filo-Bootstrap-Test-[a-f0-9]{32}$') { throw 'Unsafe test cleanup' }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
