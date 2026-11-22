package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
)

func TestBehavioralFilterCapsRange(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/behavioral/cases?from=2020-01-01T00:00:00Z&to=2026-01-01T00:00:00Z", nil)
	if _, err := behavioralFilter(req); err == nil || !strings.Contains(err.Error(), "180") {
		t.Fatalf("cap: %v", err)
	}
}

func TestBehavioralFilterDefaultIsThirtyDays(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/behavioral/series", nil)
	f, err := behavioralFilter(req)
	if err != nil {
		t.Fatal(err)
	}
	span := f.To.Sub(f.From)
	if span < 29*24*time.Hour || span > 31*24*time.Hour {
		t.Fatalf("default span %s", span)
	}
}

func TestBehavioralRoutesRejectABadRange(t *testing.T) {
	h := NewBehavioralHandlers(nil, zerolog.Nop())
	r := chi.NewRouter()
	r.Get("/api/v1/behavioral/cases", h.HandleCases)
	r.Get("/api/v1/behavioral/series", h.HandleSeries)
	r.Get("/api/v1/behavioral/breakdown", h.HandleBreakdown)
	for _, path := range []string{
		"/api/v1/behavioral/cases?from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z",
		"/api/v1/behavioral/series?from=nope",
		"/api/v1/behavioral/breakdown?group=path&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
}
