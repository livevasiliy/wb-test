// Package syncer runs one stock sync pass: pick the source (file or fallback),
// send batches in parallel, and resend the whole pass until WB accepts it.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sort"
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
	// Warehouses maps the warehouse name used in the exchange file to the WB FBS warehouse ID.
	Warehouses     map[string]int64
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
	now    func() time.Time
	pause  *pauser

	mu  sync.RWMutex
	opt Options
}

// Opt returns the current options. SetOptions changes them for the next pass.
func (s *Syncer) Opt() Options {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.opt
}

// SetOptions replaces the options. Defaults are applied as in New.
func (s *Syncer) SetOptions(opt Options) {
	opt = withDefaults(opt)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opt = opt
}

// Pause stops sending at the next batch boundary. Resume continues the pass.
func (s *Syncer) Pause() { s.pause.Pause() }

// Resume lets a paused pass continue.
func (s *Syncer) Resume() { s.pause.Resume() }

// Paused reports whether sending is paused.
func (s *Syncer) Paused() bool { return s.pause.IsPaused() }

// New creates a syncer. now may be nil (time.Now is used).
func New(client *wbclient.Client, st *status.Store, log *slog.Logger, opt Options, now func() time.Time) *Syncer {
	if now == nil {
		now = time.Now
	}
	return &Syncer{client: client, status: st, log: log, opt: withDefaults(opt), now: now, pause: &pauser{}}
}

func withDefaults(opt Options) Options {
	if opt.Workers < 1 {
		opt.Workers = 20
	}
	if opt.BatchSize < 1 || opt.BatchSize > 1000 {
		opt.BatchSize = 1000 // WB accepts 1..1000 stock items per request
	}
	if opt.RequestsPerSecond <= 0 {
		opt.RequestsPerSecond = 1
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
	return opt
}

// RunPass performs one full pass and retries it until every batch succeeds
// or ctx is cancelled. It returns ctx.Err() only on cancellation.
//
// The file is read and its version recorded before any WB call. If the file is
// unchanged since the last successful file pass, nothing is sent.
func (s *Syncer) RunPass(ctx context.Context) error {
	started := s.now()
	if !s.pause.wait(ctx) {
		return ctx.Err()
	}
	s.status.Begin("file", started)
	s.log.Info("pass started")

	res, readErr := csvsource.ReadFile(s.Opt().ExchangeFile, s.Opt().ExchangeMaxAge, s.now())
	source := "file"
	if readErr != nil {
		source = "fallback"
	}
	hash := res.Hash
	fileRows := len(res.Items) + len(res.Problems)
	s.status.SetFile(hash, fileRows)
	if hash != "" {
		s.observeFile(&res)
	}
	if last, ok := s.unchangedSinceLastPass(source, hash); ok {
		s.status.Skip(s.now(), source, last.Total)
		s.recordSkip(started, source, hash, fileRows, last.Total)
		if readErr != nil {
			// Skip clears the problem; keep the file warning visible while the fallback stands.
			s.status.SetIssue(issue.FileIssue(readErr))
		}
		s.log.Info("pass skipped: same file content already sent", "source", source, "hash", hash)
		return nil
	}

	var sizes []wbclient.Size // fetched once per pass, reused across attempts
	backoff := s.Opt().BackoffMin
	rateWait := s.Opt().RateLimitWait
	for attempt := 1; ; attempt++ {
		if !s.pause.wait(ctx) {
			return ctx.Err()
		}
		s.status.Attempt(attempt, nil)

		if sizes == nil {
			fetched, err := s.client.ListSizes(ctx)
			if err != nil {
				wrapped := fmt.Errorf("list WB sizes: %w", err)
				s.failAttempt(started, attempt, "—", "", 0, wrapped)
				wait := nextWait(err, &backoff, &rateWait, s.Opt())
				if !s.retryOrStop(ctx, attempt, wrapped, wait) {
					return ctx.Err()
				}
				continue
			}
			sizes = fetched
		}

		// Every attempt sends the whole file again, as the brief requires.
		items, problems := s.prepare(sizes, res, readErr)
		s.status.SetSource(source)
		s.status.StartAttempt(len(items))
		pl := newPlan(items, problems, source, s.Opt().BatchSize)

		_, sendErr := s.sendPending(ctx, pl)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sendErr != nil {
			s.failAttempt(started, attempt, source, hash, fileRows, sendErr)
			wait := nextWait(sendErr, &backoff, &rateWait, s.Opt())
			if !s.retryOrStop(ctx, attempt, sendErr, wait) {
				return ctx.Err()
			}
			continue
		}

		updated := len(pl.items)
		s.status.Finish(s.now(), len(pl.items), updated, pl.problems)
		s.recordPass(started, attempt, source, hash, fileRows, len(pl.items), updated, pl.problems, "")
		s.log.Info("pass finished", "source", source, "attempts", attempt,
			"total", len(pl.items), "updated", updated, "failed", len(pl.problems))
		return nil
	}
}

// unchangedSinceLastPass returns the last recorded pass when it was successful,
// used the same source (file or fallback) and the same file content. Then sending
// again would only repeat the same values.
func (s *Syncer) unchangedSinceLastPass(source, hash string) (history.Pass, bool) {
	if s.Opt().History == nil || hash == "" {
		return history.Pass{}, false
	}
	last, ok := s.Opt().History.LastPass()
	if !ok || last.LastError != "" || last.Source != source || last.FileHash != hash {
		return history.Pass{}, false
	}
	return last, true
}

// failAttempt records a failed attempt in the history so the UI shows it.
func (s *Syncer) failAttempt(started time.Time, attempt int, source, hash string, fileRows int, err error) {
	if s.Opt().History == nil {
		return
	}
	s.Opt().History.AddPass(history.Pass{
		Started:   started,
		Finished:  s.now(),
		Source:    source,
		Attempts:  attempt,
		FileHash:  hash,
		FileRows:  fileRows,
		Failed:    []history.Failure{},
		LastError: err.Error(),
	})
}

// prepare builds the stock values for one attempt, each tagged with its WB warehouse.
// It uses the file read by RunPass. When the file is unusable it uses the fallback:
// stock 1 for every size on every configured warehouse. Barcodes without a WB size,
// and warehouses missing from the config, are reported as problems.
func (s *Syncer) prepare(sizes []wbclient.Size, res csvsource.Result, readErr error) ([]sendItem, []status.Failure) {
	chrtByBarcode := make(map[string]int64, len(sizes))
	for _, sz := range sizes {
		if _, ok := chrtByBarcode[sz.SKU]; !ok {
			chrtByBarcode[sz.SKU] = sz.ChrtID
		}
	}
	warehouses := s.Opt().Warehouses

	if readErr != nil {
		s.log.Warn("exchange file unusable, using fallback", "file", s.Opt().ExchangeFile, "reason", readErr.Error())
		s.status.SetIssue(issue.FileIssue(readErr))
		ids := make([]int64, 0, len(warehouses))
		for _, id := range warehouses {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		items := make([]sendItem, 0, len(sizes)*len(ids))
		for _, id := range ids {
			for _, sz := range sizes {
				items = append(items, sendItem{warehouse: id, stock: wbclient.Stock{ChrtID: sz.ChrtID, Amount: 1}})
			}
		}
		return items, nil
	}

	s.status.SetIssue(nil)
	var failed []status.Failure
	for _, p := range res.Problems {
		failed = append(failed, status.Failure{Line: p.Line, Barcode: p.Barcode, Reason: p.Reason})
	}
	items := make([]sendItem, 0, len(res.Items))
	for _, it := range res.Items {
		whID, ok := warehouses[it.Warehouse]
		if !ok {
			failed = append(failed, status.Failure{Line: it.Line, Barcode: it.Barcode, Reason: fmt.Sprintf("склад %q не настроен в WB_WAREHOUSES", it.Warehouse)})
			continue
		}
		chrt, ok := chrtByBarcode[it.Barcode]
		if !ok {
			failed = append(failed, status.Failure{Line: it.Line, Barcode: it.Barcode, Reason: "баркод не найден в WB"})
			continue
		}
		items = append(items, sendItem{warehouse: whID, stock: wbclient.Stock{ChrtID: chrt, Amount: it.Amount}})
	}
	return items, failed
}

// observeFile records the file version if its content changed since the last pass.
func (s *Syncer) observeFile(res *csvsource.Result) {
	if s.Opt().History == nil {
		return
	}
	s.Opt().History.ObserveFile(history.FileVersion{
		Hash:     res.Hash,
		Size:     res.Size,
		ModTime:  res.ModTime,
		Rows:     len(res.Items) + len(res.Problems),
		Problems: len(res.Problems),
	}, s.now())
}

// recordPass stores a finished pass with its unsent rows and their reasons.
func (s *Syncer) recordPass(started time.Time, attempts int, source, hash string, fileRows, total, updated int, failed []status.Failure, lastErr string) {
	if s.Opt().History == nil {
		return
	}
	rows := make([]history.Failure, 0, len(failed))
	for _, f := range failed {
		rows = append(rows, history.Failure{Line: f.Line, Barcode: f.Barcode, Reason: f.Reason})
	}
	s.Opt().History.AddPass(history.Pass{
		Started:   started,
		Finished:  s.now(),
		Source:    source,
		Attempts:  attempts,
		Total:     total,
		Updated:   updated,
		FileHash:  hash,
		FileRows:  fileRows,
		Failed:    rows,
		LastError: lastErr,
	})
}

// sendItem is one stock value and the WB warehouse it belongs to.
type sendItem struct {
	warehouse int64
	stock     wbclient.Stock
}

// batchReq is one PUT request: up to BatchSize stocks for a single warehouse.
type batchReq struct {
	warehouse int64
	stocks    []wbclient.Stock
}

// plan is the work of one attempt: the batches to send and which of them WB has
// accepted so far.
type plan struct {
	items    []sendItem
	batches  []batchReq
	acked    []bool
	problems []status.Failure
	source   string
}

// newPlan groups items by warehouse (in order of first appearance) and cuts each
// group into batches of at most batchSize, because WB takes one warehouse per request.
func newPlan(items []sendItem, problems []status.Failure, source string, batchSize int) *plan {
	p := &plan{items: items, problems: problems, source: source}
	byWarehouse := make(map[int64][]wbclient.Stock)
	var order []int64
	for _, it := range items {
		if _, seen := byWarehouse[it.warehouse]; !seen {
			order = append(order, it.warehouse)
		}
		byWarehouse[it.warehouse] = append(byWarehouse[it.warehouse], it.stock)
	}
	for _, wh := range order {
		stocks := byWarehouse[wh]
		for start := 0; start < len(stocks); start += batchSize {
			p.batches = append(p.batches, batchReq{warehouse: wh, stocks: stocks[start:min(start+batchSize, len(stocks))]})
		}
	}
	p.acked = make([]bool, len(p.batches))
	return p
}

// sendPending sends every batch of p that WB has not accepted yet, with a fixed
// worker pool, paced to RequestsPerSecond. A failed attempt is retried from the
// start of the file by the caller. On HTTP 429 no new batch is sent and the 429
// error is returned, so the pass waits instead of hammering WB, which bans the
// token for repeated 429s. It returns the number of positions accepted here.
func (s *Syncer) sendPending(ctx context.Context, p *plan) (int, error) {
	pending := make([]int, 0, len(p.batches))
	for i := range p.batches {
		if !p.acked[i] {
			pending = append(pending, i)
		}
	}
	work := make(chan int)
	stop := make(chan struct{})
	var stopOnce sync.Once

	var (
		mu       sync.Mutex
		updated  int
		firstErr error
		rateErr  error
		wg       sync.WaitGroup
	)
	for range s.Opt().Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				select {
				case <-stop:
					continue
				default:
				}
				if !s.pause.wait(ctx) {
					continue
				}
				b := p.batches[i]
				err := s.client.UpdateStocks(ctx, b.warehouse, b.stocks)
				mu.Lock()
				switch {
				case err == nil:
					p.acked[i] = true
					updated += len(b.stocks)
					s.status.AddProgress(len(b.stocks), len(b.stocks))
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
	for _, i := range pending {
		select {
		case work <- i:
		case <-stop:
			break feed
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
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
		return jitter(w)
	}
	w := *backoff
	*backoff = min(*backoff*2, opt.BackoffMax)
	return jitter(w)
}

// jitter adds up to 20% to a wait, so that retries do not hit WB at the same
// moment as other passes or instances.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return d + time.Duration(rand.Int64N(int64(d)/5+1))
}

// retryOrStop records the failure, waits, and reports whether the pass should
// continue (false when ctx is cancelled).
func (s *Syncer) retryOrStop(ctx context.Context, attempt int, err error, wait time.Duration) bool {
	s.status.Attempt(attempt+1, err)
	s.log.Warn("pass failed, retrying", "attempt", attempt, "error", err.Error(), "wait", wait.String())
	s.status.SetNextRun(time.Now().Add(wait))
	ok := sleep(ctx, wait)
	s.status.SetNextRun(time.Time{})
	if !ok {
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

// recordSkip stores a pass that was skipped because the file did not change, so
// the history shows every minute, not only the passes that sent something.
func (s *Syncer) recordSkip(started time.Time, source, hash string, fileRows, total int) {
	if s.Opt().History == nil {
		return
	}
	s.Opt().History.AddPass(history.Pass{
		Started:  started,
		Finished: s.now(),
		Source:   source,
		Total:    total,
		FileRows: fileRows,
		FileHash: hash,
		Failed:   []history.Failure{},
		Skipped:  true,
	})
}
