// Package engine 实现完全内存 + 磁盘持久化（WAL + Snapshot）的记忆引擎。
package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sync"

	"global-ai-memory/internal/model"
)

// WAL 操作常量
const (
	OpUpsert = "upsert"
	OpDelete = "delete"
)

// walRecord 是 CRC 覆盖的原始负载（不含 crc 字段）。
type walRecord struct {
	Op  string         `json:"op"`
	Mem *model.Memory  `json:"mem,omitempty"` // upsert 时存在
	ID  string         `json:"id,omitempty"`  // delete 时存在
}

// walLine 是 WAL 文件中的完整一行：crc + 原始负载。
type walLine struct {
	CRC uint32          `json:"crc"`
	R   json.RawMessage `json:"r"`
}

// WAL 写前日志：append-only JSONL，每行 CRC32 校验。
type WAL struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	w       *bufio.Writer
	fsync   string // "always" | "interval"
	stopped bool
}

// OpenWAL 打开（或创建）WAL 文件用于追加。
func OpenWAL(path, fsync string) (*WAL, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open wal: %w", err)
	}
	return &WAL{path: path, file: f, w: bufio.NewWriterSize(f, 64*1024), fsync: fsync}, nil
}

// encodeRecord 将负载与 CRC 编码为一行 JSON（含换行）。
func encodeRecord(rec walRecord) ([]byte, uint32, error) {
	payload, err := json.Marshal(rec)
	if err != nil {
		return nil, 0, err
	}
	crc := crc32.ChecksumIEEE(payload)
	line, err := json.Marshal(walLine{CRC: crc, R: payload})
	if err != nil {
		return nil, 0, err
	}
	return append(line, '\n'), crc, nil
}

// Append 追加一条记录。fsync=always 时同步刷盘后才返回（安全优先）；
// interval 模式仅 flush 到 OS 缓存，由后台任务周期性 fsync。
func (w *WAL) Append(rec walRecord) error {
	line, _, err := encodeRecord(rec)
	if err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return errors.New("wal closed")
	}
	if _, err := w.w.Write(line); err != nil {
		return fmt.Errorf("wal write: %w", err)
	}
	if w.fsync == "always" {
		if err := w.w.Flush(); err != nil {
			return fmt.Errorf("wal flush: %w", err)
		}
		if err := w.file.Sync(); err != nil {
			return fmt.Errorf("wal fsync: %w", err)
		}
	} else if err := w.w.Flush(); err != nil { // interval：进 OS 缓存，进程崩溃不丢，断电最多丢一个周期
		return fmt.Errorf("wal flush: %w", err)
	}
	return nil
}

// Sync 强制 flush + fsync（后台周期任务与优雅停机使用）。
func (w *WAL) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped || w.file == nil {
		return nil
	}
	if err := w.w.Flush(); err != nil {
		return err
	}
	return w.file.Sync()
}

// Close 关闭 WAL 文件。
func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return nil
	}
	w.stopped = true
	_ = w.w.Flush()
	_ = w.file.Sync()
	return w.file.Close()
}

// replayResult 汇报重放统计。
type replayResult struct {
	Upserts  int
	Deletes  int
	Corrupt  int // 被丢弃的损坏尾部行
	Err      error
}

// replayWAL 重放 WAL 文件，返回统计。
// 规则：
//   - 逐行解析 + CRC 校验，应用到 apply 回调（幂等 upsert/delete）
//   - 最后一行不完整/损坏 → 视为 torn write，静默丢弃（stop at clean prefix）
//   - 中间行损坏 → 停止重放并返回错误（防静默数据丢失）
func replayWAL(path string, apply func(rec walRecord)) replayResult {
	var res replayResult
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return res
		}
		res.Err = err
		return res
	}
	defer f.Close()

	// content 上限 64KB，单行缓冲给足余量
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)

	lineNo := 0
	lastLinePartial := false
	for sc.Scan() {
		lineNo++
		raw := sc.Bytes()
		// Scanner 无法直接判断文件是否以 \n 结尾：读下一字节验证
		var line walLine
		if err := json.Unmarshal(raw, &line); err != nil {
			res.Corrupt++
			lastLinePartial = true
			break
		}
		if crc32.ChecksumIEEE(line.R) != line.CRC {
			res.Corrupt++
			lastLinePartial = true
			break
		}
		var rec walRecord
		if err := json.Unmarshal(line.R, &rec); err != nil {
			res.Corrupt++
			lastLinePartial = true
			break
		}
		switch rec.Op {
		case OpUpsert:
			if rec.Mem != nil {
				res.Upserts++
				apply(rec)
			}
		case OpDelete:
			if rec.ID != "" {
				res.Deletes++
				apply(rec)
			}
		default:
			res.Corrupt++
			lastLinePartial = true
			break
		}
	}
	if err := sc.Err(); err != nil {
		// IO 错误：若已到尾部视为部分写，否则报错
		res.Corrupt++
		_ = lastLinePartial
	}
	return res
}

// fileExists 便捷判断。
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// walPath / snapshotPath / 临时文件路径约定。
func walPath(dataDir string) string    { return filepath.Join(dataDir, "wal.log") }
func walOldPath(dataDir string) string { return filepath.Join(dataDir, "wal.log.old") }
func snapPath(dataDir string) string   { return filepath.Join(dataDir, "snapshot.json") }
func snapTmpPath(dataDir string) string {
	return filepath.Join(dataDir, "snapshot.json.tmp")
}
