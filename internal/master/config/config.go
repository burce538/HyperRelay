package config

import (
	"fmt"
	"net/netip"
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
	TrustedProxies   []string     `yaml:"trusted-proxies"`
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
	for _, proxy := range cfg.TrustedProxies {
		if _, err := netip.ParseAddr(proxy); err == nil {
			continue
		}
		if prefix, err := netip.ParsePrefix(proxy); err != nil || prefix.Bits() == 0 {
			return nil, fmt.Errorf("invalid or unrestricted trusted proxy %q", proxy)
		}
	}

	GlobalConfig = cfg
	return &cfg, nil
}
