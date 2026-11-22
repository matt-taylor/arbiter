package main

import "testing"
import "time"

func TestFreshTenthAndProof(t *testing.T) {
	deadline := time.Date(2026, 11, 8, 15, 33, 29, 0, time.UTC)
	tr := trans{Host: "api.pickem.me", IP: "35.236.158.117", Deadline: deadline}
	var lines []hit
	for i := 0; i < 11; i++ {
		lines = append(lines, hit{
			At:   deadline.Add(-20 * time.Second).Add(time.Duration(i) * time.Millisecond),
			Host: tr.Host, Path: "/p" + string(rune('a'+i)), Status: 404, Auth: "allow", IP: tr.IP,
		})
	}
	got := classifyFresh(tr, lines)
	if got.Attempts != 11 || got.Would != 1 || got.First == nil || *got.First != 11 {
		t.Fatalf("tenth: %+v", got)
	}
	if classifyFresh(trans{Host: "bp-06-2.proof.invalid", IP: "1.1.1.1", Deadline: deadline}, lines) != nil {
		t.Fatal("proof host")
	}
}

func TestFresh401RepeatRobots(t *testing.T) {
	deadline := time.Date(2026, 11, 10, 0, 42, 30, 0, time.UTC)
	tr := trans{Host: "doublefloor.me", IP: "23.99.228.58", Deadline: deadline}
	base := deadline.Add(-12 * time.Second)
	lines := []hit{
		{At: base, Host: "www.doublefloor.me", Path: "/robots.txt", Status: 404, Auth: "allow", IP: tr.IP},
		{At: base.Add(time.Millisecond), Host: "www.doublefloor.me", Path: "/.env", Status: 404, Auth: "allow", IP: tr.IP},
		{At: base.Add(2 * time.Millisecond), Host: "www.doublefloor.me", Path: "/.env", Status: 404, Auth: "allow", IP: tr.IP},
		{At: base.Add(3 * time.Millisecond), Host: tr.Host, Path: "/admin.php", Status: 401, Auth: "unauth", IP: tr.IP},
		{At: base.Add(4 * time.Millisecond), Host: tr.Host, Path: "/", Status: 200, Auth: "allow", IP: tr.IP},
	}
	got := classifyFresh(tr, lines)
	if got.Service != "doublefloor.me" || got.Attempts != 1 || got.Deny != 1 || got.Other != 3 {
		t.Fatalf("fixtures: %+v", got)
	}
}
