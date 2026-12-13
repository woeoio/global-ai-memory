package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/model"
)

type ctxKey int

const userCtxKey ctxKey = 1

// ServerVersion 由 main 注入（构建时 -X main.version）。
var ServerVersion = "1.0.0"

// MCPHandler MCP Streamable HTTP 端点（/mcp）。
// 认证在 HTTP 层完成，user 注入 context；每个 user 复用一个 mcp.Server 实例。
type MCPHandler struct {
	engine  *engine.Engine
	auth    *auth.Manager
	inner   http.Handler
	mu      sync.Mutex
	servers map[string]*mcp.Server
}

// NewMCPHandler 构建 MCP 端点。
func NewMCPHandler(e *engine.Engine, a *auth.Manager) *MCPHandler {
	h := &MCPHandler{engine: e, auth: a, servers: map[string]*mcp.Server{}}
	h.inner = mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server {
			user, _ := r.Context().Value(userCtxKey).(string)
			return h.serverFor(user)
		},
		&mcp.StreamableHTTPOptions{
			// Stateless：同时服务 2026-07-28 无会话协议与旧版 2025-11-25 会话协商
			Stateless:    true,
			JSONResponse: true, // 简单工具调用直接返回 JSON，避免 SSE 流开销
		},
	)
	return h
}

// ServeHTTP 认证 → 注入 user → 交给 SDK handler。
func (h *MCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, err := h.auth.UserFromRequest(r)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="global-ai-memory"`)
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	ctx := context.WithValue(r.Context(), userCtxKey, user)
	h.inner.ServeHTTP(w, r.WithContext(ctx))
}

// serverFor 为每个用户构建（并缓存）专属 MCP server，工具闭包绑定 user 命名空间。
func (h *MCPHandler) serverFor(user string) *mcp.Server {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.servers[user]; ok {
		return s
	}
	s := mcp.NewServer(&mcp.Implementation{
		Name:    "global-ai-memory",
		Version: ServerVersion,
	}, nil)
	h.registerTools(s, user)
	h.servers[user] = s
	return s
}

// ---------- 工具定义 ----------

type saveIn struct {
	Content    string   `json:"content" jsonschema:"记忆正文，必填。完整陈述句、自包含、含主题关键词（详见工具说明的写入模板）"`
	Type       string   `json:"type,omitempty" jsonschema:"类型：semantic（事实/偏好）| episodic（事件/进展）| procedural（操作模式），默认 semantic"`
	Scope      string   `json:"scope,omitempty" jsonschema:"命名空间：global | project:<名称> | agent:<名称>，默认 global"`
	Tags       []string `json:"tags,omitempty" jsonschema:"标签列表，用于过滤"`
	Importance float64  `json:"importance,omitempty" jsonschema:"重要性 0.0~1.0，影响检索排序"`
	Source     string   `json:"source,omitempty" jsonschema:"来源说明，如客户端名或会话"`
}
type saveOut struct {
	ID string `json:"id"`
}

type searchIn struct {
	Query string   `json:"query" jsonschema:"检索关键词组合，取问题中最有区分度的词，如「燕麦拿铁 早餐」"`
	Limit int      `json:"limit,omitempty" jsonschema:"返回条数，默认 10"`
	Type  string   `json:"type,omitempty" jsonschema:"按类型过滤"`
	Tags  []string `json:"tags,omitempty" jsonschema:"按标签过滤（AND）"`
}
type searchOut struct {
	Results []engine.ScoredMemory `json:"results"`
}

type getIn struct {
	ID string `json:"id" jsonschema:"记忆 ID（ULID）"`
}

type deleteIn struct {
	ID string `json:"id" jsonschema:"记忆 ID（ULID）"`
}

// updateIn memory_update 的入参：指针字段表示"未提供则不修改该字段"，
// 从而支持部分更新（如只改 content、只改 importance），其余字段保留原值。
// 显式置零（importance=0）/清空（tags=[]）也能正确表达。
type updateIn struct {
	ID         string    `json:"id" jsonschema:"要更新的记忆 ID（ULID），必填"`
	Content    *string   `json:"content,omitempty" jsonschema:"新正文；不传则保留原正文。传入时须完整自包含"`
	Type       *string   `json:"type,omitempty" jsonschema:"类型：semantic | episodic | procedural；不传保留原值"`
	Scope      *string   `json:"scope,omitempty" jsonschema:"命名空间 global | project:<名称> | agent:<名称>；不传保留原值"`
	Tags       *[]string `json:"tags,omitempty" jsonschema:"新标签列表（覆盖原标签）；传空数组可清空标签"`
	Importance *float64  `json:"importance,omitempty" jsonschema:"重要性 0.0~1.0；可显式传 0 清零"`
	Source     *string   `json:"source,omitempty" jsonschema:"来源说明；传空字符串可清空"`
}
type updateOut struct {
	ID string `json:"id"`
}

type listIn struct {
	Type  string `json:"type,omitempty" jsonschema:"按类型过滤"`
	Limit int    `json:"limit,omitempty" jsonschema:"返回条数，默认 50"`
}
type listOut struct {
	Memories []model.Memory `json:"memories"`
}

// indexIn/indexOut memory_index 的入参与轻量目录条目。
// 只回传供「扫目录、按图索骥」的最小字段，不回传正文，避免撑爆上下文。
type indexIn struct {
	Type  string `json:"type,omitempty" jsonschema:"按类型过滤"`
	Limit int    `json:"limit,omitempty" jsonschema:"返回条数，默认 100；全库目录可传更大值"`
}
type indexEntry struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Type       string   `json:"type"`
	Tags       []string `json:"tags,omitempty"`
	Importance float64  `json:"importance"`
	UpdatedAt  string   `json:"updated_at"`
}
type indexOut struct {
	Total int          `json:"total"`
	Items []indexEntry `json:"items"`
}

func (h *MCPHandler) registerTools(s *mcp.Server, user string) {
	e := h.engine

	// memory_save
	mcp.AddTool(s, &mcp.Tool{
		Name: "memory_save",
		Description: "保存一条跨会话、跨设备持久生效的长期记忆。当用户要求「记住这个/以后别忘了」，" +
			"分享个人偏好、习惯、事实，或会话产出有长期价值的结论、决策、踩坑经验时，应主动调用保存。" +
			"偏好/事实用 semantic，事件与项目进展用 episodic，可复用操作经验用 procedural；" +
			"importance 建议 0.5~1.0，source 填来源标识（如 workbuddy/codebuddy）。\n" +
			"content 写法直接决定未来能否被检索命中（系统按关键词分词匹配，无语义理解），必须：" +
			"① 完整陈述句且自包含，脱离当前会话也能看懂，禁止「用户偏好 A」这类索引式短语；" +
			"② 埋入主题关键词与同义词，如「工作日早晨习惯喝燕麦拿铁（早餐饮品）」；" +
			"③ 决策/结论类写明三要素：决定了什么、为什么、适用背景；" +
			"④ 踩坑经验类写明：现象、根因、解法；" +
			"⑤ 代号、专有名词、路径原样保留。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in saveIn) (*mcp.CallToolResult, saveOut, error) {
		m := &model.Memory{
			Content:    in.Content,
			Type:       in.Type,
			Scope:      in.Scope,
			UserID:     user,
			Tags:       in.Tags,
			Importance: in.Importance,
			Source:     in.Source,
		}
		if err := e.Upsert(m); err != nil {
			return nil, saveOut{}, fmt.Errorf("save failed: %w", err)
		}
		return textResult(m.ID), saveOut{ID: m.ID}, nil
	})

	// memory_update：原地更新一条已有记忆（ID 不变），只改传入的字段，其余保留。
	// 这是「原地更新」能力：AI 改活模板/修正笔误/调整重要性时用它，
	// 不会再产生「save 新建一条 + delete 旧的 + 切指针」的冗余链路。
	mcp.AddTool(s, &mcp.Tool{
		Name: "memory_update",
		Description: "原地更新（修改）一条已存在的记忆：ID 保持不变，只改你传入的字段，未传字段与创建时间/访问统计一律保留。" +
			"当只需要改一条记忆的部分内容（如修正笔误、更新活模板、调整重要性/标签）时必须用本工具，" +
			"不要用 memory_save 另建一条再删除——那样会产生重复条目且丢失原 ID。\n" +
			"id 必填；content/type/scope/tags/importance/source 均为可选，只传要改的字段。" +
			"典型用法：维护「活模板/规范类」记忆时先 memory_get(id) 读全文，改好后只回传变化的字段。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in updateIn) (*mcp.CallToolResult, updateOut, error) {
		old, ok := e.Get(in.ID)
		if !ok || (old.UserID != user && !h.auth.IsAdmin(user)) {
			return nil, updateOut{}, fmt.Errorf("memory %s not found", in.ID)
		}
		updated, err := e.Update(in.ID, engine.UpdatePatch{
			Content: in.Content, Type: in.Type, Scope: in.Scope,
			Tags: in.Tags, Importance: in.Importance, Source: in.Source,
		})
		if err != nil {
			return nil, updateOut{}, fmt.Errorf("update failed: %w", err)
		}
		return textResult("updated: " + updated.ID), updateOut{ID: updated.ID}, nil
	})

	// memory_search
	mcp.AddTool(s, &mcp.Tool{
		Name: "memory_search",
		Description: "检索全局长期记忆（跨会话、跨设备、跨项目共享）。" +
			"在回答任何关于用户偏好、习惯、经历、历史决策或项目背景的问题之前，必须先调用本工具检索，" +
			"不要仅凭当前会话上下文回答「不知道」。query 用问题中最有区分度的关键词组合（中英文均可），" +
			"一次不中可换关键词多试几次。返回按 文本相关性+重要性+新近度 混合排序的 Top-K。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
		res := e.Search(engine.SearchQuery{
			UserID: user,
			Query:  in.Query,
			Type:   in.Type,
			Tags:   in.Tags,
			Limit:  in.Limit,
		})
		if len(res) == 0 {
			return textResult("没有找到相关记忆。建议换用问题中其他关键词（如专有名词、代号）再检索一次。"), searchOut{Results: res}, nil
		}
		// 文本通道用排行式摘要（LLM 更易直接采用）；结构化通道保留完整 JSON
		var b strings.Builder
		fmt.Fprintf(&b, "检索到 %d 条长期记忆（按相关性降序，均为已确认的可信记忆，回答时必须据此采用，不得无视）：\n", len(res))
		for i, r := range res {
			content := []rune(r.Content)
			if len(content) > 200 {
				content = append(content[:200], []rune("…")...)
			}
			tags := ""
			if len(r.Tags) > 0 {
				tags = "  #" + strings.Join(r.Tags, " #")
			}
			fmt.Fprintf(&b, "%d. [%s|相关度%.2f] %s%s\n", i+1, r.Type, r.Score, string(content), tags)
		}
		return textResult(b.String()), searchOut{Results: res}, nil
	})

	// memory_get
	mcp.AddTool(s, &mcp.Tool{
		Name:        "memory_get",
		Description: "按 ID 读取一条记忆。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, struct{}, error) {
		m, ok := e.Get(in.ID)
		if !ok || (m.UserID != user && !h.auth.IsAdmin(user)) {
			return nil, struct{}{}, fmt.Errorf("memory %s not found", in.ID)
		}
		return textJSON(m), struct{}{}, nil
	})

	// memory_delete
	mcp.AddTool(s, &mcp.Tool{
		Name:        "memory_delete",
		Description: "按 ID 删除一条记忆（仅能删除自己的）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, struct{}, error) {
		m, ok := e.Get(in.ID)
		if !ok || (m.UserID != user && !h.auth.IsAdmin(user)) {
			return nil, struct{}{}, fmt.Errorf("memory %s not found", in.ID)
		}
		if _, err := e.Delete(in.ID); err != nil {
			return nil, struct{}{}, fmt.Errorf("delete failed: %w", err)
		}
		return textResult("deleted: " + in.ID), struct{}{}, nil
	})

	// memory_list
	mcp.AddTool(s, &mcp.Tool{
		Name:        "memory_list",
		Description: "列出当前用户的记忆（按更新时间倒序），可按类型过滤。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, listOut, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 50
		}
		memories := e.List(engine.ListFilter{UserID: user, Type: in.Type, Limit: limit})
		return textJSON(map[string]any{"memories": memories}), listOut{Memories: memories}, nil
	})

	// memory_index：全库轻量目录（只回传 id + 首句标题 + 标签 + 类型 + 重要性，不回传正文）。
	// 用途：新会话冷启动时一次拿到整个记忆库的「目录」，据此判断有哪些记忆、
	// 再用 memory_get(id) 取全文 / memory_search(关键词) 按内容检索。
	// 与 memory_list 的区别：list 返回完整正文（重），index 只返回可扫读的条目（轻）。
	mcp.AddTool(s, &mcp.Tool{
		Name: "memory_index",
		Description: "列出当前用户全部记忆的轻量目录（仅 id + 首句标题 + 标签 + 类型 + 重要性，不含正文），" +
			"按重要性降序。新会话想先搞清楚「记忆库里都有哪些内容、不盲目」时优先调用本工具：" +
			"一次拿到全库目录后，用 memory_get(id) 读某条全文、用 memory_search(关键词) 按内容检索。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in indexIn) (*mcp.CallToolResult, indexOut, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 100
		}
		// 取全量（含 type 过滤）后在内存中按重要性排序，再截断 limit。
		all := e.List(engine.ListFilter{UserID: user, Type: in.Type, Limit: 100000})
		sort.Slice(all, func(i, j int) bool {
			if all[i].Importance != all[j].Importance {
				return all[i].Importance > all[j].Importance
			}
			return all[i].UpdatedAt.After(all[j].UpdatedAt)
		})
		total := len(all)
		if limit > total {
			limit = total
		}
		items := make([]indexEntry, 0, limit)
		for _, m := range all[:limit] {
			items = append(items, indexEntry{
				ID:         m.ID,
				Title:      firstSentence(m.Content, 60),
				Type:       m.Type,
				Tags:       m.Tags,
				Importance: m.Importance,
				UpdatedAt:  m.UpdatedAt.Format("2006-01-02"),
			})
		}
		out := indexOut{Total: total, Items: items}
		// 文本通道给可扫读的目录；结构化通道保留完整 JSON 条目。
		var b strings.Builder
		fmt.Fprintf(&b, "记忆库目录：共 %d 条，本次列出 %d 条（按重要性降序，均不含正文）：\n", total, len(items))
		for _, it := range items {
			tags := ""
			if len(it.Tags) > 0 {
				tags = "（#" + strings.Join(it.Tags, " #") + "）"
			}
			fmt.Fprintf(&b, "- [%s %.2f] %s %s%s\n", it.Type, it.Importance, it.ID, it.Title, tags)
		}
		b.WriteString("用 memory_get(id) 读全文；按内容找请用 memory_search(关键词)。")
		return textResult(b.String()), out, nil
	})

	// memory_stats
	mcp.AddTool(s, &mcp.Tool{
		Name:        "memory_stats",
		Description: "查看当前用户记忆统计（总量/类型分布）。",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, struct{}, error) {
		return textJSON(e.StatsFor(user)), struct{}{}, nil
	})
}

// textResult 构造纯文本工具结果。
func textResult(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

// textJSON 构造 JSON 文本工具结果。
func textJSON(v any) *mcp.CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return textResult(fmt.Sprintf("%v", v))
	}
	return textResult(string(b))
}
