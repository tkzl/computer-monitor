@echo off
setlocal
cd /d "%~dp0"
if not exist monitor-flight.exe cd /d "%~dp0..\bin"
set "MONITOR_LAN=0"
set "MONITOR_NO_GUI=0"
set "MONITOR_FLIGHT=1"
set "MONITOR_DB=%CD%\monitor-flight.db"
start "" "%CD%\monitor-flight.exe"
