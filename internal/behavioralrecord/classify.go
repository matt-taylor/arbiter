// Package behavioralrecord classifies Loki lines into breach cases and writes them.
// The fresh-read command does not import this package.
package behavioralrecord

import (
	"strings"
	"time"
)

const (
	Capacity       = 10
	Retention      = 300 * time.Second
	Lead           = 2 * time.Minute
	Red            = 30 * time.Second
	OutcomeAttempt = "attempt"
	OutcomeWould   = "would_block"
	OutcomeDeny    = "arbiter_deny"
	OutcomeKill    = "killswitch"
	OutcomeOther   = "other"
	NodeEdge       = "infrastructure"
)

// PublicAssets are the exact paths protect.conf does not send through Arbiter.
var PublicAssets = map[string]struct{}{
	"/favicon.ico": {}, "/favicon.svg": {}, "/favicon.png": {},
	"/site.webmanifest": {}, "/manifest.webmanifest": {}, "/manifest.json": {},
	"/apple-touch-icon.png": {}, "/apple-touch-icon-precomposed.png": {},
	"/robots.txt": {}, "/sitemap.xml": {}, "/sitemap.xml.gz": {},
	"/browserconfig.xml": {},
}

// Transition is one green-to-red journal line.
type Transition struct {
	At         time.Time
	Reason     string
	Mode       string
	Escalation string
	DeadlineMs int64
	ClientIP   string
	PolicyHost string
}

// Access is one nginx json_access line.
type Access struct {
	At           time.Time
	Host         string
	Path         string
	Status       int
	AuthDecision string
	ClientIP     string
	UpstreamAddr string
}

// HourCount is one slice of a case.
type HourCount struct {
	HourStartMs int64
	Node        string
	Outcome     string
	Count       int
}

// Case is the classified Red window. Nil means the transition is not a case.
type Case struct {
	ClientIP        string
	PolicyHost      string
	ActivatedAtMs   int64
	DeadlineMs      int64
	Reason          string
	Mode            string
	Escalation      string
	Attempts        int
	WouldBlock      int
	ArbiterDeny     int
	Killswitch      int
	Other           int
	FirstWouldBlock *int
	DominantNode    string
	Hours           []HourCount
}

// FoldHost strips one leading www. after lowercasing. Ports stay, matching protect.conf.
func FoldHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(host, "www.") {
		return host[len("www."):]
	}
	return host
}

func normalizePath(path string) string {
	if path == "" {
		return "/"
	}
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	return path
}

func isPublicAsset(path string) bool {
	_, ok := PublicAssets[normalizePath(path)]
	return ok
}

func nodeOf(upstream string) string {
	n := strings.TrimSpace(upstream)
	if n == "" || n == "-" {
		return NodeEdge
	}
	return n
}

// Classify applies the breach rules to one transition and the access lines around it.
// lines may include traffic for other hosts; those lines are ignored.
func Classify(tr Transition, lines []Access) *Case {
	host := FoldHost(tr.PolicyHost)
	if host == "" || strings.HasSuffix(host, ".proof.invalid") {
		return nil
	}
	if tr.DeadlineMs <= 0 || tr.ClientIP == "" {
		return nil
	}
	open := time.UnixMilli(tr.DeadlineMs).Add(-Red)
	end := time.UnixMilli(tr.DeadlineMs)
	from := open.Add(-Lead)

	var window []Access
	for _, line := range lines {
		if line.ClientIP != tr.ClientIP {
			continue
		}
		if FoldHost(line.Host) != host {
			continue
		}
		if line.At.Before(from) || line.At.After(end) {
			continue
		}
		window = append(window, line)
	}
	sortAccess(window)

	c := &Case{
		ClientIP:      tr.ClientIP,
		PolicyHost:    host,
		ActivatedAtMs: open.UnixMilli(),
		DeadlineMs:    tr.DeadlineMs,
		Reason:        tr.Reason,
		Mode:          tr.Mode,
		Escalation:    tr.Escalation,
	}
	seen := map[string]time.Time{}
	distinct := 0
	exclusiveAttempts := 0
	nodes := map[string]int{}
	hours := map[hourKey]int{}

	for _, line := range window {
		outcome := outcomeOf(line, seen, &distinct)
		switch outcome {
		case OutcomeAttempt:
			c.Attempts++
			exclusiveAttempts++
		case OutcomeWould:
			if c.FirstWouldBlock == nil {
				n := exclusiveAttempts + 1
				c.FirstWouldBlock = &n
			}
			c.WouldBlock++
			if qualifying(line) {
				c.Attempts++
			}
		case OutcomeDeny:
			c.ArbiterDeny++
		case OutcomeKill:
			c.Killswitch++
		default:
			outcome = OutcomeOther
			c.Other++
		}
		node := nodeOf(line.UpstreamAddr)
		nodes[node]++
		hk := hourKey{hourStart(line.At), node, outcome}
		hours[hk]++
	}
	c.DominantNode = dominant(nodes)
	for k, n := range hours {
		c.Hours = append(c.Hours, HourCount{HourStartMs: k.hour, Node: k.node, Outcome: k.outcome, Count: n})
	}
	sortHours(c.Hours)
	return c
}

type hourKey struct {
	hour    int64
	node    string
	outcome string
}

func hourStart(t time.Time) int64 {
	u := t.UTC()
	h := time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), 0, 0, 0, time.UTC)
	return h.UnixMilli()
}

func outcomeOf(line Access, seen map[string]time.Time, distinct *int) string {
	switch strings.ToLower(strings.TrimSpace(line.AuthDecision)) {
	case "killswitch":
		return OutcomeKill
	case "unauth", "forbid":
		return OutcomeDeny
	}
	if *distinct >= Capacity {
		return OutcomeWould
	}
	if !qualifying(line) {
		return OutcomeOther
	}
	path := normalizePath(line.Path)
	if prev, ok := seen[path]; ok && line.At.Sub(prev) < Retention {
		return OutcomeOther
	}
	seen[path] = line.At
	*distinct++
	return OutcomeAttempt
}

func qualifying(line Access) bool {
	switch line.Status {
	case 400, 403, 404:
	default:
		return false
	}
	return !isPublicAsset(line.Path)
}

func dominant(counts map[string]int) string {
	best, n := NodeEdge, -1
	for node, c := range counts {
		if c > n || (c == n && node < best) {
			best, n = node, c
		}
	}
	if n < 0 {
		return NodeEdge
	}
	return best
}

func sortAccess(lines []Access) {
	for i := 1; i < len(lines); i++ {
		j := i
		for j > 0 && lines[j].At.Before(lines[j-1].At) {
			lines[j], lines[j-1] = lines[j-1], lines[j]
			j--
		}
	}
}

func sortHours(hours []HourCount) {
	for i := 1; i < len(hours); i++ {
		j := i
		for j > 0 && hourLess(hours[j], hours[j-1]) {
			hours[j], hours[j-1] = hours[j-1], hours[j]
			j--
		}
	}
}

func hourLess(a, b HourCount) bool {
	if a.HourStartMs != b.HourStartMs {
		return a.HourStartMs < b.HourStartMs
	}
	if a.Node != b.Node {
		return a.Node < b.Node
	}
	return a.Outcome < b.Outcome
}
