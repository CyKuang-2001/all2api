// all2api 是统一积分模型调用转 OpenAI 兼容 API 的网关入口。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/CyKuang-2001/all2api/internal/app"
	"github.com/CyKuang-2001/all2api/internal/config"
)

var version = "dev"

func main() {
	var (
		configPath = flag.String("config", os.Getenv("ALL2API_CONFIG"), "配置文件路径")
		showVer    = flag.Bool("version", false, "打印版本后退出")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("all2api", version)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}
	// 环境变量优先级高于配置文件，便于 Docker 覆盖监听地址。
	if v := os.Getenv("ALL2API_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("ALL2API_DATA_FILE"); v != "" {
		cfg.DataFile = v
	}

	application, err := app.Build(cfg)
	if err != nil {
		log.Fatalf("初始化应用失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := application.Run(ctx); err != nil {
		log.Fatalf("运行失败: %v", err)
	}
	log.Printf("all2api 已退出")
}
