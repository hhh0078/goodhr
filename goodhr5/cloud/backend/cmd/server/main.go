// 本文件负责启动 GoodHR 5 云端 HTTP 服务。
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"goodhr5/cloud/backend/internal/httpapi"
)

// main 统一启动普通接口与自动回复模块，并在退出时取消任务、等待事务收尾。
func main() {
	if len(os.Args) > 1 && os.Args[1] == "--backfill-reply-profile" {
		if err := backfillReplyProfiles(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	logPath, err := setupLogger()
	if err != nil {
		log.Fatalf("setup logger failed: %v", err)
	}
	addr := envOrDefault("GOODHR_CLOUD_ADDR", ":8084")
	embedded, err := prepareAutoReplyEnvironment(logPath)
	if err != nil {
		log.Fatal(err)
	}
	server, err := httpapi.NewServer()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var closeReply func()
	if embedded {
		runtime, err := embeddedAutoReply(addr)
		if err != nil {
			log.Fatal(err)
		}
		server.SetAutoReplyRuntime(runtime)
		closeReply = runtime.Close
		log.Print("GoodHR 自动回复模块已随后台启动")
	}
	httpapi.StartAIRetryLog(ctx, httpapi.LoadConfigFromEnv().PostgresDSN)
	server.StartDailyMaintenance(ctx)
	httpServer := &http.Server{Addr: addr, Handler: server.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		if closeReply != nil {
			closeReply()
		}
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()

	log.Printf("GoodHR 5 cloud backend log file: %s", logPath)
	log.Printf("GoodHR 5 cloud backend listening on %s", addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func envOrDefault(key string, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}

func setupLogger() (string, error) {
	logPath := envOrDefault("GOODHR_CLOUD_LOG_FILE", "logs/backend.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return "", err
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	log.SetOutput(io.MultiWriter(os.Stdout, file))
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	return logPath, nil
}

// backfillReplyProfiles 仅在运维明确给出运行编号和会话清单时补录，禁止全表操作或打印候选人资料。
func backfillReplyProfiles(args []string) error {
	if len(args) < 2 || len(args) > 101 {
		return errors.New("请提供运行编号和 1 至 100 个会话编号")
	}
	dsn := httpapi.LoadConfigFromEnv().PostgresDSN
	if dsn == "" {
		return errors.New("缺少数据库连接")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	for i, conversation := range args[1:] {
		if _, err := httpapi.BackfillReplyProfile(ctx, db, args[0], conversation); err != nil {
			return fmt.Errorf("第 %d 份补录未通过，已停止，请核对来源和版本（%T）", i+1, err)
		}
	}
	log.Printf("本次已核实 %d 份在线资料", len(args)-1)
	return nil
}
