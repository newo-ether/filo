. (Join-Path $PSScriptRoot 'Install-Support.ps1')

function Get-FiloProgramRoot {
    return Join-Path $env:ProgramFiles 'Filo'
}
function Test-FiloPathInside {
    param([string]$Path,[string]$Directory)
    if (-not $Path -or -not [IO.Path]::IsPathRooted($Path)) { return $false }
    $prefix=[IO.Path]::GetFullPath($Directory).TrimEnd('\') + '\'
    return [IO.Path]::GetFullPath($Path).StartsWith($prefix,[StringComparison]::OrdinalIgnoreCase)
}
function Get-FiloLegacyDirectories {
    param([string]$Root,[string[]]$Profiles)
    foreach ($name in @('releases','candidate','backups','packages')) { Join-Path $Root $name }
    if (Test-Path -LiteralPath $Root) {
        Get-ChildItem -LiteralPath $Root -Directory -Force | Where-Object Name -Like 'qualification-*' | ForEach-Object FullName
    }
    foreach ($profile in $Profiles) {
        Join-Path $profile 'AppData\Local\Filo'
        Join-Path $profile 'AppData\Local\FiloStandalone'
    }
}
function Test-FiloOwnedProcess {
    param($Process,[string[]]$Directories)
    # Match executable location only. Repository paths and command-line mentions
    # never establish ownership of a process.
    foreach ($directory in $Directories) {
        if (Test-FiloPathInside ([string]$Process.ExecutablePath) $directory) { return $true }
    }
    return $false
}
function Get-FiloProcessArguments {
    param([string]$CommandLine)
    if (-not ('Filo.ProcessArguments' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
namespace Filo {
    public static class ProcessArguments {
        [DllImport("shell32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        private static extern IntPtr CommandLineToArgvW(string commandLine, out int count);
        [DllImport("kernel32.dll")]
        private static extern IntPtr LocalFree(IntPtr memory);
        public static string[] Parse(string commandLine) {
            int count;
            IntPtr memory = CommandLineToArgvW(commandLine, out count);
            if (memory == IntPtr.Zero) throw new InvalidOperationException("Cannot parse process arguments");
            try {
                string[] result = new string[count];
                for (int i = 0; i < count; i++)
                    result[i] = Marshal.PtrToStringUni(Marshal.ReadIntPtr(memory, i * IntPtr.Size));
                return result;
            } finally { LocalFree(memory); }
        }
    }
}
'@
    }
    if (-not $CommandLine) { return @() }
    return [Filo.ProcessArguments]::Parse($CommandLine)
}
function Test-FiloSupervisorProcess {
    param($Process,[string[]]$Directories)
    $shell=Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    if ([string]$Process.ExecutablePath -ine $shell) { return $false }
    # Windows escaping must be decoded before inspecting actual shell arguments.
    # Stop at command payloads; text inside -Command never identifies ownership.
    $arguments=@(Get-FiloProcessArguments ([string]$Process.CommandLine))
    $script=$null
    for ($index=0; $index -lt $arguments.Count; $index++) {
        if ($arguments[$index] -in @('-Command','-EncodedCommand','-c','-ec')) { return $false }
        if ($arguments[$index] -ieq '-File') {
            if ($index+1 -ge $arguments.Count) { return $false }
            $script=$arguments[$index+1]
            break
        }
    }
    if (-not $script) { return $false }
    try {
        if ([IO.Path]::GetFileName($script) -ine 'Run-Standalone.ps1') { return $false }
        foreach ($directory in $Directories) {
            if (Test-FiloPathInside $script $directory) { return $true }
        }
    } catch [ArgumentException] { return $false }
    return $false
}
function Stop-FiloProcessIdentity {
    param($Process)
    if ([int]$Process.ProcessId -eq $PID) { throw 'Refusing to stop the installer process' }
    $current=Get-CimInstance Win32_Process -Filter "ProcessId=$($Process.ProcessId)"
    if (-not $current) { return }
    if ($current.CreationDate -ne $Process.CreationDate -or
        $current.ExecutablePath -ine $Process.ExecutablePath -or $current.CommandLine -cne $Process.CommandLine) {
        throw "Filo process identity changed before stop: $($Process.ProcessId)"
    }
    Stop-Process -Id $current.ProcessId -Force -ErrorAction Stop
}
# The gateway can be replaced while a native turn is still in progress.
# Its dedicated runner owns the transport until the native process exits.
function Test-FiloNativeOwner {
    param($Process,[string]$ProgramRoot)
    if ($Process.ExecutablePath -ieq (Join-Path $ProgramRoot 'bin\filo-codex-shim.exe')) { return $true }
    if ($Process.ExecutablePath -ine (Join-Path $ProgramRoot 'bin\filo.exe')) { return $false }
    $arguments = @(Get-FiloProcessArguments $Process.CommandLine)
    return $arguments.Count -ge 3 -and $arguments[1] -in @('executor-runner','claude-executor-runner')
}
function Stop-FiloInstalledResources {
    param([string]$Root,[string]$ProgramRoot,[string[]]$Profiles,[switch]$Upgrade)
    $directories=@($ProgramRoot,$Root) + @(Get-FiloLegacyDirectories $Root $Profiles)
    # Stop restart sources first. Names are exact Filo-owned registrations.
    foreach ($name in @('Filo-Standalone-Host','Filo-User-Agent')) {
        if (Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) {
            Stop-ScheduledTask -TaskName $name
            Remove-FiloUserTask $name
        }
    }
    $service=Get-CimInstance Win32_Service -Filter "Name='Filo'"
    if ($service) {
        $executable=([string]$service.PathName).Trim('"')
        if (-not (Test-FiloOwnedProcess ([pscustomobject]@{ExecutablePath=$executable}) $directories)) {
            throw 'Filo service executable is outside the installation directories'
        }
        if ($service.State -ne 'Stopped') {
            Stop-Service -Name Filo -NoWait
            (Get-Service -Name Filo).WaitForStatus('Stopped',[TimeSpan]::FromSeconds(30))
        }
        & sc.exe delete Filo | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Cannot remove the previous Filo service registration' }
    }
    # Detached supervisors can survive Task Scheduler. Retire them before children
    # so no process can respawn while files are being replaced. Never tree-kill an
    # unrelated native executable outside the owned installation directories.
    $deadline=[DateTime]::UtcNow.AddSeconds(30)
    do {
        $processes=@(Get-CimInstance Win32_Process)
        $supervisors=@($processes | Where-Object { Test-FiloSupervisorProcess $_ $directories })
        $launchers=@($processes | Where-Object {
            $_.Name -ieq 'FiloBackground.exe' -and (Test-FiloOwnedProcess $_ $directories)
        })
        foreach ($process in @($launchers) + @($supervisors)) { Stop-FiloProcessIdentity $process }
        $children=@($processes | Where-Object {
            $_.Name -ine 'FiloBackground.exe' -and
                (Test-FiloOwnedProcess $_ $directories) -and
                -not ($Upgrade -and (Test-FiloNativeOwner $_ $ProgramRoot))
        })
        foreach ($process in $children) { Stop-FiloProcessIdentity $process }
        $remaining=@(Get-CimInstance Win32_Process | Where-Object {
            (Test-FiloSupervisorProcess $_ $directories) -or
                ((Test-FiloOwnedProcess $_ $directories) -and
                    -not ($Upgrade -and (Test-FiloNativeOwner $_ $ProgramRoot)))
        })
        if (-not $remaining.Count) { return }
        Start-Sleep -Milliseconds 150
    } while ([DateTime]::UtcNow -lt $deadline)
    throw 'Filo processes did not stop; installation files were not replaced'
}
function Remove-FiloFirewallRules {
    foreach ($rule in @(Get-NetFirewallRule -ErrorAction Stop | Where-Object {
        $_.DisplayName -in @('Filo Remote','Filo standalone on quantum tailnet only','Filo Remote Gateway') -or
        $_.Group -eq 'Filo' -or $_.Name -eq 'Filo-Remote'
    })) { Remove-NetFirewallRule -Name $rule.Name }
}
function Remove-FiloLegacyDirectories {
    param([string]$Root,[string[]]$Profiles)
    $active=@($Profiles | ForEach-Object { Join-Path $_ 'AppData\Local\Filo' })
    foreach ($directory in @(Get-FiloLegacyDirectories $Root $Profiles)) {
        if (Test-Path -LiteralPath $directory) {
            $parent=Split-Path -Parent $directory
            $safe=Assert-FiloPrivatePath $directory $parent
            # This was once an install root. Today the live native owners also
            # publish here. Losing their records on upgrade would orphan open sessions.
            if ($safe -in $active) {
                $keep=@('providers','codex-tui','codex-ws-pump.json','codex-desktop-shim.json',
                    'codex-desktop-shim.json.publisher','codex-desktop-shim.token','codex-desktop-shim-diagnostic.log')
                foreach ($entry in @(Get-ChildItem -LiteralPath $safe -Force)) {
                    if ($entry.Name -in $keep) { continue }
                    $obsolete=Assert-FiloPrivatePath $entry.FullName $safe
                    Remove-Item -LiteralPath $obsolete -Recurse -Force
                }
                if (-not @(Get-ChildItem -LiteralPath $safe -Force).Count) { Remove-Item -LiteralPath $safe -Force }
            } else { Remove-Item -LiteralPath $safe -Recurse -Force }
        }
    }
    foreach ($name in @('nssm.exe','service.json')) {
        $path=Join-Path $Root $name
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
    }
}
function Get-FiloMachinePath {
    return [Environment]::GetEnvironmentVariable('Path','Machine')
}
function Set-FiloMachinePath {
    param([string]$Value)
    [Environment]::SetEnvironmentVariable('Path',$Value,'Machine')
}
function Send-FiloEnvironmentChange {
    if (-not ('Filo.EnvironmentBroadcast' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
namespace Filo {
    public static class EnvironmentBroadcast {
        [DllImport("user32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        public static extern IntPtr SendMessageTimeout(IntPtr window, uint message,
            UIntPtr wParam, string lParam, uint flags, uint timeout, out UIntPtr result);
    }
}
'@
    }
    $result=[UIntPtr]::Zero
    $sent=[Filo.EnvironmentBroadcast]::SendMessageTimeout([IntPtr]0xffff,0x1a,
        [UIntPtr]::Zero,'Environment',2,5000,[ref]$result)
    if ($sent -eq [IntPtr]::Zero) { Write-Warning 'PATH saved; environment notification timed out' }
}
function Update-FiloMachinePath {
    param([string]$ProgramRoot,[switch]$Remove)
    $bin=Join-Path $ProgramRoot 'bin'
    $values=[Collections.Generic.List[string]]::new()
    $seen=[Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
    foreach ($entry in ([string](Get-FiloMachinePath)).Split(';')) {
        $value=$entry.Trim()
        if (-not $value) { continue }
        $normalized=[Environment]::ExpandEnvironmentVariables($value.Trim('"')).TrimEnd('\')
        if ($normalized -ieq $bin.TrimEnd('\')) { continue }
        if ($seen.Add($normalized)) { $values.Add($value) }
    }
    if (-not $Remove) { $values.Add($bin) }
    $updated=$values -join ';'
    if ($updated -cne (Get-FiloMachinePath)) { Set-FiloMachinePath $updated }
    Send-FiloEnvironmentChange
    # Child processes from this installer see the same new entry immediately.
    $processEntries=@($env:Path.Split(';') | Where-Object { $_.Trim().Trim('"').TrimEnd('\') -ine $bin.TrimEnd('\') })
    $env:Path=(@($processEntries) + @($bin | Where-Object { -not $Remove })) -join ';'
}
function Get-FiloUserEnvironmentKey {
    param([string]$Sid)
    if ($Sid -notmatch '^S-1-(5-21|12-1)-[0-9-]+$') { throw 'Invalid desktop account SID' }
    $users=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::Users,[Microsoft.Win32.RegistryView]::Registry64)
    try {
        $account=$users.OpenSubKey($Sid,[Microsoft.Win32.RegistryKeyPermissionCheck]::ReadWriteSubTree)
        if (-not $account) { throw 'The selected user profile is not loaded; its environment cannot be changed' }
        try {
            $environment=$account.OpenSubKey('Environment',[Microsoft.Win32.RegistryKeyPermissionCheck]::ReadWriteSubTree)
            if (-not $environment) { $environment=$account.CreateSubKey('Environment') }
            if (-not $environment) { throw 'Cannot open the user Environment registry key' }
            return $environment
        } finally { $account.Dispose() }
    } finally { $users.Dispose() }
}
function Set-FiloUserCodexCliPath {
    param([string]$Sid,[string]$ShimPath,[string]$StateDirectory)
    $shim=[IO.Path]::GetFullPath($ShimPath)
    if (-not (Test-Path -LiteralPath $shim -PathType Leaf)) { throw 'The Codex shim entrypoint is missing' }
    if (-not (Test-FiloPathInside $shim (Get-FiloProgramRoot))) { throw 'The Codex shim must stay inside the Filo program directory' }
    $recordPath=Join-Path $StateDirectory 'codex-cli-path.json'
    $key=Get-FiloUserEnvironmentKey $Sid
    $changed=$false
    try {
        $current=$key.GetValue('CODEX_CLI_PATH',$null,[Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        # The first Filo install that claims the variable records the user's previous
        # value once; updates and retries never overwrite that record.
        if (-not (Test-Path -LiteralPath $recordPath)) {
            $record=@{shim=$shim;original=$null;originalKind=$null}
            if ($null -ne $current) {
                $record.original=[string]$current
                $record.originalKind=[string]$key.GetValueKind('CODEX_CLI_PATH')
            }
            Write-FiloJson $recordPath $record
        }
        if ($current -ine $shim) {
            $key.SetValue('CODEX_CLI_PATH',$shim,[Microsoft.Win32.RegistryValueKind]::ExpandString)
            $changed=$true
        }
    } finally { $key.Dispose() }
    if ($changed) { Send-FiloEnvironmentChange }
}
function Restore-FiloUserCodexCliPath {
    param([string]$Sid,[string]$StateDirectory)
    if (-not $Sid -or $Sid -notmatch '^S-1-(5-21|12-1)-[0-9-]+$') { return }
    $recordPath=Join-Path $StateDirectory 'codex-cli-path.json'
    if (-not (Test-Path -LiteralPath $recordPath)) { return }
    $record=Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
    if (-not $record.PSObject.Properties['shim']) { return }
    $key=Get-FiloUserEnvironmentKey $Sid
    try {
        $current=$key.GetValue('CODEX_CLI_PATH',$null,[Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        # Only restore while the value still points at the recorded shim; a value the
        # user replaced afterwards belongs to them.
        if ($null -eq $current -or $current -ine [string]$record.shim) { return }
        $original=[string]$record.original
        # A recorded original that points inside Filo is a stale claim from an earlier
        # install; removing the variable is the correct restoration.
        if ($original -and (Test-FiloPathInside $original (Get-FiloProgramRoot))) { $original='' }
        if (-not $original) {
            $key.DeleteValue('CODEX_CLI_PATH')
        } else {
            $kind=[Microsoft.Win32.RegistryValueKind]::ExpandString
            if ($record.PSObject.Properties['originalKind'] -and [string]$record.originalKind -eq 'String') { $kind=[Microsoft.Win32.RegistryValueKind]::String }
            $key.SetValue('CODEX_CLI_PATH',$original,$kind)
        }
    } finally { $key.Dispose() }
    Send-FiloEnvironmentChange
}
