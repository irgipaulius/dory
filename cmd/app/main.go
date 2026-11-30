package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/irgipaulius/cogs/pkg/config"
	"github.com/irgipaulius/cogs/pkg/jobs"
	"github.com/irgipaulius/dory/internal/boot"
	"github.com/irgipaulius/dory/internal/db"
	"github.com/irgipaulius/dory/internal/detect"
	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/gate"
	"github.com/irgipaulius/dory/internal/httpapi"
	"github.com/irgipaulius/dory/internal/paths"
	"github.com/irgipaulius/dory/internal/queries"
	"github.com/irgipaulius/dory/internal/settings"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve", "migrate":
	case "version":
		fmt.Println("dory 1.0.0")
		return
	default:
		usage()
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	envFile := fs.String("env", ".env", "env file")
	_ = fs.Parse(os.Args[2:])

	switch os.Args[1] {
	case "migrate":
		if err := migrate(*envFile); err != nil {
			log.Fatal(err)
		}
	case "serve":
		if err := serve(*envFile); err != nil {
			log.Fatal(err)
		}
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: app serve|migrate|version [-env .env]")
}

func prepareEnv(envFile string) (boot.Secrets, error) {
	applyDefault(envFile, "COGS_DB_PATH", "data/dory.db")
	applyDefault(envFile, "COGS_MAX_UPLOAD_BYTES", "1048576")
	applyDefault(envFile, "COGS_LISTEN", "127.0.0.1:18810")
	return boot.Ensure(envFile)
}

func applyDefault(envFile, key, value string) {
	if os.Getenv(key) != "" {
		return
	}
	b, err := os.ReadFile(envFile)
	if err == nil && bytes.Contains(b, []byte(key+"=")) {
		return
	}
	_ = os.Setenv(key, value)
}

func open(ctx context.Context, envFile string) (*queries.DB, config.App, int64, error) {
	cfg, err := config.Load(envFile)
	if err != nil {
		return nil, config.App{}, 0, err
	}
	pools, err := db.Open(cfg.DBPath)
	if err != nil {
		return nil, config.App{}, 0, err
	}
	ver, err := db.Migrate(ctx, pools.Writer)
	if err != nil {
		_ = pools.Close()
		return nil, config.App{}, 0, err
	}
	if err := jobs.EnsureSchema(ctx, pools.Writer); err != nil {
		_ = pools.Close()
		return nil, config.App{}, 0, err
	}
	q := &queries.DB{W: pools.Writer, R: pools.Reader}
	return q, cfg, ver, nil
}

func migrate(envFile string) error {
	if _, err := prepareEnv(envFile); err != nil {
		return err
	}
	ctx := context.Background()
	q, _, ver, err := open(ctx, envFile)
	if err != nil {
		return err
	}
	defer q.W.Close()
	defer q.R.Close()
	sec, _ := boot.Ensure(envFile)
	if err := q.EnsureDefaults(ctx, sec.AnonEnabled); err != nil {
		return err
	}
	fmt.Println("migration version:", ver)
	return nil
}

func serve(envFile string) error {
	sec, err := prepareEnv(envFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q, cfg, _, err := open(ctx, envFile)
	if err != nil {
		return err
	}
	defer q.W.Close()
	defer q.R.Close()
	if err := q.EnsureDefaults(ctx, sec.AnonEnabled); err != nil {
		return err
	}
	settingsFn := func() settings.Values {
		m, err := q.Settings(context.Background())
		base := settings.Defaults(sec.AnonEnabled)
		if err != nil {
			return base
		}
		return settings.Parse(m, base)
	}
	sup := &engine.Supervisor{
		EngineDir: paths.EngineDir(cfg.DBPath),
		DBPath:    cfg.DBPath,
		Settings:  settingsFn,
	}
	jobs.Expect("engine", 24*time.Hour)
	jobs.Expect("cache_purge", time.Hour)
	sup.Start(ctx)
	go func() {
		jobs.Report("cache_purge", q.PurgeExpired(context.Background()))
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				jobs.Report("cache_purge", q.PurgeExpired(context.Background()))
			}
		}
	}()

	cur := settingsFn()
	api := httpapi.New(&httpapi.Server{
		DB: q, Engine: sup, Gate: gate.New(cur.InterThreads, cur.QueueLength),
		Detect: detect.New(), PageOrigin: cfg.PublicPageOrigin, APIOrigin: cfg.PublicAPIURL,
		SessionSecret: []byte(cfg.SessionSecret), AdminUser: sec.AdminUser, AdminHash: sec.AdminHash,
		InternalToken: sec.InternalToken, TokenKey: sec.TokenKey, AnonDefault: sec.AnonEnabled, MaxBody: cfg.MaxUploadBytes,
	})
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		cancel()
		sup.Stop()
		return err
	case <-sig:
	}
	shut, shutCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer shutCancel()
	err = srv.Shutdown(shut)
	cancel()
	sup.Stop()
	return err
}
