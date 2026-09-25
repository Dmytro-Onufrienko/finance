// Command server runs the finance web app.
//
//	server               start HTTP server (default)
//	server healthcheck   GET {base}/healthz on the local server; exit 0 if healthy
//	server create-user --username NAME   create a user (password prompted, no echo)
//	server backup-now    make a backup immediately (same rules as the daily one)
package main

import (
	"context"
	"database/sql"
	"errors"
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
	"finance/internal/core/security"
	"finance/internal/core/backup"
	"finance/internal/bonds"
	"finance/internal/core/config"
	"finance/internal/core/database"
	"finance/internal/core/server"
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
	default:
		err = fmt.Errorf("unknown command %q (serve | healthcheck | create-user | backup-now)", cmd)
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
	go every(ctx, 24*time.Hour, func() {
		list, err := bonds.FetchNBU(ctx, bonds.NBUURL)
		if err != nil {
			log.Error("nbu sync", "err", err)
			return
		}
		n, err := bonds.SyncBonds(ctx, sqlDB, list, time.Now())
		if err != nil {
			log.Error("nbu sync", "err", err)
			return
		}
		log.Info("nbu sync", "bonds", len(list), "changed", n)
	})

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
