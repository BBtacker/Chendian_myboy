# ============================================================
# BCDD 服务统一管理（WSL 下运行）
#
#   make dev         启动 Python 推理服务 + Go 后端（后台常驻）
#   make dev-stop    停止所有服务
#   make dev-status  查看服务启动状态
#   make dev-logs    跟踪查看最新日志
#
# 依赖: bash。在 WSL / Git Bash 下执行。
# ============================================================

SHELL := bash
.SHELLFLAGS := -c

.PHONY: dev dev-stop dev-status dev-logs

# 启动两个服务并显示各自启动状态
dev:
	@bash scripts/dev.sh start

# 停止所有 Go / Python 服务
dev-stop:
	@bash scripts/dev.sh stop

# 查看各服务是否启动成功
dev-status:
	@bash scripts/dev.sh status

# 跟踪查看日志（Ctrl+C 退出）
dev-logs:
	@bash -c 'tail -f server/logs/py.log server/logs/go.log'