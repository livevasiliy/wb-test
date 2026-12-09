package main

import (
	"io"
	"log/slog"
	"testing"

	"wbsync/internal/status"
	"wbsync/internal/syncer"
	"wbsync/internal/wbclient"
)

func TestPauseIsReflectedInStatus(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := wbclient.New("tok", "http://127.0.0.1:1", "http://127.0.0.1:1", "http://127.0.0.1:1", logger)
	st := status.NewStore()
	sy := syncer.New(client, st, logger, syncer.Options{Workers: 1, BatchSize: 1000}, nil)
	c := &controller{sy: sy, st: st}

	c.Pause()
	if !c.Paused() || !st.Snapshot().Paused {
		t.Fatal("pause not reflected in syncer and status")
	}
	c.Resume()
	if c.Paused() || st.Snapshot().Paused {
		t.Fatal("resume not reflected in syncer and status")
	}
}
