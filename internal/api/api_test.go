package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/config"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/logger"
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

	a, err := auth.New(true, tokens)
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
	for _, want := range []string{"memory_save", "memory_search", "memory_get", "memory_delete", "memory_list", "memory_stats"} {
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
}
