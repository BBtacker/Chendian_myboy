@echo off
REM BCDD Python 推理服务独立启动（由 schtasks 运行，进程跨会话存活）
chcp 65001 >nul 2>&1
set IMG_SIZE=336
set INFERENCE_PORT=5000
cd /d "%~dp0..\server\python"
if not exist "%~dp0..\server\logs" mkdir "%~dp0..\server\logs"
echo [%date% %time%] BCDD python starting... >> "%~dp0..\server\logs\py.log"
REM 用 pythonw.exe（无控制台窗口）启动，避免控制台关闭事件触发
REM Intel Fortran 运行时的 forrtl: error (200) window-CLOSE abort
C:\Users\26248\AppData\Local\Programs\Python\Python39\pythonw.exe inference_service.py
echo [%date% %time%] BCDD python exited code=%errorlevel% >> "%~dp0..\server\logs\py.log"