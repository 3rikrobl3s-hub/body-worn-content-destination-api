package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/api"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/config"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/jobs"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/media"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/migrate"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/storage"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/store"
	"github.com/3rikrobl3s-hub/body-worn-content-destination-api/cloud/internal/twelvelabs"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err := run(); err != nil {
		slog.Error("catalog exited", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	if err := cfg.ValidateForAPI(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}
	if err := migrate.Apply(ctx, pool); err != nil {
		return err
	}

	catalog := store.NewPostgres(pool)
	var objects storage.ObjectStore
	if cfg.ObjectStoreConfigured() {
		s3, err := storage.NewS3(ctx, storage.S3Config{
			Endpoint:     cfg.S3Endpoint,
			Bucket:       cfg.S3Bucket,
			Region:       cfg.S3Region,
			AccessKey:    cfg.S3AccessKey,
			SecretKey:    cfg.S3SecretKey,
			Prefix:       cfg.S3Prefix,
			UsePathStyle: cfg.S3UsePathStyle,
		})
		if err != nil {
			return err
		}
		objects = s3
	} else {
		slog.Warn("object storage not configured; verify/remux/thumbnail steps will fail until S3_* is set")
	}

	var tl twelvelabs.Client
	if cfg.TwelveLabsConfigured() {
		tl = twelvelabs.New(cfg.TwelveLabsAPIKey, cfg.TwelveLabsBaseURL, cfg.TwelveLabsIndexID)
	} else {
		tl = twelvelabs.SkipClient{}
		slog.Info("twelvelabs not configured; indexing step will be skipped / not configured")
	}

	srv := &api.Server{
		Store:       catalog,
		APIToken:    cfg.APIToken,
		IngestToken: cfg.IngestToken,
		MaxAttempts: cfg.MaxAttempts,
	}
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("catalog api listening", "addr", cfg.HTTPAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	if cfg.WorkerEnabled {
		w := &jobs.Worker{
			Store:      catalog,
			Objects:    objects,
			Media:      media.New(cfg.FFmpegBin, cfg.FFprobeBin),
			Twelve:     tl,
			WorkerID:   cfg.WorkerID,
			PollEvery:  cfg.WorkerPollInterval,
			StaleAfter: cfg.StaleLockAfter,
		}
		go func() {
			slog.Info("catalog worker started", "worker_id", cfg.WorkerID)
			if err := w.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- err
			}
		}()
	}

	select {
	case <-ctx.Done():
	case err := <-errCh:
		stop()
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}
