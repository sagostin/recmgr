package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"recording-manager/internal/api"
	"recording-manager/internal/audio"
	"recording-manager/internal/config"
	"recording-manager/internal/db"
	"recording-manager/internal/store"
	"recording-manager/internal/worker"
)

func main() {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gdb, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	if err := db.Migrate(gdb); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	st := store.New(gdb, cfg)
	if err := st.BackfillTimelines(ctx); err != nil {
		log.Fatalf("backfill timelines: %v", err)
	}
	if err := st.SeedProviders(ctx, cfg); err != nil {
		log.Fatalf("seed providers: %v", err)
	}

	if err := st.SeedAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		log.Fatalf("seed admin: %v", err)
	}
	go func() { // tidy expired sessions daily
		for {
			st.PurgeExpiredSessions(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(24 * time.Hour):
			}
		}
	}()

	ff := audio.FFmpeg{Bin: cfg.FFmpeg}
	st.SetDecoder(func(ctx context.Context, data []byte) ([]byte, error) { return ff.Decode(ctx, data, 0) })
	wk := worker.New(st, ff)
	go wk.Run(ctx, cfg.Workers)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(st, wk, ff).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Printf("listening on %s", cfg.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
