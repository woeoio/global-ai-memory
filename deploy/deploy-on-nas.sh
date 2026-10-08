#!/usr/bin/env bash
# deploy-on-nas.sh - global-ai-memory NAS 端部署脚本（由本地 deploy/deploy-nas.bat 触发）
# 前提: 当前目录已存在 global-ai-memory_linux_amd64 与 tokens.json（随 tar 一起上传）
# 流程: 备份旧二进制 -> 首次初始化 config/compose -> 构建最小镜像 -> 重建容器 -> 健康检查
#
# 环境变量可覆盖:
#   IMG   镜像标签 (默认 global-ai-memory:latest)
set -euo pipefail
cd "$(dirname "$0")"

DOCKER="sudo env PATH=/usr/local/bin:/usr/bin:/bin docker"
COMPOSE="sudo env PATH=/usr/local/bin:/usr/bin:/bin docker-compose"
BINARY="global-ai-memory_linux_amd64"
IMG="${IMG:-global-ai-memory:latest}"

echo "=== global-ai-memory NAS 部署 ==="
echo "  目录: $(pwd)"
echo "  镜像: $IMG"

# ---------- Step 1: 校验二进制 + 备份旧版本 ----------
if [ ! -f "$BINARY" ]; then
    echo "错误: 未找到 $BINARY，请先在本地执行 deploy/deploy-nas.bat 上传" >&2
    exit 1
fi
if [ -f ./server ]; then
    BAK="server.bak.$(date +%Y%m%d%H%M%S)"
    cp ./server "$BAK"
    echo "[1/5] 旧二进制已备份为 $BAK"
else
    echo "[1/5] 首次部署，无旧二进制"
fi
cp -f "$BINARY" ./server
chmod +x ./server

# ---------- Step 2: 数据目录 + 首次生成 config.yaml ----------
mkdir -p data logs
if [ ! -f config.yaml ]; then
cat > config.yaml << 'EOF'
server:
  addr: "0.0.0.0:8900"
  data_dir: "/app/data"
auth:
  enabled: true
  tokens_file: "/app/configs/tokens.json"
persistence:
  fsync: "always"
log:
  dir: "/app/logs"
  level: "info"
EOF
    echo "[2/5] 已生成 config.yaml"
else
    echo "[2/5] config.yaml 已存在，保留现网配置"
fi

# ---------- Step 3: 首次生成 docker-compose.yml ----------
if [ ! -f docker-compose.yml ]; then
cat > docker-compose.yml << 'EOF'
services:
  global-ai-memory:
    image: global-ai-memory:latest
    container_name: global-ai-memory
    ports:
      - "8900:8900"
    volumes:
      - ./data:/app/data
      - ./logs:/app/logs
      - ./config.yaml:/app/configs/config.yaml:ro
      - ./tokens.json:/app/configs/tokens.json:ro
    restart: unless-stopped
EOF
    echo "[3/5] 已生成 docker-compose.yml"
else
    echo "[3/5] docker-compose.yml 已存在，保留"
fi

# ---------- Step 4: 最小镜像 + 重建容器 ----------
cat > Dockerfile.min << 'EOF'
FROM alpine:latest
WORKDIR /app
RUN apk --no-cache add ca-certificates tzdata
ENV TZ=Asia/Shanghai
COPY server .
RUN mkdir -p /app/data /app/logs /app/configs
EXPOSE 8900
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s \
    CMD wget -qO- http://127.0.0.1:8900/api/v1/health || exit 1
ENTRYPOINT ["/app/server", "-config", "/app/configs/config.yaml"]
EOF
echo "[4/5] 构建镜像并重建容器 ..."
$DOCKER build -f Dockerfile.min -t "$IMG" .
$COMPOSE up -d --force-recreate

# ---------- Step 5: 等待健康检查 + 验证 API ----------
echo "[5/5] 等待容器健康并验证 API ..."
STATUS="starting"
for i in $(seq 1 12); do
    sleep 5
    STATUS=$($DOCKER inspect --format '{{.State.Health.Status}}' global-ai-memory 2>/dev/null || echo starting)
    echo "      第 ${i} 次检查: $STATUS"
    [ "$STATUS" = "healthy" ] && break
done

HTTP=$(export http_proxy='' https_proxy=''; curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8900/api/v1/health)
echo ""
if [ "$STATUS" = "healthy" ] && [ "$HTTP" = "200" ]; then
    echo "=== 部署成功 ==="
    echo "  容器: healthy"
    echo "  API:  http://192.168.168.2:8900 (HTTP $HTTP)"
else
    echo "=== 部署异常 (容器: $STATUS, API: $HTTP) ==="
    echo "  查日志: sudo docker logs global-ai-memory --tail 50"
    exit 1
fi
