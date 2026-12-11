# 多阶段构建：前端 Vite 构建 → Go 静态编译 → 最小运行镜像
#
# web/embed.go 通过 //go:embed all:dist 嵌入前端产物，而 web/dist 不入库
# （见 .gitignore），因此必须在镜像构建内先完成前端构建，否则 go build 报错：
#   web/embed.go:9:12: pattern all:dist: no matching files found

# ---- 前端构建阶段 ----
# 固定跑在构建机原生平台（amd64），避免多架构构建时前端在 QEMU 模拟下重复执行
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web

# 国内网络加速（按需删除）
ENV NPM_CONFIG_REGISTRY=https://registry.npmmirror.com

# 先只拷贝依赖清单，利用层缓存避免改代码就重装依赖
COPY web/package.json web/pnpm-lock.yaml ./
RUN corepack enable && corepack prepare pnpm@10.11.0 --activate \
    && pnpm install --frozen-lockfile

COPY web/ ./
RUN pnpm run build

# ---- Go 构建阶段 ----
# 同样跑在原生平台，用 TARGETOS/TARGETARCH 交叉编译目标二进制
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder

ARG VERSION=1.1.5
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src

# 国内网络加速（按需删除）
ENV GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# 覆盖为前端阶段刚构建出的产物，满足 go:embed 要求
COPY --from=web /src/web/dist ./web/dist

RUN GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/global-ai-memory ./cmd/server

# ---- 运行阶段 ----
FROM alpine:3.20

ARG VERSION=1.1.5
LABEL org.opencontainers.image.title="global-ai-memory" \
      org.opencontainers.image.description="NAS 共享全局 AI 记忆服务：多 PC、多 AI 客户端跨设备共享一份长期记忆" \
      org.opencontainers.image.version="${VERSION}"

RUN apk add --no-cache tzdata ca-certificates su-exec \
    && addgroup -S gam && adduser -S gam -G gam

WORKDIR /app
COPY --from=builder /out/global-ai-memory /app/global-ai-memory

# 默认配置模板放在独立目录，避免被 /app/configs 的挂载卷遮蔽
COPY configs/config.example.yaml /app/defaults/config.example.yaml
COPY configs/tokens.example.json /app/defaults/tokens.example.json

COPY deploy/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh \
    && mkdir -p /app/configs /app/data /app/logs \
    && chown -R gam:gam /app

EXPOSE 8900
VOLUME ["/app/configs", "/app/data", "/app/logs"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8900/api/v1/health || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
