// Package api 提供 REST 与 MCP 两种接入协议。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"global-ai-memory/internal/auth"
	"global-ai-memory/internal/engine"
	"global-ai-memory/internal/model"
)

// Server REST 路由装配。
type Server struct {
	engine *engine.Engine
	auth   *auth.Manager
}

// NewServer 创建 REST 服务。
func NewServer(e *engine.Engine, a *auth.Manager) *Server {
	return &Server{engine: e, auth: a}
}

// Router 构建 gin 路由。
func (s *Server) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/api/v1/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := r.Group("/api/v1", s.auth.GinMiddleware())
	{
		api.POST("/memories", s.createMemory)
		api.GET("/memories/:id", s.getMemory)
		api.PATCH("/memories/:id", s.updateMemory)
		api.GET("/memories", s.listMemories)
		api.DELETE("/memories/:id", s.deleteMemory)
		api.POST("/search", s.search)
		api.GET("/stats", s.stats)
		api.POST("/snapshot", s.snapshot)
	}
	return r
}

func userOf(c *gin.Context) string { return c.GetString("user") }

// ---------- handlers ----------

type memoryReq struct {
	Content    string   `json:"content" binding:"required"`
	Type       string   `json:"type"`
	Scope      string   `json:"scope"`
	Tags       []string `json:"tags"`
	Importance float64  `json:"importance"`
	Source     string   `json:"source"`
}

func (s *Server) createMemory(c *gin.Context) {
	var req memoryReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	m := &model.Memory{
		Content:    req.Content,
		Type:       req.Type,
		Scope:      req.Scope,
		UserID:     userOf(c),
		Tags:       req.Tags,
		Importance: req.Importance,
		Source:     req.Source,
	}
	if err := s.engine.Upsert(m); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (s *Server) getMemory(c *gin.Context) {
	id := c.Param("id")
	m, ok := s.engine.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	user := userOf(c)
	if m.UserID != user && !s.auth.IsAdmin(user) {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your memory"})
		return
	}
	c.JSON(http.StatusOK, m)
}

// updateReq 部分更新请求：指针字段区分「未提供」与「显式置零/清空」。
type updateReq struct {
	Content    *string   `json:"content"`
	Type       *string   `json:"type"`
	Scope      *string   `json:"scope"`
	Tags       *[]string `json:"tags"`
	Importance *float64  `json:"importance"`
	Source     *string   `json:"source"`
}

func (s *Server) updateMemory(c *gin.Context) {
	id := c.Param("id")
	m, ok := s.engine.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	user := userOf(c)
	if m.UserID != user && !s.auth.IsAdmin(user) {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your memory"})
		return
	}
	var req updateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.engine.Update(id, engine.UpdatePatch{
		Content: req.Content, Type: req.Type, Scope: req.Scope,
		Tags: req.Tags, Importance: req.Importance, Source: req.Source,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (s *Server) listMemories(c *gin.Context) {
	f := engine.ListFilter{
		Type:   c.Query("type"),
		Scope:  c.Query("scope"),
		Tag:    c.Query("tag"),
		Limit:  atoiDefault(c.Query("limit"), 50),
		Offset: atoiDefault(c.Query("offset"), 0),
	}
	user := userOf(c)
	if !s.auth.IsAdmin(user) {
		f.UserID = user
	}
	c.JSON(http.StatusOK, gin.H{"memories": s.engine.List(f)})
}

func (s *Server) deleteMemory(c *gin.Context) {
	id := c.Param("id")
	m, ok := s.engine.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	user := userOf(c)
	if m.UserID != user && !s.auth.IsAdmin(user) {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your memory"})
		return
	}
	if _, err := s.engine.Delete(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

type searchReq struct {
	Query string   `json:"query"`
	Type  string   `json:"type"`
	Scope string   `json:"scope"`
	Tags  []string `json:"tags"`
	Limit int      `json:"limit"`
}

func (s *Server) search(c *gin.Context) {
	var req searchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	q := engine.SearchQuery{
		UserID: userOf(c),
		Query:  req.Query,
		Type:   req.Type,
		Scope:  req.Scope,
		Tags:   req.Tags,
		Limit:  req.Limit,
	}
	if s.auth.IsAdmin(q.UserID) && c.Query("all") == "1" {
		// admin 可指定跨用户检索
		if u := c.Query("user"); u != "" {
			q.UserID = u
		}
	}
	c.JSON(http.StatusOK, gin.H{"results": s.engine.Search(q)})
}

func (s *Server) stats(c *gin.Context) {
	user := userOf(c)
	scope := ""
	if !s.auth.IsAdmin(user) {
		scope = user
	}
	c.JSON(http.StatusOK, s.engine.StatsFor(scope))
}

func (s *Server) snapshot(c *gin.Context) {
	if !s.auth.IsAdmin(userOf(c)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin only"})
		return
	}
	if err := s.engine.Snapshot(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"snapshot": "ok"})
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}
