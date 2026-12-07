@echo off
setlocal EnableExtensions
chcp 65001 >nul
title Devyn :: Install

echo ============================================
echo   Devyn :: kiem tra moi truong va cai dat
echo ============================================
echo.

cd /d "%~dp0"
set "ROOT=%CD%"
set "FAILED=0"

echo [Kiem tra cong cu]
go version >nul 2>&1
if errorlevel 1 (echo   [X] Go: khong tim thay & set "FAILED=1") else (echo   [OK] Go)

python --version >nul 2>&1
if errorlevel 1 (echo   [X] Python: khong tim thay & set "FAILED=1") else (echo   [OK] Python)

node --version >nul 2>&1
if errorlevel 1 (echo   [X] Node.js: khong tim thay & set "FAILED=1") else (echo   [OK] Node.js)

call npm.cmd --version >nul 2>&1
if errorlevel 1 (echo   [X] npm: khong tim thay & set "FAILED=1") else (echo   [OK] npm)

git --version >nul 2>&1
if errorlevel 1 (echo   [X] Git: khong tim thay & set "FAILED=1") else (echo   [OK] Git)

if not "%FAILED%"=="0" (
  echo.
  echo [X] Thieu cong cu bat buoc. Cai dat roi chay lai install.bat.
  exit /b 1
)

echo.
echo [1/6] Tao .env neu chua co...
if exist ".env" (
  echo     -^> .env da ton tai, giu nguyen.
  goto env_ready
)
if not exist ".env.example" (
  echo [X] Khong tim thay .env.example
  exit /b 1
)
powershell -NoProfile -ExecutionPolicy Bypass -File "scripts\make-env.ps1"
if errorlevel 1 exit /b 1
echo     -^> Da tao .env voi mat khau va secret ngau nhien.
:env_ready

echo.
echo [2/6] Tao Python virtualenv...
if not exist ".venv\Scripts\python.exe" (
  python -m venv .venv
  if errorlevel 1 goto fail
  ".venv\Scripts\python.exe" -m pip install --upgrade pip -q --no-cache-dir
  if errorlevel 1 goto fail
) else (
  echo     -^> .venv da ton tai.
)
".venv\Scripts\python.exe" -m pip install -q --no-cache-dir -r telegram-worker\requirements.txt pytest pytest-asyncio
if errorlevel 1 goto fail
echo     -^> Python deps OK.

rem cryptg is optional: it moves Telethon's AES from pure Python into C so the
rem cipher runs on another core instead of competing with the event loop.
rem Prebuilt wheels cover Windows/macOS/Linux; when they are missing this step
rem is skipped and Telethon falls back to pyaes.
".venv\Scripts\python.exe" -m pip install -q --no-cache-dir --only-binary=:all: cryptg >nul 2>&1
if errorlevel 1 (echo     -^> cryptg khong cai duoc, dung pyaes thuan Python.) else (echo     -^> cryptg OK ^(tang toc ma hoa Telethon^).)

echo.
echo [3/6] Cai dat npm packages...
if not exist "node_modules" (
  call npm.cmd install --no-fund --no-audit
  if errorlevel 1 goto fail
) else (
  echo     -^> node_modules da ton tai.
)

echo.
echo [4/6] Build Tailwind CSS...
call npm.cmd run build:css
if errorlevel 1 goto fail
echo     -^> frontend\assets\css\app.css OK.

echo.
echo [5/6] Build Go backend...
pushd backend-go
go build -o "%ROOT%\devyn-backend.exe" .\cmd\devyn
if errorlevel 1 (popd & goto fail)
go vet ./...
if errorlevel 1 (popd & goto fail)
popd
echo     -^> devyn-backend.exe OK.

echo.
echo [6/6] Kiem tra cau hinh...
"%ROOT%\devyn-backend.exe" -check
if errorlevel 1 goto fail

echo.
echo ============================================
echo   Cai dat hoan tat.
echo ============================================
echo  Buoc tiep theo:
echo   1. Mo .env, dien DEVYN_TG_API_ID va DEVYN_TG_API_HASH
echo      ^(lay tai https://my.telegram.org/apps^)
echo   2. Chay start.bat
echo   3. Mo http://127.0.0.1:8080
echo.
exit /b 0

:fail
echo.
echo [X] Cai dat that bai. Xem loi phia tren.
exit /b 1
