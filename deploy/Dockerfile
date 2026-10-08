# 多阶段构建：静态编译 → 最小运行镜像
FROM golang:1.25-alpine AS builder

ARG VERSION=1.0.0
WORKDIR /src

# 国内网络加速（按需删除）
ENV GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 GOOS=linux

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/global-ai-memory ./cmd/server

# ---- 运行阶段 ----
FROM alpine:3.20

RUN apk add --no-cache tzdata ca-certificates \
    && addgroup -S gam && adduser -S gam -G gam

WORKDIR /app
COPY --from=builder /out/global-ai-memory /app/global-ai-memory
COPY configs/config.example.yaml /app/configs/config.yaml
COPY configs/tokens.example.json /app/configs/tokens.json

RUN mkdir -p /app/data /app/logs && chown -R gam:gam /app
USER gam

EXPOSE 8900
VOLUME ["/app/data", "/app/logs"]

HEALTHCHECK --interval=30s --timeout=3s \
    CMD wget -qO- http://127.0.0.1:8900/api/v1/health || exit 1

ENTRYPOINT ["/app/global-ai-memory", "-config", "/app/configs/config.yaml"]
