package main

import (
	"flag"
	"fmt"
	"log/slog"

	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// runMigrate opens (creating if needed) the database and applies the schema.
func runMigrate(args []string, logger *slog.Logger) {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	dbPath := fs.String("db", "", "SQLite path (overrides HORUS_DB_PATH)")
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
		logger.Error("migrate", "err", err)
		exit(1)
	}
	defer st.Close()

	fmt.Printf("schema applied to %s\n", cfg.DBPath)
}
