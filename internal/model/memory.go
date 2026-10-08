// Package model 定义记忆条目结构与校验。
package model

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// 记忆类型常量
const (
	TypeSemantic   = "semantic"   // 稳定事实、用户偏好、领域知识
	TypeEpisodic   = "episodic"   // 事件、交互历史、项目进展
	TypeProcedural = "procedural" // 操作模式、工作流、经验套路
)

// ValidTypes 合法类型集合
var ValidTypes = map[string]bool{
	TypeSemantic: true, TypeEpisodic: true, TypeProcedural: true,
}

// Memory 记忆条目（权威内存状态的一个节点）。
type Memory struct {
	ID          string    `json:"id"`
	Content     string    `json:"content"`
	Type        string    `json:"type"`
	Scope       string    `json:"scope"`
	UserID      string    `json:"user_id"`
	Tags        []string  `json:"tags,omitempty"`
	Importance  float64   `json:"importance"`
	Source      string    `json:"source,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	AccessAt    time.Time `json:"access_at"`
	AccessCount int       `json:"access_count"`
}

// NewID 生成按时间有序的 ULID。
func NewID() string {
	return ulid.MustNew(ulid.Now(), rand.Reader).String()
}

// Validate 写入前校验与规范化。
func (m *Memory) Validate() error {
	if m.Content == "" {
		return errors.New("content is required")
	}
	if len(m.Content) > 64*1024 {
		return errors.New("content too large (max 64KB)")
	}
	if m.Type == "" {
		m.Type = TypeSemantic
	}
	if !ValidTypes[m.Type] {
		return fmt.Errorf("invalid type %q (semantic|episodic|procedural)", m.Type)
	}
	if m.Scope == "" {
		m.Scope = "global"
	}
	if m.Importance < 0 {
		m.Importance = 0
	}
	if m.Importance > 1 {
		m.Importance = 1
	}
	if m.Tags == nil {
		m.Tags = []string{}
	}
	for i, t := range m.Tags {
		if len(t) > 64 {
			return errors.New("tag too long (max 64 chars)")
		}
		m.Tags[i] = toLowerASCII(t)
	}
	return nil
}

func toLowerASCII(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}
