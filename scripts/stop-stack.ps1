$ErrorActionPreference = "Stop"

$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $root
$logDir = Join-Path $root "logs"

$stopped = 0
foreach ($name in @("backend", "worker")) {
    $pidFile = Join-Path $logDir "$name.pid"
    if (-not (Test-Path $pidFile)) { continue }
    $procId = (Get-Content -LiteralPath $pidFile -ErrorAction SilentlyContinue | Select-Object -First 1)
    if (-not $procId) { Remove-Item -LiteralPath $pidFile -Force; continue }
    $proc = Get-Process -Id $procId -ErrorAction SilentlyContinue
    if ($proc) {
        try {
            Stop-Process -Id $procId -Force -ErrorAction Stop
            Write-Host "[OK] Da dung $name (pid $procId)." -ForegroundColor Green
            $stopped++
        } catch {
            Write-Host "[!] Khong dung duoc $name (pid $procId): $($_.Exception.Message)" -ForegroundColor Yellow
        }
    } else {
        Write-Host "[--] $name (pid $procId) khong con chay."
    }
    Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
}

$leftover = Get-Process -Name "devyn-backend" -ErrorAction SilentlyContinue
if ($leftover) {
    $leftover | Stop-Process -Force
    Write-Host "[OK] Da dung devyn-backend.exe con sot." -ForegroundColor Green
    $stopped++
}

$workerProcs = Get-CimInstance Win32_Process -Filter "Name = 'python.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $_.CommandLine -like "*devyn_worker*" }
foreach ($proc in $workerProcs) {
    Stop-Process -Id $proc.ProcessId -Force -ErrorAction SilentlyContinue
    Write-Host "[OK] Da dung worker python (pid $($proc.ProcessId))." -ForegroundColor Green
    $stopped++
}

if ($stopped -eq 0) {
    Write-Host "Khong co tien trinh Devyn nao dang chay."
} else {
    Write-Host ""
    Write-Host "Da dung tat ca tien trinh Devyn."
}
