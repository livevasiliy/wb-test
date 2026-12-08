// Package api serves the JSON API for the web UI and, when a build directory is
// given, the static React app with SPA fallback to index.html.
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wbsync/internal/history"
	"wbsync/internal/issue"
	"wbsync/internal/status"
)

// Deps are the collaborators of the HTTP handler.
type Deps struct {
	Status  *status.Store
	History *history.Store
	// Trigger asks the sync loop to start a pass now. It returns false if one is already queued.
	Trigger func() bool
	// Check makes one read-only request to WB to test the token and access.
	Check func(ctx context.Context) error
	// WebDir is the built React app. Empty means API only.
	WebDir string
}

// Handler builds the HTTP handler.
func Handler(d Deps) http.Handler {
	st, hist := d.Status, d.History
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/pass/run", func(w http.ResponseWriter, r *http.Request) {
		if st.Snapshot().Running {
			writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "message": "Проход уже идёт, дождитесь его окончания."})
			return
		}
		if d.Trigger == nil || !d.Trigger() {
			writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "message": "Проход уже запланирован."})
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]any{"ok": true, "message": "Проход запущен."})
	})
	mux.HandleFunc("POST /api/check-access", func(w http.ResponseWriter, r *http.Request) {
		if d.Check == nil {
			writeJSONStatus(w, http.StatusNotImplemented, map[string]any{"ok": false, "message": "Проверка недоступна."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := d.Check(ctx); err != nil {
			writeJSON(w, map[string]any{"ok": false, "issue": issue.FromError(err)})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "message": "Доступ к API Wildberries есть."})
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"current": st.Snapshot()})
	})
	mux.HandleFunc("GET /api/passes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": hist.Passes(limit(r, 50))})
	})
	mux.HandleFunc("GET /api/requests", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": hist.Requests(limit(r, 200))})
	})
	mux.HandleFunc("GET /api/files", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": hist.FileVersions(limit(r, 50))})
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	if d.WebDir != "" {
		mux.Handle("/", spa(d.WebDir))
	}
	return mux
}

// spa serves files from dir and falls back to index.html for unknown paths,
// so client-side routes work on reload.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}

func limit(r *http.Request, def int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 || n > 1000 {
		return def
	}
	return n
}

func writeJSON(w http.ResponseWriter, v any) {
	writeJSONStatus(w, http.StatusOK, v)
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
