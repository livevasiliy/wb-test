package history

import (
	"path/filepath"
	"testing"
	"time"

	"wbsync/internal/wbclient"
)

func TestHistorySurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	now := time.Now()

	h, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h.RecordRequest(wbclient.Record{Time: now, Method: "PUT", URL: "u", Status: 204, ReqBody: "req", RespBody: ""})
	h.ObserveFile(FileVersion{Hash: "aaa", Rows: 3}, now)
	h.ObserveFile(FileVersion{Hash: "aaa", Rows: 3}, now) // same content: not recorded twice
	id := h.AddPass(Pass{Source: "file", Total: 3, Updated: 2, Failed: []Failure{{Line: 4, Barcode: "9", Reason: "x"}}})
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	h2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if got := h2.Requests(10); len(got) != 1 || got[0].Status != 204 {
		t.Fatalf("requests = %+v", got)
	}
	if got := h2.FileVersions(10); len(got) != 1 || got[0].Hash != "aaa" {
		t.Fatalf("file versions = %+v", got)
	}
	passes := h2.Passes(10)
	if len(passes) != 1 || passes[0].ID != id || passes[0].Failed[0].Line != 4 {
		t.Fatalf("passes = %+v", passes)
	}
	if next := h2.AddPass(Pass{}); next != id+1 {
		t.Fatalf("next pass id = %d, want %d", next, id+1)
	}
}
