// Package status keeps the state of the current sync pass for the API.
package status

import (
	"sync"
	"time"

	"wbsync/internal/issue"
)

// Failure is a row that was not sent, with its line number and reason.
type Failure struct {
	Line    int    `json:"line"`
	Barcode string `json:"barcode"`
	Reason  string `json:"reason"`
}

// Pass is a snapshot of the current or most recent sync pass.
type Pass struct {
	Started   time.Time    `json:"started"`
	Finished  time.Time    `json:"finished"`
	Running   bool         `json:"running"`
	Paused    bool         `json:"paused"`
	NextRun   *time.Time   `json:"nextRun,omitempty"`  // when the next request/pass is scheduled to start
	FileHash  string       `json:"fileHash,omitempty"` // sha256 of the file content
	Skipped   bool         `json:"skipped"`            // file unchanged since the last successful pass: nothing sent
	Source    string       `json:"source"`             // "file" or "fallback"
	Attempt   int          `json:"attempt"`
	Updated   int          `json:"updated"`
	Total     int          `json:"total"`
	FileRows  int          `json:"fileRows"`  // all data rows in the file
	Processed int          `json:"processed"` // positions whose batch has been answered (ok or error) in this attempt
	Failed    []Failure    `json:"failed"`
	LastError string       `json:"lastError,omitempty"`
	Issue     *issue.Issue `json:"issue,omitempty"`
}

// Store is safe for concurrent use by the sync loop and the HTTP handler.
type Store struct {
	mu   sync.RWMutex
	pass Pass
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{} }

// Begin marks the start of a pass.
func (s *Store) Begin(source string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	paused := s.pass.Paused
	s.pass = Pass{Started: now, Running: true, Source: source, Attempt: 1, Paused: paused}
}

// SetFile records the sha256 and the number of data rows of the file the current pass works on.
func (s *Store) SetFile(hash string, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.FileHash = hash
	s.pass.FileRows = rows
}

// SetNextRun records when the next pass or retry starts. A zero time clears it.
func (s *Store) SetNextRun(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at.IsZero() {
		s.pass.NextRun = nil
		return
	}
	s.pass.NextRun = &at
}

// SetPaused records whether the sync loop is paused.
func (s *Store) SetPaused(paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Paused = paused
}

// SetSource records where the stock values come from for the current pass.
func (s *Store) SetSource(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Source = source
}

// StartAttempt resets progress for a new attempt over total positions.
func (s *Store) StartAttempt(total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Total = total
	s.pass.Processed = 0
	s.pass.Updated = 0
}

// AddProgress records n more positions as processed; ok are accepted by WB.
func (s *Store) AddProgress(n, ok int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Processed += n
	s.pass.Updated += ok
}

// Attempt records the attempt number and the error that caused the retry.
func (s *Store) Attempt(n int, lastErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Attempt = n
	if lastErr != nil {
		s.pass.LastError = lastErr.Error()
		s.pass.Issue = issue.FromError(lastErr)
	}
}

// Skip records a pass that was not needed because the same file content was
// already sent with the same source.
func (s *Store) Skip(now time.Time, source string, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Finished = now
	s.pass.Running = false
	s.pass.Skipped = true
	s.pass.Source = source
	s.pass.Total = total
	s.pass.Processed = 0
	s.pass.Updated = 0
	s.pass.Failed = []Failure{}
	s.pass.Issue = nil
	s.pass.LastError = ""
}

// SetIssue sets or clears (nil) the problem shown for the current pass.
func (s *Store) SetIssue(i *issue.Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Issue = i
}

// Finish records the outcome of a successful pass.
func (s *Store) Finish(now time.Time, total, updated int, failed []Failure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Finished = now
	s.pass.Running = false
	s.pass.Total = total
	s.pass.Updated = updated
	s.pass.Failed = failed
	s.pass.LastError = ""
	s.pass.Issue = nil
}

// Snapshot returns a copy of the current pass.
func (s *Store) Snapshot() Pass {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.pass
	p.Failed = append([]Failure{}, s.pass.Failed...)
	return p
}
