#Requires -Version 5.1
<#
.SYNOPSIS
  Atelier Windows 客户端 30 秒交互式安装向导（免手写 agent.yaml）
#>
[CmdletBinding()]
param(
  [string]$Agent = ""
)

$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$repoRoot = Split-Path -Parent $scriptDir
if (-not $Agent) {
  $candidates = @(
    (Join-Path $repoRoot "bin\atelier-agent.exe"),
    (Join-Path $scriptDir "atelier-agent.exe"),
    (Join-Path (Get-Location) "atelier-agent.exe")
  )
  foreach ($c in $candidates) {
    if (Test-Path $c) { $Agent = (Resolve-Path $c).Path; break }
  }
}

if (-not $Agent -or -not (Test-Path $Agent)) {
  Write-Host "未找到 atelier-agent.exe，请先下载 Release 二进制或通过 -Agent 参数指定路径。" -ForegroundColor Red
  exit 1
}

Write-Host ""
Write-Host "=== Atelier Windows 本地代理快速配置向导 ===" -ForegroundColor Cyan

$domain = (Read-Host "1/3 请输入你的 Atelier 公网域名（例如 atelier.example.com）").Trim()
$domain = $domain -replace '^https?://', '' -replace '^wss?://', '' -replace '/.*$', ''
if (-not $domain) { Write-Host "域名不能为空。" -ForegroundColor Red; exit 1 }

$defaultRoot = if (Test-Path "D:\") { "D:\AtelierBox" } else { Join-Path $env:USERPROFILE "AtelierBox" }
$workRoot = (Read-Host "2/3 请输入允许同步的本地根目录（直接回车默认 $defaultRoot）").Trim()
if (-not $workRoot) { $workRoot = $defaultRoot }

$extraProject = (Read-Host "    可选：追加一个已有代码项目目录（不需要直接回车跳过）").Trim()

$deliverables = Join-Path $workRoot "deliverables"
New-Item -ItemType Directory -Force -Path $workRoot, $deliverables | Out-Null
if ($extraProject -and -not (Test-Path $extraProject)) {
  New-Item -ItemType Directory -Force -Path $extraProject | Out-Null
}

$cfgDir = Join-Path $env:USERPROFILE ".atelier"
New-Item -ItemType Directory -Force -Path $cfgDir | Out-Null
$cfgPath = Join-Path $cfgDir "agent.yaml"
$keyPath = Join-Path $cfgDir "device.key"
$deviceName = $env:COMPUTERNAME

$rootsYaml = "  - '$($workRoot.Replace("'", "''"))'"
if ($extraProject) {
  $rootsYaml += "`n  - '$($extraProject.Replace("'", "''"))'"
}

$yaml = @"
hub_url: 'wss://$domain/ws/agent'
device_name: '$deviceName'
key_file: '$($keyPath.Replace("'", "''"))'
deliverables_root: '$($deliverables.Replace("'", "''"))'
allowed_roots:
$rootsYaml
default_ignores:
  - '*.tmp'
  - 'build-cache/'
max_file_size_mb: 200
"@

[System.IO.File]::WriteAllText($cfgPath, $yaml, (New-Object System.Text.UTF8Encoding($false)))
Write-Host "已生成配置: $cfgPath" -ForegroundColor Green

$pairCode = (Read-Host "3/3 请粘贴 Atelier 网页「连接 -> Windows 电脑 -> 生成配对码」里的 64 位配对码").Trim()
if (-not $pairCode) { Write-Host "未输入配对码，你可以稍后运行: `"$Agent`" -config `"$cfgPath`" pair" -ForegroundColor Yellow; exit 0 }

$pairCode | & $Agent -config $cfgPath pair
if ($LASTEXITCODE -ne 0) {
  Write-Host "配对失败，请确认域名可达且配对码未过期。" -ForegroundColor Red
  exit $LASTEXITCODE
}

Write-Host "设备配对成功！" -ForegroundColor Green
$autoStart = (Read-Host "是否注册 Windows 开机静默自启？(Y/n)").Trim()
if ($autoStart -eq "" -or $autoStart -match "^[yY]") {
  $taskScript = Join-Path $scriptDir "install-windows-task.ps1"
  if (Test-Path $taskScript) {
    & $taskScript -Agent $Agent -Config $cfgPath
  }
}

Write-Host ""
Write-Host "一切就绪！现在正在前台启动测试连接（在网页看到绿色“在线”后可按 Ctrl+C 关闭，若已注册开机自启则后台自动运行）：" -ForegroundColor Cyan
& $Agent -config $cfgPath run
