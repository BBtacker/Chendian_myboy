手动运行流程
依赖：MySQL 服务已启动；Python(server\python)、Node 环境已装好。

① 启动 Python 推理服务（端口 5000）
方式 A —— 任务计划（推荐，跨会话存活，关终端也不死）：


PowerShell

Start-ScheduledTask -TaskName 'BCDD_Python'
方式 B —— 手动前台运行（占终端，Ctrl+C 关闭）：


PowerShell

Set-Location C:\Users\26248\Desktop\杂项\go_learnning\BCDD\server\python
C:\Users\26248\AppData\Local\Programs\Python\Python39\python.exe inference_service.py
首次约 1~2 分钟加载模型，看到 Uvicorn running on http://0.0.0.0:5000 即就绪。

② 启动 Go 后端（端口 8080）
方式 A —— 任务计划（推荐）：


PowerShell

Start-ScheduledTask -TaskName 'BCDD_Go'
方式 B —— 手动前台运行（从 server 目录启动，保证 uploads 路径正确解析）：


PowerShell

Set-Location C:\Users\26248\Desktop\杂项\go_learnning\BCDD\server
.\logs\bcdd-server.exe
看到「BCDD 刀片涂层缺陷检测系统启动中... 端口 8080」即就绪。若你改了 Go 代码，需先重新编译成 Windows exe：


PowerShell

wsl bash -c "cd '/mnt/c/Users/26248/Desktop/杂项/go_learnning/BCDD/server' && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go.exe build -o logs/bcdd-server.exe ./cmd"
③ 启动前端（端口 5174）

PowerShell

Set-Location C:\Users\26248\Desktop\杂项\go_learnning\BCDD\web-react
npm run dev
浏览器打开 http://localhost:5174 即可。

④ 一键查验是否都起来了

PowerShell

Get-NetTCPConnection -State Listen | Where-Object { $_.LocalPort -in @(3306,5000,8080,5174) } 