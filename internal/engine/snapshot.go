package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"global-ai-memory/internal/model"
)

// snapshotFile 快照文件格式：版本 + 全量记忆列表。
type snapshotFile struct {
	Version  int             `json:"version"`
	SavedAt  string          `json:"saved_at"`
	Memories []*model.Memory `json:"memories"`
}

const snapshotVersion = 1

// writeSnapshot 原子写快照：serialize → tmp → fsync → rename。
// 任何时刻崩溃，磁盘上的 snapshot.json 都是完整可用的。
func writeSnapshot(dataDir string, mems []*model.Memory) error {
	tmp := snapTmpPath(dataDir)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create snapshot tmp: %w", err)
	}

	w := bufio.NewWriterSize(f, 256*1024)
	enc := json.NewEncoder(w)
	if err := enc.Encode(snapshotFile{
		Version:  snapshotVersion,
		Memories: mems,
	}); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("encode snapshot: %w", err)
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("flush snapshot: %w", err)
	}
	if err := f.Sync(); err != nil { // 数据先于 rename 落盘
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("fsync snapshot: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("close snapshot tmp: %w", err)
	}
	if err := os.Rename(tmp, snapPath(dataDir)); err != nil { // 原子替换
		os.Remove(tmp)
		return fmt.Errorf("rename snapshot: %w", err)
	}
	// 目录项持久化（部分文件系统需要，确保 rename 本身落盘）
	if d, err := os.Open(dataDir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// loadSnapshot 读取快照。tmp 文件是写一半的产物，永远被忽略。
func loadSnapshot(dataDir string) ([]*model.Memory, bool, error) {
	path := snapPath(dataDir)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("open snapshot: %w", err)
	}
	defer f.Close()

	var sf snapshotFile
	dec := json.NewDecoder(bufio.NewReaderSize(f, 256*1024))
	if err := dec.Decode(&sf); err != nil {
		return nil, false, fmt.Errorf("decode snapshot %s: %w", path, err)
	}
	if sf.Version > snapshotVersion {
		return nil, false, fmt.Errorf("snapshot version %d newer than supported %d", sf.Version, snapshotVersion)
	}
	return sf.Memories, true, nil
}

// compact 执行快照 + WAL 重置。
// 顺序保证崩溃安全：
//  1. snapshot.json 原子写成功（此时内存全量状态已在盘上）
//  2. WAL 关闭 → rename 为 wal.log.old → 新建空 wal.log
//  3. 删除 wal.log.old
//
// 若在 2/3 之间崩溃：恢复流程先重放 .old 再重放新 wal（upsert/delete 幂等，无副作用）。
func (e *Engine) compact() error {
	e.mu.RLock()
	mems := make([]*model.Memory, 0, len(e.mems))
	for _, m := range e.mems {
		cp := *m
		mems = append(mems, &cp)
	}
	e.mu.RUnlock()

	if err := writeSnapshot(e.dataDir, mems); err != nil {
		return err
	}

	// 关闭当前 WAL 并轮转
	oldWal := e.wal
	if err := oldWal.Close(); err != nil {
		return fmt.Errorf("close old wal: %w", err)
	}
	if err := os.Rename(walPath(e.dataDir), walOldPath(e.dataDir)); err != nil {
		return fmt.Errorf("rotate wal: %w", err)
	}
	nw, err := OpenWAL(walPath(e.dataDir), e.fsyncMode)
	if err != nil {
		return fmt.Errorf("reopen wal after compact: %w", err)
	}
	e.mu.Lock()
	e.wal = nw
	e.walCount = 0
	e.lastSnap = time.Now()
	e.mu.Unlock()

	os.Remove(walOldPath(e.dataDir)) // best-effort 清理
	_ = oldWal
	e.log.Infof("snapshot compacted: %d memories, wal reset", len(mems))
	return nil
}

// recover 从磁盘恢复全量状态：snapshot → wal.log.old（compact 中断残留）→ wal.log。
func (e *Engine) recover() error {
	// 1. 快照
	mems, hasSnap, err := loadSnapshot(e.dataDir)
	if err != nil {
		return err
	}
	for _, m := range mems {
		if m != nil && m.ID != "" {
			e.applyToMemory(*m)
		}
	}

	// 2. 旧 WAL（上次 compact 未完成的残留，幂等重放）
	if fileExists(walOldPath(e.dataDir)) {
		res := replayWAL(walOldPath(e.dataDir), e.applyRecord)
		if res.Err != nil {
			return fmt.Errorf("replay wal.old: %w", res.Err)
		}
		e.log.Infof("replayed wal.log.old: %d upserts, %d deletes, %d corrupt-tail",
			res.Upserts, res.Deletes, res.Corrupt)
		os.Remove(walOldPath(e.dataDir))
	}

	// 3. 当前 WAL
	res := replayWAL(walPath(e.dataDir), e.applyRecord)
	if res.Err != nil {
		return fmt.Errorf("replay wal: %w", res.Err)
	}
	e.walCount = res.Upserts + res.Deletes
	if res.Corrupt > 0 {
		e.log.Warnf("wal tail corrupted (%d bad lines) — truncated at last clean record", res.Corrupt)
	}
	e.log.Infof("recovered from disk: snapshot=%v, wal replay %d upserts / %d deletes, total %d memories",
		hasSnap, res.Upserts, res.Deletes, len(e.mems))
	return nil
}

// applyRecord 将 WAL 记录应用到内存（恢复期使用，幂等）。
func (e *Engine) applyRecord(rec walRecord) {
	switch rec.Op {
	case OpUpsert:
		if rec.Mem != nil {
			e.applyToMemory(*rec.Mem)
		}
	case OpDelete:
		e.removeFromMemory(rec.ID)
	}
}

var _ = filepath.Join
