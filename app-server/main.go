// app-server is ViewScale's app server: the web app, its API, and the way between a
// person or an agent and a Device. See docs/app-server.md.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/routes"
)

func main() {
	if len(os.Args) > 1 {
		command := map[string]func([]string) error{"sql": common.RunSQL, "set-password": common.RunSetPassword}[os.Args[1]]
		if command != nil {
			if err := command(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second signal ends it at once.
	context.AfterFunc(ctx, stop)
	if err := run(ctx, log); err != nil {
		log.Error("app server stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := common.LoadConfig(os.Args[1:], os.Getenv)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(cfg.Data, 0o700); err != nil {
		return err
	}
	if cfg.SealKey, err = common.SealKeyIn(cfg.Data); err != nil {
		return err
	}
	if cfg.ServerKey, err = common.ServerKeyIn(cfg.Data); err != nil {
		return err
	}
	db, err := common.OpenStore(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer db.Close()
	// What was applied is said even when a later one failed.
	applied, err := common.Migrate(ctx, db)
	for _, name := range applied {
		log.Info("migration applied", "name", name)
	}
	if err != nil {
		return err
	}

	made, generated, err := routes.Bootstrap(ctx, db, cfg.AdminEmail, cfg.AdminPassword)
	if err != nil {
		return fmt.Errorf("the settings: %w", err)
	}
	if made {
		log.Info("settings made", "email", cfg.AdminEmail)
	}
	// Written once: from here on it is kept only as a hash.
	if generated != "" {
		log.Info("first password", "email", cfg.AdminEmail, "password", generated)
	}
	var sender common.MailSender = common.MailToLog{Logger: log}
	if cfg.SMTPHost != "" {
		sender = &common.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom}
	}

	files, err := common.NewSite(os.DirFS(cfg.Web))
	if err != nil {
		return fmt.Errorf("web app: %w", err)
	}
	if err := files.Mount("/daemon/dl", os.DirFS(cfg.Downloads)); err != nil {
		return fmt.Errorf("downloads: %w", err)
	}
	// The builds beside it, described and signed with this app server's own
	// server key, served over whatever manifest the downloads folder holds.
	// Devices update when the version differs from theirs, told as they
	// connect.
	released := filepath.Join(cfg.Data, "release")
	if common.Version == "" {
		log.Warn("no release version: Devices are not told to update")
	} else if n, err := common.WriteRelease(cfg.Downloads, released, common.Version, cfg.ServerKey); err != nil {
		return fmt.Errorf("release: %w", err)
	} else if n == 0 {
		log.Warn("no daemon builds: Devices are not told to update", "folder", cfg.Downloads)
		common.Version = ""
	} else if err := files.Mount("/daemon/dl", os.DirFS(released)); err != nil {
		return fmt.Errorf("release: %w", err)
	} else {
		log.Info("release", "version", common.Version, "builds", n)
	}

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           routes.NewServer(cfg, db, files, sender, log),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// HTTP/1.1 only: every channel is a WebSocket, which takes over the
		// connection.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
	}
	certFile, keyFile := cfg.TLSCert, cfg.TLSKey
	if certFile == "" {
		dir := filepath.Join(cfg.Data, "tls")
		if certFile, keyFile, err = common.LocalCert(dir); err != nil {
			return err
		}
		log.Info("local certificate", "file", filepath.Join(dir, "cert.pem"))
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServeTLS(certFile, keyFile) }()
	log.Info("app server listening", "port", cfg.Port)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// What is in flight gets ten seconds to finish.
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
