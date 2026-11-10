#!/usr/bin/env bash
# ============================================================
# BCDD Go 后端前台启动脚本（供 Windows 任务计划 BCDD_Go 托管）。
# 与 dev.sh 的区别：不用 nohup 分离，而是 exec 前台运行——由任务计划的
# wsl.exe 常驻托底 WSL 实例，避免 Shell 会话结束后进程被回收。
# 环境变量构造与 dev.sh start_go 保持一致：
#   BCDD_ROOT / SERVER_PORT / INFERENCE_HOST / DB_DSN / LLM_*
# ============================================================
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
ROOT="$(pwd)"

# 已在运行则直接退出（幂等）
if (echo >/dev/tcp/127.0.0.1/8080) >/dev/null 2>&1; then
  echo "[BCDD_Go] 端口 8080 已被占用，视为后端已在运行"
  exit 0
fi

# LLM 配置（优先级：data/llm.env > 默认值）
LLM_API_KEY=""
LLM_BASE_URL="https://api.deepseek.com"
LLM_MODEL="deepseek-v4-flash"
if [ -f "$ROOT/data/llm.env" ]; then
  # shellcheck disable=SC1091
  . "$ROOT/data/llm.env"
fi

# 推理服务地址：镜像网络模式用 127.0.0.1，NAT 模式用 Windows 宿主网关
INFERENCE_HOST="127.0.0.1"
NET_MODE="$(wslinfo --networking-mode 2>/dev/null || echo nat)"
if [ "$NET_MODE" != "mirrored" ]; then
  GW="$(ip route show default 2>/dev/null | awk '{print $3}' | head -1)"
  [ -n "$GW" ] && INFERENCE_HOST="$GW"
fi

# MySQL DSN：读 data/mysql_config.json（系统设置页保存的凭据），否则默认 root/空
MYSQL_HOST="127.0.0.1"; MYSQL_PORT="3306"; MYSQL_USER="root"; MYSQL_PASS=""; MYSQL_DB="bcdd"
if [ -f "$ROOT/data/mysql_config.json" ]; then
  MYSQL_HOST="$(python3 -c "import json;print(json.load(open('$ROOT/data/mysql_config.json')).get('host',''))" 2>/dev/null || echo "")"
  MYSQL_PORT="$(python3 -c "import json;print(json.load(open('$ROOT/data/mysql_config.json')).get('port','3306'))" 2>/dev/null || echo 3306)"
  MYSQL_USER="$(python3 -c "import json;print(json.load(open('$ROOT/data/mysql_config.json')).get('user','root'))" 2>/dev/null || echo root)"
  MYSQL_PASS="$(python3 -c "import json;print(json.load(open('$ROOT/data/mysql_config.json')).get('password',''))" 2>/dev/null || echo "")"
  MYSQL_DB="$(python3 -c "import json;print(json.load(open('$ROOT/data/mysql_config.json')).get('dbname','bcdd'))" 2>/dev/null || echo bcdd)"
fi
[ -z "$MYSQL_HOST" ] || [ "$MYSQL_HOST" = "127.0.0.1" ] || [ "$MYSQL_HOST" = "localhost" ] && MYSQL_HOST="$INFERENCE_HOST"
DB_DSN="${MYSQL_USER}:${MYSQL_PASS}@tcp(${MYSQL_HOST}:${MYSQL_PORT})/${MYSQL_DB}?charset=utf8mb4&parseTime=True&loc=Local&timeout=5s"

echo "[BCDD_Go] 前台启动 Go 后端 (8080, 推理服务 $INFERENCE_HOST:5000)..."
cd "$ROOT/server"
exec env BCDD_ROOT="$ROOT" SERVER_PORT="8080" INFERENCE_HOST="$INFERENCE_HOST" \
  DB_DSN="$DB_DSN" \
  LLM_API_KEY="${LLM_API_KEY:-}" LLM_BASE_URL="$LLM_BASE_URL" LLM_MODEL="$LLM_MODEL" \
  ./logs/bcdd-server >> logs/go.log 2>&1
