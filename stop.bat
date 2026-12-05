@echo off
setlocal EnableExtensions
chcp 65001 >nul
title Devyn :: Stop

cd /d "%~dp0"

echo ============================================
echo   Devyn :: dung tien trinh
echo ============================================
echo.

powershell -NoProfile -ExecutionPolicy Bypass -File "scripts\stop-stack.ps1"
exit /b %errorlevel%
