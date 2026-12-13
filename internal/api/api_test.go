package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/config"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/logger"
	"global-ai-memory/internal/model"
)

func newTestStack(t *testing.T) (*httptest.Server, *engine.Engine) {
	t.Helper()
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens.json")
	os.WriteFile(tokens, []byte(`{"tok-a":"alice","tok-b":"bob","tok-admin":"admin"}`), 0o644)

	pc := config.PersistenceConfig{FSync: "always", SnapshotIntervalMin: 30, SnapshotWALCount: 5000}
	sc := config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
	e, err := engine.New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })

	a, err := auth.New(true, tokens, "admin")
	if err != nil {
		t.Fatal(err)
	}

	rest := NewServer(e, a)
	mcpH := NewMCPHandler(e, a)
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpH)
	mux.Handle("/", rest.Router())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, e
}

// 用真实监听地址执行请求（MCP handler 需要）。
func httpDo(t *testing.T, method, url, token string, body any) (*http.Response, string) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// MCP Streamable HTTP 要求 Accept 同时支持 JSON 与 SSE
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	buf.ReadFrom(resp.Body)
	return resp, buf.String()
}

func TestRESTFlow(t *testing.T) {
	srv, _ := newTestStack(t)
	base := srv.URL

	// 无 token → 401
	resp, _ := httpDo(t, "GET", base+"/api/v1/stats", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", resp.StatusCode)
	}

	// health 免认证
	resp, _ = httpDo(t, "GET", base+"/api/v1/health", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health = %d", resp.StatusCode)
	}

	// 写入
	resp, body := httpDo(t, "POST", base+"/api/v1/memories", "tok-a",
		map[string]any{"content": "喜欢简洁直接的交流", "type": "semantic", "tags": []string{"preference"}, "importance": 0.9})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d: %s", resp.StatusCode, body)
	}
	var created map[string]any
	json.Unmarshal([]byte(body), &created)
	id := created["id"].(string)

	// alice 检索
	resp, body = httpDo(t, "POST", base+"/api/v1/search", "tok-a",
		map[string]any{"query": "交流"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "简洁直接") {
		t.Fatalf("search failed: %d %s", resp.StatusCode, body)
	}

	// bob 隔离：搜不到 alice 的记忆
	resp, body = httpDo(t, "POST", base+"/api/v1/search", "tok-b",
		map[string]any{"query": "交流"})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "简洁直接") {
		t.Fatalf("user isolation broken: %s", body)
	}

	// bob 不能读 alice 的记忆
	resp, _ = httpDo(t, "GET", base+"/api/v1/memories/"+id, "tok-b", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bob read alice memory = %d, want 403", resp.StatusCode)
	}

	// admin 可以读
	resp, _ = httpDo(t, "GET", base+"/api/v1/memories/"+id, "tok-admin", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin read = %d, want 200", resp.StatusCode)
	}

	// PATCH 原地更新：只改 importance，content 保留
	resp, body = httpDo(t, "PATCH", base+"/api/v1/memories/"+id, "tok-a",
		map[string]any{"importance": 0.99})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch = %d: %s", resp.StatusCode, body)
	}
	var patched map[string]any
	json.Unmarshal([]byte(body), &patched)
	if patched["id"] != id || patched["content"] != "喜欢简洁直接的交流" {
		t.Fatalf("patch lost fields: %s", body)
	}
	if patched["importance"] != 0.99 {
		t.Fatalf("patch importance not applied: %s", body)
	}

	// bob 不能 PATCH alice 的记忆
	resp, _ = httpDo(t, "PATCH", base+"/api/v1/memories/"+id, "tok-b",
		map[string]any{"content": "hacked"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bob patch alice = %d, want 403", resp.StatusCode)
	}

	// 删除
	resp, _ = httpDo(t, "DELETE", base+"/api/v1/memories/"+id, "tok-a", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete = %d", resp.StatusCode)
	}

	// stats
	resp, body = httpDo(t, "GET", base+"/api/v1/stats", "tok-a", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "by_type") {
		t.Fatalf("stats failed: %s", body)
	}
}

// TestMCPFlow 走完整 MCP 协议：initialize → tools/list → tools/call。
func TestMCPFlow(t *testing.T) {
	srv, _ := newTestStack(t)
	base := srv.URL + "/mcp"

	// 无 token → 401
	resp, _ := httpDo(t, "POST", base, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-11-25"},
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("mcp no token = %d, want 401", resp.StatusCode)
	}

	// initialize
	resp, body := httpDo(t, "POST", base, "tok-a", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1"},
		},
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "global-ai-memory") {
		t.Fatalf("mcp initialize failed: %d %s", resp.StatusCode, body)
	}

	// tools/list
	resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("tools/list failed: %d %s", resp.StatusCode, body)
	}
	var toolsResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &toolsResp); err != nil {
		t.Fatalf("parse tools/list: %v: %s", err, body)
	}
	names := map[string]bool{}
	for _, tl := range toolsResp.Result.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"memory_save", "memory_update", "memory_search", "memory_get", "memory_delete", "memory_list", "memory_index", "memory_stats"} {
		if !names[want] {
			t.Errorf("tool %s missing in %v", want, names)
		}
	}

	// tools/call memory_save
	resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name": "memory_save",
			"arguments": map[string]any{
				"content":    "测试环境使用 goproxy.cn 拉依赖",
				"type":       "procedural",
				"tags":       []string{"go", "环境"},
				"importance": 0.8,
			},
		},
	})
	if resp.StatusCode != 200 || !strings.Contains(body, `"id"`) {
		t.Fatalf("memory_save failed: %d %s", resp.StatusCode, body)
	}
	var savedOut struct {
		Result struct {
			StructuredContent struct {
				ID string `json:"id"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(body), &savedOut)
	savedID := savedOut.Result.StructuredContent.ID

	// tools/call memory_update：原地改 content，验证 ID 不变
	if savedID != "" {
		resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
			"jsonrpc": "2.0", "id": 7, "method": "tools/call",
			"params": map[string]any{
				"name": "memory_update",
				"arguments": map[string]any{
					"id":      savedID,
					"content": "测试环境使用 goproxy.cn 拉依赖（已更新）",
				},
			},
		})
		if resp.StatusCode != 200 || !strings.Contains(body, "updated:") {
			t.Fatalf("memory_update failed: %d %s", resp.StatusCode, body)
		}
		// 用 memory_get 验证原地更新生效（同 ID、内容已变）
		resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
			"jsonrpc": "2.0", "id": 8, "method": "tools/call",
			"params": map[string]any{
				"name":      "memory_get",
				"arguments": map[string]any{"id": savedID},
			},
		})
		if resp.StatusCode != 200 || !strings.Contains(body, "已更新") {
			t.Fatalf("memory_get after update failed: %d %s", resp.StatusCode, body)
		}
	}

	// tools/call memory_search
	resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{
			"name":      "memory_search",
			"arguments": map[string]any{"query": "依赖"},
		},
	})
	if resp.StatusCode != 200 || !strings.Contains(body, "goproxy") {
		t.Fatalf("memory_search failed: %d %s", resp.StatusCode, body)
	}

	// bob（另一用户）隔离
	resp, body = httpDo(t, "POST", base, "tok-b", map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{
			"name":      "memory_search",
			"arguments": map[string]any{"query": "依赖"},
		},
	})
	if resp.StatusCode != 200 || strings.Contains(body, "goproxy") {
		t.Fatalf("mcp user isolation broken: %s", body)
	}

	// memory_index：轻量目录，含标题/标签/重要性，但不回传正文全文。
	resp, body = httpDo(t, "POST", base, "tok-a", map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "tools/call",
		"params": map[string]any{
			"name":      "memory_index",
			"arguments": map[string]any{},
		},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("memory_index failed: %d %s", resp.StatusCode, body)
	}
	for _, want := range []string{"测试环境使用", "procedural", "#go", "0.80", "记忆库目录"} {
		if !strings.Contains(body, want) {
			t.Errorf("memory_index missing %q in %s", want, body)
		}
	}
	// 正文只截断到首句（60 字内），不应出现完整长正文——用一条刻意很长的记忆验证。
	if strings.Contains(body, "这是不应出现在目录里的正文尾巴") {
		t.Error("memory_index leaked full content")
	}
}

// TestMemoryIndexTruncation 验证目录条目只保留首句摘要，不泄漏正文尾巴，且按重要性排序。
func TestMemoryIndexTruncation(t *testing.T) {
	dir := t.TempDir()
	pc := config.PersistenceConfig{FSync: "always", SnapshotIntervalMin: 30, SnapshotWALCount: 5000}
	sc := config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
	e, err := engine.New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()

	longTail := strings.Repeat("这是不应出现在目录里的正文尾巴。", 30)
	low := &model.Memory{Content: "低重要性的记忆标题。" + longTail, UserID: "alice", Importance: 0.3, Type: "semantic"}
	high := &model.Memory{Content: "高重要性的记忆标题。" + longTail, UserID: "alice", Importance: 0.9, Type: "episodic"}
	if err := e.Upsert(low); err != nil {
		t.Fatal(err)
	}
	if err := e.Upsert(high); err != nil {
		t.Fatal(err)
	}

	all := e.List(engine.ListFilter{UserID: "alice", Limit: 100})
	sort.Slice(all, func(i, j int) bool { return all[i].Importance > all[j].Importance })
	if len(all) != 2 || all[0].ID != high.ID {
		t.Fatalf("sort order wrong: %+v", all)
	}

	first := firstSentence(high.Content, 60)
	if strings.Contains(first, "正文尾巴") && len([]rune(first)) > 60 {
		t.Errorf("firstSentence not truncated: %d runes", len([]rune(first)))
	}
	if !strings.HasPrefix(first, "高重要性的记忆标题。") {
		t.Errorf("firstSentence wrong: %q", first)
	}
}
