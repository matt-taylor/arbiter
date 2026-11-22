package behavioralrecord

import (
	"testing"
	"time"
)

func TestChunksStayWithinSevenDaysAndSixHours(t *testing.T) {
	from := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	to := from.Add(32 * 24 * time.Hour)
	days := Chunks(from, to, chunkSpan)
	if len(days) != 5 {
		t.Fatalf("32 days in 7-day steps: %d", len(days))
	}
	for _, c := range days {
		if c.End.Sub(c.Start) > chunkSpan {
			t.Fatalf("chunk longer than 7 days: %s", c.End.Sub(c.Start))
		}
		for _, p := range Chunks(c.Start, c.End, maxPoll) {
			if p.End.Sub(p.Start) > maxPoll {
				t.Fatalf("poll longer than 6h: %s", p.End.Sub(p.Start))
			}
		}
	}
}

func TestSuccessfulEmptyIsNotAHole(t *testing.T) {
	if IsHole(QueryResult{Status: 200, Lines: 0}) {
		t.Fatal("empty 200 is a hole")
	}
	if !IsHole(QueryResult{Status: 400}) {
		t.Fatal("400 is quiet")
	}
	if !IsHole(QueryResult{Err: errTest}) {
		t.Fatal("error is quiet")
	}
}

var errTest = errString("rejected")

type errString string

func (e errString) Error() string { return string(e) }
