// Package syncer runs one stock sync pass: pick the source (file or fallback),
// send batches in parallel, and resend the whole pass until WB accepts it.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"wbsync/internal/csvsource"
	"wbsync/internal/history"
	"wbsync/internal/issue"
	"wbsync/internal/status"
	"wbsync/internal/wbclient"
)

// Options are the pass settings taken from config. Zero values get defaults in New.
type Options struct {
	WarehouseID    int64
	ExchangeFile   string
	ExchangeMaxAge time.Duration
	Workers        int
	BatchSize      int
	// RequestsPerSecond is applied to the WB client (see wbclient.Throttle), not here.
	RequestsPerSecond float64
	// BackoffMin/BackoffMax bound the wait before retrying after a plain error.
	// Defaults 5s and 60s.
	BackoffMin time.Duration
	BackoffMax time.Duration
	// History receives finished passes and file versions. Optional.
	History *history.Store
	// RateLimitWait is the first pause after HTTP 429; it doubles up to RateLimitMax.
	// Defaults 60s and 10m. WB bans the token for repeated 429s, so these are long.
	RateLimitWait time.Duration
	RateLimitMax  time.Duration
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
	if opt.Workers < 1 {
		opt.Workers = 20
	}
	if opt.BatchSize < 1 || opt.BatchSize > 1000 {
		opt.BatchSize = 1000 // WB accepts 1..1000 stock items per request
	}
	if opt.BackoffMin == 0 {
		opt.BackoffMin = 5 * time.Second
	}
	if opt.BackoffMax == 0 {
		opt.BackoffMax = 60 * time.Second
	}
	if opt.RateLimitWait == 0 {
		opt.RateLimitWait = 60 * time.Second
	}
	if opt.RateLimitMax == 0 {
		opt.RateLimitMax = 10 * time.Minute
	}
	if now == nil {
		now = time.Now
	}
	return &Syncer{client: client, status: st, log: log, opt: opt, now: now}
}

// RunPass performs one full pass and retries it until every batch succeeds
// or ctx is cancelled. It returns ctx.Err() only on cancellation.
//
// The file is read and its version recorded before any WB call. If the file is
// unchanged since the last successful file pass, nothing is sent.
func (s *Syncer) RunPass(ctx context.Context) error {
	started := s.now()
	s.status.Begin("file", started)
	s.log.Info("pass started")

	if res, err := csvsource.ReadFile(s.opt.ExchangeFile, s.opt.ExchangeMaxAge, s.now()); err == nil {
		s.observeFile(&res)
		if s.unchangedSinceLastPass(res.Hash) {
			s.status.Skip(s.now(), len(res.Items))
			s.log.Info("pass skipped: file unchanged since the last pass", "hash", res.Hash)
			return nil
		}
	}

	var sizes []wbclient.Size // fetched once per pass, reused across attempts
	backoff := s.opt.BackoffMin
	rateWait := s.opt.RateLimitWait
	for attempt := 1; ; attempt++ {
		s.status.Attempt(attempt, nil)

		if sizes == nil {
			fetched, err := s.client.ListSizes(ctx)
			if err != nil {
				wrapped := fmt.Errorf("list WB sizes: %w", err)
				s.failAttempt(started, attempt, "—", "", wrapped)
				wait := nextWait(err, &backoff, &rateWait, s.opt)
				if !s.retryOrStop(ctx, attempt, wrapped, wait) {
					return ctx.Err()
				}
				continue
			}
			sizes = fetched
		}

		items, problems, source, res := s.prepare(sizes)
		s.status.SetSource(source)
		s.status.StartAttempt(len(items))
		hash := ""
		if res != nil {
			hash = res.Hash
		}

		updated, sendErr := s.sendAll(ctx, items)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sendErr != nil {
			s.failAttempt(started, attempt, source, hash, sendErr)
			wait := nextWait(sendErr, &backoff, &rateWait, s.opt)
			if !s.retryOrStop(ctx, attempt, sendErr, wait) {
				return ctx.Err()
			}
			continue
		}

		s.status.Finish(s.now(), len(items), updated, problems)
		s.recordPass(started, attempt, source, hash, len(items), updated, problems, "")
		s.log.Info("pass finished", "source", source, "attempts", attempt,
			"total", len(items), "updated", updated, "failed", len(problems))
		return nil
	}
}

// unchangedSinceLastPass reports whether the last recorded pass was a successful
// pass over this exact file content. Fallback passes never count.
func (s *Syncer) unchangedSinceLastPass(hash string) bool {
	if s.opt.History == nil || hash == "" {
		return false
	}
	last, ok := s.opt.History.LastPass()
	return ok && last.LastError == "" && last.Source == "file" && last.FileHash == hash
}

// failAttempt records a failed attempt in the history so the UI shows it.
func (s *Syncer) failAttempt(started time.Time, attempt int, source, hash string, err error) {
	if s.opt.History == nil {
		return
	}
	s.opt.History.AddPass(history.Pass{
		Started:   started,
		Finished:  s.now(),
		Source:    source,
		Attempts:  attempt,
		FileHash:  hash,
		Failed:    []history.Failure{},
		LastError: err.Error(),
	})
}

// prepare builds the stock list for one attempt. It reads the exchange file;
// when the file is missing, stale or unreadable it uses the fallback: stock 1
// for every size in WB. Barcodes without a WB size are reported as problems.
func (s *Syncer) prepare(sizes []wbclient.Size) ([]wbclient.Stock, []status.Failure, string, *csvsource.Result) {
	chrtByBarcode := make(map[string]int64, len(sizes))
	for _, sz := range sizes {
		if _, ok := chrtByBarcode[sz.SKU]; !ok {
			chrtByBarcode[sz.SKU] = sz.ChrtID
		}
	}

	res, err := csvsource.ReadFile(s.opt.ExchangeFile, s.opt.ExchangeMaxAge, s.now())
	if err != nil {
		s.log.Warn("exchange file unusable, using fallback", "file", s.opt.ExchangeFile, "reason", err.Error())
		s.status.SetIssue(issue.FileIssue(err))
		items := make([]wbclient.Stock, 0, len(sizes))
		for _, sz := range sizes {
			items = append(items, wbclient.Stock{ChrtID: sz.ChrtID, Amount: 1})
		}
		return items, nil, "fallback", nil
	}

	s.status.SetIssue(nil)
	var failed []status.Failure
	for _, p := range res.Problems {
		failed = append(failed, status.Failure{Line: p.Line, Barcode: p.Barcode, Reason: p.Reason})
	}
	items := make([]wbclient.Stock, 0, len(res.Items))
	for _, it := range res.Items {
		chrt, ok := chrtByBarcode[it.Barcode]
		if !ok {
			failed = append(failed, status.Failure{Line: it.Line, Barcode: it.Barcode, Reason: "баркод не найден в WB"})
			continue
		}
		items = append(items, wbclient.Stock{ChrtID: chrt, Amount: it.Amount})
	}
	return items, failed, "file", &res
}

// observeFile records the file version if its content changed since the last pass.
func (s *Syncer) observeFile(res *csvsource.Result) {
	if s.opt.History == nil {
		return
	}
	s.opt.History.ObserveFile(history.FileVersion{
		Hash:     res.Hash,
		Size:     res.Size,
		ModTime:  res.ModTime,
		Rows:     len(res.Items) + len(res.Problems),
		Problems: len(res.Problems),
	}, s.now())
}

// recordPass stores a finished pass with its unsent rows and their reasons.
func (s *Syncer) recordPass(started time.Time, attempts int, source, hash string, total, updated int, failed []status.Failure, lastErr string) {
	if s.opt.History == nil {
		return
	}
	rows := make([]history.Failure, 0, len(failed))
	for _, f := range failed {
		rows = append(rows, history.Failure{Line: f.Line, Barcode: f.Barcode, Reason: f.Reason})
	}
	s.opt.History.AddPass(history.Pass{
		Started:   started,
		Finished:  s.now(),
		Source:    source,
		Attempts:  attempts,
		Total:     total,
		Updated:   updated,
		FileHash:  hash,
		Failed:    rows,
		LastError: lastErr,
	})
}

// sendAll splits items into batches and sends them with a fixed worker pool,
// paced to RequestsPerSecond. Without a 429 it sends every batch and returns the
// number of accepted items with the first error. On HTTP 429 it stops sending
// new batches at once and returns that 429 error, so the pass waits instead of
// hammering WB, which bans the token for repeated 429s.
func (s *Syncer) sendAll(ctx context.Context, items []wbclient.Stock) (int, error) {
	batches := make(chan []wbclient.Stock)
	stop := make(chan struct{})
	var stopOnce sync.Once

	var (
		mu       sync.Mutex
		updated  int
		firstErr error
		rateErr  error
		wg       sync.WaitGroup
	)
	for range s.opt.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for batch := range batches {
				select {
				case <-stop:
					continue
				default:
				}
				err := s.client.UpdateStocks(ctx, s.opt.WarehouseID, batch)
				if err == nil {
					s.status.AddProgress(len(batch), len(batch))
				} else {
					s.status.AddProgress(len(batch), 0)
				}
				mu.Lock()
				switch {
				case err == nil:
					updated += len(batch)
				case isRateLimited(err):
					if rateErr == nil {
						rateErr = err
					}
					stopOnce.Do(func() { close(stop) })
				default:
					if firstErr == nil {
						firstErr = err
					}
				}
				mu.Unlock()
			}
		}()
	}

feed:
	for start := 0; start < len(items); start += s.opt.BatchSize {
		end := min(start+s.opt.BatchSize, len(items))
		select {
		case batches <- items[start:end]:
		case <-stop:
			break feed
		case <-ctx.Done():
			break feed
		}
	}
	close(batches)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return updated, err
	}
	if rateErr != nil {
		return updated, rateErr
	}
	return updated, firstErr
}

// nextWait picks the pause before the next attempt. A 429 uses the rate-limit
// schedule, any other error uses the normal backoff. Both schedules double.
func nextWait(err error, backoff, rateWait *time.Duration, opt Options) time.Duration {
	if isRateLimited(err) {
		w := *rateWait
		*rateWait = min(*rateWait*2, opt.RateLimitMax)
		return w
	}
	w := *backoff
	*backoff = min(*backoff*2, opt.BackoffMax)
	return w
}

// retryOrStop records the failure, waits, and reports whether the pass should
// continue (false when ctx is cancelled).
func (s *Syncer) retryOrStop(ctx context.Context, attempt int, err error, wait time.Duration) bool {
	s.status.Attempt(attempt+1, err)
	s.log.Warn("pass failed, retrying", "attempt", attempt, "error", err.Error(), "wait", wait.String())
	if !sleep(ctx, wait) {
		return false
	}
	return ctx.Err() == nil
}

func isRateLimited(err error) bool {
	var apiErr *wbclient.APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests
}

func sleep(ctx context.Context, d time.Duration) bool {
	return sleepUntil(ctx, time.Now().Add(d))
}

func sleepUntil(ctx context.Context, at time.Time) bool {
	d := time.Until(at)
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
