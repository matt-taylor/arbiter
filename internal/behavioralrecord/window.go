package behavioralrecord

import (
	"fmt"
	"time"
)

const (
	maxPoll      = 6 * time.Hour
	chunkSpan    = 7 * 24 * time.Hour
	cursorStream = "transitions"
)

// Span is an inclusive-start exclusive-end interval.
type Span struct {
	Start time.Time
	End   time.Time
}

// Chunks splits [from, to) into steps no longer than size.
func Chunks(from, to time.Time, size time.Duration) []Span {
	if !from.Before(to) || size <= 0 {
		return nil
	}
	var out []Span
	for start := from; start.Before(to); {
		end := start.Add(size)
		if end.After(to) {
			end = to
		}
		out = append(out, Span{Start: start, End: end})
		start = end
	}
	return out
}

// QueryResult distinguishes a rejected range from a successful empty range.
type QueryResult struct {
	Status int
	Lines  int
	Err    error
}

// IsHole reports whether a Loki read failed. A successful empty body is not a hole.
func IsHole(r QueryResult) bool {
	if r.Err != nil {
		return true
	}
	return r.Status != 200
}

func holeReason(r QueryResult) string {
	if r.Err != nil {
		return fmt.Sprintf("loki query failed: %s", r.Err.Error())
	}
	return fmt.Sprintf("loki status %d", r.Status)
}
