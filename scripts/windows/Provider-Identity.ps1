# Only local, profile-specific installation evidence. No application is run by setup.
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'Provider-Service.ps1')

function Get-FiloDeepSeekInstallation {
    param([string]$Sid,[string]$Profile)
    # Never resolve the installer's HKCU for a different account.
    $location=Get-ItemPropertyValue -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$Sid" -Name ProfileImagePath -ErrorAction SilentlyContinue
    if (-not $location -or $location.TrimEnd('\') -ine $Profile.TrimEnd('\')) { return }
    foreach ($registry in @("Registry::HKEY_USERS\$Sid",'HKLM:')) {
        $key="$registry\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\1bf39983-50d0-5fe0-9ef4-cece76f67c5e"
        $root=Get-ItemPropertyValue -LiteralPath $key -Name InstallLocation -ErrorAction SilentlyContinue
        if ($root -and $root -match '^[A-Za-z]:\\[^:]+$' -and
            (Test-Path -LiteralPath (Join-Path $root 'DeepSeek Harness.exe') -PathType Leaf)) { return $root }
    }
}

function Get-FiloProviderClients {
    param([string]$Profile,[string]$Sid,[string]$Account)
    $local=Join-Path $Profile 'AppData\Local'
    Get-FiloDshServiceChoice $Sid $Profile $Account
    $npm=Join-Path $Profile 'AppData\Roaming\npm'
    $deep=Get-FiloDeepSeekInstallation $Sid $Profile
    if (-not $deep) { $deep=Join-Path $local 'Programs\DeepSeek Harness' }
    $dsh=@("$npm\dsh.cmd","$Profile\.local\bin\dsh.exe","$deep\resources\runtime\cli\bin\dsh.cmd")
    $openCodePaths=@("$npm\opencode.cmd","$Profile\.opencode\bin\opencode.exe","$Profile\.local\bin\opencode.exe","$Profile\.bun\bin\opencode.exe")
    foreach ($entry in @(
        @{Id='agora-desktop'; Name='Agora Desktop'; Paths=@("$local\Programs\Agora Desktop\AgoraDesktop.exe","$local\Programs\AgoraDesktop\AgoraDesktop.exe","$local\AgoraDesktop\filo-remote.key","$local\AgoraDesktop")
          Detail='Connect to the running desktop, with native conversation controls'}
        @{Id='opencode'; Name='OpenCode CLI'; Paths=$openCodePaths + @("$local\Filo\providers\opencode.json")
          Detail='Install the native TUI plugin for open terminals only'}
        @{Id='opencode-admin'; Name='OpenCode CLI (Admin)'; Paths=$openCodePaths
          Detail='Allow paired devices to control this account''s open administrator terminals, including SSH'}
        @{Id='opencode-desktop'; Name='OpenCode Desktop'; Paths=@("$local\Programs\ai.opencode.desktop\opencode-desktop.exe","$local\Filo\providers\opencode-desktop.json")
          Detail='Connect to the running desktop service and its sessions'}
        @{Id='deepseek-harness'; Source='deepseek-desktop'; Name='DeepSeek Harness'
          Paths=$dsh+@("$deep\DeepSeek Harness.exe","$local\Filo\providers\deepseek-harness.json","$local\Filo\providers\deepseek-desktop.json")
          Detail='Install one session plugin for the native app and web interface'}
        @{Id='antigravity-cli'; Name='Antigravity CLI'; Paths=@("$local\agy\bin\agy.exe","$Profile\.local\bin\agy.exe")
          Detail='Connect to open agy terminals only'}
        @{Id='antigravity-desktop'; Name='Antigravity Desktop'; Paths=@("$local\Programs\antigravity\Antigravity.exe")
          Detail='Connect to the running Antigravity app and its sessions'}
    )) {
        foreach ($path in $entry.Paths) {
            if (-not (Test-Path -LiteralPath $path -ErrorAction SilentlyContinue)) { continue }
            [pscustomobject]@{
                Id=($entry.Id + ':' + $Sid); Source=if ($entry.ContainsKey('Source')) { $entry.Source } else { $entry.Id }; Name=($entry.Name + " ($Account)"); Supported=$true
                RuntimeState='discovered'; Detail=$entry.Detail
                Profile=$Profile; Sid=$Sid; Account=$Account; Desktop=$null; CliCandidates=@()
            }
            break
        }
    }
}
