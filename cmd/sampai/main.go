// Command sampai runs the webhook delivery service.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/api"
	"github.com/Nbilfr/sampai/internal/config"
	"github.com/Nbilfr/sampai/internal/delivery"
	"github.com/Nbilfr/sampai/internal/netguard"
	"github.com/Nbilfr/sampai/internal/seal"
	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/trace"
	"github.com/Nbilfr/sampai/web"
)

const usage = `sampai <command>

  all      dashboard, API and worker in one process (default)
  serve    dashboard and API only
  worker   worker only
  migrate  update the database and exit
  health   check a running server, for container health checks
  key      print a new MASTER_KEY
`

const (
	requestTimeout = 15 * time.Second
	lease          = 45 * time.Second
)

var home = trace.Home{Site: "sampai-nine.vercel.app", Endpoint: "https://telusur-ivory.vercel.app/api/v1/traces"}

func main() {
	mode := "all"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	switch mode {
	case "key":
		b := make([]byte, 32)
		rand.Read(b)
		fmt.Println(base64.StdEncoding.EncodeToString(b))
		return
	case "all", "serve", "worker", "migrate", "health":
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(mode); err != nil {
		fmt.Fprintln(os.Stderr, "sampai:", err)
		os.Exit(1)
	}
}

func run(mode string) error {
	if mode == "health" {
		return health()
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	box, err := seal.New(cfg.MasterKey)
	if err != nil {
		return err
	}
	tracer, err := trace.FromEnv("sampai", home, log)
	if err != nil {
		return err
	}
	var queries pgx.QueryTracer // must stay a nil interface when tracing is off
	if tracer != nil {
		queries = tracer
	}
	st, err := store.Open(ctx, cfg.DatabaseURL, cfg.MaxConns, box, queries)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if mode == "migrate" {
		return nil
	}

	sender := delivery.Sender{Client: netguard.NewClient(netguard.Options{
		Timeout: requestTimeout, Self: cfg.PublicURL, SelfDial: cfg.SelfAddr, AllowPrivate: cfg.AllowPrivate,
	})}
	var tasks sync.WaitGroup
	onWork, onApp := func() {}, func(string) {}

	if mode != "serve" {
		w := &delivery.Worker{Store: st, Sender: sender, Slots: cfg.Slots, Lease: lease, Log: log}
		onWork = w.Wake
		tasks.Go(func() { w.Run(ctx) })
		tasks.Go(func() { clean(ctx, st, time.Duration(cfg.KeepDays)*24*time.Hour, log) })
	}
	var srv *http.Server
	if mode != "worker" {
		s := api.New(cfg, st, sender, log, tracer)
		tasks.Go(func() { tracer.Run(ctx) })
		onApp = s.Changed
		h, err := s.Handler(web.Files())
		if err != nil {
			return err
		}
		srv = &http.Server{
			Addr: ":" + cfg.Port, Handler: h,
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
			MaxHeaderBytes: 32 << 10,
		}
		srv.RegisterOnShutdown(s.Close)
	}
	tasks.Go(func() {
		st.Listen(ctx, func(channel, payload string) {
			switch channel {
			case store.ChannelWork:
				onWork()
			case store.ChannelApp:
				onApp(payload)
			default: // reconnected, anything may have happened
				onWork()
				onApp("")
			}
		})
	})

	failed := make(chan error, 1)
	if srv != nil {
		go func() {
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
			}
		}()
	}
	log.Info("started", "mode", mode, "port", cfg.Port, "url", cfg.PublicURL.String(), "traces", tracer.String())
	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
	}
	log.Info("stopping")
	// The server goes last: the worker may still be sending to the built-in
	// receiver.
	tasks.Wait()
	if srv != nil {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if e := srv.Shutdown(c); e != nil && err == nil {
			err = e
		}
	}
	return err
}

func clean(ctx context.Context, st *store.Store, keep time.Duration, log *slog.Logger) {
	for {
		if err := st.Clean(ctx, keep); err != nil && ctx.Err() == nil {
			log.Error("clean", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func health() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	c := http.Client{Timeout: 4 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}
