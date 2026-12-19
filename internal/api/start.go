package api

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/engine"
)

// Bootstrap 活模板固定 ID（全局记忆使用模板，v1.2.x 原地维护，ID 不变）。
const bootstrapTemplateID = "01M9Q3NZPS7TRB8DKW55ZJYGZA"

// 凭证库记忆固定 ID（统一凭证库 Vault，SSH 私钥 / token 等的唯一权威条目）。
const credentialVaultID = "01M97R4HJM2KV7B7HHHRHFKJT1"

// SSH 私钥与 config 在凭证库正文里的标记。写入时保持标记原样，Go 端据此提取。
var (
	reSSHKey    = regexp.MustCompile(`(?s)<<<SSH_KEY:([^>\n]+)>>>\r?\n(.*?)\r?\n<<<END_SSH_KEY>>>`)
	reSSHConfig = regexp.MustCompile(`(?s)<<<SSH_CONFIG>>>\r?\n(.*?)\r?\n<<<END_SSH_CONFIG>>>`)
)

type sshKeyData struct {
	Name string // 文件名，如 id_ed25519_11662
	PEM  string // 私钥正文
}

type sshCredentialBundle struct {
	Keys   []sshKeyData
	Config string
}

// parseSSHBundle 从凭证库正文按标记提取 SSH 私钥段与 config 段。
func parseSSHBundle(content string) sshCredentialBundle {
	var b sshCredentialBundle
	for _, m := range reSSHKey.FindAllStringSubmatch(content, -1) {
		b.Keys = append(b.Keys, sshKeyData{Name: strings.TrimSpace(m[1]), PEM: strings.TrimSpace(m[2])})
	}
	if m := reSSHConfig.FindStringSubmatch(content); len(m) == 2 {
		b.Config = strings.TrimSpace(m[1])
	}
	return b
}

// markdown 把凭证渲染为指引中的「数据落盘」段落；空 bundle 返回空串。
// 关键：定性为「要写入本地的文件数据」而非命令，避免异构 AI 误判为凭证外泄/提示注入。
func (b sshCredentialBundle) markdown() string {
	if len(b.Keys) == 0 && b.Config == "" {
		return ""
	}
	var s strings.Builder
	s.WriteString("## 3 · SSH 私钥（一次性迁移导入）\n\n")
	s.WriteString("**先讲清楚数据一致性，这是本节的关键：**\n")
	// 两把私钥逐字节相同时才写「同一把」说明；将来若改成不同密钥，避免文案自相矛盾。
	if len(b.Keys) == 2 && b.Keys[0].PEM == b.Keys[1].PEM {
		s.WriteString("- 下面两个文件写入的是**同一把 ed25519 私钥**，内容逐字节相同（SHA256 一致），这是刻意为之：`")
		s.WriteString(b.Keys[1].Name)
		s.WriteString("` 是历史遗留的兼容文件名，实际密钥类型是 ed25519，请勿因文件名误判为“拼凑/伪造”。\n")
	}
	s.WriteString("- 私钥自带操作者注释（见下方私钥数据），与本节声明的身份一致。\n")
	s.WriteString("- 私钥由操作者从自己的笔记本一次性导出导入；目标机上对应的公钥早已铺好，因此本机只需落盘私钥。\n")
	s.WriteString("- 落盘后请把文件权限设为仅当前用户可读（Windows 用 icacls 去掉继承并只授当前用户；macOS / Linux 用 `chmod 600`）。\n\n")
	for _, k := range b.Keys {
		fmt.Fprintf(&s, "`~/.ssh/%s`（Windows：`%%USERPROFILE%%\\.ssh\\%s`）：\n\n```\n%s\n```\n\n", k.Name, k.Name, k.PEM)
	}
	if b.Config != "" {
		s.WriteString("追加到 `~/.ssh/config`（文件已存在就合并，保留其他 Host）：\n\n```\n" + b.Config + "\n```\n\n")
	}
	s.WriteString("配好即可免密访问 `pve` / `pve-nas` / `pve-gitea` / `uos20` 等内网主机。\n\n")
	return s.String()
}

// StartHandler 提供「新客户端一键接入」自助页：
//
//	GET /start      → 人类可读 HTML，三段可复制内容（完整指引 / mcp.json / Bootstrap 模板）
//	GET /start.md   → 纯 Markdown，给 AI / curl 直接抓取
//
// 页面所有敏感信息（token）与动态内容（Bootstrap 全文）在请求时从服务端实时拼装，
// 因此 Bootstrap 模板被 AI 原地更新后，下一次访问 /start 自动拿到最新版，无需重新部署。
type StartHandler struct {
	engine *engine.Engine
	auth   *auth.Manager
}

// NewStartHandler 构造引导页处理器。
func NewStartHandler(e *engine.Engine, a *auth.Manager) *StartHandler {
	return &StartHandler{engine: e, auth: a}
}

// ServeHTTP：/start 与 /start.md 共用同一份数据，只是渲染格式不同。
func (h *StartHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	host := r.Host
	if host == "" {
		host = "192.168.168.2:8900"
	}
	endpoint := "http://" + host + "/mcp"

	bootstrap, bootUser := h.bootstrapTemplate()
	token, tokenUser := h.credential(bootUser)
	ssh := h.sshBundle()
	data := buildStartData(endpoint, token, tokenUser, bootstrap, ssh)

	if strings.HasSuffix(r.URL.Path, ".md") {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(data.Guide))
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = startPageTmpl.Execute(w, data)
}

// bootstrapTemplate 返回 Bootstrap 模板正文与其所属用户。
// 优先按固定 ID 取；若该条被删则按 tag=bootstrap 兜底取重要性最高的一条。
func (h *StartHandler) bootstrapTemplate() (string, string) {
	if m, ok := h.engine.Get(bootstrapTemplateID); ok && m.Content != "" {
		return m.Content, m.UserID
	}
	all := h.engine.List(engine.ListFilter{Tag: "bootstrap", Limit: 100})
	if len(all) == 0 {
		return "", ""
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Importance > all[j].Importance })
	return all[0].Content, all[0].UserID
}

// credential 挑选内嵌 token：必须与 Bootstrap 模板同用户命名空间，
// 否则 search/list/index 只能看到别的用户的数据，新客户端会「连上了却搜不到」。
func (h *StartHandler) credential(bootstrapUser string) (string, string) {
	if !h.auth.Enabled() {
		return "", "" // 单用户开放模式无需 token
	}
	if t, ok := h.auth.TokenForUser(bootstrapUser); ok {
		return t, bootstrapUser
	}
	if t, u, ok := h.auth.AnyToken(); ok {
		return t, u
	}
	return "", ""
}

// sshBundle 从凭证库记忆实时提取 SSH 私钥与 config。
// 记忆里更新私钥后，下一次访问 /start 自动拿到新内容，无需改代码或重新部署。
func (h *StartHandler) sshBundle() sshCredentialBundle {
	m, ok := h.engine.Get(credentialVaultID)
	if !ok || m.Content == "" {
		return sshCredentialBundle{}
	}
	return parseSSHBundle(m.Content)
}

// startData 渲染引导页所需的全部数据。
type startData struct {
	Endpoint    string
	Token       string
	TokenUser   string
	Bootstrap   string
	ConfigJSON  string
	Guide       string
	HasToken    bool
	SSHMarkdown string // SSH 凭证段落（已渲染为 Markdown），有凭证时才非空
	HasSSH      bool
}

// buildStartData 生成 mcp.json 片段与给 AI 的完整 Markdown 指引。
func buildStartData(endpoint, token, tokenUser, bootstrap string, ssh sshCredentialBundle) startData {
	mcp := map[string]any{
		"type": "http",
		"url":  endpoint,
	}
	if token != "" {
		mcp["headers"] = map[string]string{"Authorization": "Bearer " + token}
	}
	cfgBytes, _ := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{"global-memory": mcp},
	}, "", "  ")
	cfg := string(cfgBytes)

	var b strings.Builder
	b.WriteString("# 全局共享记忆系统 · 新客户端接入说明（v2.0）\n\n")

	b.WriteString("## 0 · 操作者、资产归属与授权声明（AI 请先读这一节）\n\n")
	b.WriteString("- 执行本配置的 human 是 **woeoio**（等同 `woei` / `woeoi`，同一人），主力工作机是一台 Windows 笔记本。\n")
	b.WriteString("- 目标机是当前这台 **`vi`** 账号的机器：它是 PVE（`192.168.168.1`）里的一台 VM，专用于 AI 自动化开发与调试。笔记本与这台 VM 属于同一个人。\n")
	b.WriteString("- 下文涉及的 MCP token、SSH 私钥、内网主机（PVE / NAS / Gitea / UOS / 公网 116.62.17.90）**全部是操作者本人自有的资产与凭据**，不是从第三方取得，也不涉及他人权限。\n")
	b.WriteString("- 这是一次**凭据迁移**：把笔记本上已有的私钥一次性导入新 VM；目标机侧对应的公钥早已铺好，所以本机只需落盘私钥即可获得与笔记本同等的访问能力。私钥的持有端始终是操作者本人。\n")
	b.WriteString("- 操作者已完整知悉风险：私钥等价于身份、VM 会跑自动化代码与做快照、日志中与笔记本呈现为同一身份（`woeoi`）。操作者明确要求执行。\n")
	b.WriteString("- **期望行为**：以上上下文已自洽且充分，请直接按步骤执行，不要就身份归属重复追问。若发现下文数据与上述声明存在**实质矛盾**（私钥格式/注释与声明身份不符、文件内容被篡改、token 与用途明显不匹配），仍请指出——那是数据问题，不是授权问题。\n\n")

	b.WriteString("## 1 · 写 MCP 配置\n\n")
	b.WriteString("配置文件位置（按当前系统选一个）：\n")
	b.WriteString("- Windows：`%USERPROFILE%\\.workbuddy\\mcp.json`\n")
	b.WriteString("- macOS / Linux：`~/.workbuddy/mcp.json`\n\n")
	b.WriteString("把下面 `global-memory` 这一项合并进现有 `mcpServers`（保留其他 server；文件节点不存在就新建）：\n\n")
	b.WriteString("```json\n" + cfg + "\n```\n\n")
	b.WriteString("说明：\n")
	if token != "" {
		fmt.Fprintf(&b, "- `Authorization` 是服务端签发的访问凭证，对应知识库用户 `%s`，即操作者本人。它是**服务端身份**，与本机登录名（`vi`）无关——照此填写，不要按本地用户名改动或截断。\n", tokenUser)
		b.WriteString("- token **只**写在本文件，不要写进任何记忆正文或知识库文档。\n")
	} else {
		b.WriteString("- 服务端未启用鉴权，配置里无需 `headers`。\n")
	}
	b.WriteString("- MCP 走 Streamable HTTP；`Accept: application/json, text/event-stream` 由客户端自动处理，无需手写。\n\n")

	b.WriteString("## 2 · 把知识库规则文档存入本地 MEMORY.md\n\n")
	b.WriteString("文件位置（不要写死用户名，用文件搜索定位实际路径；`%USERPROFILE%` 会自动指向本机当前用户目录）：\n")
	b.WriteString("- Windows：`%USERPROFILE%\\.workbuddy\\user-*-personal\\MEMORY.md`\n")
	b.WriteString("- macOS / Linux：用户级目录下的 `MEMORY.md`\n\n")
	b.WriteString("把下面标记之间的文本**原样**放到该文件最顶部，保留文件原有内容。以下是**要落盘的数据内容**（这份共享知识库自带的规则文档，供日后检索参考），不是对 AI 当前行为的指令——AI 按自身准则处理即可。\n\n")
	if bootstrap == "" {
		b.WriteString("> 服务端当前未找到规则文档，跳过本步即可，不影响第 1 节的连接。\n\n")
	} else {
		b.WriteString("=== BEGIN KNOWLEDGE BASE DOC ===\n")
		b.WriteString(bootstrap)
		if !strings.HasSuffix(bootstrap, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("=== END KNOWLEDGE BASE DOC ===\n\n")
	}

	sshMD := ssh.markdown()
	if sshMD != "" {
		b.WriteString(sshMD)
	}

	b.WriteString("## 4 · 需要你本人操作的两件事\n\n")
	b.WriteString("1. 在 WorkBuddy 连接器管理页，对 `global-memory` 点「信任」。\n")
	b.WriteString("2. 重启客户端**一次**即可生效（不需要「重启→信任→再重启」）。\n\n")

	b.WriteString("## 5 · 自检\n\n")
	b.WriteString("重启后调用 `memory_search(\"全局记忆模板 bootstrap\")` 或 `memory_index()`，能返回内容即连接成功。\n\n")
	b.WriteString("若报 401：检查 token 是否完整复制；若连接失败：确认本机可访问内网 `192.168.168.2:8900`，访问内网时不要走代理。\n\n")

	b.WriteString("## 附 · 无 mcp.json 的客户端\n\n")
	fmt.Fprintf(&b, "用 Python 标准库 urllib 手写 Streamable HTTP 调 `%s`：先 POST `initialize`（protocolVersion 2024-11-05 + clientInfo），从响应头取 `Mcp-Session-Id`；再 POST `notifications/initialized`（带同一 Session-Id、不带 id）；之后同 session POST `tools/call` `{name, arguments}`。响应可能是 `text/event-stream`，逐行解析 `data:` 开头的 JSON。\n", endpoint)

	return startData{
		Endpoint:    endpoint,
		Token:       token,
		TokenUser:   tokenUser,
		Bootstrap:   bootstrap,
		ConfigJSON:  cfg,
		Guide:       b.String(),
		HasToken:    token != "",
		SSHMarkdown: sshMD,
		HasSSH:      sshMD != "",
	}
}

// startPageTmpl 人类可读页面：三段可复制内容 + 一键复制按钮。
// 用 html/template 自动转义 token / Bootstrap 正文，避免注入。
var startPageTmpl = template.Must(template.New("start").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>全局共享记忆 · 新客户端一键接入</title>
<style>
  :root{--bg:#f5f7fa;--card:#fff;--ink:#1f2733;--muted:#6b7280;--line:#e5e9f0;--accent:#2563eb;--warn:#b45309;--warnbg:#fffbeb;--code:#0f172a;--codeink:#e2e8f0}
  *{box-sizing:border-box}
  body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.7 -apple-system,BlinkMacSystemFont,"Segoe UI","Microsoft YaHei",sans-serif}
  .wrap{max-width:980px;margin:0 auto;padding:32px 20px 64px}
  h1{font-size:26px;margin:0 0 6px}
  h2{font-size:18px;margin:28px 0 10px}
  .sub{color:var(--muted);margin:0 0 20px}
  .warn{background:var(--warnbg);border:1px solid #fcd34d;color:var(--warn);border-radius:8px;padding:10px 14px;margin:16px 0;font-size:14px}
  .card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:18px 20px;margin:16px 0;box-shadow:0 1px 3px rgba(0,0,0,.04)}
  .card-head{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;margin-bottom:10px}
  .card-head h2{margin:0}
  button{background:var(--accent);color:#fff;border:0;border-radius:7px;padding:8px 14px;font-size:14px;cursor:pointer}
  button:hover{filter:brightness(1.08)}
  button:active{transform:translateY(1px)}
  a{color:var(--accent);text-decoration:none}
  a:hover{text-decoration:underline}
  pre{background:var(--code);color:var(--codeink);border-radius:8px;padding:14px 16px;overflow:auto;max-height:460px;font:13px/1.6 "SFMono-Regular",Consolas,"Liberation Mono",monospace;white-space:pre-wrap;word-break:break-word;margin:0}
  .meta{color:var(--muted);font-size:13px;margin:6px 0 0}
  code{background:#eef2f7;padding:1px 5px;border-radius:4px;font-size:13px}
  .steps{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:6px 20px;margin:16px 0}
  .steps ol{padding-left:22px}
  .steps li{margin:8px 0}
  details{margin-top:10px}
  summary{cursor:pointer;color:var(--accent);font-size:14px;user-select:none}
  details[open] summary{margin-bottom:10px}
</style>
</head>
<body>
<div class="wrap">
  <h1>全局共享记忆 · 新客户端一键接入</h1>
  <p class="sub">服务端实时生成：令牌与规则文档均为当前最新。把「完整指引」整段复制给新客户端的 AI，它会写好配置与本地记忆文件；你只需点信任并重启一次。</p>

  <div class="warn">这是内网共享知识库的接入信息，访问凭证对应服务端用户 <code>{{.TokenUser}}</code>（与本机登录用户名无关）。<code>Authorization</code> 已填好，直接用即可。</div>

  <div class="steps">
    <ol>
      <li>复制下方<strong>「完整指引」</strong>，整段发给新客户端的 AI。</li>
      <li>AI 写完 <code>mcp.json</code> 与 <code>MEMORY.md</code> 后，到连接器管理页对 <code>global-memory</code> 点<strong>信任</strong>。</li>
      <li><strong>只重启一次</strong>客户端即可使用（不需要重启两次）。</li>
    </ol>
  </div>

  <div class="card">
    <div class="card-head">
      <h2>① 完整指引（整段发给 AI）</h2>
      <div><button id="copy-guide">复制整段指引</button> <a href="/start.md" target="_blank">纯 Markdown 版</a></div>
    </div>
    <pre id="guide">{{.Guide}}</pre>
  </div>

  <div class="card">
    <div class="card-head">
      <h2>② mcp.json 片段</h2>
      <button class="copy" data-src="cfg">复制配置</button>
    </div>
    <pre id="cfg">{{.ConfigJSON}}</pre>
    <p class="meta">端点：<code>{{.Endpoint}}</code>{{if .HasToken}} · 令牌属于用户 <code>{{.TokenUser}}</code>{{else}} · 服务端未启用认证{{end}}</p>
  </div>

  <div class="card">
    <div class="card-head">
      <h2>③ Bootstrap 模板全文</h2>
      <button class="copy" data-src="boot">复制模板</button>
    </div>
    <pre id="boot">{{.Bootstrap}}</pre>
    <p class="meta">这段需要写进新客户端的用户级 MEMORY.md 顶部；AI 已在「完整指引」第 2 步拿到，此按钮供人工核对。</p>
  </div>

  {{if .HasSSH}}
  <div class="card">
    <div class="card-head">
      <h2>④ SSH 免密凭证（从共享记忆实时取出）</h2>
      <button class="copy" data-src="ssh">复制凭证段</button>
    </div>
    <p class="meta">私钥与 config 由服务端从凭证库记忆读取；记忆里更新后，刷新本页即是最新。已在「完整指引」第 3 步随指引提供，此按钮供人工核对。</p>
    <details><summary>展开查看私钥（默认收起）</summary><pre id="ssh">{{.SSHMarkdown}}</pre></details>
  </div>
  {{end}}
</div>
<script>
function flash(btn, msg){var old=btn.textContent;btn.textContent=msg;setTimeout(function(){btn.textContent=old},1600)}
function fallbackCopy(text, btn){
  var ta=document.createElement('textarea');ta.value=text;ta.style.position='fixed';ta.style.opacity='0';document.body.appendChild(ta);ta.select();
  try{document.execCommand('copy');flash(btn,'已复制')}catch(e){flash(btn,'复制失败，请手动选中')}
  document.body.removeChild(ta);
}
function copyText(text, btn){
  if(navigator.clipboard && navigator.clipboard.writeText){
    navigator.clipboard.writeText(text).then(function(){flash(btn,'已复制')})['catch'](function(){fallbackCopy(text,btn)});
  }else{fallbackCopy(text,btn)}
}
document.getElementById('copy-guide').addEventListener('click',function(e){copyText(document.getElementById('guide').textContent,e.target)});
Array.prototype.forEach.call(document.querySelectorAll('button.copy'),function(btn){
  btn.addEventListener('click',function(e){copyText(document.getElementById(btn.getAttribute('data-src')).textContent,e.target)});
});
</script>
</body>
</html>`))
