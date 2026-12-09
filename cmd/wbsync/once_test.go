package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Runs the real binary with -once against a local fake WB. It checks the wiring
// from environment to request: the file is read, barcodes become chrtIds, the
// warehouse path is right and the printed summary matches.
func TestOnceAgainstFakeWB(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}
	var mu sync.Mutex
	received := map[int64]int{}
	var stocksPath string
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"Status":"OK"}`) })
	mux.HandleFunc("/content/v2/get/cards/list", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"cards": []map[string]any{
				{"sizes": []map[string]any{{"chrtID": 101, "skus": []string{"100"}}}},
				{"sizes": []map[string]any{{"chrtID": 102, "skus": []string{"200"}}}},
			},
			"cursor": map[string]any{"total": 2, "nmID": 0},
		})
	})
	mux.HandleFunc("/api/v3/stocks/42", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stocks []struct {
				ChrtID int64 `json:"chrtId"`
				Amount int   `json:"amount"`
			} `json:"stocks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		for _, s := range body.Stocks {
			received[s.ChrtID] = s.Amount
		}
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	stocksPath = filepath.Join(dir, "stocks.csv")
	// 100 and 200 exist in WB, 999 does not, and a bad amount is a problem row.
	csv := "баркод;склад;остаток\r\n100;Основной;5\r\n200;Основной;7\r\n999;Основной;3\r\n300;Основной;н/д\r\n"
	if err := os.WriteFile(stocksPath, []byte(csv), 0o644); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(dir, "absent.env")

	cmd := exec.Command("go", "run", ".", "-once", "-env", envFile)
	cmd.Env = append(os.Environ(),
		"WB_TOKEN=test-token",
		"WB_WAREHOUSES=Основной=42",
		"WB_CONTENT_URL="+srv.URL,
		"WB_MARKETPLACE_URL="+srv.URL,
		"WB_COMMON_URL="+srv.URL,
		"EXCHANGE_FILE="+stocksPath,
		"HISTORY_FILE="+filepath.Join(dir, "history.jsonl"),
		"LOG_FILE="+filepath.Join(dir, "wbsync.log"),
		"WEB_DIR="+filepath.Join(dir, "no-web"),
		"STATUS_ADDR=127.0.0.1:0",
		"REQUESTS_PER_SECOND=5",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("wbsync -once failed: %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "pass done: source=file total=2 updated=2 failed=2") {
		t.Fatalf("unexpected summary:\n%s", text)
	}
	if !strings.Contains(text, "баркод не найден в WB") || !strings.Contains(text, "остаток не число") {
		t.Fatalf("problem reasons missing from summary:\n%s", text)
	}
	mu.Lock()
	defer mu.Unlock()
	if received[101] != 5 || received[102] != 7 || len(received) != 2 {
		t.Fatalf("received = %v, want {101:5, 102:7}", received)
	}
}
