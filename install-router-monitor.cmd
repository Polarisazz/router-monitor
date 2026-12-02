@echo off
rem One-click launcher for the Python-free router-monitor deployment (Windows).
rem Chinese messages are in install-router-monitor.ps1 (UTF-8 with BOM).
setlocal
set "PS1=%~dp0install-router-monitor.ps1"
if not exist "%PS1%" (
    echo [ERROR] install-router-monitor.ps1 not found next to this .cmd
    pause
    exit /b 1
)
powershell -NoProfile -ExecutionPolicy Bypass -File "%PS1%" %*
echo.
pause
endlocal
