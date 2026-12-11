# global-ai-memory

NAS 共享全局记忆服务：多 PC、多 AI 客户端（CodeBuddy / WorkBuddy / 任意 MCP 客户端）跨设备共享一份长期记忆。

**完全内存 + 磁盘持久化**：读请求 100% 命中内存（P99 < 10ms），写请求 WAL 先行 + 周期快照，崩溃/断电不丢已确认写入。

## 核心特性

- **内存引擎**：全量记忆驻留内存，倒排索引检索（CJK 单字+bigram 分词），零外部依赖（不需要数据库/向量库/Ollama）
- **持久化安全**：WAL（JSONL + CRC32）→ fsync 策略可配（`always` 零丢失 / `interval` 高吞吐）+ Snapshot 原子写（tmp → fsync → rename）；torn write 自动停在前缀一致点
- **双协议接入**：
  - REST `/api/v1/*`（gin）
  - MCP Streamable HTTP `/mcp`（官方 go-sdk v1.8，同时服务 2026-07-28 无会话与 2025-11-25 会话协议）
- **认证与隔离**：Bearer token → user 命名空间，用户间记忆严格隔离；管理员（`auth.admin_user`，默认 `admin`）可全局视图
- **记忆模型**：semantic（事实/偏好）/ episodic（事件/进展）/ procedural（操作模式）三类型 + importance 评分 + 时间衰减 + Top-K 检索

## 快速开始

### 本地运行

```bash
cp configs/config.example.yaml configs/config.yaml
cp configs/tokens.example.json configs/tokens.json
# 修改 tokens.json：{"<你的token>": "<用户名>", "<管理token>": "<admin_user>"}
go build -o gam ./cmd/server
./gam -config configs/config.yaml
```

管理员用户名由 `config.yaml` 的 `auth.admin_user` 决定（默认 `admin`），
把 `tokens.json` 里某个 token 映射成该用户名即可获得全局视图与运维权限：

```yaml
auth:
  enabled: true
  tokens_file: "./configs/tokens.json"
  admin_user: "edwin"   # 该用户名的 token 拥有 admin 特权
```

### NAS 部署（一键二进制部署，主方式）

在本地 Windows cmd 执行（需本地 Go + ssh 免密登录 NAS）：

```bat
deploy\deploy-nas.bat
```

流程：本地交叉编译 linux/amd64 → tar/ssh 管道上传二进制+tokens+部署脚本到 NAS `/volume2/docker/global-ai-memory` → NAS 端 `deploy-on-nas.sh`（首次自动生成 config.yaml/docker-compose.yml；每次备份旧二进制 → Dockerfile.min 最小镜像 → 重建容器 → 健康检查）。以后更新只需再跑一次这个 bat。

- NAS 端数据在 `/volume2/docker/global-ai-memory/data/`，备份该目录即备份全部记忆
- 服务地址：`http://192.168.168.2:8900`

### NAS 部署（Docker Compose，克隆即跑）

镜像由 GitHub Actions 自动构建并推送到 GHCR（多架构 amd64 / arm64），
部署端只需拉取，无需本地 Go / Node 环境：

```bash
git clone https://github.com/woeoio/global-ai-memory.git
cd global-ai-memory
docker compose up -d
```

如需本地源码构建，注释 `docker-compose.yml` 中的 `image` 并放开 `build` 段，然后：

```bash
docker compose up -d --build
```

首次启动会自动生成 `configs/config.yaml` 与随机 token，并打印到日志：

```bash
docker compose logs global-ai-memory | grep -A6 "已生成访问 token"
# 或
docker compose exec global-ai-memory cat /app/configs/tokens.json
```

- 数据目录 `./data`（WAL + snapshot），备份该目录即备份全部记忆
- `./configs` 持久化配置与 token，容器重建后客户端无需重新配置
- 服务地址：`http://<NAS_IP>:8900`，Dashboard 在 `/dashboard`

### 客户端接入（每台 PC）

**WorkBuddy**（`~/.workbuddy/mcp.json`）：

```json
{
  "mcpServers": {
    "global-memory": {
      "type": "http",
      "url": "http://NAS_IP:8900/mcp",
      "headers": { "Authorization": "Bearer <你的token>" }
    }
  }
}
```

**CodeBuddy / Cursor 等**：同样指向 `http://NAS_IP:8900/mcp`，加 `Authorization: Bearer <token>` 请求头。

**REST 调用**：

```bash
# 保存
curl -X POST http://NAS_IP:8900/api/v1/memories \
  -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -d '{"content":"项目部署在 NAS Docker","type":"semantic","tags":["deploy"],"importance":0.8}'

# 检索
curl -X POST http://NAS_IP:8900/api/v1/search \
  -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -d '{"query":"部署"}'
```

## 可视化后台（Dashboard）

浏览器打开 `http://<服务地址>:8900/dashboard`，**免登录**，仅建议可信内网使用（`dashboard.enabled: false` 可关闭）。

- **记忆星图**：首页以力导向图（ECharts）渲染全部记忆——记忆为神经元节点（大小=重要性，颜色=类型），`#标签` 为突触枢纽，共享标签的记忆自然聚簇；支持缩放拖拽、关键词过滤、点击节点看全文
- **记忆管理**：增删改查、按内容/类型/用户/标签筛选、前端分页、重要性进度条、手动落盘快照
- 技术栈：Vue 3 + Vite + ECharts，构建产物 `web/dist` 经 `go:embed` 嵌入二进制（单文件部署不变）；修改前端后 `cd web && pnpm install && pnpm build` 再重新编译（包管理器用 pnpm，勿用 npm）

## MCP 工具

| 工具 | 说明 |
|---|---|
| `memory_save` | 保存记忆（content / type / scope / tags / importance / source） |
| `memory_search` | 混合评分检索 Top-K（相关性 + 重要性 + 新近度） |
| `memory_get` / `memory_delete` | 按 ID 读取 / 删除 |
| `memory_list` | 按类型列出 |
| `memory_stats` | 统计 |

## 架构与设计

详见 [docs/design.md](docs/design.md)：WAL+Snapshot 崩溃安全、fsync 策略权衡、compact 幂等恢复、命名空间隔离等。

```
读路径：RLock → 内存 map/倒排 → 返回（零磁盘 IO）
写路径：WAL append → fsync(策略) → 更新内存 → 应答
恢复：  snapshot → wal.log.old(残留) → wal.log → 幂等重放
```

## 开发

```bash
go test ./...      # 单元 + 集成测试（含崩溃恢复/torn write/隔离）
go vet ./...
```

## 安全提示

- tokens.json 中的 token 请自行生成（如 `openssl rand -hex 16`），妥善保管
- 服务仅建议部署在可信内网；若需公网访问请套 Tailscale/WireGuard 或反向代理 + TLS
- `auth.enabled: false` 为单用户宽松模式，仅限完全可信网络
