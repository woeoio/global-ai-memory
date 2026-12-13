package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"global-ai-memory/internal/config"
	"global-ai-memory/internal/logger"
	"global-ai-memory/internal/model"
)

// Engine 完全内存记忆引擎：内存为权威状态，WAL+Snapshot 保证崩溃安全。
// 读路径只碰内存；写路径 WAL 先行。
type Engine struct {
	mu     sync.RWMutex
	mems   map[string]*model.Memory       // id -> memory
	byUser map[string]map[string]struct{} // user -> id set
	index  map[string]map[string]struct{} // token -> id set（倒排）

	qlog *QueryLog // 查询结果日志（命中率统计）

	wal      *WAL
	walCount int
	lastSnap time.Time

	dataDir   string
	fsyncMode string
	cfg       config.PersistenceConfig
	searchCfg config.SearchConfig
	log       *logger.Logger

	stopCh chan struct{}
	wg     sync.WaitGroup
}

// New 创建引擎并从磁盘恢复状态，随后启动后台任务。
func New(cfg config.PersistenceConfig, searchCfg config.SearchConfig, dataDir string, log *logger.Logger) (*Engine, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	e := &Engine{
		mems:      make(map[string]*model.Memory),
		byUser:    make(map[string]map[string]struct{}),
		index:     make(map[string]map[string]struct{}),
		dataDir:   dataDir,
		fsyncMode: cfg.FSync,
		cfg:       cfg,
		searchCfg: searchCfg,
		log:       log,
		lastSnap:  time.Now(),
		stopCh:    make(chan struct{}),
	}

	if err := e.recover(); err != nil {
		return nil, err
	}

	w, err := OpenWAL(walPath(dataDir), cfg.FSync)
	if err != nil {
		return nil, err
	}
	e.wal = w

	// 上次 compact 中断（wal.old 已在 recover 清理），或 WAL 过长 → 启动即 compact 固化
	if e.walCount >= cfg.SnapshotWALCount {
		if err := e.compact(); err != nil {
			return nil, fmt.Errorf("startup compact: %w", err)
		}
	}

	// 查询日志：仅统计用途，打开失败降级为不记录，不影响主服务
	if ql, err := OpenQueryLog(filepath.Join(dataDir, "query_log.jsonl")); err != nil {
		log.Errorf("query log disabled: %v", err)
	} else {
		e.qlog = ql
	}

	e.startBackground()
	return e, nil
}

// startBackground 启动 interval fsync 与定时 compact 检查。
func (e *Engine) startBackground() {
	e.wg.Add(2)
	go func() { // 周期 fsync（interval 模式）
		defer e.wg.Done()
		if e.fsyncMode != "interval" {
			return
		}
		t := time.NewTicker(time.Duration(e.cfg.FSyncIntervalMs) * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				_ = e.wal.Sync()
			case <-e.stopCh:
				_ = e.wal.Sync()
				return
			}
		}
	}()
	go func() { // 定时 compact 检查
		defer e.wg.Done()
		interval := time.Duration(e.cfg.SnapshotIntervalMin) * time.Minute
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				e.mu.RLock()
				count := e.walCount
				idle := time.Since(e.lastSnap) >= interval
				e.mu.RUnlock()
				if count >= e.cfg.SnapshotWALCount || (idle && count > 0) {
					if err := e.compact(); err != nil {
						e.log.Errorf("auto compact failed: %v", err)
					}
				}
			case <-e.stopCh:
				return
			}
		}
	}()
}

// Close 优雅停机：停止后台任务 → 最终 WAL 刷盘 → 最终快照 → 关闭查询日志。
func (e *Engine) Close() error {
	close(e.stopCh)
	e.wg.Wait()
	if err := e.wal.Sync(); err != nil {
		e.log.Errorf("final wal sync: %v", err)
	}
	// 有未固化写入时做最终快照，保证下次启动零重放
	e.mu.RLock()
	dirty := e.walCount > 0
	e.mu.RUnlock()
	if dirty {
		if err := e.compact(); err != nil {
			e.log.Errorf("final compact: %v", err)
			_ = e.closeQueryLog()
			return e.wal.Close()
		}
	}
	_ = e.closeQueryLog()
	return e.wal.Close()
}

func (e *Engine) closeQueryLog() error {
	if e.qlog != nil {
		return e.qlog.Close()
	}
	return nil
}

// ---------- 内存索引维护（仅在持写锁时调用） ----------

// applyToMemory 幂等地将记忆写入内存与索引（恢复 + upsert 共用）。
func (e *Engine) applyToMemory(m model.Memory) {
	if old, ok := e.mems[m.ID]; ok {
		e.unindex(old)
	}
	cp := m
	e.mems[m.ID] = &cp
	set, ok := e.byUser[m.UserID]
	if !ok {
		set = make(map[string]struct{})
		e.byUser[m.UserID] = set
	}
	set[m.ID] = struct{}{}
	e.indexTokens(&cp)
}

// removeFromMemory 从内存与索引移除。
func (e *Engine) removeFromMemory(id string) {
	if old, ok := e.mems[id]; ok {
		e.unindex(old)
		if set := e.byUser[old.UserID]; set != nil {
			delete(set, id)
		}
	}
	delete(e.mems, id)
}

// unindex 移除旧记忆的倒排与用户索引（由 applyToMemory 调用，mems 中仍持有）。
func (e *Engine) unindex(m *model.Memory) {
	for _, tok := range tokenize(m.Content) {
		if set := e.index[tok]; set != nil {
			delete(set, m.ID)
			if len(set) == 0 {
				delete(e.index, tok)
			}
		}
	}
	for _, tag := range m.Tags {
		if set := e.index[tag]; set != nil {
			delete(set, m.ID)
			if len(set) == 0 {
				delete(e.index, tag)
			}
		}
	}
}

// indexTokens 建立倒排：content 分词 + tags 文本（tag 可直接被 query 命中）。
func (e *Engine) indexTokens(m *model.Memory) {
	for _, tok := range tokenize(m.Content) {
		set, ok := e.index[tok]
		if !ok {
			set = make(map[string]struct{})
			e.index[tok] = set
		}
		set[m.ID] = struct{}{}
	}
	for _, tag := range m.Tags {
		set, ok := e.index[tag]
		if !ok {
			set = make(map[string]struct{})
			e.index[tag] = set
		}
		set[m.ID] = struct{}{}
	}
}

// ---------- 对外 CRUD ----------

// ErrNotFound 记忆不存在。
var ErrNotFound = errors.New("memory not found")

// Upsert 写入记忆：WAL 先行 → 更新内存 → 检查 compact 阈值。
// m.ID 为空时自动生成（新建）；非空时为幂等覆盖更新。
func (e *Engine) Upsert(m *model.Memory) error {
	if m.ID == "" {
		m.ID = model.NewID()
		now := time.Now().UTC()
		m.CreatedAt, m.UpdatedAt, m.AccessAt = now, now, now
	} else {
		now := time.Now().UTC()
		if old, ok := e.Get(m.ID); ok { // 更新保留创建信息
			if m.CreatedAt.IsZero() {
				m.CreatedAt = old.CreatedAt
			}
			if m.AccessAt.IsZero() {
				m.AccessAt = old.AccessAt
			}
			if m.AccessCount == 0 {
				m.AccessCount = old.AccessCount
			}
		}
		m.UpdatedAt = now
	}
	if err := m.Validate(); err != nil {
		return err
	}

	e.mu.Lock()
	// WAL 先行：写盘成功才改内存
	if err := e.wal.Append(walRecord{Op: OpUpsert, Mem: m}); err != nil {
		e.mu.Unlock()
		return fmt.Errorf("wal append: %w", err)
	}
	e.applyToMemory(*m)
	e.walCount++
	count := e.walCount
	e.mu.Unlock()

	if count >= e.cfg.SnapshotWALCount { // 阈值触发异步 compact
		if err := e.compact(); err != nil {
			e.log.Errorf("compact after upsert failed: %v", err)
		}
	}
	return nil
}

// UpdatePatch 原地更新时允许改动的字段。nil 表示"不修改该字段"，
// 用指针区分「未提供」与「显式置零/清空」，实现真正的部分更新（PATCH 语义）。
type UpdatePatch struct {
	Content    *string
	Type       *string
	Scope      *string
	Tags       *[]string
	Importance *float64
	Source     *string
}

// Update 原地更新一条记忆：ID 保持不变，未提供的字段保留原值，
// CreatedAt/UserID/AccessAt/AccessCount 等归属与统计字段一律不动，仅刷新 UpdatedAt。
// 与 Upsert 的区别：Upsert 是整条覆盖（调用方必须传完整对象），Update 是部分更新，
// 供 AI 客户端「改一条记忆的某几个字段」而不丢失其余字段。
// 复用 OpUpsert 写 WAL（同 ID 覆盖即更新），恢复/快照逻辑无需改动，完全向后兼容。
func (e *Engine) Update(id string, p UpdatePatch) (model.Memory, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	old, ok := e.mems[id]
	if !ok {
		return model.Memory{}, ErrNotFound
	}
	m := *old // 拷贝；下面按需覆盖字段

	if p.Content != nil {
		m.Content = *p.Content
	}
	if p.Type != nil {
		m.Type = *p.Type
	}
	if p.Scope != nil {
		m.Scope = *p.Scope
	}
	if p.Tags != nil {
		m.Tags = append([]string(nil), (*p.Tags)...) // 复制，避免共享底层数组
	}
	if p.Importance != nil {
		m.Importance = *p.Importance
	}
	if p.Source != nil {
		m.Source = *p.Source
	}
	// 归属/统计字段强制保留旧值，杜绝调用方误改
	m.ID = old.ID
	m.UserID = old.UserID
	m.CreatedAt = old.CreatedAt
	m.AccessAt = old.AccessAt
	m.AccessCount = old.AccessCount
	m.UpdatedAt = time.Now().UTC()

	if err := m.Validate(); err != nil {
		return model.Memory{}, err
	}
	if err := e.wal.Append(walRecord{Op: OpUpsert, Mem: &m}); err != nil {
		return model.Memory{}, fmt.Errorf("wal append: %w", err)
	}
	e.applyToMemory(m) // 重建倒排索引（内容/标签可能变了）
	e.walCount++
	return m, nil
}

// Delete 按 ID 删除，返回是否删除成功。
func (e *Engine) Delete(id string) (bool, error) {
	e.mu.Lock()
	if _, ok := e.mems[id]; !ok {
		e.mu.Unlock()
		return false, nil
	}
	if err := e.wal.Append(walRecord{Op: OpDelete, ID: id}); err != nil {
		e.mu.Unlock()
		return false, fmt.Errorf("wal append: %w", err)
	}
	e.removeFromMemory(id)
	e.walCount++
	e.mu.Unlock()
	return true, nil
}

// Get 读取单条（纯内存路径）。
func (e *Engine) Get(id string) (model.Memory, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if m, ok := e.mems[id]; ok {
		return *m, true
	}
	return model.Memory{}, false
}

// ListFilter 列表过滤条件。
type ListFilter struct {
	UserID string
	Type   string
	Scope  string
	Tag    string
	Limit  int
	Offset int
}

// List 按过滤条件列出，按 UpdatedAt 倒序。
func (e *Engine) List(f ListFilter) []model.Memory {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]model.Memory, 0, 64)
	for _, m := range e.mems {
		if f.UserID != "" && m.UserID != f.UserID {
			continue
		}
		if f.Type != "" && m.Type != f.Type {
			continue
		}
		if f.Scope != "" && m.Scope != f.Scope {
			continue
		}
		if f.Tag != "" && !hasTag(m.Tags, f.Tag) {
			continue
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if f.Offset < len(out) {
		out = out[f.Offset:]
	} else {
		out = nil
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
}

// Stats 运行统计。
type Stats struct {
	Total      int            `json:"total"`
	ByType     map[string]int `json:"by_type"`
	ByUser     map[string]int `json:"by_user"`
	IndexTerms int            `json:"index_terms"`
	WALCount   int            `json:"wal_count_since_snapshot"`
	LastSnapAt time.Time      `json:"last_snapshot_at"`
}

// StatsFor 统计（可全量或按用户）。
func (e *Engine) StatsFor(userID string) Stats {
	e.mu.RLock()
	defer e.mu.RUnlock()
	st := Stats{
		ByType:     map[string]int{},
		ByUser:     map[string]int{},
		IndexTerms: len(e.index),
		WALCount:   e.walCount,
		LastSnapAt: e.lastSnap,
	}
	for _, m := range e.mems {
		if userID != "" && m.UserID != userID {
			continue
		}
		st.Total++
		st.ByType[m.Type]++
		st.ByUser[m.UserID]++
	}
	return st
}

// Snapshot 手动触发 compact（admin）。
func (e *Engine) Snapshot() error { return e.compact() }

// UserIDs 返回有记忆的用户列表。
func (e *Engine) UserIDs() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]string, 0, len(e.byUser))
	for u := range e.byUser {
		out = append(out, u)
	}
	return out
}

func hasTag(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}
