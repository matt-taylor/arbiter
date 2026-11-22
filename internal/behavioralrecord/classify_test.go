package behavioralrecord

import (
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func red(host, ip string, deadline time.Time) Transition {
	return Transition{
		At: deadline.Add(-Red), Reason: "distinct_failed_path_capacity", Mode: "shadow",
		Escalation: "0", DeadlineMs: deadline.UnixMilli(), ClientIP: ip, PolicyHost: host,
	}
}

func miss(when, host, ip, path string, status int) Access {
	return Access{At: at(when), Host: host, Path: path, Status: status, AuthDecision: "allow", ClientIP: ip}
}

func TestFoldHostStripsOneWWW(t *testing.T) {
	if FoldHost("WWW.Doublefloor.me") != "doublefloor.me" {
		t.Fatalf("fold: %s", FoldHost("WWW.Doublefloor.me"))
	}
	if FoldHost("www.www.example.com") != "www.example.com" {
		t.Fatalf("one strip only: %s", FoldHost("www.www.example.com"))
	}
}

func TestWWWFoldCountsOnBareHost(t *testing.T) {
	deadline := at("2026-11-15T13:52:30Z")
	tr := red("doublefloor.me", "20.106.103.160", deadline)
	var lines []Access
	for i := 0; i < 10; i++ {
		lines = append(lines, miss("2026-11-15T13:52:01Z", "www.doublefloor.me", tr.ClientIP, "/p"+string(rune('a'+i)), 404))
	}
	// distinct times so order is stable; same second is fine if we sort stably by shifting
	for i := range lines {
		lines[i].At = deadline.Add(-20 * time.Second).Add(time.Duration(i) * time.Millisecond)
	}
	lines = append(lines, miss("2026-11-15T13:52:20Z", "www.doublefloor.me", tr.ClientIP, "/after", 404))
	got := Classify(tr, lines)
	if got == nil || got.PolicyHost != "doublefloor.me" || got.Attempts != 11 || got.WouldBlock != 1 {
		t.Fatalf("www fold: %+v", got)
	}
	if got.FirstWouldBlock == nil || *got.FirstWouldBlock != 11 {
		t.Fatalf("first: %+v", got.FirstWouldBlock)
	}
}

func TestRepeatedPathDoesNotCountTwice(t *testing.T) {
	deadline := at("2026-11-10T00:42:30Z")
	tr := red("doublefloor.me", "23.99.228.58", deadline)
	base := deadline.Add(-20 * time.Second)
	lines := []Access{
		{At: base, Host: tr.PolicyHost, Path: "/.env", Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP},
		{At: base.Add(time.Second), Host: tr.PolicyHost, Path: "/.env", Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP},
	}
	got := Classify(tr, lines)
	if got.Attempts != 1 || got.Other != 1 {
		t.Fatalf("repeat: attempts=%d other=%d", got.Attempts, got.Other)
	}
}

func TestRobotsIgnored(t *testing.T) {
	deadline := at("2026-11-10T00:42:30Z")
	tr := red("doublefloor.me", "23.99.228.58", deadline)
	lines := []Access{{
		At: deadline.Add(-10 * time.Second), Host: tr.PolicyHost, Path: "/robots.txt",
		Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP,
	}}
	got := Classify(tr, lines)
	if got.Attempts != 0 || got.Other != 1 {
		t.Fatalf("robots: %+v", got)
	}
}

func TestLeading200DoesNotAdvance(t *testing.T) {
	deadline := at("2026-11-10T00:42:30Z")
	tr := red("doublefloor.me", "23.99.228.58", deadline)
	base := deadline.Add(-15 * time.Second)
	lines := []Access{
		{At: base, Host: tr.PolicyHost, Path: "/", Status: 200, AuthDecision: "allow", ClientIP: tr.ClientIP},
		{At: base.Add(time.Millisecond), Host: tr.PolicyHost, Path: "/.env", Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP},
	}
	got := Classify(tr, lines)
	if got.Attempts != 1 || got.Other != 1 {
		t.Fatalf("leading 200: attempts=%d other=%d", got.Attempts, got.Other)
	}
}

func Test401StaysArbiterDeny(t *testing.T) {
	deadline := at("2026-11-10T00:42:30Z")
	tr := red("api.pickem.me", "1.2.3.4", deadline)
	lines := []Access{{
		At: deadline.Add(-5 * time.Second), Host: tr.PolicyHost, Path: "/admin.php",
		Status: 401, AuthDecision: "unauth", ClientIP: tr.ClientIP,
	}}
	got := Classify(tr, lines)
	if got.ArbiterDeny != 1 || got.Attempts != 0 {
		t.Fatalf("401: %+v", got)
	}
}

func TestProofHostProducesNoCase(t *testing.T) {
	deadline := at("2026-11-01T00:00:30Z")
	tr := red("bp-06-2.proof.invalid", "127.0.0.1", deadline)
	lines := []Access{miss("2026-11-01T00:00:10Z", tr.PolicyHost, tr.ClientIP, "/.env", 404)}
	if Classify(tr, lines) != nil {
		t.Fatal("proof host produced a case")
	}
}

func TestTenthMissIsAttemptAndNextIsWouldBlock(t *testing.T) {
	deadline := at("2026-11-08T15:33:29Z")
	tr := red("api.pickem.me", "35.236.158.117", deadline)
	base := deadline.Add(-25 * time.Second)
	var lines []Access
	for i := 0; i < 11; i++ {
		lines = append(lines, Access{
			At: base.Add(time.Duration(i) * time.Millisecond), Host: tr.PolicyHost,
			Path: "/p" + string(rune('a'+i)), Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP,
		})
	}
	got := Classify(tr, lines)
	if got.Attempts != 11 || got.WouldBlock != 1 {
		t.Fatalf("boundary: attempts=%d would=%d", got.Attempts, got.WouldBlock)
	}
	if got.FirstWouldBlock == nil || *got.FirstWouldBlock != 11 {
		t.Fatalf("first would-block: %v", got.FirstWouldBlock)
	}
}

func TestKillswitchAndEmptyUpstream(t *testing.T) {
	deadline := at("2026-11-20T19:15:30Z")
	tr := red("doublefloor.me", "2604:a880:2:d1:0:1:dd01:7001", deadline)
	base := deadline.Add(-10 * time.Second)
	lines := []Access{
		{At: base, Host: tr.PolicyHost, Path: "/.env", Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP, UpstreamAddr: ""},
		{At: base.Add(time.Millisecond), Host: tr.PolicyHost, Path: "/.git", Status: 404, AuthDecision: "allow", ClientIP: tr.ClientIP, UpstreamAddr: ""},
		{At: base.Add(2 * time.Millisecond), Host: tr.PolicyHost, Path: "/x", Status: 503, AuthDecision: "killswitch", ClientIP: tr.ClientIP, UpstreamAddr: "10.0.0.8:8080"},
	}
	got := Classify(tr, lines)
	if got.Attempts != 2 || got.Killswitch != 1 || got.DominantNode != NodeEdge {
		t.Fatalf("node: %+v", got)
	}
}

func Test302DoesNotAdvance(t *testing.T) {
	deadline := at("2026-11-10T00:42:30Z")
	tr := red("doublefloor.me", "23.99.228.58", deadline)
	lines := []Access{{
		At: deadline.Add(-4 * time.Second), Host: tr.PolicyHost, Path: "/gone",
		Status: 302, AuthDecision: "allow", ClientIP: tr.ClientIP,
	}}
	got := Classify(tr, lines)
	if got.Attempts != 0 || got.Other != 1 {
		t.Fatalf("302: %+v", got)
	}
}
