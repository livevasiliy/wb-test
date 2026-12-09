// Package api serves the JSON API for the web UI and, when a build directory is
// given, the static React app with SPA fallback to index.html.
package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wbsync/internal/history"
	"wbsync/internal/issue"
	"wbsync/internal/status"
)

// Control is the part of the sync loop the UI can steer: pause and resume.
type Control interface {
	Pause()
	Resume()
	Paused() bool
}

// Deps are the collaborators of the HTTP handler.
type Deps struct {
	Status  *status.Store
	History *history.Store
	// Trigger asks the sync loop to start a pass now. It returns false if one is already queued.
	Trigger func() bool
	// Check makes one read-only request to WB to test the token and access.
	Check func(ctx context.Context) error
	// Control pauses and resumes the sync loop.
	Control Control
	// WebDir is the built React app. Empty means API only.
	WebDir string
}

// LocalHeader is the header the web UI sends on every POST and PUT. A page on
// another site cannot add it to a request without a CORS preflight, which the
// service never allows.
const LocalHeader = "X-Requested-With"

// guard protects /api/ from cross-site requests and DNS rebinding:
//   - Host must name the loopback address (127.0.0.1 or localhost);
//   - Origin, when sent, must be the loopback address too;
//   - POST and PUT must carry LocalHeader.
//
// Static files are not guarded: they hold no state.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if !isLoopback(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !isLoopback(u.Host) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		if (r.Method == http.MethodPost || r.Method == http.MethodPut) && r.Header.Get(LocalHeader) == "" {
			http.Error(w, "missing "+LocalHeader+" header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopback reports whether hostport (host or host:port) names the loopback address.
func isLoopback(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost"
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
		if d.Control != nil && d.Control.Paused() {
			writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "message": "Синхронизация на паузе. Нажмите «Продолжить», затем запустите проверку."})
			return
		}
		if d.Trigger == nil || !d.Trigger() {
			writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "message": "Проход уже запланирован."})
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]any{"ok": true, "message": "Проход запущен."})
	})
	mux.HandleFunc("POST /api/pause", func(w http.ResponseWriter, r *http.Request) {
		if d.Control == nil {
			writeJSONStatus(w, http.StatusNotImplemented, map[string]any{"ok": false, "message": "Управление недоступно."})
			return
		}
		d.Control.Pause()
		writeJSON(w, map[string]any{"ok": true, "paused": true, "message": "Пауза включена: новые запросы к WB не отправляются."})
	})
	mux.HandleFunc("POST /api/resume", func(w http.ResponseWriter, r *http.Request) {
		if d.Control == nil {
			writeJSONStatus(w, http.StatusNotImplemented, map[string]any{"ok": false, "message": "Управление недоступно."})
			return
		}
		d.Control.Resume()
		writeJSON(w, map[string]any{"ok": true, "paused": false, "message": "Синхронизация продолжена."})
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
	mux.HandleFunc("GET /api/requests/{id}/log", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "message": "Неверный номер запроса."})
			return
		}
		rec, ok, err := hist.RequestLog(id)
		if err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"ok": false, "message": "Не удалось прочитать историю: " + err.Error()})
			return
		}
		if !ok {
			writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "message": "Запрос не найден в истории."})
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="wb-request-`+strconv.Itoa(id)+`.json"`)
		writeJSON(w, rec)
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
	return guard(mux)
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
