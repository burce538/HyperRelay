package config

import (
	"os"

	"hyperrelay/pkg/cache"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Diagnostics      bool         `yaml:"diagnostics"`
	DatabasePath     string       `yaml:"database-path"`
	Listen           string       `yaml:"listen"`
	ListenNetwork    string       `yaml:"listen-network"`
	DefaultRateLimit int          `yaml:"default-rate-limit"`
	UserRateLimit    int          `yaml:"user-rate-limit"`
	DisableGzip      bool         `yaml:"disable-gzip"`
	DisableQueue     bool         `yaml:"disable-queue"`
	OfflineNodeTime  int          `yaml:"offline-node-time"`
	OfflineRetention int          `yaml:"offline-node-retention-time"`
	HTMLPath         string       `yaml:"html-path"`
	Debug            bool         `yaml:"debug"`
	TLSCert          string       `yaml:"tls-cert"`
	TLSKey           string       `yaml:"tls-key"`
	AllowOrigins     string       `yaml:"allow-origins"`
	Redis            cache.Config `yaml:"redis"`
}

var GlobalConfig Config

func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	cfg := Config{
		DatabasePath: "sqlite3://data.db",
		Listen:       "127.0.0.1:18888",
		HTMLPath:     "./public",
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	GlobalConfig = cfg
	return &cfg, nil
}
