package behavioralrecord

import "testing"

func TestReplaceHoursIsIdempotent(t *testing.T) {
	c := &Case{Hours: []HourCount{{HourStartMs: 10, Node: NodeEdge, Outcome: OutcomeAttempt, Count: 2}}}
	a := ReplaceCaseHours(c)
	b := ReplaceCaseHours(c)
	if len(a) != 1 || a[0] != b[0] {
		t.Fatalf("replay changed the hour rows: %#v %#v", a, b)
	}
}
