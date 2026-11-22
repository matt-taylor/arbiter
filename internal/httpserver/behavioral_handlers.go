package httpserver

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"

	"github.com/domostack/arbiter/internal/behavioralrecord"
)

const (
	defaultRange = 30 * 24 * time.Hour
	maxRange     = 180 * 24 * time.Hour
)

// BehavioralHandlers serves the breach record. It does not call Loki or Prometheus.
type BehavioralHandlers struct {
	store  *behavioralrecord.Store
	logger zerolog.Logger
}

func NewBehavioralHandlers(store *behavioralrecord.Store, logger zerolog.Logger) *BehavioralHandlers {
	return &BehavioralHandlers{store: store, logger: logger}
}

func (h *BehavioralHandlers) HandleCases(w http.ResponseWriter, r *http.Request) {
	f, err := behavioralFilter(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error(), middleware.GetReqID(r.Context()))
		return
	}
	rows, err := h.store.Cases(r.Context(), f)
	if err != nil {
		h.logger.Error().Err(err).Msg("behavioral cases")
		writeJSONError(w, http.StatusInternalServerError, "query failed", middleware.GetReqID(r.Context()))
		return
	}
	if rows == nil {
		rows = []behavioralrecord.CaseRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cases": rows})
}

func (h *BehavioralHandlers) HandleSeries(w http.ResponseWriter, r *http.Request) {
	f, err := behavioralFilter(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error(), middleware.GetReqID(r.Context()))
		return
	}
	series, err := h.store.Series(r.Context(), f)
	if err != nil {
		h.logger.Error().Err(err).Msg("behavioral series")
		writeJSONError(w, http.StatusInternalServerError, "query failed", middleware.GetReqID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, series)
}

func (h *BehavioralHandlers) HandleBreakdown(w http.ResponseWriter, r *http.Request) {
	f, err := behavioralFilter(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error(), middleware.GetReqID(r.Context()))
		return
	}
	f.Group = r.URL.Query().Get("group")
	rows, err := h.store.Breakdown(r.Context(), f)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error(), middleware.GetReqID(r.Context()))
		return
	}
	if rows == nil {
		rows = []behavioralrecord.BreakdownRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": f.Group, "rows": rows})
}

func behavioralFilter(r *http.Request) (behavioralrecord.Filter, error) {
	q := r.URL.Query()
	now := time.Now().UTC()
	to := now
	from := now.Add(-defaultRange)
	if raw := q.Get("to"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return behavioralrecord.Filter{}, err
		}
		to = parsed.UTC()
	}
	if raw := q.Get("from"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return behavioralrecord.Filter{}, err
		}
		from = parsed.UTC()
	}
	if !from.Before(to) {
		return behavioralrecord.Filter{}, errRange
	}
	if to.Sub(from) > maxRange {
		return behavioralrecord.Filter{}, errCap
	}
	group := q.Get("group")
	if group == "" {
		group = "service"
	}
	return behavioralrecord.Filter{
		From: from, To: to,
		Service: q.Get("service"), Node: q.Get("node"), IP: q.Get("ip"),
		Group: group,
	}, nil
}

var (
	errRange = rangeError("from must be before to")
	errCap   = rangeError("range exceeds 180 days")
)

type rangeError string

func (e rangeError) Error() string { return string(e) }
