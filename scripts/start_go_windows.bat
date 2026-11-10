@rem ============================================================
@rem BCDD Go backend launcher for Windows Scheduled Task (BCDD_Go).
@rem Runs the WSL foreground wrapper; Task Scheduler keeps the wsl.exe
@rem process alive across sessions so the backend is never reaped.
@rem ============================================================
@echo off
cd /d "%~dp0.."
wsl.exe -e bash ./scripts/start_go_foreground.sh
