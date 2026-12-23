package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
)

func runLogRelay(sourceFile, tokenFile, listen string, log *slog.Logger) error {
	if sourceFile == "" || tokenFile == "" {
		return errors.New("relay requires --relay-sources and --relay-token-file")
	}
	if _, _, err := net.SplitHostPort(listen); err != nil {
		return errors.New("invalid relay listen address")
	}
	sources, err := config.LoadLogSources(sourceFile)
	if err != nil {
		return err
	}
	token, err := ingestion.ReadRelayToken(tokenFile)
	if err != nil {
		return err
	}
	handler, err := ingestion.NewLogRelay(sources, token)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server := &http.Server{Addr: listen, Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 4096}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Info("read-only log relay started", "address", listen, "sources", len(sources))
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("log relay listener failed")
	case <-ctx.Done():
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	err = server.Shutdown(shutdownCtx)
	if err != nil {
		_ = server.Close()
	}
	<-done
	return err
}
