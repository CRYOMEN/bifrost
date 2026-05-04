@echo off
setlocal

REM ============================================================================
REM Bifrost dev UI launcher (Windows).
REM
REM Starts Vite at http://localhost:3000 with /api proxied to the backend on
REM http://localhost:8080 (run-backend.bat). The UI ships with hot reload, so
REM file changes under ui/ refresh the browser automatically.
REM
REM On first run this script auto-installs npm dependencies into ui\node_modules.
REM Subsequent runs reuse the cache and start in a couple of seconds.
REM ============================================================================

cd /d "%~dp0\ui"

if not exist node_modules (
    echo Installing UI dependencies for the first time...
    call npm install --no-audit --no-fund
    if errorlevel 1 (
        echo.
        echo npm install failed. Fix the error above and rerun this script.
        endlocal
        exit /b 1
    )
)

echo.
echo ===============================================================================
echo   Bifrost UI (dev mode)
echo.
echo   URL    : http://localhost:3000
echo   API    : /api/* proxied to http://localhost:8080 (run-backend.bat)
echo   Stop   : Ctrl+C
echo ===============================================================================
echo.

call npm run dev

endlocal
