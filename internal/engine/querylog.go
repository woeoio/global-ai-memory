package engine

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// QueryRecord 一次带检索词的查询结果记录。
// 用途：评估词法检索命中率（空结果率/低分率），为是否引入向量检索（v2）提供数据依据。
type QueryRecord struct {
	TS       time.Time `json:"ts"`
	UserID   string    `json:"user"`
	Query    string    `json:"query"`
	N        int       `json:"n"` // 返回条数（截断后）
	TopScore float64   `json:"top_score"`
	TopText  float64   `json:"top_text_score"` // Top1 的词法相关度（0~1）
	HitIDs   []string  `json:"hit_ids"`        // Top3 命中 ID
}

// QueryLog append-only JSONL 查询日志：独立小锁，不进 WAL 热路径，不 fsync。
// 崩溃最多丢最后几行或留半行（读取端跳过非法行），对统计场景可接受。
// 体量：每行约 200B，日常使用数月仅数百 KB，暂不做轮转。
type QueryLog struct {
	mu sync.Mutex
	f  *os.File
}

// OpenQueryLog 打开（或创建）查询日志文件，追加模式。
func OpenQueryLog(path string) (*QueryLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &QueryLog{f: f}, nil
}

// Append 追加一条记录（JSON + 换行）。
func (l *QueryLog) Append(rec QueryRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b = append(b, '\n')
	_, err = l.f.Write(b)
	return err
}

// Close 关闭日志文件。
func (l *QueryLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// ---------- 聚合统计（Dashboard 检索质量评估） ----------

// LowTextScore 词法相关度阈值：Top1 文本得分低于该值视为低分命中。
// 空结果 + 低分合计占比是判断是否需要向量检索（v2）的核心信号。
const LowTextScore = 0.2

// DayStat 单日查询统计。
type DayStat struct {
	Date  string `json:"date"`
	Total int    `json:"total"`
	Empty int    `json:"empty"`
	Low   int    `json:"low"`
	Hits  int    `json:"hits"`
}

// QueryStats 查询日志聚合结果。
type QueryStats struct {
	Total      int           `json:"total"`
	Empty      int           `json:"empty"`
	Low        int           `json:"low"`
	Hits       int           `json:"hits"`
	EmptyRate  float64       `json:"empty_rate"`
	LowRate    float64       `json:"low_rate"`
	HitRate    float64       `json:"hit_rate"`
	Days       []DayStat     `json:"days"`        // 近 N 天逐日（含零填充，升序）
	LowQueries []QueryRecord `json:"low_queries"` // 最近低分/空结果查询（新→旧）
}

// QueryStats 聚合查询日志。days 为逐日统计天数（默认 30），lowLimit 为
// 低分清单上限（默认 50）。日志文件不存在时返回全零（服务刚启用属正常）。
func (e *Engine) QueryStats(days, lowLimit int) (QueryStats, error) {
	if days <= 0 {
		days = 30
	}
	if lowLimit <= 0 {
		lowLimit = 50
	}
	st := QueryStats{Days: make([]DayStat, 0, days), LowQueries: []QueryRecord{}}

	f, err := os.Open(filepath.Join(e.dataDir, "query_log.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			st.initDays(days)
			return st, nil
		}
		return st, err
	}
	defer f.Close()

	st.initDays(days)
	byDate := make(map[string]*DayStat, days)
	for i := range st.Days {
		byDate[st.Days[i].Date] = &st.Days[i]
	}

	var bad []QueryRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	for sc.Scan() {
		var rec QueryRecord
		if json.Unmarshal(sc.Bytes(), &rec) != nil { // 跳过 torn tail / 非法行
			continue
		}
		st.Total++
		isBad := false
		switch {
		case rec.N == 0:
			st.Empty++
			isBad = true
		case rec.TopText < LowTextScore:
			st.Low++
			isBad = true
		default:
			st.Hits++
		}
		if ds := byDate[rec.TS.Local().Format("2006-01-02")]; ds != nil {
			ds.Total++
			switch {
			case rec.N == 0:
				ds.Empty++
			case rec.TopText < LowTextScore:
				ds.Low++
			default:
				ds.Hits++
			}
		}
		if isBad {
			bad = append(bad, rec)
		}
	}
	if err := sc.Err(); err != nil {
		return st, err
	}

	if st.Total > 0 {
		st.EmptyRate = round2(float64(st.Empty) / float64(st.Total))
		st.LowRate = round2(float64(st.Low) / float64(st.Total))
		st.HitRate = round2(float64(st.Hits) / float64(st.Total))
	}
	if len(bad) > lowLimit {
		bad = bad[len(bad)-lowLimit:]
	}
	for i := len(bad) - 1; i >= 0; i-- { // 新→旧
		st.LowQueries = append(st.LowQueries, bad[i])
	}
	return st, nil
}

// initDays 生成近 days 天（含今天）的零填充日历，升序。
func (st *QueryStats) initDays(days int) {
	now := time.Now()
	for i := days - 1; i >= 0; i-- {
		st.Days = append(st.Days, DayStat{Date: now.AddDate(0, 0, -i).Format("2006-01-02")})
	}
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
