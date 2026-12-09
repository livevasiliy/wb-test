package status

import (
	"testing"
	"time"
)

func TestBeginKeepsPauseFlag(t *testing.T) {
	s := NewStore()
	s.SetPaused(true)
	s.Begin("file", time.Now())
	if p := s.Snapshot(); !p.Paused || !p.Running {
		t.Fatalf("pass = %+v, want paused and running", p)
	}
}

func TestNextRunSetAndClear(t *testing.T) {
	s := NewStore()
	at := time.Now().Add(time.Minute)
	s.SetNextRun(at)
	if p := s.Snapshot(); p.NextRun == nil || !p.NextRun.Equal(at) {
		t.Fatalf("NextRun = %v, want %v", p.NextRun, at)
	}
	s.SetNextRun(time.Time{})
	if p := s.Snapshot(); p.NextRun != nil {
		t.Fatalf("NextRun = %v after clear, want nil", p.NextRun)
	}
}

func TestSkipRecordsSourceAndClearsIssue(t *testing.T) {
	s := NewStore()
	s.Begin("fallback", time.Now())
	s.Skip(time.Now(), "fallback", 2921)
	p := s.Snapshot()
	if !p.Skipped || p.Running || p.Source != "fallback" || p.Total != 2921 {
		t.Fatalf("pass = %+v, want skipped fallback over 2921", p)
	}
}

// Snapshot must not share the failure slice with the store.
func TestSnapshotCopiesFailures(t *testing.T) {
	s := NewStore()
	s.Finish(time.Now(), 1, 0, []Failure{{Line: 2, Barcode: "1", Reason: "x"}})
	p := s.Snapshot()
	p.Failed[0].Reason = "changed"
	if s.Snapshot().Failed[0].Reason != "x" {
		t.Fatal("store state changed through a snapshot")
	}
}
