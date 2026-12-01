package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A failed dependency ping must be visible to the health monitor.
func TestHealthzUnavailable(t *testing.T) {
	a := &API{
		PingPostgres: func(context.Context) error { return errors.New("connection refused") },
		PingRedis:    func(context.Context) error { return nil },
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	rec := httptest.NewRecorder()
	a.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503; body %s", rec.Code, rec.Body)
	}
}
