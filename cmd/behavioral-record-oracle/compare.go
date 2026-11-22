package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

func compareDB(dsn, path string) error {
	if dsn == "" {
		return fmt.Errorf("BP_WRITER_DB_DSN or --dsn is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fresh readFile
	if err := json.Unmarshal(raw, &fresh); err != nil {
		return err
	}
	if len(fresh.Missing) > 0 {
		return fmt.Errorf("fresh read has blank cells: %v", fresh.Missing)
	}
	if len(fresh.Cases) != len(anchors) {
		return fmt.Errorf("fresh read has %d cases, want %d", len(fresh.Cases), len(anchors))
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `
SELECT client_ip, policy_host, activated_at_ms, attempts, would_block, arbiter_deny, killswitch, other_count, first_would_block, dominant_node
  FROM bp_case`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var cases []storedCase
	var proof int
	for rows.Next() {
		var s storedCase
		var ms int64
		var first sql.NullInt64
		if err := rows.Scan(&s.ip, &s.host, &ms, &s.attempts, &s.would, &s.deny, &s.kill, &s.other, &first, &s.node); err != nil {
			return err
		}
		s.at = time.UnixMilli(ms).UTC()
		if first.Valid {
			n := int(first.Int64)
			s.first = &n
		}
		if proofHost(s.host) {
			proof++
		}
		cases = append(cases, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if proof != 0 {
		return fmt.Errorf("proof fixtures stored: %d", proof)
	}

	matched := 0
	for _, anchor := range anchors {
		var freshCase *oracleCase
		for i := range fresh.Cases {
			if fresh.Cases[i].Anchor == anchor.Label {
				freshCase = &fresh.Cases[i]
				break
			}
		}
		if freshCase == nil || freshCase.ClientIP == "" || freshCase.Node == "" || freshCase.FirstWouldBlock == nil {
			return fmt.Errorf("blank fresh cell %s", anchor.Label)
		}
		got := findStored(cases, freshCase.Service, freshCase.ClientIP, freshCase.ActivatedAt)
		if got == nil {
			return fmt.Errorf("writer has no case for %s", anchor.Label)
		}
		matched++
		if anchor.Prior {
			if got.ip != anchor.IP || got.host != anchor.Service || got.attempts != anchor.Attempts || got.would != anchor.Would || got.first == nil || *got.first != anchor.First {
				return fmt.Errorf("prior mismatch %s: stored ip=%s host=%s attempts=%d first=%v would=%d",
					anchor.Label, got.ip, got.host, got.attempts, got.first, got.would)
			}
		}
		if got.host != freshCase.Service || got.ip != freshCase.ClientIP || got.node != freshCase.Node ||
			got.would != freshCase.WouldBlock || got.deny != freshCase.ArbiterDeny || got.kill != freshCase.Killswitch || got.other != freshCase.Other {
			return fmt.Errorf("fresh mismatch %s: stored %+v fresh %+v", anchor.Label, got, freshCase)
		}
		if err := hourSums(ctx, db, got, freshCase); err != nil {
			return fmt.Errorf("%s hours: %w", anchor.Label, err)
		}
	}
	if matched != len(anchors) {
		return fmt.Errorf("matched %d of %d", matched, len(anchors))
	}
	return groupCheck(ctx, db)
}

type storedCase struct {
	ip, host, node                     string
	at                                 time.Time
	attempts, would, deny, kill, other int
	first                              *int
}

func findStored(cases []storedCase, host, ip string, at time.Time) *storedCase {
	var best *storedCase
	bestGap := 3 * time.Minute
	for i := range cases {
		if cases[i].host != host || cases[i].ip != ip {
			continue
		}
		gap := cases[i].at.Sub(at)
		if gap < 0 {
			gap = -gap
		}
		if gap <= bestGap {
			copy := cases[i]
			best = &copy
			bestGap = gap
		}
	}
	return best
}

func hourSums(ctx context.Context, db *sql.DB, s *storedCase, fresh *oracleCase) error {
	rows, err := db.QueryContext(ctx, `
SELECT outcome, SUM(count) FROM bp_outcome_hour
 WHERE client_ip=? AND policy_host=? AND activated_at_ms=?
 GROUP BY outcome`, s.ip, s.host, s.at.UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	got := map[string]int{}
	for rows.Next() {
		var outcome string
		var n int
		if err := rows.Scan(&outcome, &n); err != nil {
			return err
		}
		got[outcome] = n
	}
	want := map[string]int{}
	for key, n := range fresh.Hours {
		outcome := key
		if i := len(key) - 1; i > 0 {
			for j := 0; j < len(key); j++ {
				if key[j] == '|' {
					outcome = key[j+1:]
				}
			}
		}
		want[outcome] += n
	}
	for _, outcome := range []string{"attempt", "would_block", "arbiter_deny", "killswitch", "other"} {
		if got[outcome] != want[outcome] {
			return fmt.Errorf("outcome %s stored %d fresh %d", outcome, got[outcome], want[outcome])
		}
	}
	return rows.Err()
}

func groupCheck(ctx context.Context, db *sql.DB) error {
	var hourSum int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(count),0) FROM bp_outcome_hour`).Scan(&hourSum); err != nil {
		return err
	}
	for _, column := range []string{"policy_host", "node", "client_ip"} {
		var grouped int
		q := fmt.Sprintf(`SELECT COALESCE(SUM(count),0) FROM bp_outcome_hour GROUP BY %s`, column)
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		for rows.Next() {
			var n int
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return err
			}
			grouped += n
		}
		rows.Close()
		if grouped != hourSum {
			return fmt.Errorf("group by %s sums to %d, hour total %d", column, grouped, hourSum)
		}
	}
	return nil
}
