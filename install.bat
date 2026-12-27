@echo off
rem ARTEX Windows installer - double-click this, or run "install.bat" from
rem a cmd/PowerShell prompt. Delegates to install.ps1, which in turn hands
rem off to install.sh (the real installer - see INSTALL.md) under Git Bash
rem or WSL2. Nothing here duplicates install.sh's own logic.
setlocal
cd /d "%~dp0"
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0install.ps1" %*
exit /b %ERRORLEVEL%
