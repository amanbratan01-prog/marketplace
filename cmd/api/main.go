package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/amanbratan01-prog/marketplace/internal/auth"
	"github.com/amanbratan01-prog/marketplace/internal/cart"
	httpapi "github.com/amanbratan01-prog/marketplace/internal/http"
	"github.com/amanbratan01-prog/marketplace/internal/order"
	"github.com/amanbratan01-prog/marketplace/internal/platform/config"
	"github.com/amanbratan01-prog/marketplace/internal/platform/postgres"
	"github.com/amanbratan01-prog/marketplace/internal/product"
)

const (
	cartTTL        = 30 * 24 * time.Hour
	workerInterval = 30 * time.Second
	workerBatch    = 100
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := postgres.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	redisOpts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse REDIS_URL: %w", err)
	}
	rdb := redis.NewClient(redisOpts)
	defer rdb.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}

	tokens := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTTTL)
	authSvc := auth.NewService(auth.NewPgRepository(pool), tokens)
	productSvc := product.NewService(product.NewPgRepository(pool))
	cartSvc := cart.NewService(cart.NewRedisStore(rdb, cartTTL), productSvc)
	orderRepo := order.NewPgRepository(pool)
	orderSvc := order.NewService(orderRepo, cartSvc)

	// Background worker: cancels unpaid orders. It stops when ctx is cancelled,
	// and we wait for it before the database pool is closed.
	worker := order.NewWorker(orderRepo, cfg.OrderPaymentTTL, workerInterval, workerBatch)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		worker.Run(ctx)
	}()

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.NewRouter(httpapi.Deps{
			DB:       pool,
			Auth:     auth.NewHandler(authSvc),
			Tokens:   tokens,
			Products: product.NewHandler(productSvc),
			Cart:     cart.NewHandler(cartSvc),
			Orders:   order.NewHandler(orderSvc),
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server started", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
	case err := <-errCh:
		stop() // tell the worker to stop too
		wg.Wait()
		return err
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	err = srv.Shutdown(shutdownCtx)
	wg.Wait()
	return err
}
