package behavioralrecord

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Store writes cases. Replay replaces the case and its hour rows.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) UpsertCase(ctx context.Context, c *Case, source string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var first any
	if c.FirstWouldBlock != nil {
		first = *c.FirstWouldBlock
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO bp_case (
  client_ip, policy_host, activated_at_ms, deadline_ms, reason, mode, escalation,
  attempts, would_block, arbiter_deny, killswitch, other_count, first_would_block,
  dominant_node, source
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  deadline_ms=VALUES(deadline_ms), reason=VALUES(reason), mode=VALUES(mode),
  escalation=VALUES(escalation), attempts=VALUES(attempts), would_block=VALUES(would_block),
  arbiter_deny=VALUES(arbiter_deny), killswitch=VALUES(killswitch), other_count=VALUES(other_count),
  first_would_block=VALUES(first_would_block), dominant_node=VALUES(dominant_node), source=VALUES(source)`,
		c.ClientIP, c.PolicyHost, c.ActivatedAtMs, c.DeadlineMs, c.Reason, c.Mode, c.Escalation,
		c.Attempts, c.WouldBlock, c.ArbiterDeny, c.Killswitch, c.Other, first, c.DominantNode, source,
	)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM bp_outcome_hour WHERE client_ip=? AND policy_host=? AND activated_at_ms=?`,
		c.ClientIP, c.PolicyHost, c.ActivatedAtMs); err != nil {
		return err
	}
	for _, h := range c.Hours {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO bp_outcome_hour (activated_at_ms, hour_start_ms, policy_host, node, client_ip, outcome, count)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
			c.ActivatedAtMs, h.HourStartMs, c.PolicyHost, h.Node, c.ClientIP, h.Outcome, h.Count); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) AdvanceCursor(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO bp_writer_cursor (stream, cursor_ms) VALUES (?, ?)
ON DUPLICATE KEY UPDATE cursor_ms=GREATEST(cursor_ms, VALUES(cursor_ms))`,
		cursorStream, at.UnixMilli())
	return err
}

func (s *Store) Cursor(ctx context.Context) (time.Time, bool, error) {
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT cursor_ms FROM bp_writer_cursor WHERE stream=?`, cursorStream).Scan(&ms)
	if err == sql.ErrNoRows {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.UnixMilli(ms).UTC(), true, nil
}

func (s *Store) InsertHole(ctx context.Context, span Span, reason string) error {
	if len(reason) > 250 {
		reason = reason[:250]
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO bp_loki_hole (chunk_start_ms, chunk_end_ms, reason) VALUES (?, ?, ?)
ON DUPLICATE KEY UPDATE reason=VALUES(reason)`,
		span.Start.UnixMilli(), span.End.UnixMilli(), reason)
	return err
}

func (s *Store) ClearHole(ctx context.Context, span Span) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM bp_loki_hole WHERE chunk_start_ms=? AND chunk_end_ms=?`,
		span.Start.UnixMilli(), span.End.UnixMilli())
	return err
}

// ReplaceCaseHours is the pure shape the SQL replace writes. A second call is identical.
func ReplaceCaseHours(c *Case) []HourCount {
	out := make([]HourCount, len(c.Hours))
	copy(out, c.Hours)
	return out
}

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("mariadb: %w", err)
	}
	return nil
}
