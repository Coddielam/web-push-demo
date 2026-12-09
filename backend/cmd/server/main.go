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

	"github.com/Coddielam/web-push-demo/backend/internal/config"
	"github.com/Coddielam/web-push-demo/backend/internal/httpapi"
	"github.com/Coddielam/web-push-demo/backend/internal/push"
	"github.com/Coddielam/web-push-demo/backend/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration", "err", err)
		os.Exit(1)
	}
	if cfg.VAPIDKeysGenerated {
		logger.Warn("generated a new VAPID key pair; existing browsers must subscribe again",
			"file", cfg.VAPIDKeysFile,
			"publicKey", cfg.VAPIDPublicKey,
		)
	}
	if cfg.NotifyToken == "" {
		logger.Warn("NOTIFY_TOKEN is empty; anyone who can reach this API can send notifications")
	}

	subscriptions, err := store.Open(cfg.SubscriptionsFile)
	if err != nil {
		logger.Error("open subscriptions", "err", err)
		os.Exit(1)
	}
	existing, err := subscriptions.List(context.Background())
	if err != nil {
		logger.Error("list subscriptions", "err", err)
		os.Exit(1)
	}

	handler := httpapi.New(httpapi.Options{
		Logger:           logger,
		Store:            subscriptions,
		Sender:           &push.Sender{Subject: cfg.VAPIDSubject, PublicKey: cfg.VAPIDPublicKey, PrivateKey: cfg.VAPIDPrivateKey, TTL: cfg.PushTTL},
		PublicKey:        cfg.VAPIDPublicKey,
		AllowedOrigins:   cfg.AllowedOrigins,
		ExtraPushHosts:   cfg.ExtraPushHosts,
		NotifyToken:      cfg.NotifyToken,
		MaxSubscriptions: cfg.MaxSubscriptions,
	})
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening",
			"addr", srv.Addr,
			"subscriptions", len(existing),
			"origins", len(cfg.AllowedOrigins),
			"notify_protected", cfg.NotifyToken != "",
		)
		errCh <- srv.ListenAndServe()
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server", "err", err)
			os.Exit(1)
		}
	case <-signals:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			logger.Error("shutdown", "err", err)
			os.Exit(1)
		}
	}
}
