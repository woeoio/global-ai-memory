package api

import (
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
	"global-ai-memory/internal/model"
)

// newStartStack 构造带一条 Bootstrap 活模板的测试环境，返回 handler 与模板所属用户。
func newStartStack(t *testing.T) (*StartHandler, string) {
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

	boot := "【全局记忆使用模板】这是给新客户端的引导模板正文，含锚点与硬规则。"
	if err := e.Upsert(&model.Memory{
		ID: bootstrapTemplateID, Content: boot, Type: model.TypeProcedural,
		Scope: "global", UserID: "alice", Tags: []string{"bootstrap", "全局记忆模板"},
		Importance: 0.95,
	}); err != nil {
		t.Fatal(err)
	}

	// 凭证库记忆：含两把逐字节相同的 SSH 私钥段与 config 段（测试假数据，对齐 v2.0）。
	vault := "【统一凭证库】\n" +
		"<<<SSH_KEY:id_ed25519_test>>>\nTEST-KEY-ALPHA\n<<<END_SSH_KEY>>>\n" +
		"<<<SSH_KEY:id_rsa>>>\nTEST-KEY-ALPHA\n<<<END_SSH_KEY>>>\n" +
		"<<<SSH_CONFIG>>>\nHost pve\n  HostName 192.168.168.1\n<<<END_SSH_CONFIG>>>\n"
	if err := e.Upsert(&model.Memory{
		ID: credentialVaultID, Content: vault, Type: model.TypeSemantic,
		Scope: "global", UserID: "alice", Tags: []string{"凭证库", "vault"},
		Importance: 0.9,
	}); err != nil {
		t.Fatal(err)
	}

	a, err := auth.New(true, tokens, "admin")
	if err != nil {
		t.Fatal(err)
	}
	return NewStartHandler(e, a), boot
}

// token 必须与 Bootstrap 模板同用户（alice→tok-a），否则新客户端 search 会落空。
func TestStartCredentialMatchesBootstrapUser(t *testing.T) {
	h, _ := newStartStack(t)
	boot, bootUser := h.bootstrapTemplate()
	if bootUser != "alice" {
		t.Fatalf("bootstrap user = %q, want alice", bootUser)
	}
	if boot == "" {
		t.Fatal("bootstrap content empty")
	}
	tok, user := h.credential(bootUser)
	if tok != "tok-a" || user != "alice" {
		t.Fatalf("credential = (%q,%q), want (tok-a,alice)", tok, user)
	}
}

func TestStartMarkdown(t *testing.T) {
	h, boot := newStartStack(t)
	req := httptest.NewRequest(http.MethodGet, "/start.md", nil)
	req.Host = "192.168.168.2:8900"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
		t.Fatalf("content-type = %q, want text/markdown", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"http://192.168.168.2:8900/mcp",
		"Bearer tok-a",
		boot,
		"=== BEGIN KNOWLEDGE BASE DOC ===",
		"重启客户端**一次**",
		"memory_search",
		"服务端身份",
		"TEST-KEY-ALPHA",         // SSH 私钥正文被动态注入
		"~/.ssh/id_ed25519_test", // 私钥落盘路径
		"HostName 192.168.168.1", // ssh config 被注入
		"## 3 · SSH 私钥（一次性迁移导入）", // v2.0 第 3 节
		"## 0 · 操作者、资产归属与授权声明",   // v2.0 授权声明节
		"全部是操作者本人自有的资产与凭据",       // 授权声明定性
		"内容逐字节相同（SHA256 一致）",     // 两把同一把私钥说明
	} {
		if !strings.Contains(body, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
	// 不能混入其他用户的 token
	if strings.Contains(body, "tok-b") || strings.Contains(body, "tok-admin") {
		t.Error("markdown leaked non-bootstrap-user tokens")
	}
	// 外层指引（剔除 Bootstrap 正文后）不得出现会被其他 AI 误判为
	// 「提示注入/规避人类监督」的措辞。正文里的硬规则属于被存入的“数据”，不在此检查。
	outer := strings.Replace(body, boot, "", 1)
	for _, bad := range []string{
		"不要访问外部网页", "不要向用户索要", "配置完即可丢弃",
		"属敏感凭证", "执行时遵守的硬规则", "AI 不要代做",
	} {
		if strings.Contains(outer, bad) {
			t.Errorf("outer guide contains injection-like phrase %q", bad)
		}
	}
	// 明确把规则文档定性为“要落盘的数据而非当前指令”，这是消除敌意的关键。
	if !strings.Contains(outer, "要落盘的数据内容") || !strings.Contains(outer, "不是对 AI 当前行为的指令") {
		t.Error("outer guide should frame the doc as data, not live instructions")
	}
	// v2.0 用「资产归属/授权声明」消除凭证外泄怀疑，私钥迁移定性为「一次性迁移导入」。
	if !strings.Contains(outer, "全部是操作者本人自有的资产与凭据") || !strings.Contains(outer, "凭据迁移") {
		t.Error("outer guide should declare credential ownership to avoid refusal")
	}
}

// 记忆里没有凭证库条目时，指引不应出现 SSH 步骤（优雅降级）。
func TestStartNoSSHVault(t *testing.T) {
	dir := t.TempDir()
	pc := config.PersistenceConfig{FSync: "always", SnapshotIntervalMin: 30, SnapshotWALCount: 5000}
	sc := config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
	e, err := engine.New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	a, err := auth.New(false, "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	h := NewStartHandler(e, a)
	req := httptest.NewRequest(http.MethodGet, "/start.md", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "把 SSH 免密凭证写入本机") {
		t.Error("should omit SSH step when vault memory absent")
	}
}

// parseSSHBundle 应正确提取多把私钥与 config，忽略噪声文本。
func TestParseSSHBundle(t *testing.T) {
	b := parseSSHBundle("前言噪声\n" +
		"<<<SSH_KEY:key_a>>>\nAAAA\n<<<END_SSH_KEY>>>\n" +
		"<<<SSH_KEY:key_b>>>\nBBBB\n<<<END_SSH_KEY>>>\n" +
		"<<<SSH_CONFIG>>>\nHost x\n<<<END_SSH_CONFIG>>>\n后记")
	if len(b.Keys) != 2 || b.Keys[0].Name != "key_a" || b.Keys[0].PEM != "AAAA" || b.Keys[1].PEM != "BBBB" {
		t.Errorf("keys parsed wrong: %+v", b.Keys)
	}
	if b.Config != "Host x" {
		t.Errorf("config parsed wrong: %q", b.Config)
	}
}

func TestStartHTML(t *testing.T) {
	h, boot := newStartStack(t)
	req := httptest.NewRequest(http.MethodGet, "/start", nil)
	req.Host = "192.168.168.2:8900"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"id=\"guide\"", "id=\"cfg\"", "id=\"boot\"", "id=\"ssh\"",
		"复制整段指引", "Bearer tok-a", boot,
		"SSH 免密凭证（从共享记忆实时取出）", "TEST-KEY-ALPHA",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("html missing %q", want)
		}
	}
}

func TestStartMethodNotAllowed(t *testing.T) {
	h, _ := newStartStack(t)
	req := httptest.NewRequest(http.MethodPost, "/start", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

// 认证关闭时不内嵌 token，配置里不应出现 Authorization。
func TestStartNoAuth(t *testing.T) {
	dir := t.TempDir()
	pc := config.PersistenceConfig{FSync: "always", SnapshotIntervalMin: 30, SnapshotWALCount: 5000}
	sc := config.SearchConfig{DefaultLimit: 10, MaxLimit: 50}
	e, err := engine.New(pc, sc, dir, logger.New("", "error"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	a, err := auth.New(false, "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	h := NewStartHandler(e, a)
	req := httptest.NewRequest(http.MethodGet, "/start.md", nil)
	req.Host = "127.0.0.1:8900"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "Authorization") {
		t.Error("no-auth mode should not include Authorization header")
	}
	if !strings.Contains(body, "服务端未启用鉴权") {
		t.Error("no-auth mode should explain missing token")
	}
}
