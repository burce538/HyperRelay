package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/sirupsen/logrus"
)

type AutoBackupConfig struct {
	Enable        bool   `json:"enable"`
	IntervalHours int    `json:"interval_hours"`
	KeepCount     int    `json:"keep_count"`
	BackupDir     string `json:"backup_dir"`
}

type BackupFileInfo struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modified_at"`
}

type MetricsConfig struct {
	Enable bool   `json:"enable"`
	Token  string `json:"token"`
}

var (
	masterStartTime = time.Now()
	backupMu        sync.Mutex
	lastBackupAt    time.Time
	lastBackupFile  string
	lastBackupErr   string
)

// GetAutoBackupConfig 读取自动定时备份配置
func GetAutoBackupConfig(ctx context.Context) AutoBackupConfig {
	cfg := AutoBackupConfig{
		Enable:        false,
		IntervalHours: 24,
		KeepCount:     7,
	}
	raw, err := DefaultConfigService.GetKV(ctx, "auto_backup_config")
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if cfg.IntervalHours < 1 {
		cfg.IntervalHours = 24
	}
	if cfg.IntervalHours > 720 {
		cfg.IntervalHours = 720
	}
	if cfg.KeepCount < 1 {
		cfg.KeepCount = 7
	}
	if cfg.KeepCount > 100 {
		cfg.KeepCount = 100
	}
	return cfg
}

// GetMetricsConfig 读取 Prometheus /metrics 导出配置（支持 METRICS_TOKEN 环境变量兜底）
func GetMetricsConfig(ctx context.Context) MetricsConfig {
	cfg := MetricsConfig{}
	if raw, err := DefaultConfigService.GetKV(ctx, "metrics_config"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if envTok := strings.TrimSpace(os.Getenv("METRICS_TOKEN")); envTok != "" && cfg.Token == "" {
		cfg.Enable = true
		cfg.Token = envTok
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	return cfg
}

func resolveBackupDir(cfg AutoBackupConfig) (string, error) {
	if strings.TrimSpace(cfg.BackupDir) != "" {
		dir := filepath.Clean(strings.TrimSpace(cfg.BackupDir))
		if !filepath.IsAbs(dir) {
			return "", errors.New("备份目录必须为绝对路径")
		}
		return dir, nil
	}
	if model.DB != nil {
		if v, ok := model.DB.Statement.Settings.Load("hyperrelay:database-file"); ok {
			if dbPath, ok := v.(string); ok && dbPath != "" {
				return filepath.Join(filepath.Dir(dbPath), "backups"), nil
			}
		}
	}
	return "", errors.New("当前数据库不是本地 SQLite 文件，请先在备份设置中指定绝对备份目录或使用外部数据库备份")
}

// RunDatabaseBackup 执行一次 SQLite 在线一致性热备并按 keep_count 轮转清理旧备份
func RunDatabaseBackup(ctx context.Context, trigger string) (BackupFileInfo, error) {
	backupMu.Lock()
	defer backupMu.Unlock()

	if model.DB == nil {
		return BackupFileInfo{}, errors.New("数据库未初始化")
	}
	if model.DB.Dialector.Name() != "sqlite" {
		return BackupFileInfo{}, errors.New("内置热备仅支持 SQLite 数据库，MySQL 请使用 mysqldump")
	}

	cfg := GetAutoBackupConfig(ctx)
	dir, err := resolveBackupDir(cfg)
	if err != nil {
		lastBackupErr = err.Error()
		return BackupFileInfo{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		lastBackupErr = err.Error()
		return BackupFileInfo{}, fmt.Errorf("创建备份目录失败: %w", err)
	}

	prefix := "hyperrelay-auto-"
	if trigger == "manual" {
		prefix = "hyperrelay-manual-"
	}
	name := fmt.Sprintf("%s%s.db", prefix, time.Now().Format("20060102-150405"))
	dest := filepath.Join(dir, name)
	escaped := strings.ReplaceAll(dest, "'", "''")

	if err := model.DB.WithContext(ctx).Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)).Error; err != nil {
		lastBackupErr = err.Error()
		return BackupFileInfo{}, fmt.Errorf("执行 SQLite 热备失败: %w", err)
	}
	_ = os.Chmod(dest, 0o600)

	info, err := os.Stat(dest)
	if err != nil {
		lastBackupErr = err.Error()
		return BackupFileInfo{}, err
	}

	// 按 keep_count 自动轮转清理超出保留数量的自动备份文件
	pruneOldBackups(dir, "hyperrelay-auto-", cfg.KeepCount)

	lastBackupAt = time.Now()
	lastBackupFile = name
	lastBackupErr = ""
	return BackupFileInfo{
		Name:       name,
		Size:       info.Size(),
		ModifiedAt: info.ModTime().Unix(),
	}, nil
}

func pruneOldBackups(dir, prefix string, keep int) {
	if keep < 1 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var files []os.FileInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		if fi, err := entry.Info(); err == nil {
			files = append(files, fi)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].ModTime().After(files[j].ModTime())
	})
	for i := keep; i < len(files); i++ {
		_ = os.Remove(filepath.Join(dir, files[i].Name()))
	}
}

// ListDatabaseBackups 返回当前备份目录与已有备份列表
func ListDatabaseBackups(ctx context.Context) map[string]interface{} {
	cfg := GetAutoBackupConfig(ctx)
	dir, dirErr := resolveBackupDir(cfg)
	files := make([]BackupFileInfo, 0)
	if dirErr == nil {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".db") {
					continue
				}
				if fi, err := entry.Info(); err == nil {
					files = append(files, BackupFileInfo{
						Name:       entry.Name(),
						Size:       fi.Size(),
						ModifiedAt: fi.ModTime().Unix(),
					})
				}
			}
			sort.Slice(files, func(i, j int) bool {
				return files[i].ModifiedAt > files[j].ModifiedAt
			})
		}
	}

	backupMu.Lock()
	var lastTs int64
	if !lastBackupAt.IsZero() {
		lastTs = lastBackupAt.Unix()
	}
	lastFile := lastBackupFile
	lastErr := lastBackupErr
	backupMu.Unlock()

	return map[string]interface{}{
		"config":           cfg,
		"backup_dir":       dir,
		"files":            files,
		"last_backup_time": lastTs,
		"last_backup_file": lastFile,
		"last_error":       lastErr,
	}
}

// StartAutoBackup 启动后台定时数据库备份协程（每分钟检查一次是否到达备份间隔）
func StartAutoBackup(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cfg := GetAutoBackupConfig(ctx)
				if !cfg.Enable {
					continue
				}
				backupMu.Lock()
				due := lastBackupAt.IsZero() || time.Since(lastBackupAt) >= time.Duration(cfg.IntervalHours)*time.Hour
				backupMu.Unlock()
				if !due {
					continue
				}
				if fi, err := RunDatabaseBackup(ctx, "auto"); err != nil {
					logrus.Warnf("[AutoBackup] 定时备份失败: %v", err)
				} else {
					logrus.Infof("[AutoBackup] SQLite 定时备份完成: %s (%d bytes)", fi.Name, fi.Size)
				}
			}
		}
	}()
}

// RenderPrometheusMetrics 输出标准 Prometheus text/plain 0.0.4 监控指标
func RenderPrometheusMetrics(ctx context.Context) string {
	var usersTotal, usersBanned, rulesTotal, rulesPaused, groupsTotal, ordersOpen int64
	if model.DB != nil {
		db := model.DB.WithContext(ctx)
		db.Model(&model.User{}).Count(&usersTotal)
		db.Model(&model.User{}).Where("banned = ?", true).Count(&usersBanned)
		db.Model(&model.ForwardRule{}).Count(&rulesTotal)
		db.Model(&model.ForwardRule{}).Where("paused = ?", true).Count(&rulesPaused)
		db.Model(&model.DeviceGroup{}).Count(&groupsTotal)
		db.Model(&model.Order{}).Where("status = ?", OrderStatusOpen).Count(&ordersOpen)
	}

	var nodesTotal, nodesOnline int
	if GlobalNodeManager != nil {
		adminMock := &model.User{Admin: true}
		for _, item := range GlobalNodeManager.GetStatusList(adminMock) {
			g, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if servers, ok := g["servers"].([]map[string]interface{}); ok {
				for _, sv := range servers {
					nodesTotal++
					if on, _ := sv["online"].(bool); on {
						nodesOnline++
					} else if on, _ := sv["is_online"].(bool); on {
						nodesOnline++
					}
				}
			}
		}
	}

	var trafficToday, trafficYesterday int64
	var incomeToday, incomeMonth float64
	if stats, err := DefaultStatisticService.GetAdminStatistic(ctx, 1); err == nil && stats != nil {
		trafficToday = stats.TotalTrafficToday
		trafficYesterday = stats.TotalTrafficYesterday
		incomeToday = stats.IncomeToday
		incomeMonth = stats.IncomeThisMonth
	}

	uptime := time.Since(masterStartTime).Seconds()
	escLabel := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		return strings.ReplaceAll(s, `"`, `\"`)
	}

	var b strings.Builder
	b.WriteString("# HELP hyperrelay_build_info HyperRelay Master build metadata.\n")
	b.WriteString("# TYPE hyperrelay_build_info gauge\n")
	fmt.Fprintf(&b, "hyperrelay_build_info{release_version=\"%s\",version=\"20261022-open\"} 1\n", escLabel(BuildVersion))
	b.WriteString("# HELP hyperrelay_process_uptime_seconds Master process uptime in seconds.\n")
	b.WriteString("# TYPE hyperrelay_process_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "hyperrelay_process_uptime_seconds %.2f\n", uptime)
	b.WriteString("# HELP hyperrelay_users_total Total registered users.\n")
	b.WriteString("# TYPE hyperrelay_users_total gauge\n")
	fmt.Fprintf(&b, "hyperrelay_users_total %d\n", usersTotal)
	b.WriteString("# HELP hyperrelay_users_banned Total banned users.\n")
	b.WriteString("# TYPE hyperrelay_users_banned gauge\n")
	fmt.Fprintf(&b, "hyperrelay_users_banned %d\n", usersBanned)
	b.WriteString("# HELP hyperrelay_rules_total Total forward rules.\n")
	b.WriteString("# TYPE hyperrelay_rules_total gauge\n")
	fmt.Fprintf(&b, "hyperrelay_rules_total %d\n", rulesTotal)
	b.WriteString("# HELP hyperrelay_rules_paused Total paused forward rules.\n")
	b.WriteString("# TYPE hyperrelay_rules_paused gauge\n")
	fmt.Fprintf(&b, "hyperrelay_rules_paused %d\n", rulesPaused)
	b.WriteString("# HELP hyperrelay_device_groups_total Total device groups.\n")
	b.WriteString("# TYPE hyperrelay_device_groups_total gauge\n")
	fmt.Fprintf(&b, "hyperrelay_device_groups_total %d\n", groupsTotal)
	b.WriteString("# HELP hyperrelay_nodes_total Total registered nodes.\n")
	b.WriteString("# TYPE hyperrelay_nodes_total gauge\n")
	fmt.Fprintf(&b, "hyperrelay_nodes_total %d\n", nodesTotal)
	b.WriteString("# HELP hyperrelay_nodes_online Currently online nodes.\n")
	b.WriteString("# TYPE hyperrelay_nodes_online gauge\n")
	fmt.Fprintf(&b, "hyperrelay_nodes_online %d\n", nodesOnline)
	b.WriteString("# HELP hyperrelay_traffic_today_bytes Aggregated traffic bytes today.\n")
	b.WriteString("# TYPE hyperrelay_traffic_today_bytes gauge\n")
	fmt.Fprintf(&b, "hyperrelay_traffic_today_bytes %d\n", trafficToday)
	b.WriteString("# HELP hyperrelay_traffic_yesterday_bytes Aggregated traffic bytes yesterday.\n")
	b.WriteString("# TYPE hyperrelay_traffic_yesterday_bytes gauge\n")
	fmt.Fprintf(&b, "hyperrelay_traffic_yesterday_bytes %d\n", trafficYesterday)
	b.WriteString("# HELP hyperrelay_income_today_cny Total recharge income today in CNY.\n")
	b.WriteString("# TYPE hyperrelay_income_today_cny gauge\n")
	fmt.Fprintf(&b, "hyperrelay_income_today_cny %.2f\n", incomeToday)
	b.WriteString("# HELP hyperrelay_income_month_cny Total recharge income this month in CNY.\n")
	b.WriteString("# TYPE hyperrelay_income_month_cny gauge\n")
	fmt.Fprintf(&b, "hyperrelay_income_month_cny %.2f\n", incomeMonth)
	b.WriteString("# HELP hyperrelay_orders_open Currently open unpaid orders.\n")
	b.WriteString("# TYPE hyperrelay_orders_open gauge\n")
	fmt.Fprintf(&b, "hyperrelay_orders_open %d\n", ordersOpen)
	return b.String()
}
