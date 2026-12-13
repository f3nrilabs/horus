// Command horusd is the Horus engine: a single static binary that serves the
// JSON API on 127.0.0.1:8095 and runs the collection/verification/scoring
// pipeline in-process (PRD §5, §9).
package main

import (
	"fmt"
	"log/slog"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	logger := newLogger()

	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:], logger)
	case "scan":
		runScan(os.Args[2:], logger)
	case "migrate":
		runMigrate(os.Args[2:], logger)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `horusd — Horus brand-impersonation monitor

usage:
  horusd serve    run the API server and in-process scheduler
  horusd scan     run one full collection/verification pass and exit
  horusd migrate  create the SQLite schema and exit

subcommand flags:
  serve   -db PATH     SQLite path (overrides HORUS_DB_PATH)
  scan    -db PATH     SQLite path (overrides HORUS_DB_PATH)
  scan    -once        (accepted for compatibility; scan always runs once)
  migrate -db PATH     SQLite path (overrides HORUS_DB_PATH)

All other behaviour is configured via environment variables (see engine/README.md).
`)
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stderr, nil))
}

// exit is a thin indirection over os.Exit so deferred cleanup in main is
// bypassed consistently (deferred funcs do not run on os.Exit anyway).
func exit(code int) {
	os.Exit(code)
}
