#!/bin/sh
# 容器入口：
#   1. 首次启动自动生成 config.yaml / tokens.json（挂载卷为空时）
#   2. 按 PUID/PGID 修正卷属主后降权运行
#
# 为什么需要第 1 步：服务启动时必须能读到 config.yaml 与 tokens.json，否则直接 exit(1)；
# 两者含 token，不适合入库，故由入口在首次启动时生成。
#
# 为什么需要第 2 步：bind mount 的宿主机目录属主通常是宿主机用户，
# 若容器内以固定 UID 运行则无法写入，会导致引擎初始化失败并反复重启。
# 因此通过 PUID/PGID 对齐宿主机用户，既保证容器可写，也保证宿主机仍能管理这些文件。

set -e

CONFIG_DIR="${CONFIG_DIR:-/app/configs}"
DATA_DIR="${DATA_DIR:-/app/data}"
LOG_DIR="${LOG_DIR:-/app/logs}"
TOKENS_FILE="$CONFIG_DIR/tokens.json"
PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
# 拥有全局视图与运维权限的用户名（对应 config.yaml 的 auth.admin_user）
ADMIN_USER="${ADMIN_USER:-admin}"

mkdir -p "$CONFIG_DIR" "$DATA_DIR" "$LOG_DIR"

# 1) 配置文件缺失时用镜像内默认模板补齐
if [ ! -f "$CONFIG_DIR/config.yaml" ]; then
    cp /app/defaults/config.example.yaml "$CONFIG_DIR/config.yaml"
    if [ "$ADMIN_USER" != "admin" ]; then
        sed -i "s|^\(  admin_user:\).*\$|\1 \"$ADMIN_USER\"|" "$CONFIG_DIR/config.yaml"
    fi
    echo "[init] 已生成 config.yaml"
fi

# 2) token 缺失或仍是占位符时随机生成，保证每次部署都有可用的强 token
if [ ! -f "$TOKENS_FILE" ] || grep -q "CHANGE_ME" "$TOKENS_FILE" 2>/dev/null; then
    TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
    printf '{\n  "%s": "%s"\n}\n' "$TOKEN" "$ADMIN_USER" > "$TOKENS_FILE"
    chmod 600 "$TOKENS_FILE"
    echo "================================================================"
    echo "[init] 已生成访问 token（user=$ADMIN_USER）:"
    echo ""
    echo "    $TOKEN"
    echo ""
    echo "  客户端 MCP 配置的 Authorization 头使用: Bearer $TOKEN"
    echo "  再次查看: docker compose exec global-ai-memory cat $TOKENS_FILE"
    echo "================================================================"
fi

# 3) 以 root 启动时，按 PUID/PGID 对齐属主后降权；否则直接运行
if [ "$(id -u)" = "0" ]; then
    chown -R "$PUID:$PGID" "$CONFIG_DIR" "$DATA_DIR" "$LOG_DIR" 2>/dev/null || true
    exec su-exec "$PUID:$PGID" /app/global-ai-memory -config "$CONFIG_DIR/config.yaml"
fi

exec /app/global-ai-memory -config "$CONFIG_DIR/config.yaml"
