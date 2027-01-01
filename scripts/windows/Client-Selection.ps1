# Read-only discovery and selection of native sources under one Windows account.
Set-StrictMode -Version 2
. (Join-Path $PSScriptRoot 'Desktop-Identity.ps1')
. (Join-Path $PSScriptRoot 'Claude-Identity.ps1')
. (Join-Path $PSScriptRoot 'Provider-Identity.ps1')
. (Join-Path $PSScriptRoot 'Install-UI.ps1')
function Get-FiloClaudeCodeVersion {
    # Read-only: never execute the native client to learn its version.
    param([string]$Path)
    try {
        if ($Path -like '*.cmd') {
            $package = Join-Path (Split-Path -Parent $Path) 'node_modules\@anthropic-ai\claude-code\package.json'
            $text = [string](Get-Content -LiteralPath $package -Raw -ErrorAction Stop | ConvertFrom-Json).version
        } else { $text = [string](Get-Item -LiteralPath $Path -ErrorAction Stop).VersionInfo.ProductVersion }
        if ($text -match '^(\d+\.\d+\.\d+)') { return [version]$Matches[1] }
    } catch { }
    return $null
}
function Get-FiloClaudeCodeCompatibility {
    param([string[]]$Paths)
    $minimum = [version]'2.1.287'
    $versions = @($Paths | ForEach-Object { Get-FiloClaudeCodeVersion $_ } | Where-Object { $_ } | Sort-Object -Descending)
    if (-not $versions.Count) {
        return [pscustomobject]@{ Version=$null; State='version-unknown'
            Label="version unknown; observer needs $minimum+" }
    }
    $version = $versions[0]
    if ($version -lt $minimum) {
        return [pscustomobject]@{ Version=[string]$version; State='needs-upgrade'
            Label="version $version is below $minimum; installs but stays offline until Claude Code is upgraded" }
    }
    [pscustomobject]@{ Version=[string]$version; State='compatible'; Label="version $version, compatible" }
}
function Get-FiloClients {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $elevated = ([Security.Principal.WindowsPrincipal]::new($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $profiles = @(Get-CimInstance Win32_UserProfile | Where-Object {
        -not $_.Special -and $_.SID -match '^S-1-(5-21|12-1)-' -and
        ($elevated -or $_.SID -eq $identity.User.Value)
    })
    foreach ($profile in $profiles) {
        $applications = @()
        try { $applications = @(Get-FiloDesktopApplications -UserSid $profile.SID) } catch { }
        $account = try { ([Security.Principal.SecurityIdentifier]::new($profile.SID)).Translate([Security.Principal.NTAccount]).Value } catch { $profile.SID }
        $cliRoot = Join-Path $profile.LocalPath 'AppData\Local\OpenAI\Codex\bin'
        $cli = @(@(Get-ChildItem -LiteralPath $cliRoot -Directory -ErrorAction SilentlyContinue |
            ForEach-Object { Join-Path $_.FullName 'codex.exe' }) + @(
                (Join-Path $profile.LocalPath '.codex\packages\standalone\current\bin\codex.exe'),
                (Join-Path $profile.LocalPath '.local\bin\codex.exe'),
                (Join-Path $profile.LocalPath 'AppData\Roaming\npm\codex.cmd')) |
            Where-Object { Test-Path -LiteralPath $_ -PathType Leaf })
        Get-FiloProviderClients $profile.LocalPath $profile.SID $account
        if ($applications.Count) {
            [pscustomobject]@{
                Id='codex-desktop:' + $profile.SID; Source='codex-desktop'; Name="Codex Desktop ($account)"; Supported=$true
                RuntimeState='desktop-installed'; Detail='Original Desktop; existing task controls and history'
                Profile=$profile.LocalPath; Sid=$profile.SID; Account=$account; Desktop=$applications[0].Executable; CliCandidates=$cli
            }
        }
        if ($cli.Count) {
            [pscustomobject]@{
                Id='codex-cli:' + $profile.SID; Source='codex-cli'; Name="Codex CLI ($account)"; Supported=$true
                RuntimeState='discovered'; Detail='Open terminals for this account, including SSH and elevated terminals'
                Profile=$profile.LocalPath; Sid=$profile.SID; Account=$account; Desktop=$null; CliCandidates=$cli
            }
        }
        $claude = @(@('.local\bin\claude.exe','AppData\Roaming\npm\claude.cmd') |
            ForEach-Object { Join-Path $profile.LocalPath $_ } | Where-Object { Test-Path -LiteralPath $_ -PathType Leaf })
        if ($claude.Count) {
            $compatibility = Get-FiloClaudeCodeCompatibility $claude
            $suffix = if ($compatibility.State -eq 'compatible') { '' } elseif ($compatibility.State -eq 'needs-upgrade') { ' [needs upgrade]' } else { ' [version unknown]' }
            [pscustomobject]@{
                Id='claude-code:' + $profile.SID; Source='claude-code'; Name="Claude Code ($account)$suffix"; Supported=$true
                Version=$compatibility.Version; Compatibility=$compatibility.State
                RuntimeState='discovered'; Detail="Live native sessions, including SSH, via automatic observer; $($compatibility.Label); Mods must be enabled"
                Profile=$profile.LocalPath; Sid=$profile.SID; Account=$account; Desktop=$null; CliCandidates=@()
            }
        }
        $claudeDesktop = @(Get-FiloClaudeDesktopApplications -UserSid $profile.SID -Profile $profile.LocalPath)
        if ($claudeDesktop.Count) {
            [pscustomobject]@{
                Id='claude-desktop:' + $profile.SID; Source='claude-desktop'; Name="Claude Desktop ($account) [version unverified]"; Supported=$true
                Version=$null; Compatibility='version-unknown'
                RuntimeState='desktop-installed'; Detail='Local Code only; embedded engine version cannot be read before launch, observer needs 2.1.286+ with Mods enabled'
                Profile=$profile.LocalPath; Sid=$profile.SID; Account=$account; Desktop=$claudeDesktop[0].Executable; CliCandidates=@()
            }
        }
    }
    if (-not $profiles.Count) { Write-Warning 'No eligible Windows user profile was found.' }
}
function Get-FiloClientSource {
    param($Client)
    if ($Client.PSObject.Properties['Source']) { return [string]$Client.Source }
    $prefix = $Client.Id.Split(':')[0]
    if ($prefix -eq 'codex') { return 'codex-desktop' }
    return $prefix
}
function Resolve-FiloSelection {
    param([object[]]$Clients, [string[]]$Ids)
    $selected = @()
    # powershell.exe -File passes "-Clients a,b" as one string; accept both forms.
    $Ids = @($Ids | ForEach-Object { "$_".Split(',') } | ForEach-Object { $_.Trim() } | Where-Object { $_ })
    foreach ($requested in $Ids) {
        $id = if ($requested -eq 'codex') { 'codex-desktop' }
            elseif ($requested -match '^opencode-admin(:|$)') { $requested -replace '^opencode-admin','opencode' }
            elseif ($requested -match '^deepseek-desktop(:|$)') { $requested -replace '^deepseek-desktop','deepseek-harness' }
            elseif ($requested.StartsWith('codex:')) { 'codex-desktop:' + $requested.Substring(6) } else { $requested }
        $matches = @($Clients | Where-Object {
            $_.Id -eq $id -or $_.Id.Split(':')[0] -eq $id -or (Get-FiloClientSource $_) -eq $id -or
            ($_.Id -eq $requested -and (Get-FiloClientSource $_) -eq 'codex-desktop')
        })
        if (-not $matches.Count) { throw "Client '$requested' was not discovered. Run -ListClients to see available IDs." }
        $selected += $matches
    }
    $selected = @($selected | Sort-Object Id -Unique)
    if (-not $selected.Count) { return @() }
    if (@($selected | Where-Object { -not $_.Supported }).Count) { throw 'An unsupported client cannot be installed.' }
    $sids = @($selected | ForEach-Object {
        if ($_.PSObject.Properties['Sid']) { $_.Sid } else { $_.Id.Substring($_.Id.IndexOf(':') + 1) }
    } | Select-Object -Unique)
    if ($sids.Count -ne 1) { throw 'Choose native sources belonging to the same Windows account. Use full client IDs to disambiguate.' }
    return $selected
}
function Test-FiloExplicitSelection {
    param($Client)
    return (Get-FiloClientSource $Client) -in @('deepseek-service')
}
function Select-FiloClients {
    param([object[]]$Clients, [string[]]$InitialIds = @())
    if (-not $Clients.Count -and $FiloLanguage) { throw (Get-FiloText noClient) }
    if (-not $Clients.Count) { throw 'No supported native sources found. Install or open the intended native client, then discover again.' }
    if ([Console]::IsInputRedirected -or [Console]::IsOutputRedirected) {
        if ($FiloLanguage) { throw "$(Get-FiloText terminal). -ListClients, -Clients <id>" }
        throw 'Interactive selection needs a terminal. Use -ListClients, then -Clients <id> for unattended installation.'
    }
    $t = Get-FiloUiTheme
    $heading = (Get-FiloText select) + ' (Windows)'
    $keys = Get-FiloText keys
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2} {3}$heading{2}" -f $t.BrightCyn, $t.StepDot, $t.Reset, ($t.Bold + $t.White))
        Write-Host ("  {0}{1}{2}  {0}{3}/{4} $keys{2}" -f $t.Dim, $t.VBar, $t.Reset, $t.ArrowUp, $t.ArrowDn)
        Write-Host ("  {0}{1}{2}" -f $t.Dim, $t.VBar, $t.Reset)
    } else {
        Write-Host "  * $heading" -ForegroundColor Cyan
        Write-Host "  |  Up/Down $keys" -ForegroundColor DarkGray
        Write-Host '  |' -ForegroundColor DarkGray
    }
    $cursor = 0
    $checked = @{}
    foreach ($item in $Clients) {
        if ($item.Supported -and $InitialIds -contains $item.Id) { $checked[$item.Id] = $true }
    }
    $totalLines = ($Clients.Count * 2) + 2
    for ($i = 0; $i -lt $totalLines; $i++) { Write-Host '' }
    $originY = [Math]::Max(0, $Host.UI.RawUI.CursorPosition.Y - $totalLines)
    $origin = New-Object System.Management.Automation.Host.Coordinates(0, $originY)
    try {
        while ($true) {
            $Host.UI.RawUI.CursorPosition = $origin
            $width = [Math]::Max(24, $Host.UI.RawUI.BufferSize.Width - 2)
            for ($i = 0; $i -lt $Clients.Count; $i++) {
                $item = $Clients[$i]
                $isSel = $checked.ContainsKey($item.Id)
                $isCur = ($i -eq $cursor)
                $box = if (-not $item.Supported) { $t.Disabled } elseif ($isSel) { $t.Checked } else { $t.Unchecked }
                $lead = if ($isCur) { $t.Cursor } else { ' ' }
                $warn = $item.PSObject.Properties['Compatibility'] -and $item.Compatibility -ne 'compatible'
                $prefix = "  $($t.VBar)  $lead $box "
                $indent = "  $($t.VBar)      "
                $nameText = [string]$item.Name
                $detailText = [string]$item.Detail
                if ($FiloLanguage) {
                    $nameText = $nameText.Replace('[needs upgrade]', ('[' + (Get-FiloText upgradeNeeded) + ']')).Replace('[version unknown]', ('[' + (Get-FiloText unknownVersion) + ']')).Replace('[version unverified]', ('[' + (Get-FiloText unknownVersion) + ']'))
                    $savedOnly = $detailText -eq 'Previously installed integration; native availability is checked at runtime'
                    $detailText = switch (Get-FiloClientSource $item) {
                        'claude-desktop' { "Code: $(Get-FiloText mods), 2.1.286+" }
                        'claude-code' { "$(Get-FiloText mods), 2.1.287+; $(Get-FiloText cli)" }
                        'deepseek-service' { Get-FiloText systemRights }
                        'deepseek-desktop' { Get-FiloText plugin }
                        'agora-desktop' { Get-FiloText connect }
                        'antigravity-desktop' { Get-FiloText connect }
                        'opencode-desktop' { Get-FiloText connect }
                        'codex-desktop' { Get-FiloText connect }
                        'codex-cli' { Get-FiloText cli }
                        'antigravity-cli' { Get-FiloText cli }
                        'opencode' { 'TUI: ' + (Get-FiloText cli) }
                        default { $detailText }
                    }
                    if ($savedOnly) { $detailText = "$(Get-FiloText missing). $detailText" }
                }
                $maxName = [Math]::Max(8, $width - (Get-FiloWidth $prefix))
                $maxDetail = [Math]::Max(8, $width - (Get-FiloWidth $indent))
                $nameText = Limit-FiloText $nameText $maxName
                $detailText = Limit-FiloText $detailText $maxDetail
                $padName = ' ' * [Math]::Max(0, $maxName - (Get-FiloWidth $nameText))
                $padDetail = ' ' * [Math]::Max(0, $maxDetail - (Get-FiloWidth $detailText))
                if ($t.Ansi) {
                    $leadCol = if ($isCur) { $t.BrightCyn } else { $t.Dim }
                    $boxCol = if (-not $item.Supported) { $t.Dim } elseif ($isSel) { $t.Green } elseif ($isCur) { $t.BrightCyn } else { $t.Dim }
                    $nameCol = if (-not $item.Supported) { $t.Dim } elseif ($isCur) { $t.Bold + $t.BrightCyn } elseif ($warn) { $t.Yellow } elseif ($isSel) { $t.White } else { $t.Reset }
                    $detailCol = if ($isCur) { $t.Cyan } else { $t.Dim }
                    Write-Host ("  {0}{1}{2}  {3}{4}{2} {5}{6}{2} {7}{8}{2}{9}" -f $t.Dim, $t.VBar, $t.Reset, $leadCol, $lead, $boxCol, $box, $nameCol, $nameText, $padName)
                    Write-Host ("  {0}{1}{2}      {3}{4}{2}{5}" -f $t.Dim, $t.VBar, $t.Reset, $detailCol, $detailText, $padDetail)
                } else {
                    $color = if (-not $item.Supported) { 'DarkGray' } elseif ($isCur) { 'Cyan' } elseif ($warn) { 'Yellow' } elseif ($isSel) { 'Green' } else { 'White' }
                    Write-Host ($prefix + $nameText + $padName) -ForegroundColor $color
                    Write-Host ($indent + $detailText + $padDetail) -ForegroundColor DarkGray
                }
            }
            $count = $checked.Count
            $hint = if ($count) { Get-FiloText enter } else { Get-FiloText space }
            $summaryText = Limit-FiloText "$(Get-FiloText selected): $count $($t.MidDot) $hint" ($width - 5)
            $summaryLine = "  $($t.VBar)  $summaryText"
            $padSum = ' ' * [Math]::Max(0, $width - (Get-FiloWidth $summaryLine))
            if ($t.Ansi) {
                $padEmpty = ' ' * [Math]::Max(0, $width - 3)
                $sumCol = if ($count -gt 0) { $t.Green } else { $t.Dim }
                Write-Host ("  {0}{1}{2}{3}" -f $t.Dim, $t.VBar, $t.Reset, $padEmpty)
                Write-Host ("  {0}{1}{2}  {3}{4}{2}{5}" -f $t.Dim, $t.VBar, $t.Reset, $sumCol, $summaryText, $padSum)
            } else {
                Write-Host ("  $($t.VBar)".PadRight($width)) -ForegroundColor DarkGray
                Write-Host ($summaryLine + $padSum) -ForegroundColor $(if ($count -gt 0) { 'Green' } else { 'DarkGray' })
            }
            $key = $Host.UI.RawUI.ReadKey('NoEcho,IncludeKeyDown')
            switch ($key.VirtualKeyCode) {
                38 { $cursor = ($cursor + $Clients.Count - 1) % $Clients.Count }
                75 { $cursor = ($cursor + $Clients.Count - 1) % $Clients.Count }
                40 { $cursor = ($cursor + 1) % $Clients.Count }
                74 { $cursor = ($cursor + 1) % $Clients.Count }
                32 {
                    $item = $Clients[$cursor]
                    if ($item.Supported) {
                        if ($checked.ContainsKey($item.Id)) { $checked.Remove($item.Id) } else { $checked[$item.Id] = $true }
                    }
                }
                65 {
                    $activeSid = $Clients[$cursor].Sid
                    $eligible = @($Clients | Where-Object { $_.Supported -and $_.Sid -eq $activeSid -and -not (Test-FiloExplicitSelection $_) })
                    $allChecked = ($eligible.Count -gt 0) -and (@($eligible | Where-Object { -not $checked.ContainsKey($_.Id) }).Count -eq 0)
                    # Bulk selection must never grant privileged execution.
                    $explicit=@($Clients | Where-Object { $_.Sid -eq $activeSid -and (Test-FiloExplicitSelection $_) -and $checked.ContainsKey($_.Id) })
                    $checked.Clear()
                    foreach ($kept in $explicit) { $checked[$kept.Id]=$true }
                    if (-not $allChecked) {
                        foreach ($el in $eligible) { $checked[$el.Id] = $true }
                    }
                }
                13 { return @(Resolve-FiloSelection -Clients $Clients -Ids @($checked.Keys)) }
                27 { return @() }
            }
        }
    } finally { Write-FiloUiRail }
}
