# Global AI Memory — NAS 共享全局记忆服务设计方案

> 版本：v1.0（2026-10-07）
> 定位：部署在 NAS Docker 上的**多客户端共享记忆中心**，供不同 PC 上的 CodeBuddy / WorkBuddy / 其他 MCP 客户端跨设备读写。
> 技术路线：Go 自研，**完全内存运行 + 磁盘持久化**（WAL + Snapshot），追求读性能与数据安全。

---

## 1. 目标与约束

| 项 | 内容 |
|---|---|
| 核心目标 | 多 PC、多 AI 客户端共享一份持久化记忆；读写均走网络服务，不做文件同步 |
| 性能要求 | 读请求 100% 命中内存（无磁盘 IO）；目标 P99 < 10ms（内网） |
| 安全要求 | 崩溃/断电不丢已确认写入（可配置每写 fsync）；认证与命名空间隔离 |
| 部署约束 | NAS Docker 单容器、单二进制、低资源占用（内存即数据规模，万条记忆 ≈ 数 MB） |
| 客户端 | 任何支持 MCP（Streamable HTTP）或 REST 的客户端，零改造接入 |

## 2. 架构总览

```
PC1 CodeBuddy ─┐                        ┌──────────────────────────────┐
PC2 WorkBuddy ─┼─ MCP /mcp (Streamable) │  global-ai-memory (Go)       │
其他 MCP 客户端 ─┤                        │  ┌────────────────────────┐  │
               │ REST /api/v1/*         │  │ 内存引擎（权威状态）     │  │
               ▼                        │  │ map[id]Memory + 倒排索引 │  │
        Bearer Token → user_id          │  └───────┬────────────────┘  │
                                        │          │ 写路径             │
                                        │  ┌───────▼────────────────┐  │
                                        │  │ WAL (JSONL + CRC32)    │  │
                                        │  │ Snapshot (原子写)       │  │
                                        │  │ data/ 目录（容器卷）    │  │
                                        │  └────────────────────────┘  │
                                        └──────────────────────────────┘
```

设计原则（源自业界最佳实践）：

1. **读路径只碰内存**：启动时从 Snapshot + WAL 重放恢复全量状态，之后所有读操作 = 一次 RLock + map/索引查找，零磁盘 IO。
2. **写路径 WAL 先行**：`WAL append → fsync（策略可配）→ 更新内存 → 应答客户端`。崩溃后最多丢失 fsync 间隔内的写入（默认 1s），`always` 模式零丢失。
3. **Snapshot 原子替换**：`snapshot.json.tmp → fsync → rename`，任何时刻磁盘上的 snapshot 文件都是完整可用的，不存在半写状态。
4. **WAL 重放幂等**：upsert/delete 均按 ID 幂等，compact 中途崩溃导致的 snapshot+WAL 重叠重放无副作用。
5. **DB 只属于服务进程**：数据目录挂载给容器，客户端永远只走 HTTP——规避 SQLite-on-NFS 的文件锁损坏问题（这也是中心化服务优于文件同步的根本原因）。

## 3. 数据模型

```go
type Memory struct {
    ID          string    // ULID，按时间有序，可作主键
    Content     string    // 记忆正文
    Type        string    // semantic（事实/偏好）| episodic（事件/进展）| procedural（操作模式）
    Scope       string    // "global" | "project:<name>" | "agent:<name>"，命名空间
    UserID      string    // 归属用户（由 token 推导，防伪造）
    Tags        []string  // 标签，参与检索
    Importance  float64   // 0.0~1.0 重要性，写入时给定，参与排序与衰减
    Source      string    // 来源溯源：客户端名/会话 id（provenance）
    CreatedAt   time.Time
    UpdatedAt   time.Time
    AccessAt    time.Time // 最近一次被检索命中
    AccessCount int
}
```

设计要点（对照记忆系统最佳实践）：

- **三类型分区**：semantic/episodic/procedural 分开存储与过滤，避免"稳定事实"被"流水日志"淹没（Pitfall: mixing memory types）。
- **Importance 评分**：检索排序融合 `文本相关性 + 重要性 + 时间新近度`，避免纯 recency 偏置。
- **Provenance**：每条记忆记录来源，便于诊断污染。
- **遗忘策略**：检索时对长期未命中的记忆做重要性衰减（软遗忘），不物理删除；预留 TTL 字段扩展。
- **Top-K 检索**：默认返回 10 条、上限 50，绝不全量注入。

## 4. 持久化设计（性能 × 安全的核心）

### 4.1 文件布局

```
data/
├── snapshot.json      # 全量状态快照（原子写）
├── snapshot.json.tmp  # 写入中的临时文件（崩溃时被忽略）
├── wal.log            # 增量写日志（JSONL，每行含 CRC32）
└── wal.log.old        # compact 切换中的旧 WAL（恢复后自动清理）
```

### 4.2 WAL 记录格式

```json
{"op":"upsert","crc":2913012312,"mem":{...Memory 全字段...}}
{"op":"delete","crc":842110932,"id":"01J..." }
```

- 每行 `\n` 结尾；`crc` 覆盖该行除 crc 字段外的规范化 JSON。
- 重放规则：逐行读取 → 解析 + CRC 校验；**尾部不完整/损坏行静默丢弃**（torn write），中间损坏则停止重放并告警——即"停在前缀一致点"。

### 4.3 写路径（单写者顺序保证）

```
Engine.mu.Lock
  → WAL 编码追加（bufio buffer）
  → 按 fsync 策略刷盘（always: 每条 flush+fsync / interval: 后台 ticker）
  → 更新内存 map + 倒排索引
Engine.mu.Unlock → 应答客户端
```

### 4.4 Snapshot / Compact 触发

| 触发条件 | 说明 |
|---|---|
| WAL 累计 ≥ `snapshot_wal_count`（默认 5000） | 自动 |
| 距上次 ≥ `snapshot_interval_min`（默认 30min）且有新写入 | 自动 |
| SIGTERM 优雅停机 | 必做（最终 snapshot + fsync） |
| `POST /api/v1/snapshot`（admin） | 手动 |

Compact 流程：序列化全量 → 写 `snapshot.json.tmp` → fsync → `rename` 为 `snapshot.json` → 关闭旧 WAL → `rename wal.log → wal.log.old` → 新建空 `wal.log` → 删除 `.old`。

> Windows 兼容注意：不能对打开中的文件做 truncate，因此 compact 采用 **close + rename + 新建**，不做原地截断。

### 4.5 fsync 策略权衡

| 策略 | 语义 | 性能 | 适用 |
|---|---|---|---|
| `always` | 每条写 flush+fsync 后才更新内存 | ~1-5ms/写 | 记忆写入低频，**推荐默认** |
| `interval` | 后台每 1s fsync | ~µs/写 | 写入频繁场景，最多丢 1s |

记忆服务的写入频率天然较低（每天几十~几百条），默认 `always` 几乎无感，安全最大化。

### 4.6 恢复流程

```
启动 → 读 snapshot.json（若存在 tmp 则忽略）→ 逐条加载内存
     → 重放 wal.log（CRC 校验，尾损截断）
     → 校验 wal.log.old 存在则说明上次 compact 未完成：先重放 .old 再重放 wal.log（幂等）
     → 就绪
```

## 5. 检索设计

v1 采用**内存混合评分检索**（零外部依赖：不需要嵌入模型/Ollama，NAS 低配可跑），预留 Embedder 接口后续升级向量检索。

```
tokenize: CJK 单字 + 相邻 bigram；Latin 按词
score = 0.60 × textScore   // TF 匹配（content + tags 加权）
      + 0.25 × importance  // 重要性
      + 0.15 × recency     // 时间衰减 exp(-Δt/τ)，τ=30 天
过滤: user_id（强制） + type / scope / tags（可选）
排序: score DESC → 取 Top-K → 更新 AccessAt/AccessCount（异步批量写回 WAL，避免读放大）
```

Embedder 接口（v2 路线）：`type Embedder interface { Embed(text string) ([]float32, error) }`，实现顺序：内存余弦相似 → Ollama nomic-embed-text。

## 6. API 设计

### 6.1 REST（前缀 `/api/v1`，除 health 外均需 Bearer Token）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | /memories | 写入 {content, type, scope, tags, importance, source} |
| GET | /memories/:id | 读取单条 |
| GET | /memories?type=&tag=&limit=&offset= | 列表过滤 |
| DELETE | /memories/:id | 删除 |
| POST | /search | 检索 {query, type?, tags?, scope?, limit?} |
| GET | /stats | 统计（总量/按类型/内存占用/WAL 状态） |
| POST | /snapshot | 手动触发 compact（admin） |
| GET | /health | 健康检查（免认证） |

### 6.2 MCP（`/mcp`，Streamable HTTP，官方 go-sdk）

工具集（面向 AI agent 的动词化命名）：

| 工具 | 入参 | 说明 |
|---|---|---|
| `memory_save` | content, type?, scope?, tags?, importance?, source? | 保存记忆 |
| `memory_search` | query, limit?, type?, tags? | 语义检索 Top-K |
| `memory_get` | id | 读取单条 |
| `memory_delete` | id | 删除 |
| `memory_list` | type?, limit? | 按类型列出 |
| `memory_stats` | — | 全局统计 |

MCP 传输层同样走 Bearer Token 认证中间件，user_id 由 token 推导并注入工具上下文。

### 6.3 认证与隔离

```
tokens.json: { "tok_woei_9f3a...": "woei", "tok_nasadmin_...": "admin" }
Authorization: Bearer <token> → user_id
```

- 普通用户：只能检索/读写 `UserID == 自己` 的记忆 + 标记为共享的记忆（scope=global 且 user 写入时可选 shared）
- admin：可查全部、手动 snapshot
- `auth.enabled=false`：单用户默认模式（`default`），仅建议纯内网使用，启动时打印醒目警告

## 7. 项目结构

```
global-ai-memory/
├── cmd/server/main.go          # 入口：装配 config/logger/engine/api
├── internal/
│   ├── config/                 # YAML 配置加载
│   ├── logger/                 # 按日期文件 + stdout 双写日志
│   ├── model/                  # Memory 结构、校验、ULID
│   ├── engine/                 # 内存引擎（权威状态）+ 检索
│   │   ├── engine.go           # CRUD、索引、生命周期
│   │   ├── wal.go              # WAL 读写、CRC、fsync 策略
│   │   ├── snapshot.go         # 原子快照、compact、恢复
│   │   └── search.go           # 分词、混合评分、Top-K
│   ├── auth/                   # token→user 加载与中间件
│   └── api/
│       ├── rest.go             # gin REST 路由
│       └── mcp.go              # MCP server（go-sdk Streamable HTTP）
├── configs/config.example.yaml
├── configs/tokens.example.json
├── deploy/Dockerfile           # 多阶段构建 → alpine
├── deploy/docker-entrypoint.sh # 首次生成配置/token + 修正卷权限 + 降权启动
├── docker-compose.yml          # 根目录一键部署
├── docs/design.md              # 本文档
└── README.md
```

## 8. 部署（NAS Docker）

镜像通过 GitHub Actions 构建并推送到 GHCR，支持多架构（linux/amd64、linux/arm64）：

```bash
git clone https://github.com/woeoio/global-ai-memory.git
cd global-ai-memory
docker compose up -d
```

```yaml
# docker-compose.yml 核心片断
services:
  global-ai-memory:
    image: ghcr.io/woeoio/global-ai-memory:latest
    ports: ["8900:8900"]
    volumes:
      - ./data:/app/data       # 持久化卷（WAL + snapshot）
      - ./logs:/app/logs
      - ./configs:/app/configs # 配置与 token，重建不易失
    restart: unless-stopped
```

镜像标签策略：`main` 分支 → `latest`，Git tag `v*` → `1.2.3` / `1.2`，PR → `pr-<n>`。

首次启动由 `docker-entrypoint.sh` 自动生成 `config.yaml` 与随机 token 并打印到日志。

客户端接入（每台 PC 的 mcp.json）：

```json
{
  "mcpServers": {
    "global-memory": {
      "type": "http",
      "url": "http://NAS_IP:8900/mcp",
      "headers": { "Authorization": "Bearer tok_woei_9f3a..." }
    }
  }
}
```

## 9. 路线图

| 阶段 | 内容 |
|---|---|
| v1（本次） | 内存引擎 + WAL/Snapshot 持久化 + REST + MCP + 认证 + Docker |
| v1.1 | 记忆衰减任务（后台每日 decay）、TTL、重复检测（相似度 > 0.9 时合并提示） |
| v2 | Embedder 接口 + Ollama 向量检索、Web Dashboard |
| v3 | 记忆自动提炼（写入时 LLM 抽取/合并）、知识图谱关联 |
