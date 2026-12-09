package history

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wbsync/internal/wbclient"
)

// The download must have the full body; the list keeps the clipped copy.
func TestRequestLogKeepsFullBody(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	hist, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", bodyLimit+500)
	hist.RecordRequest(wbclient.Record{Time: time.Now(), Method: "PUT", URL: "u", Status: 204, ReqBody: long, RespBody: "ok"})

	listed := hist.Requests(1)[0]
	if !listed.Truncated || len(listed.ReqBody) != bodyLimit || listed.ID != 1 {
		t.Fatalf("list copy = id %d truncated %v len %d", listed.ID, listed.Truncated, len(listed.ReqBody))
	}
	full, ok, err := hist.RequestLog(1)
	if err != nil || !ok {
		t.Fatalf("RequestLog: ok=%v err=%v", ok, err)
	}
	if full.ReqBody != long || full.Truncated {
		t.Fatalf("full body len = %d, truncated %v, want the whole body", len(full.ReqBody), full.Truncated)
	}
	if err := hist.Close(); err != nil {
		t.Fatal(err)
	}

	// IDs continue after a restart instead of starting again at 1.
	hist2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer hist2.Close()
	hist2.RecordRequest(wbclient.Record{Time: time.Now(), Method: "GET", URL: "u", Status: 200})
	if got := hist2.Requests(1)[0].ID; got != 2 {
		t.Fatalf("ID after restart = %d, want 2", got)
	}
	if _, ok, _ := hist2.RequestLog(99); ok {
		t.Fatal("unknown ID must not be found")
	}
}
