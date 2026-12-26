Set-StrictMode -Version 2

function Assert-FiloComponentPath {
    param([string]$Path)
    if (-not $Path -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.IndexOf([char]0) -ge 0 -or
        $Path.Substring(2).Contains(':')) { throw 'Filo component path must be an absolute local path' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\')
    for ($part = $full; $part; $part = [IO.Path]::GetDirectoryName($part)) {
        # Check every ancestor at the time of access. Do not cache these across preflight and writes.
        try { $attrs = [IO.File]::GetAttributes($part) }
        catch [IO.FileNotFoundException] { continue }
        catch [IO.DirectoryNotFoundException] { continue }
        if ($attrs -band [IO.FileAttributes]::ReparsePoint) { throw 'Filo component paths must not contain links' }
    }
    return $full
}
function Read-FiloComponentBytes {
    param([string]$Path, [int]$Limit = 524288)
    $null = Assert-FiloComponentPath $Path
    if (-not (Test-Path -LiteralPath $Path)) { return $null }
    $item = Get-Item -LiteralPath $Path -Force
    if ($item.PSIsContainer -or $item.Length -gt $Limit) { throw 'Invalid Filo component file' }
    return ,([IO.File]::ReadAllBytes($Path))
}
function Get-FiloComponentHash {
    param([byte[]]$Bytes)
    $hash = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($hash.ComputeHash($Bytes))).Replace('-', '').ToLowerInvariant() }
    finally { $hash.Dispose() }
}
function Test-FiloComponentBytes {
    param($Left, $Right)
    if ($null -eq $Left -or $null -eq $Right) { return $null -eq $Left -and $null -eq $Right }
    return [Convert]::ToBase64String($Left) -ceq [Convert]::ToBase64String($Right)
}
function ConvertTo-FiloComponentBytes {
    param($Value)
    return ,([Text.UTF8Encoding]::new($false).GetBytes(($Value | ConvertTo-Json -Depth 6)))
}
function Set-FiloComponentBytes {
    param([string]$Path, $Bytes, [string]$PrivateSid='')
    $null = Assert-FiloComponentPath $Path
    if ($null -eq $Bytes) {
        if (Test-Path -LiteralPath $Path) { Remove-Item -LiteralPath $Path -Force }
        return
    }
    $temporary = Join-Path (Split-Path -Parent $Path) ('.filo-write-' + [guid]::NewGuid().ToString('N'))
    try {
        if ($PrivateSid) {
            # Apply the ACL before any secret bytes are written, even if the
            # user's profile is shared. Never alter a native directory's ACL.
            $acl=[Security.AccessControl.FileSecurity]::new()
            $acl.SetAccessRuleProtection($true,$false)
            foreach ($id in @('S-1-5-18','S-1-5-32-544',$PrivateSid)) {
                $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
                    [Security.Principal.SecurityIdentifier]::new($id),'FullControl','Allow'))
            }
            [IO.File]::Create($temporary).Dispose()
            Set-Acl -LiteralPath $temporary -AclObject $acl -ErrorAction Stop
        }
        [IO.File]::WriteAllBytes($temporary, $Bytes)
        if (Test-Path -LiteralPath $Path) { [IO.File]::Replace($temporary, $Path, [NullString]::Value) }
        else { [IO.File]::Move($temporary, $Path) }
    } finally { if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force } }
}
function New-FiloComponentDirectory {
    param($Plan, [string]$Path)
    $null = Assert-FiloComponentPath $Path
    if (Test-Path -LiteralPath $Path -PathType Container) { return }
    $parent = Split-Path -Parent $Path
    if (-not $parent) { throw 'Invalid Filo component directory' }
    New-FiloComponentDirectory $Plan $parent
    New-Item -ItemType Directory -Path $Path -ErrorAction Stop | Out-Null
    $Plan.CreatedDirectories.Add($Path)
}
function Write-FiloComponentBytes {
    param($Plan, [string]$Path, $Bytes)
    $expected = $Plan.Snapshots[$Path]
    if ($Plan.Written.ContainsKey($Path)) { $expected = $Plan.Written[$Path] }
    if (-not (Test-FiloComponentBytes (Read-FiloComponentBytes $Path) $expected)) {
        throw 'Filo component changed before write; current files were preserved'
    }
    $sid=if ($Plan.PSObject.Properties['Secrets'] -and $Plan.Secrets.ContainsKey($Path)) { $Plan.Sid }
    Set-FiloComponentBytes $Path $Bytes $sid
    $Plan.Written[$Path] = $Bytes
}
function Restore-FiloComponentFiles {
    param($Plan, [string[]]$PublishLast=@())
    # Reject outside edits before restoring any bytes, including an interrupted installation.
    foreach ($path in $Plan.Written.Keys) {
        if (-not (Test-FiloComponentBytes (Read-FiloComponentBytes $path) $Plan.Written[$path])) {
            throw 'Filo component changed during rollback; current files were preserved'
        }
    }
    for ($i = $Plan.RemovedDirectories.Count - 1; $i -ge 0; $i--) {
        $entry = $Plan.RemovedDirectories[$i]
        $null = Assert-FiloComponentPath $entry.Path
        if (Test-Path -LiteralPath $entry.Path) { throw 'Filo component directory appeared during rollback; current files were preserved' }
        New-Item -ItemType Directory -Path $entry.Path -ErrorAction Stop | Out-Null
        Set-Acl -LiteralPath $entry.Path -AclObject $entry.Acl
        $Plan.RemovedDirectories.RemoveAt($i)
    }
    $restorePaths = @($Plan.Written.Keys | Sort-Object @{Expression={ $PublishLast -contains $_ }}, @{Expression={$_}})
    foreach ($path in $restorePaths) {
        $sid=if ($Plan.PSObject.Properties['Secrets'] -and $Plan.Secrets.ContainsKey($path)) { $Plan.Sid }
        Set-FiloComponentBytes $path $Plan.Snapshots[$path] $sid
        $Plan.Written.Remove($path)
    }
    for ($i = $Plan.CreatedDirectories.Count - 1; $i -ge 0; $i--) {
        $path = $Plan.CreatedDirectories[$i]
        $null = Assert-FiloComponentPath $path
        if ((Test-Path -LiteralPath $path -PathType Container) -and
            -not @(Get-ChildItem -LiteralPath $path -Force).Count) { Remove-Item -LiteralPath $path -Force }
    }
    $Plan.CreatedDirectories.Clear()
}
