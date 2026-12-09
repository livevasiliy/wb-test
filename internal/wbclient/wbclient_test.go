package wbclient

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New("tok", srv.URL, srv.URL, srv.URL, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// Requests must be spaced by the throttle interval (rps 10 means 100 ms apart).
func TestThrottleSpacesRequests(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Status":"OK"}`))
	}))
	c.Throttle(10)

	start := time.Now()
	for i := 0; i < 4; i++ {
		if err := c.Ping(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 290*time.Millisecond {
		t.Fatalf("4 requests took %v, want at least 3 intervals of 100 ms", elapsed)
	}
}

// The request timeout must cut a slow response instead of waiting for it.
func TestTimeoutCutsSlowRequest(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Write([]byte(`{}`))
	}))
	c.SetTimeout(50 * time.Millisecond)

	start := time.Now()
	if err := c.Ping(t.Context()); err == nil {
		t.Fatal("want a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("request took %v, timeout 50 ms was not applied", elapsed)
	}
}

// The Authorization header must never reach the log in clear text.
func TestHeadersMaskAuthorization(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "secret-token")
	h.Set("Content-Type", "application/json")
	got := headers(h)
	if got["Authorization"] != "***" {
		t.Fatalf("Authorization = %q, want masked", got["Authorization"])
	}
	if got["Content-Type"] != "application/json" {
		t.Fatalf("Content-Type = %q", got["Content-Type"])
	}
}

// ListSizes follows the cursor until a page is shorter than the limit.
func TestListSizesFollowsCursor(t *testing.T) {
	var calls int32
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := atomic.AddInt32(&calls, 1)
		var cards []map[string]any
		n, total := 100, 100
		if page == 2 {
			n, total = 5, 5
		}
		for i := 0; i < n; i++ {
			cards = append(cards, map[string]any{"sizes": []map[string]any{
				{"chrtID": int64(int(page)*1000 + i), "skus": []string{"sku"}},
			}})
		}
		json.NewEncoder(w).Encode(map[string]any{
			"cards":  cards,
			"cursor": map[string]any{"total": total, "nmID": 500 + page, "updatedAt": "x"},
		})
	}))

	sizes, err := c.ListSizes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 105 {
		t.Fatalf("sizes = %d, want 105", len(sizes))
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("calls = %d, want 2 pages", calls)
	}
}

// HTTP errors keep their status and body for the issue classifier.
func TestAPIErrorKeepsStatusAndBody(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"title":"too many requests"}`, http.StatusTooManyRequests)
	}))
	err := c.UpdateStocks(t.Context(), 42, []Stock{{ChrtID: 1, Amount: 1}})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want APIError with status 429", err)
	}
}
