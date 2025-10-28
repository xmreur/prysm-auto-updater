@echo off
setlocal

REM Set your Go project name
set APP_NAME=prysm-updater

REM Build for Windows
echo Building Windows...
set GOOS=windows
set GOARCH=amd64
go build -o %APP_NAME%-windows.exe
if errorlevel 1 echo Failed to build Windows binary

REM Build for Linux
echo Building Linux...
set GOOS=linux
set GOARCH=amd64
go build -o %APP_NAME%-linux
if errorlevel 1 echo Failed to build Linux binary

REM Build for macOS
echo Building macOS...
set GOOS=darwin
set GOARCH=amd64
go build -o %APP_NAME%-macos
if errorlevel 1 echo Failed to build macOS binary

echo All builds done!
pause
