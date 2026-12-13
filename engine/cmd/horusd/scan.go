package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// runScan runs one full pipeline pass (collect CT + NRD, verify, score, alert)
// and exits. It is the systemd-timer / cron alternative to the in-process
// scheduler, and is handy for testing.
func runScan(args []string, logger *slog.Logger) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	dbPath := fs.String("db", "", "SQLite path (overrides HORUS_DB_PATH)")
	kind := fs.String("kind", "full", "scan kind: ct, nrd, or full")
	_ = fs.Bool("once", false, "accepted for compatibility; scan always runs once")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config", "err", err)
		exit(1)
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("store", "err", err)
		exit(1)
	}
	defer st.Close()

	al := alert.New(cfg)
	runner := newRunner(cfg, st, al, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	if err := runner.Run(runCtx, *kind); err != nil {
		logger.Error("scan", "err", err)
		exit(1)
	}
}
