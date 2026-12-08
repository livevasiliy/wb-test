// Package status keeps the state of the last sync pass and serves it as an HTML page.
package status

import (
	"html/template"
	"net/http"
	"sync"
	"time"
)

// Failure is a product that was not sent, with the reason.
type Failure struct {
	Line    int
	Barcode string
	Reason  string
}

// Pass is a snapshot of the most recent sync pass.
type Pass struct {
	Started   time.Time
	Finished  time.Time
	Running   bool
	Source    string // "file" or "fallback"
	Attempt   int
	Updated   int
	Failed    []Failure
	LastError string
	Total     int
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
	s.pass = Pass{Started: now, Running: true, Source: source, Attempt: 1}
}

// SetSource records where the stock values come from for the current pass.
func (s *Store) SetSource(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Source = source
}

// Attempt records a failed attempt and the error that caused the retry.
func (s *Store) Attempt(n int, lastErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pass.Attempt = n
	if lastErr != nil {
		s.pass.LastError = lastErr.Error()
	}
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
}

// Snapshot returns a copy of the current pass.
func (s *Store) Snapshot() Pass {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.pass
	p.Failed = append([]Failure(nil), s.pass.Failed...)
	return p
}

var page = template.Must(template.New("status").Parse(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta http-equiv="refresh" content="5">
<title>wbsync: статус</title>
<style>body{font-family:system-ui,sans-serif;margin:24px;color:#222}table{border-collapse:collapse}td,th{border:1px solid #ccc;padding:4px 8px;text-align:left}</style>
</head><body>
<h1>Синхронизация остатков WB</h1>
<p>Состояние: {{if .Running}}идёт проход, попытка {{.Attempt}}{{else}}проход завершён{{end}}</p>
<table>
<tr><th>Последний проход начат</th><td>{{.Started}}</td></tr>
<tr><th>Последний проход завершён</th><td>{{.Finished}}</td></tr>
<tr><th>Источник остатков</th><td>{{.Source}}</td></tr>
<tr><th>Всего позиций</th><td>{{.Total}}</td></tr>
<tr><th>Обновлено</th><td>{{.Updated}}</td></tr>
<tr><th>Не прошло</th><td>{{len .Failed}}</td></tr>
<tr><th>Последняя ошибка WB</th><td>{{.LastError}}</td></tr>
</table>
{{if .Failed}}
<h2>Не прошло</h2>
<table><tr><th>Строка</th><th>Баркод</th><th>Причина</th></tr>
{{range .Failed}}<tr><td>{{.Line}}</td><td>{{.Barcode}}</td><td>{{.Reason}}</td></tr>{{end}}
</table>
{{end}}
</body></html>`))

// Handler serves the status page at /.
func (s *Store) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(w, pageView(s.Snapshot())); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
}

// pageView formats times for the template.
func pageView(p Pass) any {
	return struct {
		Running   bool
		Attempt   int
		Started   string
		Finished  string
		Source    string
		Total     int
		Updated   int
		Failed    []Failure
		LastError string
	}{
		Running:   p.Running,
		Attempt:   p.Attempt,
		Started:   fmtTime(p.Started),
		Finished:  fmtTime(p.Finished),
		Source:    p.Source,
		Total:     p.Total,
		Updated:   p.Updated,
		Failed:    p.Failed,
		LastError: p.LastError,
	}
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Format("2006-01-02 15:04:05 MST")
}
