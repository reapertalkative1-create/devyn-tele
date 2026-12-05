$ErrorActionPreference = "Stop"

$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $root

function Read-EnvValue([string]$key, [string]$default) {
    $line = Get-Content -LiteralPath (Join-Path $root ".env") -ErrorAction SilentlyContinue |
        Where-Object { $_ -match "^$([regex]::Escape($key))=" } |
        Select-Object -First 1
    if (-not $line) { return $default }
    $value = ($line -split "=", 2)[1].Trim()
    if ($value) { return $value }
    return $default
}

$backendAddr = Read-EnvValue "DEVYN_ADDR" "127.0.0.1:8080"
$workerAddr = Read-EnvValue "DEVYN_WORKER_ADDR" "127.0.0.1:8090"
$logDir = Join-Path $root "logs"
New-Item -ItemType Directory -Force -Path $logDir | Out-Null

$backendPort = [int]($backendAddr.Split(":")[-1])
$listening = Get-NetTCPConnection -State Listen -LocalPort $backendPort -ErrorAction SilentlyContinue
if ($listening) {
    Write-Host "[X] Cong $backendPort dang duoc dung. Doi DEVYN_ADDR trong .env hoac chay stop.bat." -ForegroundColor Red
    exit 1
}

$python = Join-Path $root ".venv\Scripts\python.exe"
$env:PYTHONPATH = Join-Path $root "telegram-worker"
$env:PYTHONUNBUFFERED = "1"
$env:PYTHONIOENCODING = "utf-8"
$worker = Start-Process -FilePath $python `
    -ArgumentList "-m", "devyn_worker" `
    -WorkingDirectory (Join-Path $root "telegram-worker") `
    -WindowStyle Hidden -PassThru `
    -RedirectStandardOutput (Join-Path $logDir "worker.log") `
    -RedirectStandardError (Join-Path $logDir "worker.err.log")

$backend = Start-Process -FilePath (Join-Path $root "devyn-backend.exe") `
    -WorkingDirectory $root `
    -WindowStyle Hidden -PassThru `
    -RedirectStandardOutput (Join-Path $logDir "backend.log") `
    -RedirectStandardError (Join-Path $logDir "backend.err.log")

$backend.Id | Set-Content -LiteralPath (Join-Path $logDir "backend.pid")
$worker.Id | Set-Content -LiteralPath (Join-Path $logDir "worker.pid")

Start-Sleep -Seconds 2

$backendOk = $false
for ($i = 0; $i -lt 15; $i++) {
    try {
        $response = Invoke-WebRequest -Uri "http://$backendAddr/api/health" -UseBasicParsing -TimeoutSec 2
        if ($response.StatusCode -eq 200) { $backendOk = $true; break }
    } catch {
        Start-Sleep -Milliseconds 500
    }
}

if (-not $backendOk) {
    Write-Host "[X] Backend khong phan hoi. Xem logs\backend.log" -ForegroundColor Red
    exit 1
}

Write-Host ""
Write-Host "  Dashboard : http://$backendAddr" -ForegroundColor Green
Write-Host "  Worker    : http://$workerAddr"
Write-Host "  Logs      : logs\backend.log , logs\worker.log"
Write-Host "  PID       : backend=$($backend.Id) worker=$($worker.Id)"
Write-Host ""
Write-Host "  Dung stop.bat de tat ca tien trinh."

if ($env:DEVYN_NO_BROWSER -ne "1") {
    try { Start-Process "http://$backendAddr" } catch { }
}
