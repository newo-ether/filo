$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot '..\windows\Provider-Components.ps1')
. (Join-Path $PSScriptRoot '..\windows\Install-Support.ps1')
function Assert($Ok,[string]$Message) { if (-not $Ok) { throw $Message } }
function Rejects($Action) {
    try { & $Action | Out-Null } catch { return }
    throw "Expected rejection at line $($MyInvocation.ScriptLineNumber)"
}
$bundle=(Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$userSid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$elevated=([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltinRole]::Administrator)
$base=Join-Path ([IO.Path]::GetTempPath()) ('filo-svc-'+[guid]::NewGuid().ToString('N'))
$private=Join-Path $base 'service'
$person=Join-Path $base 'user'
$dsh=Join-Path $base 'DSH service'
$data=Join-Path $dsh 'store'
$entry=Join-Path $dsh 'node_modules\@deepseek-ai\dsh\lib\bin.js'
$patch=Join-Path $data 'cordis.patch.yml'
$svc=[pscustomobject]@{ImagePath='"C:\NSSM Files\nssm.exe"';ObjectName='LocalSystem'}
$parameters=[pscustomobject]@{Application=(Join-Path $dsh 'node.exe');AppParameters=('"'+$entry+'" web --no-open');AppEnvironmentExtra=@("DSH_HOME=$data",'USER_ENV=preserve')}
$active=@('deepseek-service')
$key=Join-Path $private 'dsh\deepseek-service.key'
function Get-FiloProviderDirectory { return (Join-Path $person '.dsh') }
function Get-FiloDshService { return Resolve-FiloDshService $svc $parameters $userSid $person }
function ServicePlan([string[]]$Sources) {
    $plan=New-FiloServicePlan $bundle $private $userSid $person $Sources
    if ($plan) {
        Assert ($plan.Sid -eq 'S-1-5-18' -and $plan.Secrets[$key]) 'Only SYSTEM may provision the service key'
        # The standard test runner cannot read SYSTEM keys. Exercise the
        # identical transaction with its own private test identity.
        if (-not $elevated) { $plan.Sid=$userSid }
    }
    return $plan
}
try {
    Protect-FiloDirectory $base $userSid
    foreach ($dir in @($private,$data,(Split-Path -Parent $entry))) {
        $null=New-Item -ItemType Directory -Path $dir -Force
    }
    [IO.File]::WriteAllText($parameters.Application,'fixture')
    [IO.File]::WriteAllText($entry,'fixture')
    [IO.File]::WriteAllText((Join-Path $dsh 'node_modules\@deepseek-ai\dsh\package.json'),'{"name":"@deepseek-ai/dsh","version":"0.4.0-rc.1"}')
    $original="# keep original settings"+[Environment]::NewLine+"- insert: []"
    [IO.File]::WriteAllText($patch,$original,[Text.UTF8Encoding]::new($true))
    $before=[IO.File]::ReadAllBytes($patch)
    Assert ((Get-FiloDshService).Home -ceq $data) 'Resolve the service home without running Node'
    Assert ($null -eq (ServicePlan @('deepseek-desktop'))) 'User selection grants no service access'
    $svc.ObjectName='Other User'
    Rejects { Get-FiloDshService }
    $svc.ObjectName='LocalSystem'
    $parameters.AppEnvironmentExtra=@("DSH_HOME=$data","dsh_home=$data")
    Rejects { Get-FiloDshService }
    $parameters.AppEnvironmentExtra=@("DSH_HOME=$data")
    $saved=$parameters.AppParameters
    foreach ($arg in @('another.exe web',$saved.Replace(' web',' headless'),($saved+' --patch untrusted'))) {
        $parameters.AppParameters=$arg
        Rejects { Get-FiloDshService }
    }
    $parameters.AppParameters=$saved
    $plan=ServicePlan $active
    [IO.File]::AppendAllText($patch,'edited')
    Rejects { Install-FiloProviderComponents $plan }
    Assert (-not (Test-Path $key)) 'No partial service enablement'
    [IO.File]::WriteAllBytes($patch,$before)
    Install-FiloProviderComponents (ServicePlan $active)
    $installed=[IO.File]::ReadAllBytes($patch)
    $keyBytes=[IO.File]::ReadAllBytes($key)
    Assert ($keyBytes.Length -eq 32) 'Expected a dedicated service key'
    Assert ([IO.File]::ReadAllText($patch).Contains('# Begin Filo native sessions')) 'Published patch'
    $again=ServicePlan $active
    Install-FiloProviderComponents $again
    Assert ($again.Written.Count -eq 0) 'An identical upgrade must not reload the plugin or rotate the key'
    Assert (Test-FiloComponentBytes $keyBytes ([IO.File]::ReadAllBytes($key))) 'Stable key'
    $parameters.AppEnvironmentExtra=@("DSH_HOME=$private")
    Rejects { ServicePlan $active }
    $parameters.AppEnvironmentExtra=@("DSH_HOME=$data")
    $remove=ServicePlan @()
    Install-FiloProviderComponents $remove
    Assert (-not (Test-Path $key) -and (Test-FiloComponentBytes $before ([IO.File]::ReadAllBytes($patch)))) 'Lossless uninstall'
    Restore-FiloComponentFiles $remove $remove.PublishLast
    Assert ((Test-FiloComponentBytes $keyBytes ([IO.File]::ReadAllBytes($key))) -and (Test-FiloComponentBytes $installed ([IO.File]::ReadAllBytes($patch)))) 'Restore after failed update'
    Install-FiloProviderComponents (ServicePlan @())
    Assert ($null -eq (ServicePlan @())) 'Idempotent removal'
} finally {
    $path=[IO.Path]::GetFullPath($base)
    if ($path -eq $base -and (Split-Path -Parent $path) -eq [IO.Path]::GetTempPath().TrimEnd('\') -and (Split-Path -Leaf $path) -match '^filo-svc-[a-f0-9]{32}$') {
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Recurse -Force }
    }
}
