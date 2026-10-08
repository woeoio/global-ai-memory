package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/model"
	"global-ai-memory/web"
)

// Dashboard 内置可视化后台：
// /dashboard          前端单页（embed 静态资源）
// /dashboard/api/*    免认证 JSON API（全局视图，等价 admin 权限）
//
// 仅建议在可信内网启用；配置 dashboard.enabled=false 可完全关闭。
type Dashboard struct {
	engine *engine.Engine
	static http.Handler
}

// NewDashboard 创建后台处理器。
func NewDashboard(e *engine.Engine) *Dashboard {
	sub, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		panic("dashboard: embedded dist missing: " + err.Error())
	}
	return &Dashboard{
		engine: e,
		static: http.StripPrefix("/dashboard", http.FileServer(http.FS(sub))),
	}
}

// ServeHTTP 路由分发：API 优先，其余走静态文件（SPA hash 路由，无需 fallback）。
func (d *Dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/dashboard/api/") {
		d.api(w, r)
		return
	}
	if r.URL.Path == "/dashboard" {
		r.URL.Path = "/dashboard/"
	}
	d.static.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (d *Dashboard) api(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/dashboard/api/")
	switch {
	case path == "stats" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, d.engine.StatsFor(""))

	case path == "memories" && r.Method == http.MethodGet:
		limit := 5000
		if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
			limit = v
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"memories": d.engine.List(engine.ListFilter{Limit: limit}),
			"users":    d.engine.UserIDs(),
		})

	case path == "memories" && r.Method == http.MethodPost:
		var req dashMemReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
			return
		}
		m := &model.Memory{
			Content:    req.Content,
			Type:       req.Type,
			Scope:      req.Scope,
			UserID:     req.UserID,
			Tags:       req.Tags,
			Importance: req.Importance,
			Source:     req.Source,
		}
		if m.UserID == "" {
			m.UserID = d.defaultUser()
		}
		if m.Source == "" {
			m.Source = "dashboard"
		}
		if err := d.engine.Upsert(m); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, m)

	case strings.HasPrefix(path, "memories/") && r.Method == http.MethodPut:
		id := strings.TrimPrefix(path, "memories/")
		old, ok := d.engine.Get(id)
		if !ok {
			writeErr(w, http.StatusNotFound, "memory not found")
			return
		}
		var req dashMemReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
			return
		}
		m := old // 继承 ID/UserID/创建与访问统计
		m.Content = req.Content
		m.Type = req.Type
		m.Scope = req.Scope
		m.Tags = req.Tags
		m.Importance = req.Importance
		if req.UserID != "" {
			m.UserID = req.UserID
		}
		if err := d.engine.Upsert(&m); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, m)

	case strings.HasPrefix(path, "memories/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "memories/")
		if _, err := d.engine.Delete(id); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": id})

	case path == "snapshot" && r.Method == http.MethodPost:
		if err := d.engine.Snapshot(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"snapshot": "ok"})

	case path == "query-stats" && r.Method == http.MethodGet:
		// 检索质量统计：空结果率/低分率是判断是否需要向量检索（v2）的数据依据。
		days, lowLimit := 30, 50
		if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v > 0 {
			days = v
		}
		if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
			lowLimit = v
		}
		st, err := d.engine.QueryStats(days, lowLimit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)

	case path == "index" && r.Method == http.MethodGet:
		// 生成「锚点索引」Markdown 区块：按重要性选 Top-N 记忆，每条取首句摘要。
		// 用途：贴入客户端本地记忆文件（自动注入每个会话），解决 LLM 冷启动
		// 不会主动检索的问题——锚点关键词直接在场，短记忆索引即答案（Letta core memory 模式）。
		limit := 20
		if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
			limit = v
		}
		memAll := d.engine.List(engine.ListFilter{Limit: 5000})
		sort.Slice(memAll, func(i, j int) bool {
			if memAll[i].Importance != memAll[j].Importance {
				return memAll[i].Importance > memAll[j].Importance
			}
			return memAll[i].UpdatedAt.After(memAll[j].UpdatedAt)
		})
		if len(memAll) > limit {
			memAll = memAll[:limit]
		}
		var b strings.Builder
		fmt.Fprintf(&b, "## 远程记忆锚点索引（NAS 全局记忆 · 生成于 %s）\n", time.Now().Format("2006-01-02 15:04"))
		b.WriteString("> 摘要索引：完整内容用 mcp 工具 memory_search 检索。重大记忆变更后经 Dashboard 重新生成并覆盖本区块。\n")
		for _, m := range memAll {
			line := firstSentence(m.Content, 60)
			if len(m.Tags) > 0 {
				line += "（#" + strings.Join(m.Tags, " #") + "）"
			}
			b.WriteString("- " + line + "\n")
		}
		writeJSON(w, http.StatusOK, map[string]any{"block": b.String(), "count": len(memAll)})

	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// dashMemReq 后台写请求体（user_id 可选，缺省落 dominant 用户）。
type dashMemReq struct {
	Content    string   `json:"content"`
	Type       string   `json:"type"`
	Scope      string   `json:"scope"`
	UserID     string   `json:"user_id"`
	Tags       []string `json:"tags"`
	Importance float64  `json:"importance"`
	Source     string   `json:"source"`
}

// defaultUser 返回记忆数最多的用户（记忆通常应写入主用户命名空间）。
func (d *Dashboard) defaultUser() string {
	st := d.engine.StatsFor("")
	best, bestN := "dashboard", -1
	for u, n := range st.ByUser {
		if n > bestN {
			best, bestN = u, n
		}
	}
	return best
}

// firstSentence 取首句（句末标点截断）或 maxRunes 字截断（补省略号），供索引行使用。
func firstSentence(s string, maxRunes int) string {
	runes := []rune(s)
	cut, hitEnd := len(runes), false
	for i, r := range runes {
		if i >= maxRunes {
			cut = maxRunes
			break
		}
		if r == '。' || r == '！' || r == '？' || r == '!' || r == '?' || r == '\n' {
			cut, hitEnd = i+1, true
			break
		}
	}
	if cut >= len(runes) {
		return s
	}
	out := string(runes[:cut])
	if !hitEnd {
		out += "…"
	}
	return out
}
