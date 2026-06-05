package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"news_proxy/config"
	"news_proxy/logger"
	"news_proxy/proxy"
	"news_proxy/uploader"
)

func main() {
	// 命令行参数
	configPath := flag.String("config", "config.yaml", "配置文件路径")
	flag.Parse()

	// 加载配置
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("[FATAL] 配置加载失败: %v", err)
	}
	// 文件不存在时 Load 使用默认配置，仅提示
	if _, statErr := os.Stat(*configPath); os.IsNotExist(statErr) {
		log.Printf("[WARN] 配置文件 %s 不存在，使用默认配置", *configPath)
	}

	// 确保数据目录存在
	if err := os.MkdirAll(cfg.Storage.DataDir, 0755); err != nil {
		log.Fatalf("[FATAL] 创建数据目录失败: %v", err)
	}

	// 初始化 logger
	writer := logger.NewWriter(cfg.Storage.DataDir, cfg.Storage.FilePrefix)

	// 初始化上传器（若启用）
	var up *uploader.Uploader
	if cfg.ModelScope.Enabled {
		up, err = uploader.NewUploader(cfg.ModelScope, cfg.Storage.DataDir, cfg.Storage.FilePrefix)
		if err != nil {
			log.Fatalf("[FATAL] 初始化 ModelScope 上传器失败: %v", err)
		}

		// 启动时后台异步上传一次
		go func() {
			log.Printf("[INFO] 启动时执行首次上传检查...")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()

			if files, err := up.Upload(ctx); err != nil {
				log.Printf("[ERROR] 启动上传失败: %v", err)
			} else if len(files) > 0 {
				log.Printf("[INFO] 启动上传完成，%d 个文件: %v", len(files), files)
			} else {
				log.Printf("[INFO] 启动上传：无新文件需要上传")
			}
		}()

		// 定时上传 goroutine
		if cfg.ModelScope.UploadIntervalHours > 0 {
			go func() {
				interval := time.Duration(cfg.ModelScope.UploadIntervalHours) * time.Hour
				log.Printf("[INFO] 定时上传已启动，间隔 %d 小时", cfg.ModelScope.UploadIntervalHours)
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for range ticker.C {
					log.Printf("[INFO] 定时上传触发...")
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
					if files, err := up.Upload(ctx); err != nil {
						log.Printf("[ERROR] 定时上传失败: %v", err)
					} else if len(files) > 0 {
						log.Printf("[INFO] 定时上传完成，%d 个文件: %v", len(files), files)
					} else {
						log.Printf("[INFO] 定时上传：无新文件需要上传")
					}
					cancel()
				}
			}()
		}
	}

	// 初始化 handler
	handler := proxy.NewHandler(cfg, writer)

	// 注册路由（Go 1.22 支持方法模式）
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/summarize", handler.HandleSummarize)
	mux.HandleFunc("POST /v1/chat/completions", handler.HandleChatCompletions)
	mux.HandleFunc("GET /api/v1/health", handler.HandleHealth)
	mux.HandleFunc("GET /api/v1/records", handler.HandleGetRecords)
	if up != nil {
		mux.HandleFunc("POST /api/v1/upload", proxy.MakeHandleUpload(up))
	}

	// 请求日志中间件
	loggedMux := proxy.LoggingMiddleware(mux)

	// 创建 HTTP Server 实例（用于优雅关闭）
	srv := &http.Server{
		Addr:    cfg.Server.Listen,
		Handler: loggedMux,
	}

	// 优雅关闭：监听系统信号
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		sig := <-sigCh
		log.Printf("[INFO] 收到信号 %v，正在优雅关闭服务...", sig)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("[ERROR] 服务关闭异常: %v", err)
		}
	}()

	// 打印启动信息
	fmt.Println("============================================")
	fmt.Println("  News Proxy - llama.cpp HTTP 代理服务")
	fmt.Println("============================================")
	fmt.Printf("  监听地址:     %s\n", cfg.Server.Listen)
	fmt.Printf("  llama.cpp:    %s%s\n", cfg.LlamaCPP.BaseURL, cfg.LlamaCPP.ChatEndpoint)
	fmt.Printf("  模型:         %s\n", cfg.LlamaCPP.Model)
	fmt.Printf("  数据目录:     %s\n", cfg.Storage.DataDir)
	if up != nil {
		fmt.Printf("  ModelScope:   %s (自动上传已启用，间隔 %dh)\n", cfg.ModelScope.DatasetID, cfg.ModelScope.UploadIntervalHours)
	}
	fmt.Println("============================================")

	// 启动 HTTP 服务
	log.Printf("[INFO] 服务启动于 %s", cfg.Server.Listen)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[FATAL] 服务启动失败: %v", err)
	}

	log.Println("[INFO] 服务已关闭")
}
