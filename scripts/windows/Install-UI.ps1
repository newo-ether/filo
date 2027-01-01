# Unified terminal UI helpers for the Filo Windows installer.
# Pure ASCII source for Windows PowerShell 5.1 compatibility; emits exclusively
# to the console host stream so pipeline return objects remain untouched.
Set-StrictMode -Version 2

function Get-FiloUiTheme {
    $redirected = $false
    try { $redirected = [Console]::IsOutputRedirected } catch { $redirected = $false }
    $hasVt = [bool]($Host.UI -and $Host.UI.PSObject.Properties['SupportsVirtualTerminal'] -and $Host.UI.SupportsVirtualTerminal)
    $term = [string]$env:TERM
    $ansi = (-not $redirected) -and ($hasVt -or [bool]$env:WT_SESSION -or [bool]$env:ConEmuANSI -or ($term -match 'xterm|vt100|ansi'))
    $esc = [char]27
    if ($ansi) {
        return [pscustomobject]@{
            Ansi      = $true
            Width     = 48
            Reset     = "$esc[0m"
            Bold      = "$esc[1m"
            Dim       = "$esc[90m"
            Cyan      = "$esc[36m"
            BrightCyn = "$esc[96m"
            Green     = "$esc[92m"
            Yellow    = "$esc[93m"
            Red       = "$esc[91m"
            White     = "$esc[97m"
            TopLeft   = [string][char]0x256D
            BotLeft   = [string][char]0x2570
            HBar      = [string][char]0x2500
            VBar      = [string][char]0x2502
            Brand     = [string][char]0x25C6
            StepDot   = [string][char]0x25CF
            OkMark    = [string][char]0x2713
            InfoMark  = [string][char]0x25B8
            WarnMark  = '!'
            ErrMark   = [string][char]0x2717
            Checked   = [string][char]0x25CF
            Unchecked = [string][char]0x25CB
            Disabled  = [string][char]0x2500
            Cursor    = [string][char]0x203A
            MidDot    = [string][char]0x00B7
            ArrowUp   = [string][char]0x2191
            ArrowDn   = [string][char]0x2193
        }
    }
    return [pscustomobject]@{
        Ansi      = $false
        Width     = 48
        Reset     = ''
        Bold      = ''
        Dim       = ''
        Cyan      = ''
        BrightCyn = ''
        Green     = ''
        Yellow    = ''
        Red       = ''
        White     = ''
        TopLeft   = '+'
        BotLeft   = '+'
        HBar      = '-'
        VBar      = '|'
        Brand     = '*'
        StepDot   = '*'
        OkMark    = '+'
        InfoMark  = '>'
        WarnMark  = '!'
        ErrMark   = 'x'
        Checked   = '[x]'
        Unchecked = '[ ]'
        Disabled  = '[-]'
        Cursor    = '>'
        MidDot    = '-'
        ArrowUp   = 'Up'
        ArrowDn   = 'Down'
    }
}

function Write-FiloUiBanner {
    param(
        [string]$Title = 'Filo',
        [string]$Subtitle = 'Agent Bridge',
        [string]$Meta = ''
    )
    $t = Get-FiloUiTheme
    $headLen = 7 + $Title.Length
    $tailCount = [Math]::Max(4, $t.Width - $headLen)
    $tail = $t.HBar * $tailCount
    $bot = $t.HBar * ($t.Width - 1)
    Write-Host ''
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}{2} {3}{4} {5}{6} {0}{7}{8}" -f $t.Dim, $t.TopLeft, $t.HBar, $t.BrightCyn, $t.Brand, ($t.Bold + $t.White), $Title, $tail, $t.Reset)
        if ($Meta) {
            Write-Host ("  {0}{1}{2}  {3} {0}{4} {5}{2}" -f $t.Dim, $t.VBar, $t.Reset, $Subtitle, $t.MidDot, $Meta)
        } else {
            Write-Host ("  {0}{1}{2}  {3}" -f $t.Dim, $t.VBar, $t.Reset, $Subtitle)
        }
        Write-Host ("  {0}{1}{2}{3}" -f $t.Dim, $t.BotLeft, $bot, $t.Reset)
    } else {
        $subLine = if ($Meta) { "$Subtitle - $Meta" } else { $Subtitle }
        Write-Host ("  {0}{1}{1} {2} {3} {4}" -f $t.TopLeft, $t.HBar, $t.Brand, $Title, $tail) -ForegroundColor Cyan
        Write-Host ("  {0}  {1}" -f $t.VBar, $subLine)
        Write-Host ("  {0}{1}" -f $t.BotLeft, $bot) -ForegroundColor DarkGray
    }
    Write-Host ''
}

function Write-FiloUiStep {
    param(
        [int]$Current,
        [int]$Total,
        [string]$Text
    )
    $t = Get-FiloUiTheme
    $filled = [int][Math]::Floor(8.0 * [int]$Current / [Math]::Max(1, [int]$Total))
    $filled = [Math]::Min(8, [Math]::Max(0, $filled))
    if ($t.Ansi) {
        $bar = ([string][char]0x2501 * $filled) + $t.Dim + ([string][char]0x2500 * (8 - $filled))
        Write-Host ("  {0}{1}{2} [{3}/{4}] {5}{6}{7}" -f $t.BrightCyn, $bar, $t.Dim, $Current, $Total, ($t.Bold + $t.White), $Text, $t.Reset)
    } else {
        $bar = ('=' * $filled) + ('-' * (8 - $filled))
        Write-Host ("  {0} [{1}/{2}] {3}" -f $bar, $Current, $Total, $Text) -ForegroundColor Cyan
    }
}

function Write-FiloUiOk {
    param([string]$Message)
    $t = Get-FiloUiTheme
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}  {3}{4}{2} {5}" -f $t.Dim, $t.VBar, $t.Reset, $t.Green, $t.OkMark, $Message)
    } else {
        Write-Host ("  {0}  {1} {2}" -f $t.VBar, $t.OkMark, $Message) -ForegroundColor Green
    }
}

function Write-FiloUiInfo {
    param([string]$Message)
    $t = Get-FiloUiTheme
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}  {3}{4}{2} {5}" -f $t.Dim, $t.VBar, $t.Reset, $t.Cyan, $t.InfoMark, $Message)
    } else {
        Write-Host ("  {0}  {1} {2}" -f $t.VBar, $t.InfoMark, $Message)
    }
}

function Write-FiloUiWarn {
    param([string]$Message)
    $t = Get-FiloUiTheme
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}  {3}{4} {5}{2}" -f $t.Dim, $t.VBar, $t.Reset, $t.Yellow, $t.WarnMark, $Message)
    } else {
        Write-Host ("  {0}  {1} {2}" -f $t.VBar, $t.WarnMark, $Message) -ForegroundColor Yellow
    }
}

function Write-FiloUiErr {
    param([string]$Message)
    $t = Get-FiloUiTheme
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}  {3}{4} {5}{2}" -f $t.Dim, $t.VBar, $t.Reset, $t.Red, $t.ErrMark, $Message)
    } else {
        Write-Host ("  {0}  {1} {2}" -f $t.VBar, $t.ErrMark, $Message) -ForegroundColor Red
    }
}

function Write-FiloUiRail {
    $t = Get-FiloUiTheme
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}" -f $t.Dim, $t.VBar, $t.Reset)
    } else {
        Write-Host ("  {0}" -f $t.VBar) -ForegroundColor DarkGray
    }
}

function Write-FiloUiCard {
    param(
        [string]$Title,
        [ValidateSet('ok', 'err', 'info')]
        [string]$Tone = 'ok',
        [object[]]$Rows = @(),
        [string[]]$Footer = @()
    )
    $t = Get-FiloUiTheme
    $mark = switch ($Tone) {
        'ok'   { $t.OkMark }
        'err'  { $t.ErrMark }
        default { $t.InfoMark }
    }
    $ansiTone = switch ($Tone) {
        'ok'   { $t.Green }
        'err'  { $t.Red }
        default { $t.BrightCyn }
    }
    $fgTone = switch ($Tone) {
        'ok'   { 'Green' }
        'err'  { 'Red' }
        default { 'Cyan' }
    }
    $tailCount = [Math]::Max(4, $t.Width - 7 - $Title.Length)
    $tail = $t.HBar * $tailCount
    $bot = $t.HBar * ($t.Width - 1)
    Write-Host ''
    if ($t.Ansi) {
        Write-Host ("  {0}{1}{2}{2} {3} {4}{5}{6} {0}{7}{6}" -f $ansiTone, $t.TopLeft, $t.HBar, $mark, ($t.Bold + $t.White), $Title, $t.Reset, $tail)
        foreach ($row in $Rows) {
            if (-not $row) { continue }
            $label = ([string]$row.Label + ':').PadRight(14)
            Write-Host ("  {0}{1}{2}  {3}{4}{2}{5}" -f $ansiTone, $t.VBar, $t.Reset, $t.Cyan, $label, [string]$row.Value)
        }
        if ($Footer.Count) {
            Write-Host ("  {0}{1}{2}" -f $ansiTone, $t.VBar, $t.Reset)
            foreach ($line in $Footer) {
                Write-Host ("  {0}{1}{2}  {3}{4}{2}" -f $ansiTone, $t.VBar, $t.Reset, $t.Dim, $line)
            }
        }
        Write-Host ("  {0}{1}{2}{3}" -f $ansiTone, $t.BotLeft, $bot, $t.Reset)
    } else {
        Write-Host ("  {0}{1}{1} {2} {3} {4}" -f $t.TopLeft, $t.HBar, $mark, $Title, $tail) -ForegroundColor $fgTone
        foreach ($row in $Rows) {
            if (-not $row) { continue }
            $label = ([string]$row.Label + ':').PadRight(14)
            Write-Host ("  {0}  {1}{2}" -f $t.VBar, $label, [string]$row.Value)
        }
        if ($Footer.Count) {
            Write-Host ("  {0}" -f $t.VBar) -ForegroundColor $fgTone
            foreach ($line in $Footer) {
                Write-Host ("  {0}  {1}" -f $t.VBar, $line) -ForegroundColor DarkGray
            }
        }
        Write-Host ("  {0}{1}" -f $t.BotLeft, $bot) -ForegroundColor $fgTone
    }
    Write-Host ''
}
