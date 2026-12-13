package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/api"
	"f3nri.com/horus/internal/collect"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// runServe runs the HTTP API plus the in-process scheduler until SIGTERM.
func runServe(args []string, logger *slog.Logger) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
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
	if err := cfg.ValidateListenSecurity(); err != nil {
		logger.Error("config", "err", err)
		exit(1)
	}
	if cfg.EphemeralSecret() {
		logger.Warn("HORUS_SESSION_SECRET unset; sessions will not survive a restart")
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("store", "err", err)
		exit(1)
	}
	defer st.Close()

	al := alert.New(cfg)
	srv := api.New(cfg, st, al, logger)
	httpSrv := &http.Server{Addr: cfg.Listen, Handler: srv.Handler()}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sched := newScheduler(cfg, st, al, logger)
	srv.SetOnBrandCreated(func(b store.Brand) {
		go func() {
			onbCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			sched.runner.OnboardBrand(onbCtx, b)
		}()
	})
	sched.Start(ctx)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Listen)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("signal received; shutting down")
	case err := <-errCh:
		logger.Error("server", "err", err)
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	sched.Wait()
	logger.Info("stopped")
}

// scheduler runs the CT poll and the daily NRD pass in background goroutines.
type scheduler struct {
	cfg    *config.Config
	runner *Runner
	log    *slog.Logger

	wg     sync.WaitGroup
	cancel context.CancelFunc
}

func newScheduler(cfg *config.Config, st *store.Store, al *alert.Dispatcher, logger *slog.Logger) *scheduler {
	return &scheduler{
		cfg:    cfg,
		runner: newRunner(cfg, st, al, logger),
		log:    logger,
	}
}

// Start launches the scheduler goroutines under a derived context.
func (s *scheduler) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel

	s.wg.Add(1)
	go s.ctLoop(ctx)

	s.wg.Add(1)
	go s.nrdLoop(ctx)

	if cs := collect.NewCertstreamClient(s.cfg.CertstreamURL); cs != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.log.Info("certstream enabled", "url", s.cfg.CertstreamURL)
			_ = cs.Run(ctx, func(domain, issuer string) {
				inCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				s.runner.IngestCertstreamDomain(inCtx, domain, issuer)
			})
		}()
	}
}

// Wait cancels the scheduler context and blocks until goroutines exit.
func (s *scheduler) Wait() {
	s.cancel()
	s.wg.Wait()
}

// ctLoop polls CT immediately, then every CTInterval (PRD §7.2).
func (s *scheduler) ctLoop(ctx context.Context) {
	defer s.wg.Done()
	run := func() {
		runCtx, cancel := context.WithTimeout(ctx, s.cfg.CTInterval)
		defer cancel()
		if err := s.runner.Run(runCtx, "ct"); err != nil {
			s.log.Error("ct scan", "err", err)
		}
	}
	run()
	t := time.NewTicker(s.cfg.CTInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

// nrdLoop runs the NRD pass daily at the configured UTC time (PRD §7.3).
// The next-run time is recomputed each iteration, so clock drift or a missed
// tick self-corrects.
func (s *scheduler) nrdLoop(ctx context.Context) {
	defer s.wg.Done()
	for {
		next, err := nextNRD(s.cfg.NRDTime)
		if err != nil {
			s.log.Error("nrd schedule", "err", err)
			return
		}
		s.log.Info("next NRD run", "at", next.UTC().Format(time.RFC3339))
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			if err := s.runner.Run(runCtx, "nrd"); err != nil {
				s.log.Error("nrd scan", "err", err)
			}
			cancel()
		}
	}
}

// nextNRD returns the next HH:MM (UTC) instant strictly after now.
func nextNRD(hhmm string) (time.Time, error) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return time.Time{}, err
	}
	now := time.Now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next, nil
}
