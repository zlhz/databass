@echo off
cd /d "%~dp0"
set "DATABASS_DATA=%~dp0data"
set "DATABASS_ADDR=127.0.0.1:18736"
if exist "%~dp0bin\mysql-client\mysql.exe" if exist "%~dp0bin\mysql-client\mysqldump.exe" set "PATH=%~dp0bin\mysql-client;%PATH%"
echo databass - http://127.0.0.1:18736
bin\databass.exe
if errorlevel 1 pause
