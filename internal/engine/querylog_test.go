package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"global-ai-memory/internal/model"
)

// TestQueryLogRecord Search 应按查询结果落 query_log.jsonl：命中/空结果/浏览模式三类。
func TestQueryLogRecord(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	defer e.Close()

	mustUpsert(t, e, "用户工作日早餐喝燕麦拿铁", model.TypeSemantic, "woei", 0.9, "preference")

	// 命中查询
	e.Search(SearchQuery{UserID: "woei", Query: "早上喝什么"})
	// 空结果查询
	e.Search(SearchQuery{UserID: "woei", Query: "量子纠缠实验"})
	// 浏览模式（空 query）不应记录
	e.Search(SearchQuery{UserID: "woei"})

	b, err := os.ReadFile(filepath.Join(dir, "query_log.jsonl"))
	if err != nil {
		t.Fatalf("query_log.jsonl missing: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("query log lines = %d, want 2 (browse excluded)\n%s", len(lines), b)
	}
	if !strings.Contains(lines[0], `"query":"早上喝什么"`) || !strings.Contains(lines[0], `"n":1`) {
		t.Fatalf("hit record wrong: %s", lines[0])
	}
	if !strings.Contains(lines[0], `"hit_ids":["`) {
		t.Fatalf("hit_ids missing: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"query":"量子纠缠实验"`) || !strings.Contains(lines[1], `"n":0`) {
		t.Fatalf("empty record wrong: %s", lines[1])
	}
}

// TestQueryStats 聚合：命中率/空结果率/低分率/低分清单。
func TestQueryStats(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	defer e.Close()

	mustUpsert(t, e, "用户工作日早餐喝燕麦拿铁", model.TypeSemantic, "woei", 0.9, "preference")
	mustUpsert(t, e, "Go 项目 NAS 部署约定：交叉编译二进制上传", model.TypeProcedural, "woei", 0.8, "deploy", "nas")

	// 2 次高分命中（多 token 命中单条记忆，词法分高）
	e.Search(SearchQuery{UserID: "woei", Query: "早餐 喝 燕麦拿铁"})
	e.Search(SearchQuery{UserID: "woei", Query: "NAS 部署 二进制"})
	// 1 次单 token 弱命中（词法分 = 1/token数，低于 0.2 阈值：tokenize("它") 产生 1 个 token，
	// 实际单字查询词法分为 1.0 不算低分——改用多 token 查询只擦边命中一个字）
	e.Search(SearchQuery{UserID: "woei", Query: "完全无关的一整句话内容碰巧包含喝字"})
	// 1 次空结果
	e.Search(SearchQuery{UserID: "woei", Query: "不存在的主题量子力学"})

	st, err := e.QueryStats(7, 10)
	if err != nil {
		t.Fatalf("QueryStats: %v", err)
	}
	if st.Total != 4 {
		t.Fatalf("total = %d, want 4", st.Total)
	}
	if st.Empty != 1 || st.Hits != 2 || st.Low != 1 {
		t.Fatalf("empty=%d hits=%d low=%d, want 1/2/1", st.Empty, st.Hits, st.Low)
	}
	if st.HitRate != 0.5 || st.EmptyRate != 0.25 || st.LowRate != 0.25 {
		t.Fatalf("rates = %v/%v/%v, want .5/.25/.25", st.HitRate, st.EmptyRate, st.LowRate)
	}
	if len(st.LowQueries) != 2 { // 1 低分 + 1 空结果
		t.Fatalf("low_queries = %d, want 2", len(st.LowQueries))
	}
	if len(st.Days) != 7 || st.Days[6].Total != 4 {
		t.Fatalf("days wrong: len=%d lastTotal=%d", len(st.Days), st.Days[6].Total)
	}
}
