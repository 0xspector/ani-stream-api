@echo off
echo AniVerse Stream API
echo ===================
cd /d "%~dp0"

where go >nul 2>&1
if %errorlevel% neq 0 (
    echo ERROR: Go not found. Download from https://go.dev/dl/
    pause & exit /b 1
)

echo Building API...
go build -o stream-api.exe main.go
if %errorlevel% neq 0 ( echo Build failed & pause & exit /b 1 )

echo.
echo ====================================================
echo  Open your site at: http://localhost:8080/watch
echo  Make sure AnimeKai is running: python app.py
echo ====================================================
echo.
stream-api.exe
