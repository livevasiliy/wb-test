package syncer

import (
	"context"
	"encoding/json"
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

	"wbsync/internal/status"
	"wbsync/internal/wbclient"
)

// fakeWB serves the content, marketplace and common endpoints used by the client.
type fakeWB struct {
	mu        sync.Mutex
	failFirst int32 // number of stock PUTs to answer with HTTP 500
	puts      int32
	received  map[string]int // sku -> amount of accepted updates
	skus      []string       // returned by cards/list
	warehouse string         // expected warehouse path segment
	auth      string         // expected Authorization value
	badAuth   int32
}

func (f *fakeWB) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Status":"OK"}`))
	})
	mux.HandleFunc("/content/v2/get/cards/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != f.auth {
			atomic.AddInt32(&f.badAuth, 1)
		}
		cards := []map[string]any{{"sizes": []map[string]any{}}}
		for _, sku := range f.skus {
			cards[0]["sizes"] = append(cards[0]["sizes"].([]map[string]any), map[string]any{"skus": []string{sku}})
		}
		json.NewEncoder(w).Encode(map[string]any{"cards": cards, "cursor": map[string]any{"total": 0, "nmID": 0}})
	})
	mux.HandleFunc("/api/v3/stocks/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&f.puts, 1)
		if r.Header.Get("Authorization") != f.auth {
			atomic.AddInt32(&f.badAuth, 1)
		}
		if !strings.HasSuffix(r.URL.Path, "/"+f.warehouse) {
			http.Error(w, "wrong warehouse", http.StatusBadRequest)
			return
		}
		if atomic.LoadInt32(&f.failFirst) > 0 {
			atomic.AddInt32(&f.failFirst, -1)
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			return
		}
		var body struct {
			Stocks []wbclient.Stock `json:"stocks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		for _, s := range body.Stocks {
			f.received[s.SKU] = s.Amount
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func newFixture(t *testing.T, fw *fakeWB, opt Options) (*Syncer, *status.Store) {
	t.Helper()
	srv := httptest.NewServer(fw.handler(t))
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

func TestPassSendsFileAndReportsProblems(t *testing.T) {
	fw := &fakeWB{received: map[string]int{}, warehouse: "42", auth: "tok"}
	path := writeCSV(t, "баркод;остаток\n1;5\n2;7\n3;н/д\n4;2,9\n", 0)
	sy, st := newFixture(t, fw, Options{WarehouseID: 42, ExchangeFile: path, ExchangeMaxAge: time.Hour})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fw.received["1"] != 5 || fw.received["2"] != 7 || fw.received["4"] != 2 {
		t.Fatalf("received = %v", fw.received)
	}
	if _, ok := fw.received["3"]; ok {
		t.Fatal("invalid row 3 must not be sent")
	}
	p := st.Snapshot()
	if p.Source != "file" || p.Total != 3 || p.Updated != 3 || len(p.Failed) != 1 || p.Running {
		t.Fatalf("pass = %+v", p)
	}
	if fw.badAuth != 0 {
		t.Fatalf("%d requests with wrong Authorization", fw.badAuth)
	}
}

func TestPassRetriesWholeFileOnWBError(t *testing.T) {
	fw := &fakeWB{received: map[string]int{}, warehouse: "42", auth: "tok", failFirst: 2}
	path := writeCSV(t, "баркод;остаток\n1;5\n2;7\n3;1\n", 0)
	sy, st := newFixture(t, fw, Options{WarehouseID: 42, ExchangeFile: path, ExchangeMaxAge: time.Hour, BatchSize: 3})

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
	fw := &fakeWB{received: map[string]int{}, warehouse: "42", auth: "tok", skus: []string{"9", "8"}}
	path := writeCSV(t, "баркод;остаток\n1;5\n", 2*time.Hour)
	sy, st := newFixture(t, fw, Options{WarehouseID: 42, ExchangeFile: path, ExchangeMaxAge: time.Hour})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fw.received) != 2 || fw.received["9"] != 1 || fw.received["8"] != 1 {
		t.Fatalf("received = %v, want all WB SKUs with stock 1", fw.received)
	}
	if _, ok := fw.received["1"]; ok {
		t.Fatal("stale file must not be used")
	}
	if p := st.Snapshot(); p.Source != "fallback" {
		t.Fatalf("source = %q, want fallback", p.Source)
	}
}

func TestPassCancelStopsRetries(t *testing.T) {
	fw := &fakeWB{received: map[string]int{}, warehouse: "42", auth: "tok", failFirst: 1 << 30}
	path := writeCSV(t, "баркод;остаток\n1;5\n", 0)
	sy, _ := newFixture(t, fw, Options{WarehouseID: 42, ExchangeFile: path, ExchangeMaxAge: time.Hour,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 10 * time.Millisecond})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := sy.RunPass(ctx); err == nil {
		t.Fatal("expected context error")
	}
}

func TestClientLogsMaskToken(t *testing.T) {
	fw := &fakeWB{received: map[string]int{}, warehouse: "42", auth: "secret-token", failFirst: 0}
	srv := httptest.NewServer(fw.handler(t))
	defer srv.Close()

	var logBuf strings.Builder
	var mu sync.Mutex
	logger := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logBuf.Write(p)
	}), nil))
	client := wbclient.New("secret-token", srv.URL, srv.URL, srv.URL, logger)
	if err := client.UpdateStocks(context.Background(), 42, []wbclient.Stock{{SKU: "1", Amount: 2}}); err != nil {
		t.Fatal(err)
	}
	out := logBuf.String()
	if strings.Contains(out, "secret-token") {
		t.Fatalf("token leaked into log: %s", out)
	}
	if !strings.Contains(out, "resp_body") || !strings.Contains(out, "req_body") || !strings.Contains(out, "sku") {
		t.Fatalf("log lacks request/response details: %s", out)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
