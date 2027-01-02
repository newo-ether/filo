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
    [string]$Transport,
    [string]$Bind,
    [string]$CodexDaemonSocket,
    [ValidateRange(1024,65535)][int]$ClaudeBridgePort = 7438,
    [switch]$CopyClaudeMod,
    [string]$ClaudeModDirectory,
    [ValidateRange(1024,65535)][int]$Port = 7435
)
function Get-FiloBootstrapMessages {
# BEGIN generated installer messages
$catalog = @'
{
"install":["Installer", "\u5b89\u88c5\u7a0b\u5e8f", "\u5b89\u88dd\u7a0b\u5f0f", "\u30a4\u30f3\u30b9\u30c8\u30fc\u30e9\u30fc", "\uc124\uce58 \ud504\ub85c\uadf8\ub7a8", "Installation", "Instalador", "Installation", "Instalator", "Instalador", "\u0423\u0441\u0442\u0430\u043d\u043e\u0432\u043a\u0430", "Tr\u00ecnh c\u00e0i \u0111\u1eb7t", "\u0627\u0644\u0645\u062b\u0628\u0651\u062a"],
"bridge":["Agent bridge", "\u667a\u80fd\u4f53\u6865\u63a5\u670d\u52a1", "\u4ee3\u7406\u7a0b\u5f0f\u6a4b\u63a5\u670d\u52d9", "\u30a8\u30fc\u30b8\u30a7\u30f3\u30c8\u30d6\u30ea\u30c3\u30b8", "\uc5d0\uc774\uc804\ud2b8 \ube0c\ub9ac\uc9c0", "Agentenbr\u00fccke", "Puente de agentes", "Passerelle d\u2019agents", "Most agent\u00f3w", "Ponte de agentes", "\u041c\u043e\u0441\u0442 \u0430\u0433\u0435\u043d\u0442\u043e\u0432", "C\u1ea7u n\u1ed1i t\u00e1c nh\u00e2n", "\u062c\u0633\u0631 \u0627\u0644\u0648\u0643\u0644\u0627\u0621"],
"lookup":["Finding the Windows release", "\u6b63\u5728\u67e5\u627e Windows \u53d1\u884c\u7248", "\u6b63\u5728\u5c0b\u627e Windows \u7248\u672c", "Windows \u7248\u3092\u691c\u7d22\u4e2d", "Windows \ub9b4\ub9ac\uc2a4 \ucc3e\ub294 \uc911", "Windows-Version suchen", "Buscando la versi\u00f3n para Windows", "Recherche de la version Windows", "Szukanie wydania dla Windows", "Buscando a vers\u00e3o do Windows", "\u041f\u043e\u0438\u0441\u043a \u0432\u0435\u0440\u0441\u0438\u0438 \u0434\u043b\u044f Windows", "\u0110ang t\u00ecm b\u1ea3n Windows", "\u062c\u0627\u0631\u064d \u0627\u0644\u0628\u062d\u062b \u0639\u0646 \u0625\u0635\u062f\u0627\u0631 Windows"],
"release":["Release", "\u53d1\u884c\u7248", "\u767c\u884c\u7248", "\u30ea\u30ea\u30fc\u30b9", "\ub9b4\ub9ac\uc2a4", "Version", "Versi\u00f3n", "Version", "Wydanie", "Vers\u00e3o", "\u0412\u044b\u043f\u0443\u0441\u043a", "B\u1ea3n ph\u00e1t h\u00e0nh", "\u0627\u0644\u0625\u0635\u062f\u0627\u0631"],
"verifiedSource":["Verified source", "\u5df2\u9a8c\u8bc1\u6e90\u7801\u7248\u672c", "\u5df2\u9a57\u8b49\u539f\u59cb\u78bc\u7248\u672c", "\u30bd\u30fc\u30b9\u3092\u691c\u8a3c\u6e08\u307f", "\uc18c\uc2a4 \uac80\uc99d \uc644\ub8cc", "Quellstand gepr\u00fcft", "C\u00f3digo fuente verificado", "Source v\u00e9rifi\u00e9e", "Sprawdzono \u017ar\u00f3d\u0142o", "C\u00f3digo verificado", "\u0418\u0441\u0445\u043e\u0434\u043d\u044b\u0439 \u043a\u043e\u0434 \u043f\u0440\u043e\u0432\u0435\u0440\u0435\u043d", "\u0110\u00e3 x\u00e1c minh m\u00e3 ngu\u1ed3n", "\u062a\u0645 \u0627\u0644\u062a\u062d\u0642\u0642 \u0645\u0646 \u0627\u0644\u0645\u0635\u062f\u0631"],
"download":["Downloading and verifying", "\u6b63\u5728\u4e0b\u8f7d\u5e76\u6821\u9a8c", "\u6b63\u5728\u4e0b\u8f09\u4e26\u9a57\u8b49", "\u30c0\u30a6\u30f3\u30ed\u30fc\u30c9\u3068\u691c\u8a3c\u4e2d", "\ub2e4\uc6b4\ub85c\ub4dc \ubc0f \uac80\uc99d \uc911", "Download und Pr\u00fcfung", "Descargando y verificando", "T\u00e9l\u00e9chargement et v\u00e9rification", "Pobieranie i weryfikacja", "Baixando e verificando", "\u0421\u043a\u0430\u0447\u0438\u0432\u0430\u043d\u0438\u0435 \u0438 \u043f\u0440\u043e\u0432\u0435\u0440\u043a\u0430", "\u0110ang t\u1ea3i v\u00e0 x\u00e1c minh", "\u062c\u0627\u0631\u064d \u0627\u0644\u062a\u0646\u0632\u064a\u0644 \u0648\u0627\u0644\u062a\u062d\u0642\u0642"],
"launch":["Starting Filo installer", "\u6b63\u5728\u542f\u52a8 Filo \u5b89\u88c5\u7a0b\u5e8f", "\u6b63\u5728\u555f\u52d5 Filo \u5b89\u88dd\u7a0b\u5f0f", "Filo \u30a4\u30f3\u30b9\u30c8\u30fc\u30e9\u30fc\u3092\u8d77\u52d5\u4e2d", "Filo \uc124\uce58 \ud504\ub85c\uadf8\ub7a8 \uc2dc\uc791 \uc911", "Filo-Installation starten", "Iniciando el instalador de Filo", "Lancement de l\u2019installation de Filo", "Uruchamianie instalatora Filo", "Iniciando o instalador do Filo", "\u0417\u0430\u043f\u0443\u0441\u043a \u0443\u0441\u0442\u0430\u043d\u043e\u0432\u0449\u0438\u043a\u0430 Filo", "\u0110ang kh\u1edfi ch\u1ea1y tr\u00ecnh c\u00e0i Filo", "\u062c\u0627\u0631\u064d \u0628\u062f\u0621 \u0645\u062b\u0628\u0651\u062a Filo"],
"admin":["Run PowerShell as administrator.", "\u8bf7\u4ee5\u7ba1\u7406\u5458\u8eab\u4efd\u8fd0\u884c PowerShell\u3002", "\u8acb\u4ee5\u7cfb\u7d71\u7ba1\u7406\u54e1\u8eab\u5206\u57f7\u884c PowerShell\u3002", "\u7ba1\u7406\u8005\u3068\u3057\u3066 PowerShell \u3092\u5b9f\u884c\u3057\u3066\u304f\u3060\u3055\u3044\u3002", "\uad00\ub9ac\uc790 \uad8c\ud55c\uc73c\ub85c PowerShell\uc744 \uc2e4\ud589\ud558\uc138\uc694.", "PowerShell als Administrator ausf\u00fchren.", "Ejecuta PowerShell como administrador.", "Ex\u00e9cutez PowerShell en tant qu\u2019administrateur.", "Uruchom PowerShell jako administrator.", "Execute o PowerShell como administrador.", "\u0417\u0430\u043f\u0443\u0441\u0442\u0438\u0442\u0435 PowerShell \u043e\u0442 \u0438\u043c\u0435\u043d\u0438 \u0430\u0434\u043c\u0438\u043d\u0438\u0441\u0442\u0440\u0430\u0442\u043e\u0440\u0430.", "Ch\u1ea1y PowerShell v\u1edbi quy\u1ec1n qu\u1ea3n tr\u1ecb.", "\u0634\u063a\u0651\u0644 PowerShell \u0628\u0635\u0644\u0627\u062d\u064a\u0627\u062a \u0627\u0644\u0645\u0633\u0624\u0648\u0644."],
"invalid":["Invalid option or value", "\u53c2\u6570\u6216\u503c\u65e0\u6548", "\u9078\u9805\u6216\u503c\u7121\u6548", "\u30aa\u30d7\u30b7\u30e7\u30f3\u307e\u305f\u306f\u5024\u304c\u7121\u52b9\u3067\u3059", "\uc798\ubabb\ub41c \uc635\uc158 \ub610\ub294 \uac12", "Ung\u00fcltige Option oder Angabe", "Opci\u00f3n o valor no v\u00e1lido", "Option ou valeur incorrecte", "Nieprawid\u0142owa opcja lub warto\u015b\u0107", "Op\u00e7\u00e3o ou valor inv\u00e1lido", "\u041d\u0435\u0432\u0435\u0440\u043d\u044b\u0439 \u043f\u0430\u0440\u0430\u043c\u0435\u0442\u0440 \u0438\u043b\u0438 \u0437\u043d\u0430\u0447\u0435\u043d\u0438\u0435", "T\u00f9y ch\u1ecdn ho\u1eb7c gi\u00e1 tr\u1ecb kh\u00f4ng h\u1ee3p l\u1ec7", "\u062e\u064a\u0627\u0631 \u0623\u0648 \u0642\u064a\u0645\u0629 \u063a\u064a\u0631 \u0635\u0627\u0644\u062d\u0629"],
"checksum":["Checksum mismatch", "\u6821\u9a8c\u548c\u4e0d\u5339\u914d", "\u6821\u9a57\u78bc\u4e0d\u7b26", "\u30c1\u30a7\u30c3\u30af\u30b5\u30e0\u304c\u4e00\u81f4\u3057\u307e\u305b\u3093", "\uccb4\ud06c\uc12c \ubd88\uc77c\uce58", "Pr\u00fcfsumme stimmt nicht \u00fcberein", "La suma de verificaci\u00f3n no coincide", "Somme de contr\u00f4le incorrecte", "Niezgodna suma kontrolna", "Soma de verifica\u00e7\u00e3o incorreta", "\u041a\u043e\u043d\u0442\u0440\u043e\u043b\u044c\u043d\u0430\u044f \u0441\u0443\u043c\u043c\u0430 \u043d\u0435 \u0441\u043e\u0432\u043f\u0430\u0434\u0430\u0435\u0442", "M\u00e3 ki\u1ec3m tra kh\u00f4ng kh\u1edbp", "\u0627\u0644\u0645\u062c\u0645\u0648\u0639 \u0627\u0644\u0627\u062e\u062a\u0628\u0627\u0631\u064a \u063a\u064a\u0631 \u0645\u062a\u0637\u0627\u0628\u0642"],
"fetchFailed":["Could not download the release", "\u65e0\u6cd5\u4e0b\u8f7d\u53d1\u884c\u5305", "\u7121\u6cd5\u4e0b\u8f09\u767c\u884c\u7248", "\u30ea\u30ea\u30fc\u30b9\u3092\u30c0\u30a6\u30f3\u30ed\u30fc\u30c9\u3067\u304d\u307e\u305b\u3093", "\ub9b4\ub9ac\uc2a4\ub97c \ub2e4\uc6b4\ub85c\ub4dc\ud560 \uc218 \uc5c6\uc2b5\ub2c8\ub2e4", "Download der Version fehlgeschlagen", "No se pudo descargar la versi\u00f3n", "T\u00e9l\u00e9chargement de la version impossible", "Nie mo\u017cna pobra\u0107 wydania", "N\u00e3o foi poss\u00edvel baixar a vers\u00e3o", "\u041d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u0441\u043a\u0430\u0447\u0430\u0442\u044c \u0432\u044b\u043f\u0443\u0441\u043a", "Kh\u00f4ng t\u1ea3i \u0111\u01b0\u1ee3c b\u1ea3n ph\u00e1t h\u00e0nh", "\u062a\u0639\u0630\u0651\u0631 \u062a\u0646\u0632\u064a\u0644 \u0627\u0644\u0625\u0635\u062f\u0627\u0631"],
"notStarted":["Installation has not started.", "\u5b89\u88c5\u5c1a\u672a\u5f00\u59cb\u3002", "\u5c1a\u672a\u958b\u59cb\u5b89\u88dd\u3002", "\u30a4\u30f3\u30b9\u30c8\u30fc\u30eb\u306f\u958b\u59cb\u3055\u308c\u3066\u3044\u307e\u305b\u3093\u3002", "\uc124\uce58\uac00 \uc2dc\uc791\ub418\uc9c0 \uc54a\uc558\uc2b5\ub2c8\ub2e4.", "Installation noch nicht gestartet.", "La instalaci\u00f3n no ha comenzado.", "L\u2019installation n\u2019a pas commenc\u00e9.", "Nie rozpocz\u0119to instalacji.", "A instala\u00e7\u00e3o n\u00e3o foi iniciada.", "\u0423\u0441\u0442\u0430\u043d\u043e\u0432\u043a\u0430 \u043d\u0435 \u043d\u0430\u0447\u0430\u043b\u0430\u0441\u044c.", "Ch\u01b0a b\u1eaft \u0111\u1ea7u c\u00e0i \u0111\u1eb7t.", "\u0644\u0645 \u064a\u0628\u062f\u0623 \u0627\u0644\u062a\u062b\u0628\u064a\u062a."],
"unsupported":["Unsupported platform", "\u4e0d\u652f\u6301\u6b64\u5e73\u53f0", "\u4e0d\u652f\u63f4\u6b64\u5e73\u53f0", "\u672a\u5bfe\u5fdc\u306e\u30d7\u30e9\u30c3\u30c8\u30d5\u30a9\u30fc\u30e0", "\uc9c0\uc6d0\ud558\uc9c0 \uc54a\ub294 \ud50c\ub7ab\ud3fc", "Plattform nicht unterst\u00fctzt", "Plataforma no compatible", "Plateforme non prise en charge", "Nieobs\u0142ugiwana platforma", "Plataforma n\u00e3o compat\u00edvel", "\u041f\u043b\u0430\u0442\u0444\u043e\u0440\u043c\u0430 \u043d\u0435 \u043f\u043e\u0434\u0434\u0435\u0440\u0436\u0438\u0432\u0430\u0435\u0442\u0441\u044f", "N\u1ec1n t\u1ea3ng kh\u00f4ng \u0111\u01b0\u1ee3c h\u1ed7 tr\u1ee3", "\u0627\u0644\u0645\u0646\u0635\u0629 \u063a\u064a\u0631 \u0645\u062f\u0639\u0648\u0645\u0629"],
"retry":["Retrying", "\u6b63\u5728\u91cd\u8bd5", "\u6b63\u5728\u91cd\u8a66", "\u518d\u8a66\u884c\u4e2d", "\uc7ac\uc2dc\ub3c4 \uc911", "Erneuter Versuch", "Reintentando", "Nouvelle tentative", "Ponawianie", "Tentando novamente", "\u041f\u043e\u0432\u0442\u043e\u0440\u043d\u0430\u044f \u043f\u043e\u043f\u044b\u0442\u043a\u0430", "\u0110ang th\u1eed l\u1ea1i", "\u062c\u0627\u0631\u064d \u0625\u0639\u0627\u062f\u0629 \u0627\u0644\u0645\u062d\u0627\u0648\u0644\u0629"]
}
'@ | ConvertFrom-Json
# END generated installer messages
    return $catalog
}
function Get-FiloBootstrapLanguage([string]$Name) {
    $tag = ($Name -split '[.@]')[0].Replace('_','-').ToLowerInvariant()
    if ($tag -match '^zh-(hant|tw|mo|hk|cht)(-|$)') { return 2 }
    $index = [array]::IndexOf([string[]]'en zh zh-tw ja ko de es fr pl pt ru vi ar'.Split(' '), $tag.Split('-')[0])
    return [Math]::Max(0, $index)
}
$FiloBootstrapMessages = Get-FiloBootstrapMessages
$FiloBootstrapLanguage = Get-FiloBootstrapLanguage ([Globalization.CultureInfo]::CurrentUICulture.Name)
function Get-FiloBootstrapText([string]$Id) {
    return $FiloBootstrapMessages.PSObject.Properties[$Id].Value[$FiloBootstrapLanguage]
}
$installerOptions = @{}
foreach ($name in @('Clients','ListClients','ValidateOnly','Uninstall','KeepSettings','ReuseClients','Transport','Bind','Port','CodexDaemonSocket','ClaudeBridgePort','CopyClaudeMod','ClaudeModDirectory')) {
    if ($PSBoundParameters.ContainsKey($name)) { $installerOptions[$name] = $PSBoundParameters[$name] }
}
if ($KeepSettings -and -not $Uninstall) { throw 'KeepSettings requires Uninstall.' }
if ($PSBoundParameters.ContainsKey('Transport') -and $Transport -cnotin @('ip','tailcat','both')) {
    throw 'Invalid Filo transport'
}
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
            if ((Get-Variable FiloBootstrapLanguage -ValueOnly -ErrorAction SilentlyContinue)) {
                Write-Warning "$(Get-FiloBootstrapText lookup). $(Get-FiloBootstrapText retry) $attempt/2. $(Get-FiloBootstrapText notStarted)"
            } else { Write-Warning "Release lookup interrupted; retry $attempt of 2. Installation has not started." }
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
            if ((Get-Variable FiloBootstrapLanguage -ValueOnly -ErrorAction SilentlyContinue)) {
                Write-Warning "$(Get-FiloBootstrapText fetchFailed). $(Get-FiloBootstrapText retry) $attempt/2. $(Get-FiloBootstrapText notStarted)"
            } else { Write-Warning "Download interrupted; retry $attempt of 2. Installation has not started." }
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
        if ($FiloBootstrapLanguage) { throw "$(Get-FiloBootstrapText unsupported) (Windows x64)" }
        throw 'Filo currently supports Windows x64 with explicitly selected native sources.'
    }
    if ($ValidateOnly -and $Uninstall) { throw 'ValidateOnly cannot be combined with Uninstall.' }
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = ([Security.Principal.WindowsPrincipal]::new($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if (-not $admin -and -not ($ValidateOnly -or $ListClients)) {
        if ($FiloBootstrapLanguage) { throw (Get-FiloBootstrapText admin) }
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
        $bridge = Get-FiloBootstrapText bridge
        $caption = 'Windows ' + (Get-FiloBootstrapText install) + ' (x64)'
        $lookup = Get-FiloBootstrapText lookup
        $releaseLabel = Get-FiloBootstrapText release
        $downloading = Get-FiloBootstrapText download
        $verifiedLabel = Get-FiloBootstrapText verifiedSource
        $launch = Get-FiloBootstrapText launch
        $redirected = $false
        try { $redirected = [Console]::IsOutputRedirected } catch { $redirected = $false }
        $hasVt = [bool]($Host.UI -and $Host.UI.PSObject.Properties['SupportsVirtualTerminal'] -and $Host.UI.SupportsVirtualTerminal)
        $ansi = (-not $redirected) -and ($hasVt -or [bool]$env:WT_SESSION -or [bool]$env:ConEmuANSI -or ([string]$env:TERM -match 'xterm|vt100|ansi'))
        $esc = [char]27
        if ($ansi) {
            $d = "$esc[90m"; $bc = "$esc[96m"; $bw = "$esc[1m$esc[97m"; $g = "$esc[92m"; $r = "$esc[0m"
            $tl = [char]0x256D; $bl = [char]0x2570; $hb = [string][char]0x2500; $vb = [char]0x2502
            $dm = [char]0x25C6; $dt = [char]0x25CF; $ok = [char]0x2713; $md = [char]0x00B7
            try { $Host.UI.RawUI.WindowTitle = "Filo $(Get-FiloBootstrapText install)" } catch { }
            Write-Host ''
            Write-Host ("  {0}{1}{2}{2} {3}{4} {5}Filo {0}{6}{7}" -f $d, $tl, $hb, $bc, $dm, $bw, ($hb * 37), $r)
            Write-Host ("  {0}{1}{2}  $bridge {0}{3} $caption{2}" -f $d, $vb, $r, $md)
            Write-Host ("  {0}{1}{2}{3}" -f $d, $bl, ($hb * 47), $r)
            Write-Host ''
            Write-Host ("  {0}{1}{2} {3}[1/3]{2} {4}$lookup{2}" -f $bc, (([string][char]0x2501 * 2) + $d + ([string][char]0x2500 * 6)), $r, $d, $bw)
        } else {
            Write-Host ''
            Write-Host ('  +-- * Filo ' + ('-' * 37)) -ForegroundColor Cyan
            Write-Host "  |  $bridge - $caption"
            Write-Host ('  +' + ('-' * 47)) -ForegroundColor DarkGray
            Write-Host ''
            Write-Host "  ==------ [1/3] $lookup" -ForegroundColor Cyan
        }
        $tag = $Version
        if ($tag -eq 'latest') { $tag = Get-FiloLatestReleaseTag }
        $url = "https://github.com/newo-ether/filo/releases/download/$tag"
        $asset = 'filo-windows-amd64.zip'
        $checksums = Join-Path $stage 'checksums.txt'
        $archive = Join-Path $stage $asset
        if ($ansi) {
            Write-Host ("  {0}{1}{2}  {3}{4}{2} $releaseLabel {5}" -f $d, $vb, $r, $g, $ok, $tag)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
            Write-Host ("  {0}{1}{2} {3}[2/3]{2} {4}$downloading {5}{2}" -f $bc, (([string][char]0x2501 * 5) + $d + ([string][char]0x2500 * 3)), $r, $d, $bw, $tag)
        } else {
            Write-Host "  |  + $releaseLabel $tag" -ForegroundColor Green
            Write-Host '  |' -ForegroundColor DarkGray
            Write-Host "  =====--- [2/3] $downloading $tag" -ForegroundColor Cyan
        }
        Receive-FiloReleaseFile "$url/checksums.txt" $checksums 64KB
        $expected = Get-FiloReleaseHash $checksums $asset
        Receive-FiloReleaseFile "$url/$asset" $archive 64MB
        if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ine $expected) {
            if ($FiloBootstrapLanguage) { throw "$(Get-FiloBootstrapText checksum) (SHA-256). $(Get-FiloBootstrapText notStarted)" }
            throw 'Windows bundle SHA-256 mismatch. Installation has not started; run the installer again.'
        }
        $bundle = Expand-FiloRelease $archive (Join-Path $stage 'bundle')
        $revision = Assert-FiloReleaseContents $bundle
        if ($ansi) {
            Write-Host ("  {0}{1}{2}  {3}{4}{2} $verifiedLabel {5}" -f $d, $vb, $r, $g, $ok, $revision)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
            Write-Host ("  {0}{1}{2} {3}[3/3]{2} {4}$launch{2}" -f $bc, (([string][char]0x2501 * 8) + $d + ([string][char]0x2500 * 0)), $r, $d, $bw)
            Write-Host ("  {0}{1}{2}" -f $d, $vb, $r)
        } else {
            Write-Host "  |  + $verifiedLabel $revision" -ForegroundColor Green
            Write-Host '  |' -ForegroundColor DarkGray
            Write-Host "  ======== [3/3] $launch" -ForegroundColor Cyan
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
