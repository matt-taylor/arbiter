package main

import (
	"strings"
	"time"
)

const (
	freshCapacity = 10
	freshRetain   = 300 * time.Second
	freshLead     = 2 * time.Minute
	freshRed      = 30 * time.Second
	edgeNode      = "infrastructure"
)

type trans struct {
	Host, IP, Reason, Mode, Escalation string
	Deadline                           time.Time
}

type hit struct {
	At       time.Time
	Host     string
	Path     string
	Status   int
	Auth     string
	IP       string
	Upstream string
}

type classified struct {
	Service, IP, Node string
	Activated         time.Time
	Attempts          int
	Would             int
	Deny              int
	Kill              int
	Other             int
	First             *int
	Hours             map[string]int
}

func proofHost(host string) bool {
	return strings.HasSuffix(fold(host), ".proof.invalid")
}

func fold(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(h, "www.") {
		return strings.TrimPrefix(h, "www.")
	}
	return h
}

func pathKey(path string) string {
	if path == "" {
		return "/"
	}
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	return path
}

func publicFile(path string) bool {
	switch pathKey(path) {
	case "/favicon.ico", "/favicon.svg", "/favicon.png",
		"/site.webmanifest", "/manifest.webmanifest", "/manifest.json",
		"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png",
		"/robots.txt", "/sitemap.xml", "/sitemap.xml.gz", "/browserconfig.xml":
		return true
	default:
		return false
	}
}

func classifyFresh(tr trans, lines []hit) *classified {
	host := fold(tr.Host)
	if host == "" || proofHost(host) || tr.IP == "" || tr.Deadline.IsZero() {
		return nil
	}
	open := tr.Deadline.Add(-freshRed)
	from := open.Add(-freshLead)
	var window []hit
	for _, line := range lines {
		if line.IP != tr.IP || fold(line.Host) != host {
			continue
		}
		if line.At.Before(from) || line.At.After(tr.Deadline) {
			continue
		}
		window = append(window, line)
	}
	for i := 1; i < len(window); i++ {
		j := i
		for j > 0 && window[j].At.Before(window[j-1].At) {
			window[j], window[j-1] = window[j-1], window[j]
			j--
		}
	}

	out := &classified{
		Service: host, IP: tr.IP, Activated: open, Node: edgeNode,
		Hours: map[string]int{},
	}
	type seenPath struct {
		at time.Time
	}
	seen := map[string]seenPath{}
	distinct := 0
	exclusiveAttempts := 0
	nodeVotes := map[string]int{}

	for _, line := range window {
		outcome := "other"
		auth := strings.ToLower(strings.TrimSpace(line.Auth))
		switch auth {
		case "killswitch":
			outcome = "killswitch"
		case "unauth", "forbid":
			outcome = "arbiter_deny"
		default:
			if distinct >= freshCapacity {
				outcome = "would_block"
			} else if miss, key := isMiss(line); miss {
				prev, dup := seen[key]
				if dup && line.At.Sub(prev.at) < freshRetain {
					outcome = "other"
				} else {
					seen[key] = seenPath{at: line.At}
					distinct++
					outcome = "attempt"
				}
			}
		}
		switch outcome {
		case "attempt":
			out.Attempts++
			exclusiveAttempts++
		case "would_block":
			if out.First == nil {
				n := exclusiveAttempts + 1
				out.First = &n
			}
			out.Would++
			if miss, _ := isMiss(line); miss {
				out.Attempts++
			}
		case "arbiter_deny":
			out.Deny++
		case "killswitch":
			out.Kill++
		default:
			out.Other++
		}
		node := strings.TrimSpace(line.Upstream)
		if node == "" || node == "-" {
			node = edgeNode
		}
		nodeVotes[node]++
		hour := line.At.UTC().Truncate(time.Hour).Format(time.RFC3339)
		out.Hours[hour+"|"+outcome] += 1
	}
	best, votes := edgeNode, -1
	for node, n := range nodeVotes {
		if n > votes || (n == votes && node < best) {
			best, votes = node, n
		}
	}
	if votes >= 0 {
		out.Node = best
	}
	return out
}

func isMiss(line hit) (bool, string) {
	if line.Status != 400 && line.Status != 403 && line.Status != 404 {
		return false, ""
	}
	key := pathKey(line.Path)
	if publicFile(key) {
		return false, ""
	}
	return true, key
}
