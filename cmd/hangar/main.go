// SPDX-License-Identifier: MIT

// Command hangar is a self-hosted update server.
//
//	hangar serve    [--config hangar.yaml]   run the server
//	hangar migrate  [--config hangar.yaml]   bring the database schema up to date
//	hangar keygen   --out key.pem [--kid K]  make an Ed25519 manifest signing key
//	hangar publish  ...                      create, upload, publish and place a release
//	hangar version                           print the version
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/manifest"
	"github.com/Imposter/hangar/internal/metrics"
	"github.com/Imposter/hangar/internal/server"
	"github.com/Imposter/hangar/internal/storage"
	"github.com/Imposter/hangar/internal/telemetry"
	"github.com/Imposter/hangar/ui"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func usage() {
	fmt.Fprintf(os.Stderr, `hangar %s: a self-hosted update server

Usage:
  hangar serve    [--config FILE]     run the server
  hangar migrate  [--config FILE]     bring the database schema up to date and exit
  hangar keygen   --out FILE [--kid K] make an Ed25519 manifest signing key
  hangar publish  [flags]             publish a release from CI (hangar publish --help)
  hangar version                      print the version

The config file defaults to $HANGAR_CONFIG, else hangar.yaml if it exists. Every setting
can be overridden with HANGAR_<PATH> environment variables (HANGAR_AUTH_CLIENT_SECRET).
`, version)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "migrate":
		err = migrate(os.Args[2:])
	case "keygen":
		err = keygen(os.Args[2:])
	case "publish":
		err = publish(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(version)
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hangar:", err)
		os.Exit(1)
	}
}

func configPath(fs *flag.FlagSet) *string {
	def := os.Getenv("HANGAR_CONFIG")
	if def == "" {
		if _, err := os.Stat("hangar.yaml"); err == nil {
			def = "hangar.yaml"
		}
	}
	return fs.String("config", def, "config file (empty: defaults and environment only)")
}

func loadConfig(args []string, name string) (*config.Config, error) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	path := configPath(fs)
	fs.Parse(args)
	return config.Load(*path)
}

func newLogger(c *config.Config) *slog.Logger {
	var lvl slog.Level
	lvl.UnmarshalText([]byte(c.Log.Level))
	opts := &slog.HandlerOptions{Level: lvl}
	if c.Log.Format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

func openStore(ctx context.Context, c *config.Config) (storage.Store, error) {
	if c.Storage.Driver == "s3" {
		s := c.Storage.S3
		return storage.NewS3(ctx, storage.S3Config{
			Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Prefix: s.Prefix, AccessKeyID: s.AccessKeyID,
			SecretAccessKey: s.SecretAccessKey, UsePathStyle: s.UsePathStyle, InsecureSkipVerify: s.InsecureSkipVerify, PartSize: int64(s.PartSize),
		})
	}
	return storage.NewFS(c.Storage.FS.Dir)
}

func migrate(args []string) error {
	c, err := loadConfig(args, "migrate")
	if err != nil {
		return err
	}
	d, err := db.Open(c.Database.Driver, c.Database.DSN, true)
	if err != nil {
		return err
	}
	defer d.Close()
	fmt.Println("the database schema is up to date")
	return nil
}

func serve(args []string) error {
	c, err := loadConfig(args, "serve")
	if err != nil {
		return err
	}
	log := newLogger(c)
	slog.SetDefault(log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	tel, err := telemetry.Setup(ctx, c, version, true)
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		sctx, cancel := telemetry.ShutdownTimeout()
		defer cancel()
		if err := tel.Shutdown(sctx); err != nil {
			log.Warn("flushing telemetry", "err", err)
		}
	}()
	d, err := db.Open(c.Database.Driver, c.Database.DSN, true)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer d.Close()
	if tel.Tracer != nil {
		if err := d.Gorm().Use(telemetry.GormTracing{Tracer: tel.Tracer, Statements: c.Telemetry.Traces.DBStatements}); err != nil {
			return fmt.Errorf("database tracing: %w", err)
		}
	}
	st, err := openStore(ctx, c)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	var signer *manifest.Signer
	if c.Signing.KeyFile != "" {
		if signer, err = manifest.LoadSigner(c.Signing.KeyFile, c.Signing.Kid); err != nil {
			return fmt.Errorf("signing: %w", err)
		}
	}
	webFS := ui.FS()
	if c.Web.Dir != "" {
		webFS = os.DirFS(c.Web.Dir)
	}
	m, err := metrics.New(tel.Meters, version)
	if err != nil {
		return err
	}
	srv, err := server.New(server.Options{Config: c, DB: d, Store: st, Signer: signer, Logger: log, Metrics: m, Prometheus: tel.Prometheus, Tracer: tel.Tracer, UI: webFS, Version: version})
	if err != nil {
		return err
	}
	go srv.Sweep(ctx, 10*time.Minute)

	if c.Auth.DevUser != nil {
		log.Warn("development sign-in is on: anyone who can reach this address is signed in as auth.dev_user", "listen", c.Listen, "user", c.Auth.DevUser.Sub)
	} else if !c.Auth.OIDCEnabled() {
		log.Warn("no auth.issuer: the publisher API refuses every request; only the client API works")
	}
	if c.Telemetry.OTLP.Endpoint != "" {
		log.Info("telemetry export on", "endpoint", c.Telemetry.OTLP.Endpoint, "protocol", c.Telemetry.OTLP.Protocol, "metrics", c.Telemetry.MetricsPushed(), "traces", c.Telemetry.TracesEnabled())
	}
	if !ui.Built() && c.Web.Dir == "" {
		log.Warn("this binary was built without the web UI (ui/dist); serving a placeholder page")
	}

	hs := &http.Server{Addr: c.Listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, BaseContext: func(net.Listener) context.Context { return ctx }}
	errc := make(chan error, 2)
	go func() {
		log.Info("listening", "addr", c.Listen, "public_url", c.PublicURL, "version", version, "storage", c.Storage.Driver, "database", c.Database.Driver)
		errc <- hs.ListenAndServe()
	}()
	var ms *http.Server
	if c.MetricsListen != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", srv.MetricsHandler())
		ms = &http.Server{Addr: c.MetricsListen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			log.Info("metrics listening", "addr", c.MetricsListen)
			errc <- ms.ListenAndServe()
		}()
	}
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if ms != nil {
		ms.Shutdown(sctx)
	}
	return hs.Shutdown(sctx)
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "", "where to write the PEM private key (required; not overwritten)")
	kid := fs.String("kid", "", "key ID (default: derived from the public key)")
	fs.Parse(args)
	if *out == "" {
		fs.Usage()
		return errors.New("--out is required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pemKey, err := manifest.EncodePrivateKey(priv)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(pemKey); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	k := *kid
	if k == "" {
		k = manifest.DefaultKid(pub)
	}
	fmt.Printf("wrote %s\nkid: %s\nx:   %s\n\nConfigure:\n  signing:\n    key_file: %s\n    kid: %q\n", *out, k, base64.RawURLEncoding.EncodeToString(pub), *out, k)
	return nil
}
