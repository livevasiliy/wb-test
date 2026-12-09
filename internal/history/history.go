// Package history keeps the request, pass and file-version history. Records are
// appended to a JSON Lines file so they survive restarts, and the newest ones
// are kept in memory for the API.
package history

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"wbsync/internal/wbclient"
)

// bodyLimit caps stored request/response bodies in the history (the full text
// stays in the log file).
const bodyLimit = 4000

// Request is one WB call as shown in the request history.
type Request struct {
	ID              int               `json:"id"`
	Time            time.Time         `json:"time"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Status          int               `json:"status"`
	DurationMS      int64             `json:"durationMs"`
	Error           string            `json:"error,omitempty"`
	ReqHeaders      map[string]string `json:"reqHeaders,omitempty"`
	RespContentType string            `json:"respContentType,omitempty"`
	ReqBody         string            `json:"reqBody,omitempty"`
	RespBody        string            `json:"respBody,omitempty"`
	Truncated       bool              `json:"truncated,omitempty"`
}

// Failure is one row that was not sent to WB, with its reason.
type Failure struct {
	Line    int    `json:"line"`
	Barcode string `json:"barcode"`
	Reason  string `json:"reason"`
}

// Pass is one finished sync pass.
type Pass struct {
	ID        int       `json:"id"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished"`
	Source    string    `json:"source"`
	Attempts  int       `json:"attempts"`
	Total     int       `json:"total"`
	FileRows  int       `json:"fileRows"` // all data rows in the file, including rows that were not sent
	Updated   int       `json:"updated"`
	FileHash  string    `json:"fileHash,omitempty"`
	Failed    []Failure `json:"failed"`
	LastError string    `json:"lastError,omitempty"`
	Skipped   bool      `json:"skipped,omitempty"` // file unchanged: nothing was sent
}

// FileVersion is one distinct content of the exchange file, first seen at FirstSeen.
type FileVersion struct {
	Hash      string    `json:"hash"`
	Size      int64     `json:"size"`
	ModTime   time.Time `json:"modTime"`
	FirstSeen time.Time `json:"firstSeen"`
	Rows      int       `json:"rows"`
	Problems  int       `json:"problems"`
}

// Limits for the in-memory copies.
const (
	maxRequests = 1000
	maxPasses   = 200
	maxFiles    = 200
)

// Store is safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	path     string
	f        *os.File
	requests []Request
	passes   []Pass
	files    []FileVersion
	nextPass int
	nextReq  int
}

// line is the on-disk form of one record.
type line struct {
	Kind    string       `json:"kind"`
	Request *Request     `json:"request,omitempty"`
	Pass    *Pass        `json:"pass,omitempty"`
	File    *FileVersion `json:"file,omitempty"`
}

// Open loads existing history from path (created if missing).
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: path, nextPass: 1, nextReq: 1}
	if err := s.load(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	s.f = f
	return s, nil
}

func (s *Store) load(path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var l line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return fmt.Errorf("history %s: %w", path, err)
		}
		switch {
		case l.Kind == "request" && l.Request != nil:
			rec := *l.Request
			s.nextReq = max(s.nextReq, rec.ID+1)
			rec.ReqBody, rec.Truncated = clip(rec.ReqBody, false)
			rec.RespBody, rec.Truncated = clip(rec.RespBody, rec.Truncated)
			s.keepRequest(rec)
		case l.Kind == "pass" && l.Pass != nil:
			s.keepPass(*l.Pass)
			s.nextPass = max(s.nextPass, l.Pass.ID+1)
		case l.Kind == "file" && l.File != nil:
			s.keepFile(*l.File)
		}
	}
	return sc.Err()
}

// RecordRequest implements wbclient.Recorder. The file keeps the full bodies,
// memory and the request list keep only the first bodyLimit characters.
func (s *Store) RecordRequest(r wbclient.Record) {
	full := Request{
		Time: r.Time, Method: r.Method, URL: r.URL, Status: r.Status,
		DurationMS: r.DurationMS, Error: r.Error,
		ReqHeaders: r.ReqHeaders, RespContentType: r.RespContentType,
		ReqBody: r.ReqBody, RespBody: r.RespBody,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	full.ID = s.nextReq
	s.nextReq++
	short := full
	short.ReqBody, short.Truncated = clip(full.ReqBody, false)
	short.RespBody, short.Truncated = clip(full.RespBody, short.Truncated)
	s.keepRequest(short)
	s.append(line{Kind: "request", Request: &full})
}

// RequestLog returns the full record of one request, read back from the file.
func (s *Store) RequestLog(id int) (Request, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.path)
	if err != nil {
		return Request{}, false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var l line
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Kind != "request" || l.Request == nil {
			continue
		}
		if l.Request.ID == id {
			return *l.Request, true, nil
		}
	}
	return Request{}, false, sc.Err()
}

// AddPass stores a finished pass and returns its ID.
func (s *Store) AddPass(p Pass) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.ID = s.nextPass
	s.nextPass++
	if p.Failed == nil {
		p.Failed = []Failure{}
	}
	s.keepPass(p)
	s.append(line{Kind: "pass", Pass: &p})
	return p.ID
}

// ObserveFile records a file version if its hash differs from the last one seen.
func (s *Store) ObserveFile(v FileVersion, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.files); n > 0 && s.files[n-1].Hash == v.Hash {
		return
	}
	v.FirstSeen = now
	s.keepFile(v)
	s.append(line{Kind: "file", File: &v})
}

// LastPass returns the most recent pass record, if any.
func (s *Store) LastPass() (Pass, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.passes) == 0 {
		return Pass{}, false
	}
	return s.passes[len(s.passes)-1], true
}

// Requests returns up to limit newest requests, newest first.
func (s *Store) Requests(limit int) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reversedTail(s.requests, limit)
}

// Passes returns up to limit newest passes, newest first.
func (s *Store) Passes(limit int) []Pass {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reversedTail(s.passes, limit)
}

// FileVersions returns up to limit newest file versions, newest first.
func (s *Store) FileVersions(limit int) []FileVersion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reversedTail(s.files, limit)
}

// Close flushes and closes the file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	return s.f.Close()
}

func (s *Store) append(l line) {
	if s.f == nil {
		return
	}
	b, err := json.Marshal(l)
	if err != nil {
		return
	}
	s.f.Write(append(b, '\n'))
}

func (s *Store) keepRequest(r Request) { s.requests = keep(s.requests, r, maxRequests) }
func (s *Store) keepPass(p Pass)       { s.passes = keep(s.passes, p, maxPasses) }
func (s *Store) keepFile(v FileVersion) {
	s.files = keep(s.files, v, maxFiles)
}

func keep[T any](list []T, item T, limit int) []T {
	list = append(list, item)
	if len(list) > limit {
		list = append([]T(nil), list[len(list)-limit:]...)
	}
	return list
}

func reversedTail[T any](list []T, limit int) []T {
	if limit <= 0 || limit > len(list) {
		limit = len(list)
	}
	out := make([]T, 0, limit)
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, list[i])
	}
	return out
}

func clip(s string, already bool) (string, bool) {
	if len(s) <= bodyLimit {
		return s, already
	}
	return s[:bodyLimit], true
}
