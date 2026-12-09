package syncer

import (
	"context"
	"testing"
	"time"
)

func TestPauserBlocksUntilResume(t *testing.T) {
	p := &pauser{}
	p.Pause()
	done := make(chan bool, 1)
	go func() { done <- p.wait(context.Background()) }()

	select {
	case <-done:
		t.Fatal("wait returned while paused")
	case <-time.After(50 * time.Millisecond):
	}
	p.Resume()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("wait returned false after resume")
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not return after resume")
	}
}

func TestPauserWaitStopsOnCancel(t *testing.T) {
	p := &pauser{}
	p.Pause()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- p.wait(ctx) }()
	cancel()
	if ok := <-done; ok {
		t.Fatal("wait should report cancellation")
	}
}
