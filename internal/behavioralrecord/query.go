package behavioralrecord

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// CaseRow is one stored Red window.
type CaseRow struct {
	ClientIP        string    `json:"client_ip"`
	PolicyHost      string    `json:"service"`
	ActivatedAt     time.Time `json:"activated_at"`
	DeadlineMs      int64     `json:"deadline_ms"`
	Reason          string    `json:"reason"`
	Mode            string    `json:"mode"`
	Escalation      string    `json:"escalation"`
	Attempts        int       `json:"attempts"`
	WouldBlock      int       `json:"would_block"`
	ArbiterDeny     int       `json:"arbiter_deny"`
	Killswitch      int       `json:"killswitch"`
	Other           int       `json:"other"`
	FirstWouldBlock *int      `json:"first_would_block"`
	DominantNode    string    `json:"node"`
	Source          string    `json:"source"`
}

// SeriesPoint is one hour of one outcome.
type SeriesPoint struct {
	HourStart time.Time `json:"hour_start"`
	Outcome   string    `json:"outcome"`
	Count     int       `json:"count"`
}

// HoleRow is a Loki range the writer could not read.
type HoleRow struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Reason string    `json:"reason"`
}

// Series is the chart payload.
type Series struct {
	Points []SeriesPoint `json:"points"`
	Holes  []HoleRow     `json:"holes"`
}

// BreakdownRow is one group total.
type BreakdownRow struct {
	Key         string `json:"key"`
	Attempts    int    `json:"attempts"`
	WouldBlock  int    `json:"would_block"`
	ArbiterDeny int    `json:"arbiter_deny"`
	Killswitch  int    `json:"killswitch"`
	Other       int    `json:"other"`
}

// Filter is the read-API query.
type Filter struct {
	From    time.Time
	To      time.Time
	Service string
	Node    string
	IP      string
	Group   string
}

func (s *Store) Cases(ctx context.Context, f Filter) ([]CaseRow, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT client_ip, policy_host, activated_at_ms, deadline_ms, reason, mode, escalation,
       attempts, would_block, arbiter_deny, killswitch, other_count, first_would_block,
       dominant_node, source
  FROM bp_case
 WHERE activated_at_ms >= ? AND activated_at_ms < ?
   AND (? = '' OR policy_host = ?)
   AND (? = '' OR dominant_node = ?)
   AND (? = '' OR client_ip = ?)
 ORDER BY activated_at_ms`,
		f.From.UnixMilli(), f.To.UnixMilli(),
		f.Service, f.Service, f.Node, f.Node, f.IP, f.IP)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CaseRow
	for rows.Next() {
		var row CaseRow
		var activated int64
		var first sql.NullInt64
		if err := rows.Scan(
			&row.ClientIP, &row.PolicyHost, &activated, &row.DeadlineMs, &row.Reason, &row.Mode, &row.Escalation,
			&row.Attempts, &row.WouldBlock, &row.ArbiterDeny, &row.Killswitch, &row.Other, &first,
			&row.DominantNode, &row.Source,
		); err != nil {
			return nil, err
		}
		row.ActivatedAt = time.UnixMilli(activated).UTC()
		if first.Valid {
			n := int(first.Int64)
			row.FirstWouldBlock = &n
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) Series(ctx context.Context, f Filter) (Series, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT hour_start_ms, outcome, SUM(count)
  FROM bp_outcome_hour
 WHERE hour_start_ms >= ? AND hour_start_ms < ?
   AND (? = '' OR policy_host = ?)
   AND (? = '' OR node = ?)
   AND (? = '' OR client_ip = ?)
 GROUP BY hour_start_ms, outcome
 ORDER BY hour_start_ms, outcome`,
		f.From.UnixMilli(), f.To.UnixMilli(),
		f.Service, f.Service, f.Node, f.Node, f.IP, f.IP)
	if err != nil {
		return Series{}, err
	}
	defer rows.Close()
	var series Series
	for rows.Next() {
		var ms int64
		var point SeriesPoint
		if err := rows.Scan(&ms, &point.Outcome, &point.Count); err != nil {
			return Series{}, err
		}
		point.HourStart = time.UnixMilli(ms).UTC()
		series.Points = append(series.Points, point)
	}
	if err := rows.Err(); err != nil {
		return Series{}, err
	}
	if series.Points == nil {
		series.Points = []SeriesPoint{}
	}
	holes, err := s.holes(ctx, f.From, f.To)
	if err != nil {
		return Series{}, err
	}
	series.Holes = holes
	return series, nil
}

func (s *Store) holes(ctx context.Context, from, to time.Time) ([]HoleRow, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT chunk_start_ms, chunk_end_ms, reason
  FROM bp_loki_hole
 WHERE chunk_end_ms > ? AND chunk_start_ms < ?
 ORDER BY chunk_start_ms`, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HoleRow{}
	for rows.Next() {
		var start, end int64
		var row HoleRow
		if err := rows.Scan(&start, &end, &row.Reason); err != nil {
			return nil, err
		}
		row.Start = time.UnixMilli(start).UTC()
		row.End = time.UnixMilli(end).UTC()
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) Breakdown(ctx context.Context, f Filter) ([]BreakdownRow, error) {
	column := "policy_host"
	switch f.Group {
	case "node":
		column = "node"
	case "ip":
		column = "client_ip"
	case "service", "":
		column = "policy_host"
	default:
		return nil, errGroup
	}
	q := `
SELECT ` + column + `,
       SUM(CASE WHEN outcome = 'attempt' THEN count ELSE 0 END),
       SUM(CASE WHEN outcome = 'would_block' THEN count ELSE 0 END),
       SUM(CASE WHEN outcome = 'arbiter_deny' THEN count ELSE 0 END),
       SUM(CASE WHEN outcome = 'killswitch' THEN count ELSE 0 END),
       SUM(CASE WHEN outcome = 'other' THEN count ELSE 0 END)
  FROM bp_outcome_hour
 WHERE hour_start_ms >= ? AND hour_start_ms < ?
   AND (? = '' OR policy_host = ?)
   AND (? = '' OR node = ?)
   AND (? = '' OR client_ip = ?)
 GROUP BY ` + column + `
 ORDER BY ` + column
	rows, err := s.db.QueryContext(ctx, q,
		f.From.UnixMilli(), f.To.UnixMilli(),
		f.Service, f.Service, f.Node, f.Node, f.IP, f.IP)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BreakdownRow
	for rows.Next() {
		var row BreakdownRow
		if err := rows.Scan(&row.Key, &row.Attempts, &row.WouldBlock, &row.ArbiterDeny, &row.Killswitch, &row.Other); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

var errGroup = fmt.Errorf("group must be service, node, or ip")
