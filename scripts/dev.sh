#!/usr/bin/env bash
# ============================================================
# BCDD 服务统一启停脚本（可在 WSL 或 Windows Git Bash 下运行）
#
#   启动:  ./scripts/dev.sh start    （等价 make dev）
#   停止:  ./scripts/dev.sh stop     （等价 make dev-stop）
#   状态:  ./scripts/dev.sh status   （等价 make dev-status）
#
# 启动两个服务并后台常驻：
#   1. Python MoECLIP 推理服务  (端口 5000)
#   2. Go 后端                  (端口 8080)
# 各自日志写入 server/logs/{py,go}.log，PID 写入 {py,go}.pid
# ============================================================

set -euo pipefail

# 项目根目录（本脚本位于 <root>/scripts/ 下）
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SERVER="$ROOT/server"
PY_DIR="$SERVER/python"
LOG_DIR="$SERVER/logs"
PY_PID_FILE="$LOG_DIR/py.pid"
GO_PID_FILE="$LOG_DIR/go.pid"
PY_LOG="$LOG_DIR/py.log"
GO_LOG="$LOG_DIR/go.log"
PY_PORT="${INFERENCE_PORT:-5000}"
GO_PORT="${SERVER_PORT:-8080}"

mkdir -p "$LOG_DIR"

# ---------- 颜色输出 ----------
C_BLUE='\033[1;34m'; C_GREEN='\033[1;32m'; C_RED='\033[1;31m'; C_YELLOW='\033[1;33m'; C_RESET='\033[0m'
info()  { echo -e "${C_BLUE}[BCDD]${C_RESET} $*"; }
ok()    { echo -e "${C_GREEN}[BCDD]${C_RESET} $*"; }
warn()  { echo -e "${C_YELLOW}[BCDD]${C_RESET} $*"; }
err()   { echo -e "${C_RED}[BCDD]${C_RESET} $*"; }

# ---------- LLM 配置 ----------
# 优先级：环境变量 > data/llm.env > 内置默认值
LLM_ENV_FILE="$ROOT/data/llm.env"
if [ -f "$LLM_ENV_FILE" ]; then
  # shellcheck disable=SC1090
  . "$LLM_ENV_FILE"
fi
LLM_API_KEY="${LLM_API_KEY:-}"
LLM_BASE_URL="${LLM_BASE_URL:-https://api.deepseek.com}"
LLM_MODEL="${LLM_MODEL:-deepseek-v4-flash}"
if [ -n "$LLM_API_KEY" ]; then
  info "LLM 已配置: $LLM_BASE_URL / $LLM_MODEL"
else
  warn "LLM_API_KEY 未配置（可在 data/llm.env 或环境变量中设置），Agent 将使用回退响应"
fi

# ---------- 环境探测 ----------
# 是否在 WSL
IS_WSL=0
if [ -f /proc/version ] && grep -qi microsoft /proc/version 2>/dev/null; then
  IS_WSL=1
fi

# Go 可执行文件
GO_CMD=""
for cand in "$(command -v go 2>/dev/null)" "$(command -v go.exe 2>/dev/null)"; do
  if [ -n "$cand" ]; then GO_CMD="$cand"; break; fi
done
if [ -z "$GO_CMD" ]; then
  # WSL 内常见安装路径
  for p in /usr/local/go/bin/go /usr/lib/go/bin/go /opt/go/bin/go; do
    [ -x "$p" ] && { GO_CMD="$p"; break; }
  done
fi

# Python 可执行文件：优先用户显式指定，其次 WSL 内带 torch 的 python3，最后 Windows Python39
# 注意：Windows 下优先使用 pythonw.exe（无控制台窗口），避免 schtasks/控制台窗口关闭
# 触发 forrtl: window-CLOSE event 导致推理进程在检测后异常退出。
PYTHON_CMD="${PYTHON:-}"
if [ -z "$PYTHON_CMD" ]; then
  if command -v python3 >/dev/null 2>&1 && python3 -c "import torch" >/dev/null 2>&1; then
    PYTHON_CMD="python3"
  elif [ "$IS_WSL" = "1" ] && [ -x /mnt/c/Users/26248/AppData/Local/Programs/Python/Python39/pythonw.exe ]; then
    PYTHON_CMD="/mnt/c/Users/26248/AppData/Local/Programs/Python/Python39/pythonw.exe"
  elif [ "$IS_WSL" = "1" ] && [ -x /mnt/c/Users/26248/AppData/Local/Programs/Python/Python39/python.exe ]; then
    PYTHON_CMD="/mnt/c/Users/26248/AppData/Local/Programs/Python/Python39/python.exe"
  elif command -v python >/dev/null 2>&1 && python -c "import torch" >/dev/null 2>&1; then
    PYTHON_CMD="python"
  else
    warn "未找到带 torch 的 Python，推理服务可能无法启动；可用环境变量 PYTHON=... 指定"
  fi
fi

# ---------- 推理服务 Host 探测 ----------
# Go 后端在 WSL 中运行，若 Python 推理服务由 Windows python.exe 启动，
# Go 无法通过 127.0.0.1 访问（WSL2 的 localhost ≠ Windows 的 localhost），
# 需要用 WSL 默认路由的网关 IP（即 Windows 宿主机 IP）。
INFERENCE_HOST="127.0.0.1"
if [ "$IS_WSL" = "1" ]; then
  case "$PYTHON_CMD" in
    /mnt/*|*.exe)
      # 镜像网络模式(mirrored)下 WSL 与 Windows 共享 localhost，直接用 127.0.0.1；
      # NAT 模式下 Windows 宿主是 WSL 默认路由的网关，需取网关 IP。
      NET_MODE="$(wslinfo --networking-mode 2>/dev/null || echo nat)"
      if [ "$NET_MODE" = "mirrored" ]; then
        INFERENCE_HOST="127.0.0.1"
        info "WSL 镜像网络模式：Go 后端将通过 $INFERENCE_HOST:5000 访问 Windows 推理服务"
      else
        INFERENCE_HOST=$(ip route show default 2>/dev/null | awk '{print $3}' | head -1)
        if [ -z "$INFERENCE_HOST" ]; then
          INFERENCE_HOST=$(grep -m1 nameserver /etc/resolv.conf 2>/dev/null | awk '{print $2}')
        fi
        if [ -z "$INFERENCE_HOST" ]; then
          INFERENCE_HOST="127.0.0.1"
        fi
        info "检测到 Windows Python，Go 后端将通过 $INFERENCE_HOST:5000 访问推理服务"
      fi
      ;;
  esac
fi

# ---------- 端口探测工具 ----------
port_open() { local host="${2:-127.0.0.1}"; (echo >/dev/tcp/"$host"/"$1") >/dev/null 2>&1; }

# ---------- WSL 下 MySQL 宿主探测 ----------
# WSL 内 127.0.0.1:3306 可能指向 WSL 自身/容器的另一个 MySQL 实例，
# 而 Windows 宿主 MySQL 需通过网关 IP 访问。若网关 IP 的 3306 可达，
# 则用宿主 MySQL（避免误连 WSL 内部实例导致中文乱码等问题）。
MYSQL_HOST_SOURCE="127.0.0.1"
if [ "$IS_WSL" = "1" ] && [ "$INFERENCE_HOST" != "127.0.0.1" ]; then
  if port_open 3306 "$INFERENCE_HOST"; then
    MYSQL_HOST_SOURCE="$INFERENCE_HOST"
    info "检测到 Windows 宿主 MySQL ($MYSQL_HOST_SOURCE:3306)，Go 后端将使用宿主 MySQL"
  fi
fi

# 读取 data/mysql_config.json 中的 MySQL 凭据（存在则用之，否则默认）
read_mysql_config() {
  local f="$ROOT/data/mysql_config.json"
  MYSQL_CFG_HOST=""; MYSQL_CFG_PORT="3306"; MYSQL_CFG_USER="root"; MYSQL_CFG_PASSWORD=""; MYSQL_CFG_DB="bcdd"
  if [ -f "$f" ]; then
    local val
    val=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1])).get('host',''))" "$f" 2>/dev/null) && [ -n "$val" ] && MYSQL_CFG_HOST="$val"
    val=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1])).get('port',''))" "$f" 2>/dev/null) && [ -n "$val" ] && MYSQL_CFG_PORT="$val"
    val=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1])).get('user',''))" "$f" 2>/dev/null) && [ -n "$val" ] && MYSQL_CFG_USER="$val"
    val=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1])).get('password',''))" "$f" 2>/dev/null) && [ -n "$val" ] && MYSQL_CFG_PASSWORD="$val"
    val=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1])).get('dbname',''))" "$f" 2>/dev/null) && [ -n "$val" ] && MYSQL_CFG_DB="$val"
  fi
}
read_mysql_config
if [ -z "$MYSQL_CFG_HOST" ] || [ "$MYSQL_CFG_HOST" = "127.0.0.1" ] || [ "$MYSQL_CFG_HOST" = "localhost" ]; then
  MYSQL_CFG_HOST="$MYSQL_HOST_SOURCE"
fi
# 构造注入 Go 后端的 DSN（环境变量优先于已保存配置）
DB_DSN="$MYSQL_CFG_USER:$MYSQL_CFG_PASSWORD@tcp($MYSQL_CFG_HOST:$MYSQL_CFG_PORT)/$MYSQL_CFG_DB?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s"

# ---------- Windows 命令完整路径 ----------
# WSL interop 默认会把 Windows 路径加入 PATH，但非交互式 shell（wsl -e bash）可能不加载，
# 导致 powershell.exe / cmd.exe 找不到。这里用完整路径，最稳。
POWERSHELL_EXE=""
for p in /mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe /mnt/c/Windows/System32/powershell.exe; do
  if [ -x "$p" ]; then POWERSHELL_EXE="$p"; break; fi
done
[ -z "$POWERSHELL_EXE" ] && POWERSHELL_EXE="$(command -v powershell.exe 2>/dev/null || true)"
CMD_EXE=""
for p in /mnt/c/Windows/System32/cmd.exe; do
  if [ -x "$p" ]; then CMD_EXE="$p"; break; fi
done
[ -z "$CMD_EXE" ] && CMD_EXE="$(command -v cmd.exe 2>/dev/null || true)"
TASKKILL_EXE=""
for p in /mnt/c/Windows/System32/taskkill.exe; do
  if [ -x "$p" ]; then TASKKILL_EXE="$p"; break; fi
done
[ -z "$TASKKILL_EXE" ] && TASKKILL_EXE="$(command -v taskkill.exe 2>/dev/null || true)"

# Python 推理服务端口检测：同时检查 localhost 和 INFERENCE_HOST
# （WSL 中 Windows Python 监听的端口只能通过网关 IP 访问）
py_port_open() {
  port_open "$PY_PORT" "127.0.0.1" || port_open "$PY_PORT" "$INFERENCE_HOST"
}

# PID 是否存活（PID=0 表示 Windows 进程，用端口检测代替）
pid_alive() {
  [ -f "$1" ] || return 1
  local pid
  pid="$(cat "$1")"
  [ "$pid" = "0" ] && return 1   # Windows 进程无法通过 PID 判断，交给端口检测
  kill -0 "$pid" 2>/dev/null
}

# ---------- WSL → Windows 路径转换 ----------
# wslpath 不可用或失败时的手动后备（支持中文路径）
to_win_path() {
  local p="$1"
  # 优先用 wslpath
  local result
  result=$(wslpath -w "$p" 2>/dev/null) && [ -n "$result" ] && { echo "$result"; return; }
  # 手动转换: /mnt/c/... → C:\...
  if [[ "$p" =~ ^/mnt/([a-zA-Z])/(.*)$ ]]; then
    local drive="${BASH_REMATCH[1]}"
    local rest="${BASH_REMATCH[2]}"
    echo "${drive^^}:\\${rest//\//\\}"
  else
    echo "$p"
  fi
}

# ---------- 启动单个服务 ----------
start_python() {
  if pid_alive "$PY_PID_FILE"; then
    warn "Python 推理服务已在运行 (PID $(cat "$PY_PID_FILE"))，跳过"
    return 0
  fi
  if py_port_open; then
    warn "端口 $PY_PORT 已被占用（127.0.0.1 或 $INFERENCE_HOST），视为推理服务已在运行"
    return 0
  fi
  if [ -z "$PYTHON_CMD" ]; then err "未找到 Python，推理服务未启动"; return 1; fi

  info "启动 Python MoECLIP 推理服务 (端口 $PY_PORT)..."

  # 判断是否为 Windows Python（通过 WSL interop 启动）
  IS_WIN_PY=0
  case "$PYTHON_CMD" in
    /mnt/*|*.exe) IS_WIN_PY=1 ;;
  esac

  local py_started=0

  if [ "$IS_WIN_PY" = "1" ]; then
    # Windows Python：用 nohup 直接启动（WSL interop）。
    # 注意：不要用 PowerShell Start-Process -RedirectStandardOutput 或 cmd.exe /c start，
    # 它们从 WSL 调用会因句柄继承而挂起。nohup 直接启动最稳。
    # 若 PYTHON_CMD 指向 pythonw.exe（无控制台窗口），可避免 schtasks/窗口关闭事件
    # 触发 forrtl: window-CLOSE abort；日志通过 Python 侧 flush 写入文件。
    # Windows Python：用 Windows 任务计划（schtasks）启动完全脱离控制台的独立进程。
    # 最稳方案：nohup/Start-Process/cmd start 从 WSL 调用 Windows Python 时，进程挂在
    # 某个控制台窗口，窗口关闭事件（forrtl: window-CLOSE）会触发 abort，导致推理服务
    # 检测后异常退出。schtasks 由 Task Scheduler 托管，无控制台，可跨会话存活。
    info "通过 Windows 任务计划启动 Python 推理服务（独立进程，最稳定）..."
    local bat
    bat="$(to_win_path "$ROOT/scripts/start_python_windows.bat")"
    if [ -n "$POWERSHELL_EXE" ]; then
      "$POWERSHELL_EXE" -NoProfile -Command \
        "\$a = New-ScheduledTaskAction -Execute '$bat' -WorkingDirectory '$(to_win_path "$ROOT")'; \$t = New-ScheduledTaskTrigger -Once -At (Get-Date); \$p = New-ScheduledTaskPrincipal -UserId \"\$env:USERNAME\" -LogonType Interactive -RunLevel Limited; Register-ScheduledTask -TaskName 'BCDD_Python' -Action \$a -Trigger \$t -Principal \$p -Force | Out-Null; Start-ScheduledTask -TaskName 'BCDD_Python'" \
        >/dev/null 2>&1 && py_started=1
    fi
    # 任务计划启动的进程无法用 WSL PID 判断存活，PID 记为 0（由端口检测代替）
    echo "0" > "$PY_PID_FILE"
  else
    # Linux Python：nohup + disown 确保进程脱离 shell
    cd "$PY_DIR"
    IMG_SIZE="${IMG_SIZE:-336}" nohup "$PYTHON_CMD" inference_service.py >"$PY_LOG" 2>&1 &
    local py_pid=$!
    echo "$py_pid" > "$PY_PID_FILE"
    disown "$py_pid" 2>/dev/null || true
    cd "$ROOT"
    py_started=1
  fi

  if [ "$py_started" = "1" ]; then
    ok  "Python 推理服务已后台启动，日志: server/logs/py.log"
  else
    err "Python 推理服务启动失败，请手动检查"
    return 1
  fi
}

start_go() {
  if pid_alive "$GO_PID_FILE"; then
    warn "Go 后端已在运行 (PID $(cat "$GO_PID_FILE"))，跳过"
    return 0
  fi
  if port_open "$GO_PORT"; then
    warn "端口 $GO_PORT 已被占用，视为 Go 后端已在运行（未写入 PID）"
    return 0
  fi
  if [ -z "$GO_CMD" ]; then err "未找到 go，Go 后端未启动"; return 1; fi

  info "编译并启动 Go 后端 (端口 $GO_PORT)..."
  GO_BIN="$LOG_DIR/bcdd-server"
  # WSL 下若使用 Windows 的 go.exe，需交叉编译为 Linux 二进制才能在 WSL 内运行。
  # 注意：必须用 WSLENV 把 GOOS/GOARCH/CGO_ENABLED 传给 Windows 进程，
  # 且输出路径用相对路径（绝对路径 /mnt/c/... 在 go.exe 中会失效）。
  GO_ENV=""
  if [ "$IS_WSL" = "1" ] && [[ "$GO_CMD" == *.exe ]]; then
    GO_ENV="WSLENV=GOOS:GOARCH:CGO_ENABLED GOOS=linux GOARCH=amd64 CGO_ENABLED=0"
    info "检测到 Windows go.exe + WSL，交叉编译 Linux 二进制..."
  fi
  if ! ( cd "$SERVER" && env $GO_ENV "$GO_CMD" build -o logs/bcdd-server ./cmd ); then
    err "Go 后端编译失败，请查看日志 $GO_LOG"; return 1
  fi
  (
    cd "$SERVER"
    BCDD_ROOT="$ROOT" INFERENCE_HOST="$INFERENCE_HOST" SERVER_PORT="$GO_PORT" \
    DB_DSN="$DB_DSN" \
    LLM_API_KEY="$LLM_API_KEY" LLM_BASE_URL="$LLM_BASE_URL" LLM_MODEL="$LLM_MODEL" \
    nohup "$GO_BIN" >"$GO_LOG" 2>&1 &
    echo $! > "$GO_PID_FILE"
  )
  ok  "Go 后端已后台启动 (PID $(cat "$GO_PID_FILE"))，日志: server/logs/go.log"
}

# ---------- 等待就绪 ----------
# 参数: name, port, pid_file, [host], [max_iterations]
wait_ready() {
  local name=$1 port=$2 pid_file=$3 host="${4:-127.0.0.1}" max="${5:-120}"
  info "等待 $name 就绪 ($host:$port, 超时 ${max}x0.5s=${max}x0.5s)..."
  for i in $(seq 1 "$max"); do
    if port_open "$port" "$host"; then
      ok  "$name 已就绪 (http://$host:$port)"
      return 0
    fi
    # PID=0 表示 Windows 进程（无法通过 PID 判断存活），仅靠端口检测
    local pid=""
    [ -f "$pid_file" ] && pid="$(cat "$pid_file")"
    if [ "$pid" != "0" ] && ! pid_alive "$pid_file"; then
      err "$name 进程已退出，请查看日志 $LOG_DIR"
      return 1
    fi
    # 每 10 秒打印一次等待提示（仅在长时间等待时）
    if [ $((i % 20)) -eq 0 ] && [ "$i" -gt 0 ]; then
      info "  仍在等待 $name ... (${i}x0.5s=${i}s)"
    fi
    sleep 0.5
  done
  err "$name 启动超时（${max}x0.5s），请查看日志 $LOG_DIR"
  return 1
}

# ---------- 快速就绪检查（不长时间阻塞，make dev 启动后立即返回）----------
# 参数: name, port, [host]
wait_ready_quick() {
  local name=$1 port=$2 host="${3:-127.0.0.1}" i timeout=20
  for i in $(seq 1 "$timeout"); do
    if port_open "$port" "$host"; then
      ok  "$name 已就绪 (http://$host:$port)"
      return 0
    fi
    sleep 0.5
  done
  warn "$name 尚未就绪（可能仍在加载，请稍后运行 make dev-status 确认）"
  return 1
}

# ---------- 状态 ----------
print_status() {
  echo ""
  echo "=============================================="
  echo "  BCDD 服务状态"
  echo "=============================================="
  echo "  项目根: $ROOT"
  echo "  Python: $PYTHON_CMD"
  echo "  Go    : $GO_CMD"
  echo "----------------------------------------------"
  # Python
  if pid_alive "$PY_PID_FILE"; then
    ok   "  Python 推理服务 : ● 运行中 (PID $(cat "$PY_PID_FILE"), 端口 $PY_PORT)"
  elif [ -f "$PY_PID_FILE" ] && [ "$(cat "$PY_PID_FILE")" = "0" ] && py_port_open; then
    ok   "  Python 推理服务 : ● 运行中 (Windows 任务计划, 端口 $PY_PORT)"
  elif py_port_open; then
    warn "  Python 推理服务 : ● 运行中 (端口 $PY_PORT, 非本脚本启动)"
  else
    err  "  Python 推理服务 : ○ 未运行"
  fi
  # Go
  if pid_alive "$GO_PID_FILE"; then
    ok   "  Go 后端          : ● 运行中 (PID $(cat "$GO_PID_FILE"), 端口 $GO_PORT)"
  elif port_open "$GO_PORT"; then
    warn "  Go 后端          : ● 运行中 (端口 $GO_PORT, 非本脚本启动)"
  else
    err  "  Go 后端          : ○ 未运行"
  fi
  echo "----------------------------------------------"
  echo "  日志: $LOG_DIR"
  echo "=============================================="
}

# ---------- 停止 ----------
stop_all() {
  for pair in "$PY_PID_FILE:Python 推理服务" "$GO_PID_FILE:Go 后端"; do
    local pf="${pair%%:*}" name="${pair##*:}"
    if [ -f "$pf" ]; then
      local pid
      pid="$(cat "$pf")"
      if [ "$pid" = "0" ]; then
        # Windows 进程（通过任务计划/端口启动），先停掉计划任务再按端口终止
        info "停止 $name (Windows 进程，通过端口 $PY_PORT 查找)..."
        # 停止并删除 BCDD_Python 计划任务（若存在）
        if [ -n "$POWERSHELL_EXE" ]; then
          "$POWERSHELL_EXE" -NoProfile -Command \
            "Stop-ScheduledTask -TaskName 'BCDD_Python' -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName 'BCDD_Python' -Confirm:\$false -ErrorAction SilentlyContinue" \
            >/dev/null 2>&1 || true
        fi
        # 优先用 PowerShell 按端口查找并终止（最可靠）
        if [ -n "$POWERSHELL_EXE" ]; then
          "$POWERSHELL_EXE" -NoProfile -Command \
            "Get-NetTCPConnection -LocalPort $PY_PORT -ErrorAction SilentlyContinue | Select-Object -ExpandProperty OwningProcess -Unique | ForEach-Object { Stop-Process -Id \$_ -Force -ErrorAction SilentlyContinue }" \
            >/dev/null 2>&1 || true
        fi
        # 后备用 taskkill 按进程名终止
        [ -n "$TASKKILL_EXE" ] && "$TASKKILL_EXE" /F /IM pythonw.exe 2>/dev/null || "$TASKKILL_EXE" /F /IM python.exe 2>/dev/null || true
        ok  "$name 已停止"
      elif kill -0 "$pid" 2>/dev/null; then
        info "停止 $name (PID $pid)..."
        kill "$pid" 2>/dev/null || true
        # 给点时间优雅退出，再强制
        for _ in 1 2 3; do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
        kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null || true
        ok  "$name 已停止"
      else
        warn "$name 进程不存在，清理 PID 文件"
      fi
      rm -f "$pf"
    else
      warn "$name 无 PID 文件，跳过"
    fi
  done
  # 若端口仍占用且是本脚本未记录的服务，提示
  if py_port_open; then warn "端口 $PY_PORT 仍被占用（可能由其它进程启动）"; fi
  if port_open "$GO_PORT"; then warn "端口 $GO_PORT 仍被占用（可能由其它进程启动）"; fi
}

# ---------- Windows 防火墙规则（确保 WSL 能访问 Windows Python 服务端口）----------
# 注意：New-NetFirewallRule 需要管理员权限，可能弹 UAC 或卡住终端。
# 因此这里改为【完全后台、非阻塞】执行，成败都不影响启动流程。
ensure_firewall_rule_async() {
  if [ "$IS_WSL" != "1" ]; then return; fi
  if [ -z "$POWERSHELL_EXE" ]; then return; fi
  info "后台尝试添加防火墙规则（允许 WSL 访问端口 $PY_PORT，不影响启动）..."
  (
    "$POWERSHELL_EXE" -NoProfile -Command \
      "if (-not (Get-NetFirewallRule -DisplayName 'BCDD Python Inference' -ErrorAction SilentlyContinue)) { New-NetFirewallRule -DisplayName 'BCDD Python Inference' -Direction Inbound -Protocol TCP -LocalPort $PY_PORT -Action Allow -Profile Any -ErrorAction SilentlyContinue }" \
      >/dev/null 2>&1
  ) &
  # 不等待，立即返回
  disown $! 2>/dev/null || true
}

# 为兼容现有调用，保留原名（内部调用异步版本）
ensure_firewall_rule() {
  ensure_firewall_rule_async
}

# ---------- 主流程 ----------
case "${1:-start}" in
  start)
    print_status
    # 非阻塞：后台尝试添加防火墙规则，不拖慢/不阻塞启动流程
    ensure_firewall_rule_async
    start_python || true
    start_go || true
    echo ""
    info "服务已进入后台启动流程，正在做快速就绪探测（约 10-15 秒后返回）..."
    # 快速就绪检查（不长时间阻塞 CLI）
    wait_ready_quick "Go 后端" "$GO_PORT" "127.0.0.1"
    wait_ready_quick "Python 推理服务" "$PY_PORT" "$INFERENCE_HOST"
    echo ""
    echo "──────────────────────────────────────────────"
    echo "  服务已在后台运行，当前终端已可继续使用。"
    echo "  查看详细状态: make dev-status"
    echo "  查看实时日志: make dev-logs"
    echo "  停止所有服务: make dev-stop"
    echo "  ────────────────────────────────────────"
    echo "  提示：Python 首次加载模型（CLIP ~900MB）"
    echo "  约需 1-3 分钟。若上方显示『Python 尚未就绪』，"
    echo "  请稍后运行 make dev-status 或 make dev-logs 确认。"
    echo "──────────────────────────────────────────────"
    ;;
  stop)
    stop_all
    ;;
  status)
    print_status
    ;;
  *)
    echo "用法: $0 {start|stop|status}"
    exit 1
    ;;
esac