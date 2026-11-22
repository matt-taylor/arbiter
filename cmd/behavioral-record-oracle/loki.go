package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func loadTransitions(ctx context.Context, base string, from, to time.Time) ([]trans, error) {
	var out []trans
	for _, span := range split(from, to, 6*time.Hour) {
		lines, err := lokiLines(ctx, base, `{app="behavioral-protection"} | json | msg="transition" | from="green" | to="red"`, span[0], span[1])
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			tr, ok := transitionFrom(line)
			if ok {
				out = append(out, tr)
			}
		}
	}
	return out, nil
}

func loadAccess(ctx context.Context, base string, tr trans) ([]hit, error) {
	from := tr.Deadline.Add(-freshRed - freshLead)
	query := fmt.Sprintf(`{job="nginx"} | json | client_ip="%s"`, strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(tr.IP))
	raw, err := lokiLines(ctx, base, query, from, tr.Deadline)
	if err != nil {
		return nil, err
	}
	var hits []hit
	for _, line := range raw {
		if h, ok := accessFrom(line); ok {
			hits = append(hits, h)
		}
	}
	return hits, nil
}

func split(from, to time.Time, size time.Duration) [][2]time.Time {
	var out [][2]time.Time
	for start := from; start.Before(to); {
		end := start.Add(size)
		if end.After(to) {
			end = to
		}
		out = append(out, [2]time.Time{start, end})
		start = end
	}
	return out
}

func lokiLines(ctx context.Context, base, query string, start, end time.Time) ([]raw, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + "/loki/api/v1/query_range")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	q.Set("limit", "5000")
	q.Set("direction", "forward")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("loki %d: %s", resp.StatusCode, trimBody(body))
	}
	var parsed struct {
		Data struct {
			Result []struct {
				Values [][]string `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	var lines []raw
	for _, stream := range parsed.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) < 2 {
				continue
			}
			ns, err := strconv.ParseInt(pair[0], 10, 64)
			if err != nil {
				continue
			}
			lines = append(lines, raw{At: time.Unix(0, ns).UTC(), Text: pair[1]})
		}
	}
	if len(lines) >= 5000 {
		return nil, fmt.Errorf("loki window %s returned the line limit", start.Format(time.RFC3339))
	}
	return lines, nil
}

type raw struct {
	At   time.Time
	Text string
}

func trimBody(b []byte) string {
	if len(b) > 160 {
		return string(b[:160])
	}
	return string(b)
}

func object(text string) map[string]any {
	var obj map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &obj) != nil {
		return nil
	}
	if inner, ok := obj["MESSAGE"].(string); ok {
		if nested := object(inner); nested != nil {
			return nested
		}
	}
	return obj
}

func str(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return ""
	}
}

func num(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	default:
		return 0
	}
}

func transitionFrom(line raw) (trans, bool) {
	obj := object(line.Text)
	if obj == nil || str(obj["msg"]) != "transition" || str(obj["from"]) != "green" || str(obj["to"]) != "red" {
		return trans{}, false
	}
	ms := num(obj["deadline_ms"])
	if ms == 0 || str(obj["client_ip"]) == "" {
		return trans{}, false
	}
	return trans{
		Host: str(obj["policy_host"]), IP: str(obj["client_ip"]),
		Reason: str(obj["reason"]), Mode: str(obj["mode"]), Escalation: str(obj["escalation"]),
		Deadline: time.UnixMilli(ms).UTC(),
	}, true
}

func accessFrom(line raw) (hit, bool) {
	obj := object(line.Text)
	if obj == nil || str(obj["client_ip"]) == "" {
		return hit{}, false
	}
	when := line.At
	if ts := str(obj["timestamp"]); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			when = parsed
		}
	}
	return hit{
		At: when, Host: str(obj["host"]), Path: str(obj["path"]), Status: int(num(obj["status"])),
		Auth: str(obj["auth_decision"]), IP: str(obj["client_ip"]), Upstream: str(obj["upstream_addr"]),
	}, true
}
