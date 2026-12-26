# A shared Cordis patch belongs to the user. Only a verified, delimited
# sequence item is managed. Do not reformat comments, the BOM or line endings.
Set-StrictMode -Version 2

function Get-FiloProviderDirectory {
    param([string]$Profile,[string]$Sid,[string]$Variable,[string]$Fallback)
    $envKey=Get-ItemProperty -LiteralPath "Registry::HKEY_USERS\$Sid\Environment" -ErrorAction SilentlyContinue
    $value=if ($envKey -and $envKey.PSObject.Properties[$Variable]) { $envKey.$Variable }
    if (-not $value) { return (Join-Path $Profile $Fallback) }
    $path=Assert-FiloComponentPath ($value.Replace('%USERPROFILE%',$Profile))
    if (-not $path.StartsWith($Profile.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase)) {
        throw "$Variable must point inside the selected profile to install this native plugin"
    }
    return $path
}

function Get-FiloHarnessItem {
    param([string]$Path,[string]$Build,[string]$Newline)
    $url=([uri]$Path).AbsoluteUri.Replace("'","''")
    return (@('# Begin Filo native sessions','- insert:',"    - id: filo-$Build","      name: '$url'",'# End Filo native sessions','') -join $Newline)
}

function Update-FiloHarnessPatch {
    param($Plan,[string]$Path,[string]$Old,[string]$Build,[bool]$Created)
    $utf=[Text.UTF8Encoding]::new($false,$true)
    $before=Read-FiloComponentBytes $Path
    $Plan.Snapshots[$Path]=$before
    $body=''
    if ($null -ne $before) { $body=$utf.GetString($before) }
    $bom=''
    if ($body.StartsWith([string][char]0xfeff,[StringComparison]::Ordinal)) {
        $bom=[string][char]0xfeff
        $body=$body.Substring(1)
    }
    $nl=if ($body.Contains([string][char]13+[char]10)) { [string][char]13+[char]10 } else { [string][char]10 }
    if ($Old -and $body.Contains('# Begin Filo native sessions')) {
        $previous=Get-FiloHarnessItem (Join-Path $Plan.Root "deepseek-$Old.mjs") $Old $nl
        $offset=$body.IndexOf($previous,[StringComparison]::Ordinal)
        if ($offset -lt 0) { throw 'The managed DeepSeek patch was edited. Preserved the current configuration.' }
        $body=$body.Remove($offset,$previous.Length)
        $note='# Filo preserved empty sequence: '
        if ($body.Substring($offset).StartsWith($note+'[]',[StringComparison]::Ordinal)) {
            $body=$body.Remove($offset,$note.Length)
        }
    }
    if ($body -match '(?m)^# (Begin|End) Filo native sessions|^\s*- id: filo-[a-f0-9]{16}\s*$') {
        throw 'Unrecognized Filo entry in the DeepSeek patch. Kept the existing file.'
    }
    if ($Build) {
        # Insert before the first sequence item, following any document header.
        $header=[regex]::Match($body,'\A(?:(?:[ \t]*(?:#[^\r\n]*|---[ \t]*)?)\r?\n)*').Length
        $tail=$body.Substring($header)
        if ($tail -match '^\[\][ \t]*(?:#[^\r\n]*)?(\r?\n[ \t]*)*$') {
            $tail='# Filo preserved empty sequence: '+$tail
        } elseif ($tail -and $tail -notmatch '^-(?:\s|$)|^[ \t]*(?:#|$)') {
            throw 'Expected a YAML sequence in the DeepSeek patch. Preserved the current configuration.'
        }
        $item=Get-FiloHarnessItem (Join-Path $Plan.Root "deepseek-$Build.mjs") $Build $nl
        $body=$body.Substring(0,$header)+$item+$tail
        $Plan.PatchCreated=$Created -or $null -eq $before
    }
    $Plan.Desired[$Path]=if (-not $Build -and ($Created -or $null -eq $before) -and -not $body) { $null }
        else { ,($utf.GetBytes($bom+$body)) }
    $Plan.PublishLast.Add($Path)
}
