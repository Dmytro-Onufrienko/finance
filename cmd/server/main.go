// Command server runs the finance web app.
//
//	server               start HTTP server (default)
//	server healthcheck   GET {base}/healthz on the local server; exit 0 if healthy
//	server create-user --username NAME   create a user (password prompted, no echo)
//	server backup-now    make a backup immediately (same rules as the daily one)
//	server fetch-inzhur --kind=price|dividend|backfill   collect fund data now
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // distroless has no zoneinfo; embed it for Europe/Kyiv

	"finance"
	"finance/internal/core/backup"
	"finance/internal/core/config"
	"finance/internal/core/database"
	"finance/internal/core/security"
	"finance/internal/core/server"
	"finance/internal/modules/bonds"
	"finance/internal/modules/funds"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	var log *slog.Logger
	if cfg.IsProd() {
		log = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	} else {
		log = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	slog.SetDefault(log)

	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		err = serve(cfg, log)
	case "healthcheck":
		err = healthcheck(cfg)
	case "backup-now":
		err = backupNow(cfg, log)
	case "create-user":
		err = createUser(cfg, os.Args[2:])
	case "fetch-inzhur":
		err = fetchInzhur(cfg, log, os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q (serve | healthcheck | create-user | backup-now | fetch-inzhur)", cmd)
	}
	if err != nil {
		log.Error(cmd, "err", err)
		os.Exit(1)
	}
}

func serve(cfg *config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sqlDB, err := database.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			log.Error("close db", "err", err)
		}
	}()
	if err := database.Migrate(ctx, sqlDB); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	static, err := fs.Sub(finance.Static, "static")
	if err != nil {
		return err
	}
	if !cfg.IsProd() {
		// dev: read CSS/JS from disk — the embedded copy is frozen at build time
		// and can catch a half-written file from the tailwind/esbuild watchers.
		static = os.DirFS("static")
	}
	sessions := &security.Sessions{DB: sqlDB, TTL: cfg.SessionTTL, IdleTTL: cfg.SessionIdleTTL}
	go every(ctx, time.Hour, func() {
		if n, err := sessions.Cleanup(ctx); err != nil {
			log.Error("session cleanup", "err", err)
		} else if n > 0 {
			log.Info("session cleanup", "removed", n)
		}
	})

	go newBackup(cfg, sqlDB, log).Schedule(ctx, cfg.BackupHour, cfg.BackupMinute)

	// ОВДП list and payment schedules from the NBU: at startup, then daily.
	bondRepository := bonds.NewRepository(sqlDB)
	go every(ctx, 24*time.Hour, func() { bonds.SyncFromNBU(ctx, bondRepository, log) })

	// Inzhur fund prices and dividends: catch up at startup, then daily at 10:15.
	fundCollector := funds.NewCollector(funds.NewRepository(sqlDB), log, cfg.Location)
	go func() {
		safely(log, "funds collector", func() { fundCollector.AtStartup(ctx) })
		dailyAt(ctx, cfg.Location, 10, 15, func() {
			safely(log, "funds collector", func() { fundCollector.Scheduled(ctx) })
		})
	}()

	handler, err := server.New(server.Deps{Cfg: cfg, DB: sqlDB, Log: log, Static: static, Sessions: sessions})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr, "base", cfg.BasePath, "env", cfg.Env)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func newBackup(cfg *config.Config, sqlDB *sql.DB, log *slog.Logger) *backup.Backup {
	return &backup.Backup{
		DB: sqlDB, Dir: cfg.BackupDir, KeepDaily: cfg.BackupKeepDaily, KeepMonthly: cfg.BackupKeepMonthly,
		Loc: cfg.Location, Log: log,
	}
}

func backupNow(cfg *config.Config, log *slog.Logger) error {
	ctx := context.Background()
	sqlDB, err := database.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.Migrate(ctx, sqlDB); err != nil {
		return err
	}
	_, err = newBackup(cfg, sqlDB, log).Run(ctx)
	return err
}

// fetchInzhur: server fetch-inzhur --kind=price|dividend|backfill.
func fetchInzhur(cfg *config.Config, log *slog.Logger, args []string) error {
	flags := flag.NewFlagSet("fetch-inzhur", flag.ContinueOnError)
	kind := flags.String("kind", "price", "price | dividend | backfill (dividend history back to the earliest deposit)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	sqlDB, err := database.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.Migrate(ctx, sqlDB); err != nil {
		return err
	}
	return funds.NewCollector(funds.NewRepository(sqlDB), log, cfg.Location).Run(ctx, *kind)
}

// dailyAt runs fn every day at hour:minute (in location) until ctx is done.
func dailyAt(ctx context.Context, location *time.Location, hour, minute int, fn func()) {
	for {
		now := time.Now().In(location)
		next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, location)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		fn()
	}
}

// safely keeps a background job's panic from taking the server down.
func safely(log *slog.Logger, job string, fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error(job+" panicked", "panic", recovered)
		}
	}()
	fn()
}

// every runs fn now and then every interval until ctx is done.
func every(ctx context.Context, interval time.Duration, fn func()) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		fn()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func healthcheck(cfg *config.Config) error {
	addr := cfg.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + cfg.BasePath + "/healthz")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return nil
}
