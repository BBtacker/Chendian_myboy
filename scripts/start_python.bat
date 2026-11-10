@echo off
chcp 65001 >nul
setlocal
set ROOT=C:\Users\26248\Desktop\杂项\go_learnning\BCDD
set PY=C:\Users\26248\AppData\Local\Programs\Python\Python39\python.exe
set DIR=%ROOT%\server\python
set LOG=%ROOT%\server\logs\py.log
set ERR=%ROOT%\server\logs\py_err.log
cd /d "%DIR%"
set IMG_SIZE=336
set INFERENCE_PORT=5000
"%PY%" inference_service.py 1> "%LOG%" 2> "%ERR%"
endlocal