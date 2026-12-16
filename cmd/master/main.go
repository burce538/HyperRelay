package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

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
	versionLine := version
	if service.BuildVersion != "" && service.BuildVersion != "dev" {
		versionLine = fmt.Sprintf("%s (%s)", service.BuildVersion, version)
	}
	if *versionFlag {
		fmt.Printf("Version: %s\n", versionLine)
		return
	}
	fmt.Printf("Version: %s\n", versionLine)

	// 1. 读取配置文件
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		logrus.Fatalf("读取配置失败: %v", err)
	}
	if (cfg.TLSCert == "") != (cfg.TLSKey == "") {
		logrus.Fatal("tls-cert 和 tls-key 必须一起配置")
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
	if err := model.BootstrapDefaultData(db, *adminPassFlag); err != nil {
		logrus.Fatalf("初始化管理员失败: %v", err)
	}
	if os.Getenv("MIGRATE") == "1" {
		return
	}

	// 4. 构建 Web 引擎与启动定时内存流量聚合器
	engine := router.SetupRouter(cfg)
	observationCtx, cancelObservations := context.WithCancel(context.Background())
	defer cancelObservations()
	service.StartMasterObservations(observationCtx)
	service.StartAutoRenewal(observationCtx)
	service.StartAutoBackup(observationCtx)
	service.StartTelegramNotifications(observationCtx)
	service.GlobalTrafficAggregator.Start()
	defer service.GlobalTrafficAggregator.Stop()

	logrus.Infof("HyperRelay 主控面板启动成功，监听地址: %s", cfg.Listen)
	server := &http.Server{
		Addr: cfg.Listen, Handler: engine,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	if cfg.TLSCert != "" {
		err = server.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logrus.Fatalf("服务启动失败: %v", err)
	}
}
