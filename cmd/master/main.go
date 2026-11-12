package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/router"
	"hyperrelay/internal/master/service"
	"hyperrelay/pkg/cache"
	"hyperrelay/pkg/diagnostics"

	"github.com/sirupsen/logrus"
)

func main() {
	configPath := flag.String("config", "config.yml", "Path to config.yml")
	versionFlag := flag.Bool("version", false, "Print version")
	adminPassFlag := flag.String("admin-pass", "", "Set or reset admin password")
	flag.Parse()

	version := "20261022-open"
	if *versionFlag {
		fmt.Printf("Version: %s\n", version)
		return
	}
	fmt.Printf("Version: %s\n", version)

	// 1. 读取配置文件
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		logrus.Warnf("未找到配置文件 %s，使用默认配置: %v", *configPath, err)
		cfg = &config.Config{
			DatabasePath: "sqlite3://data.db",
			Listen:       "127.0.0.1:18888",
			HTMLPath:     "./public",
		}
	}

	if cfg.Diagnostics {
		diagnostics.Enabled.Store(true)
	}
	// 2. 初始化缓存与数据库
	cache.InitGlobalCache(cfg.Redis)
	db, err := model.InitDB(cfg.DatabasePath, cfg.Debug)
	if err != nil {
		logrus.Fatalf("数据库连接失败: %v", err)
	}

	// 3. 执行表结构迁移与默认业务数据初始化
	if err := model.AutoMigrate(db); err != nil {
		logrus.Fatalf("数据库迁移失败: %v", err)
	}
	model.BootstrapDefaultData(db, *adminPassFlag)
	if os.Getenv("MIGRATE") == "1" {
		return
	}

	// 4. 构建 Web 引擎与启动定时内存流量聚合器
	engine := router.SetupRouter(cfg)
	observationCtx, cancelObservations := context.WithCancel(context.Background())
	defer cancelObservations()
	service.StartMasterObservations(observationCtx)
	service.StartAutoRenewal(observationCtx)
	service.StartTelegramNotifications(observationCtx)
	service.GlobalTrafficAggregator.Start()
	defer service.GlobalTrafficAggregator.Stop()

	logrus.Infof("HyperRelay 主控面板启动成功，监听地址: %s", cfg.Listen)
	if err := engine.Run(cfg.Listen); err != nil {
		logrus.Fatalf("服务启动失败: %v", err)
	}
}
