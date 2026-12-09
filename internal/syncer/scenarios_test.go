package syncer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wbsync/internal/history"
)

// The batch limit: 2500 positions with BatchSize 1000 must go out as three
// requests and every chrtId must be accepted.
func TestBatchBoundaries(t *testing.T) {
	const n = 2500
	chrt := make(map[string]int64, n)
	var csv strings.Builder
	csv.WriteString("баркод;склад;остаток\n")
	for i := 1; i <= n; i++ {
		barcode := fmt.Sprintf("%d", 1000000+i)
		chrt[barcode] = int64(i)
		fmt.Fprintf(&csv, "%s;Основной;%d\n", barcode, i%7+1)
	}
	fw := newWB(chrt)
	path := writeCSV(t, csv.String(), 0)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, Workers: 1, BatchSize: 1000})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != 3 {
		t.Fatalf("PUT count = %d, want 3 (1000+1000+500)", got)
	}
	if len(fw.accepted()) != n {
		t.Fatalf("accepted chrtIds = %d, want %d", len(fw.accepted()), n)
	}
	if p := st.Snapshot(); p.Updated != n || len(p.Failed) != 0 {
		t.Fatalf("updated=%d failed=%d, want %d and 0", p.Updated, len(p.Failed), n)
	}
}

// A request that hits the client timeout is retried as part of the whole pass.
func TestTimeoutRetriesWholePass(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103, "4": 104})
	fw.slow = 300 * time.Millisecond
	fw.slowFirst = 1
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;6\n3;Основной;7\n4;Основной;8\n", 0)
	sy, _ := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, Workers: 1, BatchSize: 2})
	sy.client.SetTimeout(50 * time.Millisecond)

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&fw.puts) < 3 {
		t.Fatalf("PUT count = %d, want a retry after the timeout", atomic.LoadInt32(&fw.puts))
	}
	if len(fw.accepted()) != 4 {
		t.Fatalf("accepted chrtIds = %d, want 4", len(fw.accepted()))
	}
}

// A 500 on the second batch repeats the whole file, so no position is lost.
func TestFailureOnSecondBatchRepeatsWholeFile(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103, "4": 104})
	fw.failOn = 2
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;6\n3;Основной;7\n4;Основной;8\n", 0)
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, Workers: 1, BatchSize: 2})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != 4 {
		t.Fatalf("PUT count = %d, want 4 (two for the failed attempt, two for the retry)", got)
	}
	if len(fw.accepted()) != 4 || fw.accepted()[101] != 5 || fw.accepted()[104] != 8 {
		t.Fatalf("received = %v, want all four file values", fw.accepted())
	}
	if p := st.Snapshot(); p.Updated != 4 || p.Attempt != 2 {
		t.Fatalf("updated=%d attempt=%d, want 4 and 2", p.Updated, p.Attempt)
	}
}

// Pause during a pass stops sending at the next batch and resumes from there.
func TestPauseStopsBetweenBatches(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101, "2": 102, "3": 103})
	var holder atomic.Pointer[Syncer]
	fw.onPut = func(n int32) {
		if n == 1 {
			holder.Load().Pause()
		}
	}
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n2;Основной;6\n3;Основной;7\n", 0)
	sy, _ := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, Workers: 1, BatchSize: 1})
	holder.Store(sy)

	done := make(chan error, 1)
	go func() { done <- sy.RunPass(context.Background()) }()
	time.Sleep(300 * time.Millisecond)
	if got := atomic.LoadInt32(&fw.puts); got != 1 {
		t.Fatalf("while paused: PUT count = %d, want 1", got)
	}
	sy.Resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got != 3 {
		t.Fatalf("after resume: PUT count = %d, want 3", got)
	}
}

// A file that became fresh again with the same bytes must be sent after a
// fallback pass: the last pass used another source, so the skip does not apply.
func TestFreshFileAfterFallbackIsSent(t *testing.T) {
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
	afterFallback := atomic.LoadInt32(&fw.puts)

	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&fw.puts); got <= afterFallback {
		t.Fatalf("PUT count = %d after the file became fresh, want more than %d", got, afterFallback)
	}
	if fw.accepted()[101] != 5 {
		t.Fatalf("received[101] = %d, want the file value 5", fw.accepted()[101])
	}
	if p := st.Snapshot(); p.Skipped || p.Source != "file" {
		t.Fatalf("pass = %+v, want a sent file pass", p)
	}
}

// The pass record keeps every data row of the file, including rows that were
// not sent, so the UI can show the file size without duplicating "processed".
func TestPassRecordsFileRows(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n999;Основной;3\n300;Основной;н/д\n", 0)
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	sy, _ := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, History: hist})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	last, ok := hist.LastPass()
	if !ok || last.FileRows != 3 || last.Total != 1 {
		t.Fatalf("last pass = %+v, want FileRows 3 and Total 1", last)
	}
}

// Retry waits are never shorter than the schedule and at most 20% longer.
func TestNextWaitHasJitter(t *testing.T) {
	opt := Options{BackoffMax: time.Minute, RateLimitMax: 10 * time.Minute}
	for i := 0; i < 50; i++ {
		backoff, rateWait := 10*time.Second, time.Minute
		w := nextWait(fmt.Errorf("boom"), &backoff, &rateWait, opt)
		if w < 10*time.Second || w > 12*time.Second {
			t.Fatalf("wait = %v, want between 10s and 12s", w)
		}
		if backoff != 20*time.Second {
			t.Fatalf("schedule = %v, want it to double to 20s", backoff)
		}
	}
}

// While a stale file keeps the fallback in place, every skipped minute must still
// carry the file warning, otherwise the banner disappears after the first minute.
func TestSkippedFallbackKeepsFileWarning(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n", 2*time.Hour)
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	sy, st := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, History: hist})

	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := sy.RunPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p := st.Snapshot(); !p.Skipped || p.Issue == nil {
		t.Fatalf("skipped fallback pass = %+v, want skipped with the file warning", p)
	}
}

// A skipped minute is recorded in the pass history as skipped.
func TestSkippedPassIsRecorded(t *testing.T) {
	fw := newWB(map[string]int64{"1": 101})
	path := writeCSV(t, "баркод;склад;остаток\n1;Основной;5\n", 0)
	hist, err := history.Open(filepath.Join(t.TempDir(), "history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	sy, _ := newFixture(t, fw, Options{Warehouses: map[string]int64{"Основной": 42}, ExchangeFile: path, ExchangeMaxAge: time.Hour, History: hist})

	for i := 0; i < 2; i++ {
		if err := sy.RunPass(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	passes := hist.Passes(10)
	if len(passes) != 2 || !passes[0].Skipped || passes[1].Skipped {
		t.Fatalf("passes = %+v, want the second one recorded as skipped", passes)
	}
	if passes[0].FileRows != 1 || passes[0].Total != 1 {
		t.Fatalf("skipped pass = %+v, want FileRows 1 and Total 1", passes[0])
	}
}
