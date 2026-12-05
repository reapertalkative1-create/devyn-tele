@echo off
setlocal EnableExtensions
chcp 65001 >nul
title Devyn :: Start

cd /d "%~dp0"

echo ============================================
echo   Devyn :: khoi dong
echo ============================================
echo.

if not exist ".env" (
  echo [X] Chua co .env. Chay install.bat truoc.
  exit /b 1
)
if not exist ".venv\Scripts\python.exe" (
  echo [X] Chua co .venv. Chay install.bat truoc.
  exit /b 1
)
if not exist "devyn-backend.exe" (
  echo [X] Chua build backend. Chay install.bat truoc.
  exit /b 1
)

powershell -NoProfile -ExecutionPolicy Bypass -File "scripts\start-stack.ps1" < nul
exit /b %errorlevel%
