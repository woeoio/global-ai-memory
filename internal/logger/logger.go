// Package logger 提供按日期文件 + stdout 双写的简易日志。
package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

func parseLevel(s string) Level {
	switch strings.ToLower(s) {
	case "debug":
		return LevelDebug
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	default:
		return LevelInfo
	}
}

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

// Logger 日期轮转的简易日志器：logs/YYYY-MM-DD.log + stdout。
type Logger struct {
	mu     sync.Mutex
	level  Level
	dir    string
	day    string
	file   *os.File
	stdout io.Writer
}

// New 创建 Logger。dir 为空表示只输出 stdout。
func New(dir, level string) *Logger {
	l := &Logger{level: parseLevel(level), dir: dir, stdout: os.Stdout}
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		l.rotate() // best-effort，失败则降级为仅 stdout
	}
	return l
}

func (l *Logger) rotate() {
	today := time.Now().Format("2006-01-02")
	if l.file != nil && today == l.day {
		return
	}
	f, err := os.OpenFile(filepath.Join(l.dir, today+".log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(l.stdout, "[logger] open file failed, file-log disabled: %v\n", err)
		return
	}
	if l.file != nil {
		_ = l.file.Close()
	}
	l.file = f
	l.day = today
}

func (l *Logger) log(lv Level, format string, args ...any) {
	if lv < l.level {
		return
	}
	msg := fmt.Sprintf(format, args...)
	ts := time.Now().Format("2006-01-02 15:04:05.000")
	line := fmt.Sprintf("%s [%s] %s\n", ts, lv.String(), msg)

	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprint(l.stdout, line)
	if l.dir != "" {
		l.rotate()
		if l.file != nil {
			_, _ = l.file.WriteString(line)
		}
	}
}

func (l *Logger) Debugf(format string, args ...any) { l.log(LevelDebug, format, args...) }
func (l *Logger) Infof(format string, args ...any)  { l.log(LevelInfo, format, args...) }
func (l *Logger) Warnf(format string, args ...any)  { l.log(LevelWarn, format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.log(LevelError, format, args...) }

// Close 关闭当前日志文件（进程退出前调用）。
func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}
