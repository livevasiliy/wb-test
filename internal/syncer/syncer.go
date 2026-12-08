// Package syncer runs one stock sync pass: pick the source (file or fallback),
// send batches in parallel, and resend the whole pass until WB accepts it.
package syncer

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"wbsync/internal/csvsource"
	"wbsync/internal/status"
	"wbsync/internal/wbclient"
)

// Options are the pass settings taken from config.
type Options struct {
	WarehouseID    int64
	ExchangeFile   string
	ExchangeMaxAge time.Duration
	Workers        int
	BatchSize      int
	// Backoff bounds for retrying a failed pass. Zero values mean 5s and 60s.
	BackoffMin time.Duration
	BackoffMax time.Duration
}

// Syncer owns one WB client and the shared status store.
type Syncer struct {
	client *wbclient.Client
	status *status.Store
	log    *slog.Logger
	opt    Options
	now    func() time.Time
}

// New creates a syncer. now may be nil (time.Now is used).
func New(client *wbclient.Client, st *status.Store, log *slog.Logger, opt Options, now func() time.Time) *Syncer {
	if opt.BackoffMin == 0 {
		opt.BackoffMin = 5 * time.Second
	}
	if opt.BackoffMax == 0 {
		opt.BackoffMax = 60 * time.Second
	}
	if now == nil {
		now = time.Now
	}
	return &Syncer{client: client, status: st, log: log, opt: opt, now: now}
}

// RunPass performs one full pass and retries it until every batch succeeds
// or ctx is cancelled. It returns ctx.Err() only on cancellation.
func (s *Syncer) RunPass(ctx context.Context) error {
	s.status.Begin("file", s.now())
	s.log.Info("pass started")

	backoff := s.opt.BackoffMin
	for attempt := 1; ; attempt++ {
		s.status.Attempt(attempt, nil)
		items, problems, source, err := s.prepare(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.retry(ctx, attempt, err, &backoff)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		s.status.SetSource(source)

		updated, sendErr := s.sendAll(ctx, items)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sendErr != nil {
			s.retry(ctx, attempt, sendErr, &backoff)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}

		s.status.Finish(s.now(), len(items), updated, problems)
		s.log.Info("pass finished", "source", source, "attempts", attempt,
			"total", len(items), "updated", updated, "failed", len(problems))
		return nil
	}
}

// prepare returns the items to send for this attempt. It reads the file, or,
// when the file is missing, stale or unreadable, lists all WB SKUs with stock 1.
func (s *Syncer) prepare(ctx context.Context) ([]wbclient.Stock, []status.Failure, string, error) {
	res, err := csvsource.ReadFile(s.opt.ExchangeFile, s.opt.ExchangeMaxAge, s.now())
	if err == nil {
		items := make([]wbclient.Stock, 0, len(res.Items))
		for _, it := range res.Items {
			items = append(items, wbclient.Stock{SKU: it.Barcode, Amount: it.Amount})
		}
		failed := make([]status.Failure, 0, len(res.Problems))
		for _, p := range res.Problems {
			failed = append(failed, status.Failure{Line: p.Line, Barcode: p.Barcode, Reason: p.Reason})
		}
		return items, failed, "file", nil
	}
	s.log.Warn("exchange file unusable, using fallback", "file", s.opt.ExchangeFile, "reason", err.Error())

	skus, err := s.client.ListSKUs(ctx)
	if err != nil {
		return nil, nil, "fallback", fmt.Errorf("list WB SKUs for fallback: %w", err)
	}
	items := make([]wbclient.Stock, 0, len(skus))
	for _, sku := range skus {
		items = append(items, wbclient.Stock{SKU: sku, Amount: 1})
	}
	return items, nil, "fallback", nil
}

// sendAll splits items into batches and sends them with a fixed worker pool.
// It sends every batch even if some fail, and returns the number of items that
// were accepted together with the first error (nil if all succeeded).
func (s *Syncer) sendAll(ctx context.Context, items []wbclient.Stock) (int, error) {
	batches := make(chan []wbclient.Stock)
	var (
		mu       sync.Mutex
		updated  int
		firstErr error
		wg       sync.WaitGroup
	)
	for range s.opt.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for batch := range batches {
				err := s.client.UpdateStocks(ctx, s.opt.WarehouseID, batch)
				mu.Lock()
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
				} else {
					updated += len(batch)
				}
				mu.Unlock()
			}
		}()
	}

	for start := 0; start < len(items); start += s.opt.BatchSize {
		end := min(start+s.opt.BatchSize, len(items))
		select {
		case batches <- items[start:end]:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(batches)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return updated, err
	}
	return updated, firstErr
}

// retry records the failure and sleeps with exponential backoff, capped.
func (s *Syncer) retry(ctx context.Context, attempt int, err error, backoff *time.Duration) {
	s.status.Attempt(attempt+1, err)
	s.log.Warn("pass failed, retrying", "attempt", attempt, "error", err.Error(), "wait", backoff.String())
	if !sleep(ctx, *backoff) {
		return
	}
	*backoff = min(*backoff*2, s.opt.BackoffMax)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
