param(
    [Parameter(Mandatory = $true)][string] $Agent,
    [Parameter(Mandatory = $true)][string] $Config,
    [string] $TaskName = 'Atelier Agent'
)

$ErrorActionPreference = 'Stop'
$agentPath = (Resolve-Path -LiteralPath $Agent).ProviderPath
$configPath = (Resolve-Path -LiteralPath $Config).ProviderPath
$identity = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$directory = Split-Path -Parent $configPath
$launcher = Join-Path $directory 'atelier-agent-launch.vbs'
$command = '""' + $agentPath + '"" -config ""' + $configPath + '"" run'
$body = 'CreateObject("WScript.Shell").Run "' + $command + '", 0, True'
Set-Content -LiteralPath $launcher -Value $body -Encoding Unicode

$action = New-ScheduledTaskAction -Execute (Join-Path $env:SystemRoot 'System32\wscript.exe') -Argument ('//B "' + $launcher + '"') -WorkingDirectory $directory
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $identity
$principal = New-ScheduledTaskPrincipal -UserId $identity -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force
