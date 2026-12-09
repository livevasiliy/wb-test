package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wbsync/internal/status"
)

type fakeControl struct {
	paused bool
}

func (f *fakeControl) Pause()       { f.paused = true }
func (f *fakeControl) Resume()      { f.paused = false }
func (f *fakeControl) Paused() bool { return f.paused }
func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	if method == http.MethodPost || method == http.MethodPut {
		req.Header.Set(LocalHeader, "wbsync")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPauseBlocksManualRun(t *testing.T) {
	ctl := &fakeControl{}
	triggered := 0
	h := Handler(Deps{Status: status.NewStore(), Control: ctl, Trigger: func() bool { triggered++; return true }})

	if rec := do(h, "POST", "/api/pause", ""); rec.Code != http.StatusOK || !ctl.paused {
		t.Fatalf("pause: code %d paused %v", rec.Code, ctl.paused)
	}
	if rec := do(h, "POST", "/api/pass/run", ""); rec.Code != http.StatusConflict || triggered != 0 {
		t.Fatalf("run while paused: code %d triggered %d", rec.Code, triggered)
	}
	if rec := do(h, "POST", "/api/resume", ""); rec.Code != http.StatusOK || ctl.paused {
		t.Fatalf("resume: code %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/pass/run", ""); rec.Code != http.StatusAccepted || triggered != 1 {
		t.Fatalf("run after resume: code %d triggered %d", rec.Code, triggered)
	}
}

func TestGuardRejectsForeignHostAndOrigin(t *testing.T) {
	ctl := &fakeControl{}
	h := Handler(Deps{Status: status.NewStore(), Control: ctl})

	// DNS rebinding: the page reads state through a foreign Host name.
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Host = "evil.example:8080"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign Host: code %d, want 403", rec.Code)
	}

	// Cross-site POST: Origin is a foreign site.
	req = httptest.NewRequest(http.MethodPost, "/api/pause", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set(LocalHeader, "wbsync")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || ctl.paused {
		t.Fatalf("foreign Origin: code %d, paused %v", rec.Code, ctl.paused)
	}
}

func TestGuardRequiresLocalHeaderForWrites(t *testing.T) {
	ctl := &fakeControl{}
	h := Handler(Deps{Status: status.NewStore(), Control: ctl})

	req := httptest.NewRequest(http.MethodPost, "/api/pause", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || ctl.paused {
		t.Fatalf("write without header: code %d, paused %v", rec.Code, ctl.paused)
	}

	// Same-origin UI: loopback Origin and the header are both present.
	req = httptest.NewRequest(http.MethodPost, "/api/pause", nil)
	req.Host = "localhost:5173"
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set(LocalHeader, "wbsync")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !ctl.paused {
		t.Fatalf("local UI write: code %d, paused %v", rec.Code, ctl.paused)
	}
}
