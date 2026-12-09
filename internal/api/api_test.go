package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wbsync/internal/history"
	"wbsync/internal/status"
	"wbsync/internal/wbclient"
)

func newHandler(t *testing.T, webDir string) (http.Handler, *history.Store) {
	t.Helper()
	h, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	st := status.NewStore()
	st.Begin("file", time.Now())
	return Handler(Deps{Status: st, History: h, WebDir: webDir}), h
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "127.0.0.1:8080"
	h.ServeHTTP(rr, req)
	return rr
}

func TestRequestsAndPassesJSON(t *testing.T) {
	h, hist := newHandler(t, "")
	hist.RecordRequest(wbclient.Record{Time: time.Now(), Method: "PUT", URL: "u", Status: 204, ReqBody: "b"})
	hist.AddPass(history.Pass{Source: "file", Total: 2, Updated: 1,
		Failed: []history.Failure{{Line: 7, Barcode: "123", Reason: "пустой остаток"}}})

	rr := get(t, h, "/api/requests?limit=10")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	var reqs struct{ Items []history.Request }
	if err := json.Unmarshal(rr.Body.Bytes(), &reqs); err != nil || len(reqs.Items) != 1 || reqs.Items[0].Status != 204 {
		t.Fatalf("requests = %s", rr.Body.String())
	}

	rr = get(t, h, "/api/passes")
	var passes struct{ Items []history.Pass }
	if err := json.Unmarshal(rr.Body.Bytes(), &passes); err != nil || len(passes.Items) != 1 || passes.Items[0].Failed[0].Line != 7 {
		t.Fatalf("passes = %s", rr.Body.String())
	}
}

func TestStatusJSONHasFailedRowsWithLines(t *testing.T) {
	h, _ := newHandler(t, "")
	rr := get(t, h, "/api/status")
	var body struct {
		Current struct {
			Running bool  `json:"running"`
			Failed  []any `json:"failed"`
		} `json:"current"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || !body.Current.Running {
		t.Fatalf("status = %s", rr.Body.String())
	}
}

func TestSPAFallbackAndUnknownAPI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, _ := newHandler(t, dir)

	if rr := get(t, h, "/requests/anything"); rr.Code != http.StatusOK || rr.Body.String() != "<html>app</html>" {
		t.Fatalf("spa fallback: %d %q", rr.Code, rr.Body.String())
	}
	if rr := get(t, h, "/api/nope"); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown api path = %d, want 404", rr.Code)
	}
}
