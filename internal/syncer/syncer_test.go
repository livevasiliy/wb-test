package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wbsync/internal/history"
	"wbsync/internal/status"
	"wbsync/internal/wbclient"
)

// fakeWB serves the content, marketplace and common endpoints used by the client.
// Like the sandbox, it rejects stock uploads that identify items by "sku".
type fakeWB struct {
	mu        sync.Mutex
	failFirst int32            // number of stock PUTs to answer with HTTP 500
	rateFirst int32            // number of stock PUTs to answer with HTTP 429
	puts      int32            // number of stock PUTs received
	received  map[int64]int    // chrtId -> amount of accepted updates
	chrt      map[string]int64 // barcode -> chrtId, returned by cards/list
	warehouse string           // expected warehouse path segment
	auth      string           // expected Authorization value
	badAuth   int32            // requests with a wrong Authorization header
	skuUsed   int32            // requests that used "sku" instead of "chrtId"
	failOn    int32            // 1-based PUT number to answer with HTTP 500 once (0 = none)
	slowFirst int32            // number of first stock PUTs to delay by slow
	slow      time.Duration    // delay of the slowed PUTs
	onPut     func(n int32)    // called with the 1-based PUT number before answering
}

func (f *fakeWB) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Status":"OK"}`))
	})
	mux.HandleFunc("/content/v2/get/cards/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != f.auth {
			atomic.AddInt32(&f.badAuth, 1)
		}
		var cards []map[string]any
		for sku, chrt := range f.chrt {
			cards = append(cards, map[string]any{
				"sizes": []map[string]any{{"chrtID": chrt, "skus": []string{sku}}},
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"cards": cards, "cursor": map[string]any{"total": 0, "nmID": 0}})
	})
	mux.HandleFunc("/api/v3/stocks/", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&f.puts, 1)
		if f.onPut != nil {
			f.onPut(n)
		}
		if f.slow > 0 && atomic.AddInt32(&f.slowFirst, -1) >= 0 {
			time.Sleep(f.slow)
		}
		if r.Header.Get("Authorization") != f.auth {
			atomic.AddInt32(&f.badAuth, 1)
		}
		if !strings.HasSuffix(r.URL.Path, "/"+f.warehouse) {
			http.Error(w, "wrong warehouse", http.StatusBadRequest)
			return
		}
		var body struct {
			Stocks []struct {
				ChrtID *int64  `json:"chrtId"`
				SKU    *string `json:"sku"`
				Amount int     `json:"amount"`
			} `json:"stocks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, s := range body.Stocks {
			if s.SKU != nil || s.ChrtID == nil {
				atomic.AddInt32(&f.skuUsed, 1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"code":"SKUUploadDisabled","message":"Use the 'chrtId' key"}`)
				return
			}
		}
		if atomic.LoadInt32(&f.rateFirst) > 0 {
			atomic.AddInt32(&f.rateFirst, -1)
			http.Error(w, `{"title":"too many requests"}`, http.StatusTooManyRequests)
			return
		}
		if n == f.failOn {
			http.Error(w, `{"error":"boom on batch"}`, http.StatusInternalServerError)
			return
		}
		if atomic.LoadInt32(&f.failFirst) > 0 {
			atomic.AddInt32(&f.failFirst, -1)
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		for _, s := range body.Stocks {
			f.received[*s.ChrtID] = s.Amount
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// accepted returns a copy of the accepted updates, safe to read while a
// timed-out request may still be running on the server.
func (f *fakeWB) accepted() map[int64]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[int64]int, len(f.received))
	for k, v := range f.received {
		out[k] = v
	}
	return out
}

func newFixture(t *testing.T, fw *fakeWB, opt Options) (*Syncer, *status.Store) {
	t.Helper()
	srv := httptest.NewServer(fw.handler())
	t.Cleanup(srv.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := wbclient.New("tok", srv.URL, srv.URL, srv.URL, logger)
	st := status.NewStore()
	if opt.BackoffMin == 0 {
		opt.BackoffMin = time.Millisecond
		opt.BackoffMax = 2 * time.Millisecond
	}
	if opt.Workers == 0 {
		opt.Workers = 4
	}
	if opt.BatchSize == 0 {
		opt.BatchSize = 2
	}
	return New(client, st, logger, opt, nil), st
}

func writeCSV(t *testing.T, body string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stocks.csv")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	return path
}

func newWB(chrt map[string]int64) *fakeWB {
	return &fakeWB{received: map[int64]int{}, warehouse: "42", auth: "tok", chrt: chrt}
}

func TestPassSendsFileAndReportsProblems(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103, "4": 104})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;7\n3;Основной;н/д\n4;Основной;2,9\n99;Основной;4\n", 0)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fw.skuUsed != 0 {
		t.Fatalf("%d stock uploads used sku instead of chrtId", fw.skuUsed)
	}
	if fw.received[101] != 5 || fw.received[102] != 7 || fw.received[104] != 2 {
		t.Fatalf("received = %v", fw.received)
	}
	if _, ok := fw.received[103]; ok {
		t.Fatal("invalid row 3 must not be sent")
	}
	p := st.Snapshot()
	if p.Source != "file" || p.Total != 3 || p.Updated != 3 || len(p.Failed) != 2 || p.Running {
		t.Fatalf("pass = %+v", p)
	}
	var notFound bool
	for _, f := range p.Failed {
		if f.Barcode == "99" && f.Reason == "баркод не найден в WB" {
			notFound = true
		}
	}
	if !notFound {
		t.Fatalf("barcode 99 missing from WB must be reported: %+v", p.Failed)
	}
	if fw.badAuth != 0 {
		t.Fatalf("%d requests with wrong Authorization", fw.badAuth)
	}
}

func TestPassRetriesWholeFileOnWBError(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103})
	fw.failFirst = 2
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;7\n3;Основной;1\n", 0)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, BatchSize: 3})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fw.received) != 3 {
		t.Fatalf("received = %v, want all 3 items after retries", fw.received)
	}
	if got := atomic.LoadInt32(&fw.puts); got != 3 {
		t.Fatalf("PUT count = %d, want 3 (two failures, one success)", got)
	}
	if p := st.Snapshot(); p.Attempt != 3 || p.Updated != 3 {
		t.Fatalf("pass = %+v, want attempt 3, updated 3", p)
	}
}

func TestPassFallsBackWhenFileStale(t *testing.T) {
	fw := newWB(map[string]int64{"9": 109, "8": 108})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n", 2*time.Hour)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fw.received) != 2 || fw.received[109] != 1 || fw.received[108] != 1 {
		t.Fatalf("received = %v, want every WB size with stock 1", fw.received)
	}
	if p := st.Snapshot(); p.Source != "fallback" {
		t.Fatalf("source = %q, want fallback", p.Source)
	}
}

func TestPassCancelStopsRetries(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101})
	fw.failFirst = 1 << 30
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n", 0)
	sy, _ := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 10 * time.Millisecond})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := sy.RunPass(ctx); err == nil {
		t.Fatal("expected context error")
	}
}

func TestClientLogsMaskToken(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101})
	srv := httptest.NewServer(fw.handler())
	defer srv.Close()
	fw.auth = "secret-token"

	var logBuf strings.Builder
	var mu sync.Mutex
	logger := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logBuf.Write(p)
	}), nil))
	client := wbclient.New("secret-token", srv.URL, srv.URL, srv.URL, logger)
	if err := client.UpdateStocks(context.Background(), 42, []wbclient.Stock{{ChrtID: 101, Amount: 2}}); err != nil {
		t.Fatal(err)
	}
	out := logBuf.String()
	if strings.Contains(out, "secret-token") {
		t.Fatalf("token leaked into log: %s", out)
	}
	if !strings.Contains(out, "resp_body") || !strings.Contains(out, "req_body") || !strings.Contains(out, "chrtId") {
		t.Fatalf("log lacks request/response details: %s", out)
	}
}

func TestPassStopsOnRateLimitAndWaits(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103})
	fw.rateFirst = 1
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;7\n3;Основной;1\n", 0)
	// One worker and batch size 1: after the first 429 no other batch may be sent
	// in that attempt, so the total is 1 (rejected) + 3 (second attempt).
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour,
		Workers: 1, BatchSize: 1, RequestsPerSecond: 1000,
		RateLimitWait: time.Millisecond, RateLimitMax: 2 * time.Millisecond})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != 4 {
		t.Fatalf("PUT count = %d, want 4 (one 429, then a full pass)", got)
	}
	if len(fw.received) != 3 {
		t.Fatalf("received = %v, want all 3 items", fw.received)
	}
	if p := st.Snapshot(); p.Attempt != 2 || p.Updated != 3 {
		t.Fatalf("pass = %+v, want attempt 2, updated 3", p)
	}
}

func TestProgressCountsEveryPosition(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103, "4": 104, "5": 105})
	fw.failFirst = 1 // first batch fails once: progress must still reach the total
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;1\n2;Основной;2\n3;Основной;3\n4;Основной;4\n5;Основной;5\n", 0)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, Workers: 1, BatchSize: 2})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := st.Snapshot()
	if p.Total != 5 || p.Processed != 5 || p.Updated != 5 {
		t.Fatalf("progress = total %d processed %d updated %d, want 5/5/5", p.Total, p.Processed, p.Updated)
	}
}

func TestUnchangedFileIsNotSentAgain(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;7\n", 0)
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, History: hist})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	sent := atomic.LoadInt32(&fw.puts)
	if sent == 0 {
		t.Fatal("first pass must send the file")
	}

	// Same content: no WB calls at all, the pass is reported as skipped.
	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != sent {
		t.Fatalf("PUT count = %d after unchanged file, want %d", got, sent)
	}
	if p := st.Snapshot(); !p.Skipped || p.Running {
		t.Fatalf("pass = %+v, want skipped and finished", p)
	}

	// Changed content: the file is sent again.
	if err := os.WriteFile(path, []byte("баркод;склад;остаток\n1;Основной;9\n2;Основной;7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got <= sent {
		t.Fatalf("changed file was not sent: PUT count %d", got)
	}
	if p := st.Snapshot(); p.Skipped {
		t.Fatalf("changed file must not be skipped: %+v", p)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A stale file falls back to stock 1 once; the next minute with the same stale
// content must not send the fallback again.
func TestStaleFileFallbackIsNotSentAgain(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;7\n", 2*time.Hour)
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, History: hist})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	sent := atomic.LoadInt32(&fw.puts)
	if sent == 0 {
		t.Fatal("first stale pass must send the fallback")
	}
	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != sent {
		t.Fatalf("PUT count = %d after the same stale file, want %d", got, sent)
	}
	if p := st.Snapshot(); !p.Skipped || p.Source != "fallback" {
		t.Fatalf("pass = %+v, want skipped fallback", p)
	}
}
