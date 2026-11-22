package behavioralrecord

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

const transitionQuery = `{app="behavioral-protection"} | json | msg="transition" | from="green" | to="red"`

// Runner reads Loki and writes cases.
type Runner struct {
	Loki  Loki
	Store *Store
	Log   zerolog.Logger
	Limit int
}

func (r Runner) limit() int {
	if r.Limit > 0 {
		return r.Limit
	}
	return 5000
}

// Backfill walks [from, to) in 7-day chunks. A rejected chunk is a hole. An empty chunk is not.
func (r Runner) Backfill(ctx context.Context, from, to time.Time) error {
	for _, chunk := range Chunks(from, to, chunkSpan) {
		if err := r.Poll(ctx, chunk.Start, chunk.End, "backfill"); err != nil {
			reason := err.Error()
			r.Log.Error().Err(err).Time("from", chunk.Start).Time("to", chunk.End).Msg("loki chunk failed")
			if herr := r.Store.InsertHole(ctx, chunk, reason); herr != nil {
				return herr
			}
			continue
		}
		if err := r.Store.ClearHole(ctx, chunk); err != nil {
			return err
		}
		if err := r.Store.AdvanceCursor(ctx, chunk.End); err != nil {
			return err
		}
	}
	return nil
}

// Poll reads at most 6 hours at a time and upserts each new case before moving on.
func (r Runner) Poll(ctx context.Context, from, to time.Time, source string) error {
	for _, span := range Chunks(from, to, maxPoll) {
		res, lines, err := r.Loki.QueryRange(ctx, transitionQuery, span.Start, span.End, r.limit())
		if err != nil || IsHole(res) {
			if err == nil {
				err = fmt.Errorf("%s", holeReason(res))
			}
			return fmt.Errorf("%s to %s: %w", span.Start.Format(time.RFC3339), span.End.Format(time.RFC3339), err)
		}
		if res.Lines >= r.limit() {
			return fmt.Errorf("%s to %s: transition query hit the line limit", span.Start.Format(time.RFC3339), span.End.Format(time.RFC3339))
		}
		for _, line := range lines {
			tr, ok := parseTransition(line)
			if !ok {
				continue
			}
			if err := r.one(ctx, tr, source); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r Runner) one(ctx context.Context, tr Transition, source string) error {
	host := FoldHost(tr.PolicyHost)
	if host == "" || strings.HasSuffix(host, ".proof.invalid") {
		return nil
	}
	open := time.UnixMilli(tr.DeadlineMs).Add(-Red)
	end := time.UnixMilli(tr.DeadlineMs)
	from := open.Add(-Lead)
	query := fmt.Sprintf(`{job="nginx"} | json | client_ip="%s"`, logqlQuote(tr.ClientIP))
	res, lines, err := r.Loki.QueryRange(ctx, query, from, end, r.limit())
	if err != nil || IsHole(res) {
		if err == nil {
			err = fmt.Errorf("%s", holeReason(res))
		}
		return fmt.Errorf("access %s %s: %w", tr.ClientIP, host, err)
	}
	if res.Lines >= r.limit() {
		return fmt.Errorf("access %s %s hit the line limit", tr.ClientIP, host)
	}
	var access []Access
	for _, line := range lines {
		parsed, ok := parseAccess(line)
		if ok {
			access = append(access, parsed)
		}
	}
	classified := Classify(tr, access)
	if classified == nil {
		return nil
	}
	return r.Store.UpsertCase(ctx, classified, source)
}

// Daemon polls from the cursor until ctx is cancelled.
func (r Runner) Daemon(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = time.Minute
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if err := r.step(ctx); err != nil {
			r.Log.Error().Err(err).Msg("poll failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (r Runner) step(ctx context.Context) error {
	now := time.Now().UTC()
	from := now.Add(-intervalFloor)
	if cur, ok, err := r.Store.Cursor(ctx); err != nil {
		return err
	} else if ok && cur.Before(now) {
		from = cur
	}
	if !from.Before(now) {
		return nil
	}
	if err := r.Poll(ctx, from, now, "live"); err != nil {
		return err
	}
	return r.Store.AdvanceCursor(ctx, now)
}

const intervalFloor = time.Minute
