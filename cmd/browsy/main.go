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
	"syscall"
	"time"

	"github.com/GatoSerio/browsy/internal/api"
	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/mounter"
	"github.com/GatoSerio/browsy/web"
)

var (
	version = "dev" // set with -ldflags "-X main.version=..."
	built   = ""    // build time, set with -ldflags "-X main.built=..."
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck(config.Load().Addr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// Work a module does in a process of its own (internal/module).
	if ran, err := module.RunCommand(os.Args); ran {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := config.Load()
	// The data folder holds the database: password hashes, two-step login
	// secrets, mail/Telegram/ntfy passwords and the cookie signing key.
	// Only Browsy's own user may read it. The umask is private only while
	// the folder and the database files are made: files Browsy writes onto
	// the disks keep the usual permissions, so other programs on the host
	// can still read them.
	var database *sql.DB
	err := withUmask(0o077, func() error {
		if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
			return err
		}
		if err := checkWritable(cfg.DataDir); err != nil {
			return err
		}
		var err error
		database, err = db.Open(cfg.DBPath())
		return err
	})
	if err != nil {
		return err
	}
	defer database.Close()
	makePrivate(cfg.DataDir, cfg.DBPath())

	srv := api.New(cfg, database, web.FS(), version)
	srv.Built = built
	if cfg.MounterSocket != "" {
		// SMART data for the disks browsy-mounter manages is read by it on
		// the host, so the container needs no access to the disk devices.
		srv.Health.Helper = mounter.NewClient(cfg.MounterSocket)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		// No read/write timeouts: downloads, uploads and event streams are
		// long. Request bodies have their own deadlines (api/deadline.go).
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()
	srv.Start(ctx)
	go housekeeping(ctx, srv)

	if !cfg.RequireMount {
		slog.Warn("BROWSY_REQUIRE_MOUNT is off: unmounted disk folders will be written to (development only)")
	}
	if api.Require2FAMode(cfg.Require2FA) == "off" {
		slog.Warn("BROWSY_REQUIRE_2FA is off: a password alone logs in from anywhere; set it to outside if Browsy can be reached from the internet")
	}
	slog.Info("browsy starting", "version", version, "addr", cfg.Addr, "disks", cfg.DisksRoot, "data", cfg.DataDir)
	err = httpSrv.ListenAndServe()
	srv.LiveShutdown() // text being edited live is saved; live editors stop waiting
	srv.SaveStats()    // the traffic totals and records, kept across restarts
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func housekeeping(ctx context.Context, srv *api.Server) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	var lastPrune time.Time
	for {
		srv.Sessions.PurgeExpired(ctx)
		srv.CleanupUploads()
		srv.ExpireTrash(ctx)
		if time.Since(lastPrune) > 24*time.Hour {
			lastPrune = time.Now()
			srv.Thumbs.Prune(90 * 24 * time.Hour) // drop thumbnails unused for 3 months
			srv.Jobs.Prune(ctx, 90*24*time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// withUmask runs fn with the process umask set to mask, then restores it.
// Only call it before other goroutines start creating files.
func withUmask(mask int, fn func() error) error {
	old := syscall.Umask(mask)
	defer syscall.Umask(old)
	return fn()
}

// makePrivate makes the data folder 0700 and the database files 0600, also
// when an older version created them readable by everyone.
func makePrivate(dir, dbPath string) {
	if err := os.Chmod(dir, 0o700); err != nil {
		slog.Warn("could not make the data folder private (chmod 700)", "dir", dir, "err", err)
	}
	for _, f := range []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"} {
		if err := os.Chmod(f, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("could not make a database file private (chmod 600)", "file", f, "err", err)
		}
	}
}

// checkWritable fails early, with the fix, when the data folder belongs to
// another user (e.g. created by an older image that ran as root).
func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("the data folder %s is not writable by uid %d: on the host run `sudo chown -R %d:%d <data folder>` (%w)",
			dir, os.Getuid(), os.Getuid(), os.Getgid(), err)
	}
	f.Close()
	return os.Remove(f.Name())
}
