package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	ts := httptest.NewServer(New(slog.New(slog.NewTextHandler(&logs, nil)), Routes{}))
	t.Cleanup(ts.Close)
	return ts, &logs
}

func TestHealthz(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body["status"] != "ok" {
		t.Fatalf("body = %v, err = %v", body, err)
	}
}

func TestVersion(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/version")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["version"] == "" {
		t.Fatalf("missing version in %v", body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, h := range []string{"X-Content-Type-Options", "Content-Security-Policy", "Referrer-Policy", "X-Frame-Options"} {
		if resp.Header.Get(h) == "" {
			t.Errorf("missing header %s", h)
		}
	}
}

func TestUnknownAPIRouteIs404(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestLogsNeverContainQueryStrings(t *testing.T) {
	ts, logs := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/version?apikey=secret123&q=spangas")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if strings.Contains(logs.String(), "secret123") || strings.Contains(logs.String(), "spangas") {
		t.Fatalf("query string leaked into logs: %s", logs.String())
	}
}

func TestRedactPath(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/spots/123/image": "/api/v1/spots/:id/image",
		"/link/abcDEF_12":         "/link/:token",
		"/api/v1/auth/link/xyz":   "/api/v1/auth/link/:token",
		"/browse":                 "/browse",
	} {
		if got := redactPath(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestFlusherPassesThrough(t *testing.T) {
	var flushed bool
	h := New(slog.New(slog.NewTextHandler(io.Discard, nil)), Routes{API: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, flushed = w.(http.Flusher)
	})})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/events", nil))
	if !flushed {
		t.Fatal("response writer does not implement http.Flusher")
	}
}
