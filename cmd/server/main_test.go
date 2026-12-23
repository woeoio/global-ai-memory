package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"global-ai-memory/internal/api"
	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/config"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/logger"
)

// TestMCPSubscriptionsListenFlushesAckPastAccessLog 回归测试：
// 2026-07-28 协议的 subscriptions/listen 先写一条
// notifications/subscriptions/acknowledged，再阻塞等待客户端取消。
// go-sdk 通过 http.ResponseController 逐事件 Flush，但访问日志中间件
// （statusWriter）若未暴露 Unwrap，ResponseController 找不到底层 Flusher，
// Flush 静默失败 → ack 滞留 → 客户端启动超时，MCP server 显示 disconnected。
// 本测试跑的是生产同款链路 accessLog(log, mux)，因此能真正守住
// statusWriter.Unwrap 这一修复。
func TestMCPSubscriptionsListenFlushesAckPastAccessLog(t *testing.T) {
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens.json")
	if err := os.WriteFile(tokens, []byte(`{"tok-a":"alice"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := config.PersistenceConfig{FSync: "always", SnapshotIntervalMin: 30, SnapshotWALCount: 5000}
	sc := config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
	eng, err := engine.New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })

	authMgr, err := auth.New(true, tokens, "admin")
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", api.NewMCPHandler(eng, authMgr))
	srv := httptest.NewServer(accessLog(logger.New("", "error"), mux))
	t.Cleanup(srv.Close)

	payload := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{` +
		`"notifications":{"toolsListChanged":true},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},` +
		`"io.modelcontextprotocol/clientCapabilities":{"tools":{}}}}}`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/mcp", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer tok-a")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("listen status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("listen content-type = %q, want text/event-stream", ct)
	}

	// 关键断言：ack 必须在 2s 内到达，而不是等 handler 结束（它永远不结束）。
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "subscriptions/acknowledged") {
				got <- sc.Text()
				return
			}
		}
	}()
	select {
	case ln := <-got:
		if !strings.Contains(ln, `"toolsListChanged":true`) {
			t.Errorf("ack payload unexpected: %s", ln)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("subscriptions/listen ack not flushed: 响应缓冲未刷出，客户端会启动超时")
	}
}
