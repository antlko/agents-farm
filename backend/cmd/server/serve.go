package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"agent-farm/internal/api"
	"agent-farm/internal/config"
	"agent-farm/internal/crypt"
	"agent-farm/internal/db"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
	"agent-farm/internal/webui"
)

// serve runs the HTTP server until ctx is cancelled.
func serve(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("the configuration is not valid:\n%w\nSee .env.example for every setting", err)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))

	pool, err := db.Open(ctx, cfg.DatabaseURL.Reveal(), 60*time.Second)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	st := store.New(pool)
	fs, err := files.New(cfg.DataDir)
	if err != nil {
		return err
	}
	box, err := crypt.New(cfg.MasterKeyBytes)
	if err != nil {
		return err
	}
	hub := events.NewHub()
	f := flow.New(st, fs, hub, flow.Settings{
		Lease: cfg.Lease, Undo: cfg.Undo, SlotCPUs: cfg.SlotCPUs, SlotMemoryMB: cfg.SlotMemoryMB,
		CommitName: cfg.CommitName, CommitEmail: cfg.CommitEmail, PublicURL: cfg.PublicURL,
	}, nil)

	seeds := map[string]string{}
	var order []string
	for _, s := range pipeline.Seeds() {
		seeds[s.Name] = s.YAML
		order = append(order, s.Name)
	}
	if seeded, err := st.SeedPipelines(ctx, seeds, order, time.Now()); err != nil {
		return err
	} else if seeded {
		slog.Info("created the default pipelines", "names", order)
	}
	// a restart must not make every running step look lost
	if err := f.ExtendLeases(ctx); err != nil {
		return err
	}

	app := api.New(cfg, st, f, fs, box, hub, webui.Handler(webui.Dist()), version)
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}

	if n, err := st.Q().CountUsers(ctx); err == nil && n == 0 {
		slog.Info("no account exists yet: open the dashboard and create the first admin",
			"url", cfg.PublicURL, "setup_code", cfg.AdminSetupToken.Reveal())
	}

	bg, stopBg := context.WithCancel(ctx)
	defer stopBg()
	// tasks that finished before round 2 get their memory summary (idempotent;
	// an error is logged and does not stop the server)
	go func() {
		if err := f.BackfillSummaries(bg); err != nil && bg.Err() == nil {
			slog.Error("building the summaries of finished tasks failed", "err", err)
		}
	}()
	go sweepLoop(bg, f)
	go prLoop(bg, f)

	errc := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", cfg.ListenAddr, "public_url", cfg.PublicURL, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	select {
	case err := <-errc:
		return fmt.Errorf("cannot listen on %s: %w", cfg.ListenAddr, err)
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

// sweepLoop runs the lease, time-limit and approval sweeper every 5 s.
func sweepLoop(ctx context.Context, f *flow.Flow) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := f.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.Error("sweeper failed", "err", err)
			}
		}
	}
}

// prLoop finishes pull_request steps in the open_pr phase; it also resumes
// them after a restart.
func prLoop(ctx context.Context, f *flow.Flow) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-f.PRNudge():
		}
		if err := f.ProcessOpenPR(ctx); err != nil && ctx.Err() == nil {
			slog.Error("opening pull requests failed", "err", err)
		}
	}
}
