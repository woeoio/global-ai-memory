package engine

import (
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"global-ai-memory/internal/model"
)

// 检索权重（见 docs/design.md §5）
const (
	wText       = 0.60
	wImportance = 0.25
	wRecency    = 0.15
	recencyTau  = 30 * 24 * time.Hour // 半衰尺度：30 天
)

// SearchQuery 检索请求。
type SearchQuery struct {
	UserID string   // 强制隔离：token 推导
	Query  string   // 检索词（空则按重要性+新近度列出）
	Type   string   // 可选类型过滤
	Scope  string   // 可选 scope 过滤
	Tags   []string // 可选标签过滤（AND 语义）
	Limit  int      // Top-K
}

// ScoredMemory 带得分的记忆。TextScore 为纯词法相关度（0~1），
// 仅供查询日志统计，json:"-" 不出现在 API 响应中。
type ScoredMemory struct {
	model.Memory
	Score     float64 `json:"score"`
	TextScore float64 `json:"-"`
}

// tokenize 分词：CJK 单字 + 相邻 bigram，Latin/数字按词。
// 单字保证"早上喝什么"这类自然查询能靠"喝"字命中"燕麦拿铁"记忆；
// bigram 保证中文两字词（如"证书"、"部署"）精确命中。
func tokenize(s string) []string {
	s = strings.ToLower(s)
	var runes []rune
	var tokens []string
	flush := func() {
		if len(runes) == 0 {
			return
		}
		tokens = append(tokens, string(runes)) // 整段（短英文词组/单词）
		for i := 0; i+2 <= len(runes); i++ {
			tokens = append(tokens, string(runes[i:i+2])) // CJK bigram
		}
		for _, r := range runes {
			if unicode.Is(unicode.Han, r) {
				tokens = append(tokens, string(r)) // CJK 单字
			}
		}
		runes = runes[:0]
	}
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for _, r := range s {
		switch {
		case isWord(r):
			runes = append(runes, r)
		default:
			flush()
		}
	}
	flush()
	return tokens
}

// Search 检索并记录查询结果日志（锁外），供命中率统计。
func (e *Engine) Search(q SearchQuery) []ScoredMemory {
	out := e.search(q)
	e.logQuery(q, out)
	return out
}

// logQuery 追加查询结果记录（空 query 的浏览模式不记录）。
func (e *Engine) logQuery(q SearchQuery, out []ScoredMemory) {
	if e.qlog == nil || strings.TrimSpace(q.Query) == "" {
		return
	}
	rec := QueryRecord{
		TS:     time.Now().UTC(),
		UserID: q.UserID,
		Query:  q.Query,
		N:      len(out),
		HitIDs: []string{},
	}
	if len(out) > 0 {
		rec.TopScore = out[0].Score
		rec.TopText = out[0].TextScore
		for i := 0; i < len(out) && i < 3; i++ {
			rec.HitIDs = append(rec.HitIDs, out[i].ID)
		}
	}
	if err := e.qlog.Append(rec); err != nil {
		e.log.Errorf("query log append: %v", err)
	}
}

// Search 混合评分检索：文本相关性 + 重要性 + 时间新近度。
// 纯内存路径，锁期间完成打分；命中条目就地更新访问统计（不写 WAL，
// 统计字段崩溃后回退到快照值，可接受）。
func (e *Engine) search(q SearchQuery) []ScoredMemory {
	limit := q.Limit
	if limit <= 0 {
		limit = e.searchCfg.DefaultLimit
	}
	if limit > e.searchCfg.MaxLimit {
		limit = e.searchCfg.MaxLimit
	}

	e.mu.Lock() // 写锁：命中后更新 AccessAt/AccessCount
	defer e.mu.Unlock()

	userSet := e.byUser[q.UserID]
	if len(userSet) == 0 {
		return nil
	}

	qTokens := tokenize(q.Query)
	tokenSet := map[string]bool{}
	for _, t := range qTokens {
		tokenSet[t] = true
	}

	// 候选收集：query token 的倒排命中（content 分词与 tag 均可命中）
	type cand struct {
		mem  *model.Memory
		hits float64
	}
	cands := map[string]*cand{}
	for tok := range tokenSet {
		for id := range e.index[tok] {
			if _, ok := userSet[id]; !ok {
				continue
			}
			c, ok := cands[id]
			if !ok {
				m := e.mems[id]
				if m == nil {
					continue
				}
				c = &cand{mem: m}
				cands[id] = c
			}
			c.hits++
		}
	}

	denom := float64(len(tokenSet))
	now := time.Now()
	out := make([]ScoredMemory, 0, limit+8)

	scoreMem := func(m *model.Memory, textScore float64) float64 {
		age := now.Sub(m.UpdatedAt)
		recency := 1.0
		if age > 0 {
			recency = expDecay(age)
		}
		return wText*textScore + wImportance*m.Importance + wRecency*recency
	}

	match := func(m *model.Memory) bool {
		if q.Type != "" && m.Type != q.Type {
			return false
		}
		if q.Scope != "" && m.Scope != q.Scope {
			return false
		}
		for _, want := range q.Tags {
			if !hasTag(m.Tags, want) {
				return false
			}
		}
		return true
	}

	if len(qTokens) == 0 {
		// 无检索词：按重要性+新近度浏览
		for id := range userSet {
			m := e.mems[id]
			if m == nil || !match(m) {
				continue
			}
			out = append(out, ScoredMemory{Memory: *m, Score: scoreMem(m, 0)})
		}
	} else {
		for _, c := range cands {
			if !match(c.mem) {
				continue
			}
			text := c.hits / denom
			if text <= 0 {
				continue
			}
			out = append(out, ScoredMemory{Memory: *c.mem, Score: scoreMem(c.mem, text), TextScore: text})
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}

	// 就地更新访问统计（内存 only）
	for i := range out {
		id := out[i].ID
		if m := e.mems[id]; m != nil {
			m.AccessCount++
			m.AccessAt = now.UTC()
			out[i].AccessCount = m.AccessCount
			out[i].AccessAt = m.AccessAt
		}
	}
	return out
}

// expDecay 时间衰减 exp(-age/τ)。
func expDecay(age time.Duration) float64 {
	return math.Exp(-float64(age) / float64(recencyTau))
}
