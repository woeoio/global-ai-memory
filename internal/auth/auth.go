// Package auth 提供 Bearer Token → UserID 的认证与隔离。
package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// AdminUser 拥有全局视图与运维权限的内置用户。
const AdminUser = "admin"

// DefaultUser 未启用认证时的单用户。
const DefaultUser = "default"

// Manager 认证管理器。
type Manager struct {
	enabled bool
	tokens  map[string]string // token -> userID
}

// New 加载 tokens 文件（JSON: {"<token>": "<userID>"}）。
// enabled=false 时进入单用户宽松模式。
func New(enabled bool, tokensFile string) (*Manager, error) {
	m := &Manager{enabled: enabled, tokens: map[string]string{}}
	if !enabled {
		return m, nil
	}
	data, err := os.ReadFile(tokensFile)
	if err != nil {
		return nil, fmt.Errorf("read tokens file: %w", err)
	}
	if err := json.Unmarshal(data, &m.tokens); err != nil {
		return nil, fmt.Errorf("parse tokens file %s: %w", tokensFile, err)
	}
	if len(m.tokens) == 0 {
		return nil, fmt.Errorf("tokens file %s is empty", tokensFile)
	}
	return m, nil
}

// Enabled 是否启用认证。
func (m *Manager) Enabled() bool { return m.enabled }

// UserFromRequest 从请求解析 user：
//   - 启用认证：Bearer token → userID；无效 token 返回错误
//   - 未启用：恒为 default
func (m *Manager) UserFromRequest(r *http.Request) (string, error) {
	if !m.enabled {
		return DefaultUser, nil
	}
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return "", fmt.Errorf("missing bearer token")
	}
	tok := strings.TrimSpace(h[len(prefix):])
	user, ok := m.tokens[tok]
	if !ok {
		return "", fmt.Errorf("invalid token")
	}
	return user, nil
}

// GinMiddleware gin 认证中间件：将 user 写入 context key "user"。
func (m *Manager) GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, err := m.UserFromRequest(c.Request)
		if err != nil {
			c.Header("WWW-Authenticate", `Bearer realm="global-ai-memory"`)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		}
		c.Set("user", user)
		c.Next()
	}
}

// IsAdmin 判断用户是否管理员。
func IsAdmin(user string) bool { return user == AdminUser }
