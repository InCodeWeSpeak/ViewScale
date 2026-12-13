// app-server is ViewScale's app server: the web app, its API, and the way between a
// person or an agent and a Device. See docs/app-server.md.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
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
		command := map[string]func([]string) error{"sql": common.RunSQL}[os.Args[1]]
		if command != nil {
			if err := command(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	// Its log goes to whatever reads stderr, conmon under Podman. If that reader
	// dies, Go ends a program on its next write to stderr unless SIGPIPE is
	// handled: one log line would take the server down without a word. Ignored,
	// the write fails and the server keeps serving.
	signal.Ignore(syscall.SIGPIPE)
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
	if cfg.SealKey, cfg.ServerKey, err = common.ServerKeyIn(cfg.Data); err != nil {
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

	made, err := routes.Bootstrap(ctx, db, cfg.OwnerEmail, cfg.OwnerPassword)
	if err != nil {
		return err
	}
	if made {
		log.Info("owner made", "email", cfg.OwnerEmail)
	}

	files, err := common.NewSite(os.DirFS(cfg.Web))
	if err != nil {
		return fmt.Errorf("web app: %w", err)
	}
	if err := files.Mount("/api/daemon/downloads", os.DirFS(cfg.Downloads)); err != nil {
		return fmt.Errorf("downloads: %w", err)
	}
	// The builds beside it, described in a manifest held in memory and served
	// over whatever one the downloads folder holds. Devices update when the
	// version differs from theirs, told on their sealed socket as they
	// connect, with the hash of their build.
	if common.Version == "" {
		log.Warn("no release version: Devices are not told to update")
	} else if release, err := common.MakeRelease(cfg.Downloads, common.Version); err != nil {
		return fmt.Errorf("release: %w", err)
	} else if release == nil {
		log.Warn("no daemon builds: Devices are not told to update", "folder", cfg.Downloads)
		common.Version = ""
	} else {
		for name, body := range release {
			files.Put("/api/daemon/downloads/"+name, body)
		}
		log.Info("release", "version", common.Version)
	}

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           routes.NewServer(cfg, db, files, common.Mail{Logger: log}, log),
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
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ServeTLS(common.RedirectHTTP{Listener: ln}, certFile, keyFile) }()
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
