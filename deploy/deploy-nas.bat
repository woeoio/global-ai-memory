@echo off
rem ============================================================
rem  global-ai-memory - one-click binary deployment to NAS
rem  Usage (local cmd):  deploy\deploy-nas.bat
rem  Flow: cross-compile linux/amd64 -> tar pipe over ssh ->
rem        run deploy-on-nas.sh on NAS (backup/build/restart/health)
rem  Requirements: local Go toolchain + ssh (key auth to NAS)
rem  (ASCII only in this file to avoid cmd codepage garbling)
rem ============================================================
cd /d "%~dp0.."

set "NAS_HOST=woeoio@192.168.168.2"
set "NAS_DIR=/volume2/docker/global-ai-memory"
set "BINARY=global-ai-memory_linux_amd64"

where go >nul 2>nul
if errorlevel 1 (
    echo [ERROR] Go toolchain not found, install Go 1.25+ first
    exit /b 1
)

if not exist dist mkdir dist

echo [1/3] Cross-compile linux/amd64 ...
set GOOS=linux&& set GOARCH=amd64&& set CGO_ENABLED=0&& go build -trimpath -ldflags="-s -w -X main.version=1.1.4" -o dist\%BINARY% ./cmd/server
if errorlevel 1 (
    echo [ERROR] build failed
    exit /b 1
)
echo [OK] dist\%BINARY%

echo [2/3] Upload binary + tokens + deploy script ...
tar -cf - -C dist %BINARY% -C ../configs tokens.json -C ../deploy deploy-on-nas.sh | ssh %NAS_HOST% "mkdir -p %NAS_DIR% && tar -xf - -C %NAS_DIR%"
if errorlevel 1 (
    echo [ERROR] upload failed - check ssh key auth: ssh %NAS_HOST%
    exit /b 1
)

echo [3/3] Deploy on NAS ...
ssh %NAS_HOST% "cd %NAS_DIR% && sed -i 's/\r$//' deploy-on-nas.sh && bash deploy-on-nas.sh"
if errorlevel 1 (
    echo [ERROR] deploy failed - see output above
    exit /b 1
)

echo.
echo [DONE] deploy finished: http://192.168.168.2:8900
