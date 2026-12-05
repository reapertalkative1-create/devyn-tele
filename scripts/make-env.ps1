$ErrorActionPreference = "Stop"

Start-Sleep -Milliseconds 1
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $root

function New-Secret([int]$length) {
    $alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
    $bytes = New-Object byte[] $length
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $chars = foreach ($b in $bytes) { $alphabet[$b % $alphabet.Length] }
    -join $chars
}

$password = New-Secret 18
$session = New-Secret 48
$token = New-Secret 40

$template = [System.IO.File]::ReadAllText((Join-Path $root ".env.example"))
$template = $template -replace "(?m)^DEVYN_ADMIN_PASSWORD=.*$", "DEVYN_ADMIN_PASSWORD=$password"
$template = $template -replace "(?m)^DEVYN_SESSION_SECRET=.*$", "DEVYN_SESSION_SECRET=$session"
$template = $template -replace "(?m)^DEVYN_WORKER_TOKEN=.*$", "DEVYN_WORKER_TOKEN=$token"

$envPath = Join-Path $root ".env"
[System.IO.File]::WriteAllText($envPath, $template, (New-Object System.Text.UTF8Encoding($false)))
Write-Host "     -> .env created at $envPath"
