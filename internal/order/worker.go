package order

import (
	"context"
	"log/slog"
	"time"
)

// Worker periodically cancels unpaid orders and returns their stock to the catalog.
type Worker struct {
	repo     Repository
	ttl      time.Duration // how long an order may stay unpaid
	interval time.Duration // how often to look for expired orders
	batch    int
}

func NewWorker(repo Repository, ttl, interval time.Duration, batch int) *Worker {
	return &Worker{repo: repo, ttl: ttl, interval: interval, batch: batch}
}

// Run blocks until ctx is cancelled. Start it in a goroutine.
func (w *Worker) Run(ctx context.Context) {
	slog.Info("order worker started", "ttl", w.ttl.String(), "interval", w.interval.String())

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	w.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			slog.Info("order worker stopped")
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	n, err := w.repo.CancelExpired(ctx, time.Now().Add(-w.ttl), w.batch)
	if err != nil && ctx.Err() == nil { // errors caused by shutdown are not worth logging
		slog.Error("order worker: cancel expired failed", "err", err)
	}
	if n > 0 {
		slog.Info("order worker: cancelled unpaid orders", "count", n)
	}
}
