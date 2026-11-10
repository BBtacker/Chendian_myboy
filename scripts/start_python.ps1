# BCDD Python MoECLIP 推理服务启动脚本（PowerShell）
# 通过 Start-Process 启动此脚本，确保 Python 进程完全独立

$env:IMG_SIZE = '336'
$env:INFERENCE_PORT = '5000'

$pyDir = Join-Path $PSScriptRoot '..\server\python'
$pyLog = Join-Path $PSScriptRoot '..\server\logs\py.log'
$pyExe = "$env:LOCALAPPDATA\Programs\Python\Python39\python.exe"

if (-not (Test-Path $pyExe)) {
    $pyExe = (Get-Command python -ErrorAction SilentlyContinue).Source
}

if (-not $pyExe) {
    Write-Error "Python not found"
    exit 1
}

Set-Location $pyDir
& $pyExe inference_service.py *>&1 | Tee-Object -FilePath $pyLog
