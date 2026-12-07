package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"devyn/backend/internal/api"
	"devyn/backend/internal/config"
	"devyn/backend/internal/jobs"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

func main() {
	check := flag.Bool("check", false, "validate configuration and exit")
	flag.Parse()

	// Go already schedules goroutines across every core, but the default
	// container-aware CPU quota can be wrong on Windows. GOMAXPROCS is set
	// explicitly from the real core count so no core sits idle.
	if os.Getenv("GOMAXPROCS") == "" {
		if n := runtime.NumCPU(); n > 0 {
			runtime.GOMAXPROCS(n)
		}
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}
	if *check {
		logger.Info("configuration ok", "addr", cfg.Addr, "worker", cfg.WorkerURL)
		return
	}

	db, err := store.Open(cfg.DataDir)
	if err != nil {
		logger.Error("cannot open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	recovered, err := db.RecoverStaleJobs(context.Background())
	if err == nil && recovered > 0 {
		logger.Info("recovered stale jobs", "count", recovered)
	}

	worker := tgworker.New(cfg.WorkerURL, cfg.WorkerToken, cfg.WorkerTimeout)
	runner := jobs.NewRunner(db, worker, logger, cfg.MaxPerMinute)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go runner.Run(ctx)

	handler := api.New(cfg, db, worker, runner, logger)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go handler.SyncCredentials(ctx)

	go func() {
		logger.Info("devyn backend listening", "addr", cfg.Addr, "worker", cfg.WorkerURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown failed", "error", err)
	}
	logger.Info("devyn backend stopped")
}
