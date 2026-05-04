@echo off
setlocal

REM ============================================================================
REM Bifrost dev backend launcher (Windows).
REM
REM Runs `go run ./transports/bifrost-http` with the application data directory
REM pointed at %TEMP%\bifrost-dev so all SQLite databases, logs, and runtime
REM state stay in the user's temp folder rather than the repo. Delete that
REM folder to reset to a clean slate.
REM
REM Defaults can be overridden via environment variables before invoking:
REM   BIFROST_DEV_PORT     -- HTTP listen port (default 8080)
REM   BIFROST_DEV_HOST     -- bind address (default 127.0.0.1, loopback only)
REM   BIFROST_DEV_STATE    -- override the state directory path entirely
REM ============================================================================

if "%BIFROST_DEV_STATE%"=="" set "BIFROST_DEV_STATE=%TEMP%\bifrost-dev"
if "%BIFROST_DEV_PORT%"=="" set "BIFROST_DEV_PORT=8080"
if "%BIFROST_DEV_HOST%"=="" set "BIFROST_DEV_HOST=127.0.0.1"

if not exist "%BIFROST_DEV_STATE%" mkdir "%BIFROST_DEV_STATE%"

REM ----------------------------------------------------------------------------
REM CGO is required because the default ConfigStore uses go-sqlite3, which is
REM a CGO-bound driver. Without a C compiler in PATH the bootstrap fails with
REM "Binary was compiled with 'CGO_ENABLED=0', go-sqlite3 requires cgo to work".
REM Detect a missing gcc up front and surface a clear install hint instead.
REM ----------------------------------------------------------------------------
where gcc >nul 2>nul
if errorlevel 1 (
    echo.
    echo ERROR: gcc not found in PATH.
    echo.
    echo Bifrost's default ConfigStore requires CGO-enabled SQLite. On Windows
    echo this means a MinGW-style C compiler must be installed.
    echo.
    echo Easiest option: install TDM-GCC ^(64-bit, ~80 MB^):
    echo   https://jmeubank.github.io/tdm-gcc/
    echo Run the installer, then open a NEW terminal and rerun this script.
    echo Verify with:  gcc --version
    echo.
    endlocal
    exit /b 1
)

REM ----------------------------------------------------------------------------
REM Ensure the //go:embed all:ui directive in main.go has something to embed.
REM In dev mode the real UI runs from Vite (run-ui.bat) on port 3000, but the
REM Go compiler still requires transports\bifrost-http\ui\ to be non-empty.
REM A placeholder index.html is enough; npm run build will overwrite it later.
REM ----------------------------------------------------------------------------
set "EMBED_DIR=%~dp0transports\bifrost-http\ui"
if not exist "%EMBED_DIR%" mkdir "%EMBED_DIR%"
if not exist "%EMBED_DIR%\index.html" (
    > "%EMBED_DIR%\index.html" echo ^<!doctype html^>^<title^>Bifrost dev placeholder^</title^>^<p^>UI runs at http://localhost:3000 via run-ui.bat^</p^>
)

REM CGO_ENABLED=1 is the Go default when a C compiler is present, but pin it
REM explicitly so future Go releases or environment overrides can't quietly
REM disable it and re-introduce the sqlite stub error above.
set "CGO_ENABLED=1"

echo.
echo ===============================================================================
echo   Bifrost backend (dev mode)
echo.
echo   Listening : http://%BIFROST_DEV_HOST%:%BIFROST_DEV_PORT%
echo   State dir : %BIFROST_DEV_STATE%
echo   UI proxy  : run-ui.bat (Vite at http://localhost:3000 forwards /api here)
echo   Stop      : Ctrl+C
echo.
echo   Reset state: rmdir /s /q "%BIFROST_DEV_STATE%"
echo ===============================================================================
echo.

REM cd to the repo root so go run resolves the module path correctly.
cd /d "%~dp0"

go run .\transports\bifrost-http -host "%BIFROST_DEV_HOST%" -port "%BIFROST_DEV_PORT%" -app-dir "%BIFROST_DEV_STATE%"

endlocal
