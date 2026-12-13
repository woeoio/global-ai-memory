package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"global-ai-memory/internal/config"
	"global-ai-memory/internal/logger"
	"global-ai-memory/internal/model"
)

func testConfig() (config.PersistenceConfig, config.SearchConfig) {
	return config.PersistenceConfig{
			FSync:               "always",
			FSyncIntervalMs:     1000,
			SnapshotIntervalMin: 30,
			SnapshotWALCount:    5000,
		},
		config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
}

func newTestEngine(t *testing.T, dir string) *Engine {
	t.Helper()
	pc, sc := testConfig()
	e, err := New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return e
}

func mustUpsert(t *testing.T, e *Engine, content, typ, user string, imp float64, tags ...string) *model.Memory {
	t.Helper()
	m := &model.Memory{Content: content, Type: typ, UserID: user, Importance: imp, Tags: tags}
	if err := e.Upsert(m); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	return m
}

// TestWALRoundtrip 写入 → 关闭 → 重开，验证全量恢复。
func TestWALRoundtrip(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	m1 := mustUpsert(t, e, "用户偏好简洁直接的技术交流", model.TypeSemantic, "woei", 0.9, "preference")
	mustUpsert(t, e, "VBMan Dictionary.cls 重构进行中", model.TypeEpisodic, "woei", 0.6, "vbman")
	m2 := mustUpsert(t, e, "部署采用 Docker 单容器", model.TypeProcedural, "nas", 0.7)
	if ok, _ := e.Delete(m2.ID); !ok {
		t.Fatal("delete should succeed")
	}
	// 更新（同 ID 幂等覆盖）
	m1 = &model.Memory{ID: m1.ID, Content: "用户偏好简洁直接的技术交流（更新）",
		Type: model.TypeSemantic, UserID: "woei", Importance: 0.95, Tags: []string{"preference"}}
	if err := e.Upsert(m1); err != nil {
		t.Fatalf("Upsert update: %v", err)
	}

	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	e2 := newTestEngine(t, dir)
	defer e2.Close()
	if got := len(e2.List(ListFilter{UserID: "woei"})); got != 2 {
		t.Fatalf("user woei memories = %d, want 2", got)
	}
	if _, ok := e2.Get(m2.ID); ok {
		t.Fatal("deleted memory should not exist after restart")
	}
	got, ok := e2.Get(m1.ID)
	if !ok || got.Content != "用户偏好简洁直接的技术交流（更新）" {
		t.Fatalf("updated memory not recovered correctly: %+v", got)
	}
}

// TestUpdateInPlace 原地更新：ID/归属/创建信息不变，只改传入字段，未传字段保留。
func TestUpdateInPlace(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	m := mustUpsert(t, e, "原始正文 苹果香蕉", model.TypeSemantic, "woei", 0.5, "oldtag", "keep")
	created := m.CreatedAt

	// 只改 content 与 importance；type/scope/tags/source 均未传 → 应保留
	newContent := "更新后的正文 葡萄西瓜"
	newImp := 0.9
	got, err := e.Update(m.ID, UpdatePatch{Content: &newContent, Importance: &newImp})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.ID != m.ID {
		t.Errorf("ID changed: %s -> %s", m.ID, got.ID)
	}
	if got.Content != newContent || got.Importance != newImp {
		t.Errorf("patch not applied: %+v", got)
	}
	if got.Type != model.TypeSemantic || got.Scope != "global" {
		t.Errorf("unprovided type/scope lost: %+v", got)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "oldtag" || got.Tags[1] != "keep" {
		t.Errorf("unprovided tags lost: %+v", got.Tags)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("created_at changed: %v -> %v", created, got.CreatedAt)
	}
	if got.UserID != "woei" {
		t.Errorf("user_id changed: %s", got.UserID)
	}

	// 倒排索引重建：旧词不再命中，新词命中（用完全不重叠的 CJK 词避免 bigram 重叠干扰）
	if res := e.Search(SearchQuery{UserID: "woei", Query: "苹果香蕉"}); len(res) != 0 {
		t.Errorf("old content still indexed: %+v", res)
	}
	if res := e.Search(SearchQuery{UserID: "woei", Query: "葡萄西瓜"}); len(res) != 1 || res[0].ID != m.ID {
		t.Errorf("new content not indexed: %+v", res)
	}

	// 显式清空 tags / 置零 importance（指针区分零值）
	emptyTags := []string{}
	zeroImp := 0.0
	got2, err := e.Update(m.ID, UpdatePatch{Tags: &emptyTags, Importance: &zeroImp})
	if err != nil {
		t.Fatalf("Update clear: %v", err)
	}
	if len(got2.Tags) != 0 || got2.Importance != 0 {
		t.Errorf("explicit zero/empty not applied: %+v", got2)
	}

	// 不存在 ID → ErrNotFound
	if _, err := e.Update("no-such-id", UpdatePatch{Content: &newContent}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update missing = %v, want ErrNotFound", err)
	}

	// 关闭重开：原地更新结果应完整恢复
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	e2 := newTestEngine(t, dir)
	defer e2.Close()
	restored, ok := e2.Get(m.ID)
	if !ok || restored.Content != newContent || restored.Importance != 0 || len(restored.Tags) != 0 {
		t.Fatalf("updated memory not recovered: %+v", restored)
	}
	if !restored.CreatedAt.Equal(created) {
		t.Errorf("created_at changed after restart: %v", restored.CreatedAt)
	}
}

// TestWALTornWrite 模拟崩溃：WAL 尾部截断 → 恢复应停在前缀一致点。
func TestWALTornWrite(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	mustUpsert(t, e, "memory-1", model.TypeSemantic, "u1", 0.5)
	mustUpsert(t, e, "memory-2", model.TypeSemantic, "u1", 0.5)
	e.Close()

	// 模拟 torn write：在 WAL 尾部追加半行
	f, err := os.OpenFile(filepath.Join(dir, "wal.log"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"crc":123,"r":{"op":"upse`)
	f.Close()

	e2 := newTestEngine(t, dir)
	defer e2.Close()
	if got := len(e2.List(ListFilter{UserID: "u1"})); got != 2 {
		t.Fatalf("after torn tail, memories = %d, want 2 (clean prefix preserved)", got)
	}
}

// TestCompactCompact 幂等 compact：snapshot + WAL 重置后重启，状态一致。
func TestCompactIdempotent(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	mustUpsert(t, e, "a", model.TypeSemantic, "u", 0.5)
	mustUpsert(t, e, "b", model.TypeSemantic, "u", 0.5)
	if err := e.Snapshot(); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	mustUpsert(t, e, "c", model.TypeSemantic, "u", 0.5)
	e.Close()

	e2 := newTestEngine(t, dir)
	defer e2.Close()
	if got := len(e2.List(ListFilter{UserID: "u"})); got != 3 {
		t.Fatalf("after compact+write+restart, memories = %d, want 3", got)
	}
}

// TestSearch 检索打分：相关性 + 用户隔离 + 过滤。
func TestSearch(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	defer e.Close()
	mustUpsert(t, e, "用户偏好简洁直接的技术交流", model.TypeSemantic, "woei", 0.9, "preference")
	mustUpsert(t, e, "ACME 自动证书申请方案", model.TypeSemantic, "woei", 0.8, "tls", "acme")
	mustUpsert(t, e, "Go 后端使用 GIN 框架", model.TypeProcedural, "woei", 0.5)
	mustUpsert(t, e, "别人家的记忆不应被搜到", model.TypeSemantic, "other", 0.9)

	res := e.Search(SearchQuery{UserID: "woei", Query: "证书"})
	if len(res) == 0 || res[0].Content != "ACME 自动证书申请方案" {
		t.Fatalf("search '证书' should hit ACME memory first, got %+v", res)
	}

	res = e.Search(SearchQuery{UserID: "woei", Query: "技术交流"})
	if len(res) == 0 || res[0].Content != "用户偏好简洁直接的技术交流" {
		t.Fatalf("search '技术交流' failed: %+v", res)
	}

	// 用户隔离
	res = e.Search(SearchQuery{UserID: "other", Query: "记忆"})
	if len(res) != 1 {
		t.Fatalf("user isolation broken: %+v", res)
	}

	// 标签过滤
	res = e.Search(SearchQuery{UserID: "woei", Query: "", Tags: []string{"tls"}})
	if len(res) != 1 || res[0].Content != "ACME 自动证书申请方案" {
		t.Fatalf("tag filter failed: %+v", res)
	}

	// 类型过滤
	res = e.Search(SearchQuery{UserID: "woei", Query: "", Type: model.TypeProcedural})
	if len(res) != 1 || res[0].Content != "Go 后端使用 GIN 框架" {
		t.Fatalf("type filter failed: %+v", res)
	}
}

// TestSearchAccessUpdate 命中后访问统计更新。
func TestSearchAccessUpdate(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	defer e.Close()
	m := mustUpsert(t, e, "重要偏好", model.TypeSemantic, "u", 0.9)
	res := e.Search(SearchQuery{UserID: "u", Query: "偏好"})
	if len(res) != 1 {
		t.Fatalf("search failed")
	}
	got, _ := e.Get(m.ID)
	if got.AccessCount != 1 {
		t.Fatalf("access count = %d, want 1", got.AccessCount)
	}
}

// TestRecoveryPreservesTimestamps 恢复后时间戳完整。
func TestRecoveryPreservesTimestamps(t *testing.T) {
	dir := t.TempDir()
	e := newTestEngine(t, dir)
	m := mustUpsert(t, e, "ts", model.TypeSemantic, "u", 0.5)
	created := m.CreatedAt
	e.Close()

	e2 := newTestEngine(t, dir)
	defer e2.Close()
	got, _ := e2.Get(m.ID)
	if !got.CreatedAt.Equal(created) {
		t.Fatalf("created_at changed: %v vs %v", got.CreatedAt, created)
	}
}

// TestSnapshotEveryNWrites 阈值自动 compact（小阈值模拟）。
func TestSnapshotEveryNWrites(t *testing.T) {
	dir := t.TempDir()
	pc, sc := testConfig()
	pc.SnapshotWALCount = 3
	e, err := New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		mustUpsert(t, e, "m"+string(rune('a'+i)), model.TypeSemantic, "u", 0.5)
	}
	e.Close()
	if _, err := os.Stat(filepath.Join(dir, "snapshot.json")); err != nil {
		t.Fatalf("snapshot should exist after threshold: %v", err)
	}
	e2 := newTestEngine(t, dir)
	defer e2.Close()
	if got := len(e2.List(ListFilter{UserID: "u"})); got != 7 {
		t.Fatalf("memories = %d, want 7", got)
	}
}

func TestTokenize(t *testing.T) {
	toks := tokenize("ACME 自动证书")
	set := map[string]bool{}
	for _, s := range toks {
		set[s] = true
	}
	for _, want := range []string{"acme", "自动证书", "自动", "动证", "证书"} {
		if !set[want] {
			t.Errorf("token %q missing in %v", want, toks)
		}
	}
}

func TestExpDecay(t *testing.T) {
	v := expDecay(recencyTau)
	if v < 0.367 || v > 0.369 { // e^-1
		t.Fatalf("expDecay(tau) = %v, want ~0.368", v)
	}
	if expDecay(0) != 1 {
		t.Fatal("expDecay(0) != 1")
	}
	if expDecay(time.Hour) <= 0.99 {
		t.Fatalf("expDecay(1h) too small: %v", expDecay(time.Hour))
	}
}
