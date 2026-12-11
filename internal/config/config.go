package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config 全局配置，对应 configs/config.yaml
type Config struct {
	Server      ServerConfig      `yaml:"server"`
	Auth        AuthConfig        `yaml:"auth"`
	Persistence PersistenceConfig `yaml:"persistence"`
	Log         LogConfig         `yaml:"log"`
	Search      SearchConfig      `yaml:"search"`
	Dashboard   DashboardConfig   `yaml:"dashboard"`
}

type ServerConfig struct {
	// Addr HTTP 监听地址，默认 :8900
	Addr string `yaml:"addr"`
	// DataDir 数据目录（WAL + snapshot），默认 ./data
	DataDir string `yaml:"data_dir"`
}

type AuthConfig struct {
	// Enabled 是否启用 token 认证；false 时进入单用户宽松模式
	Enabled bool `yaml:"enabled"`
	// TokensFile token→user 映射文件（JSON）
	TokensFile string `yaml:"tokens_file"`
	// AdminUser 拥有全局视图与运维权限的用户名，默认 admin
	AdminUser string `yaml:"admin_user"`
}

type PersistenceConfig struct {
	// FSync 策略："always" 每写刷盘 | "interval" 后台定时
	FSync string `yaml:"fsync"`
	// FSyncIntervalMs interval 模式的刷盘间隔（毫秒）
	FSyncIntervalMs int `yaml:"fsync_interval_ms"`
	// SnapshotIntervalMin 自动快照最小间隔（分钟）
	SnapshotIntervalMin int `yaml:"snapshot_interval_min"`
	// SnapshotWALCount WAL 累计条数达到该值触发 compact
	SnapshotWALCount int `yaml:"snapshot_wal_count"`
}

type LogConfig struct {
	// Dir 日志目录，按日期 YYYY-MM-DD.log 落盘；留空则仅输出 stdout
	Dir string `yaml:"dir"`
	// Level debug|info|warn|error
	Level string `yaml:"level"`
}

type SearchConfig struct {
	// DefaultLimit 检索默认返回条数
	DefaultLimit int `yaml:"default_limit"`
	// MaxLimit 单次检索上限
	MaxLimit int `yaml:"max_limit"`
}

type DashboardConfig struct {
	// Enabled 是否启用内置可视化后台（/dashboard，免认证，仅建议可信内网开启）
	Enabled bool `yaml:"enabled"`
}

// Default 返回带默认值的配置
func Default() *Config {
	return &Config{
		Server: ServerConfig{Addr: ":8900", DataDir: "./data"},
		Auth:   AuthConfig{Enabled: true, TokensFile: "./configs/tokens.json", AdminUser: "admin"},
		Persistence: PersistenceConfig{
			FSync:               "always",
			FSyncIntervalMs:     1000,
			SnapshotIntervalMin: 30,
			SnapshotWALCount:    5000,
		},
		Log:      LogConfig{Dir: "./logs", Level: "info"},
		Search:   SearchConfig{DefaultLimit: 10, MaxLimit: 50},
		Dashboard: DashboardConfig{Enabled: true},
	}
}

// Load 从 path 读取 YAML 配置，缺省字段以 Default 补齐
func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8900"
	}
	if c.Auth.AdminUser == "" {
		c.Auth.AdminUser = "admin"
	}
	if c.Server.DataDir == "" {
		c.Server.DataDir = "./data"
	}
	if c.Persistence.FSync != "always" && c.Persistence.FSync != "interval" {
		c.Persistence.FSync = "always"
	}
	if c.Persistence.FSyncIntervalMs <= 0 {
		c.Persistence.FSyncIntervalMs = 1000
	}
	if c.Persistence.SnapshotIntervalMin <= 0 {
		c.Persistence.SnapshotIntervalMin = 30
	}
	if c.Persistence.SnapshotWALCount <= 0 {
		c.Persistence.SnapshotWALCount = 5000
	}
	if c.Search.DefaultLimit <= 0 {
		c.Search.DefaultLimit = 10
	}
	if c.Search.MaxLimit <= 0 || c.Search.MaxLimit < c.Search.DefaultLimit {
		c.Search.MaxLimit = 50
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
}
