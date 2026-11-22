package behavioralrecord

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

func parseObject(text string) map[string]any {
	var obj map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &obj); err != nil {
		return nil
	}
	if inner, ok := obj["log"].(string); ok {
		if nested := parseObject(inner); nested != nil {
			return nested
		}
	}
	if inner, ok := obj["MESSAGE"].(string); ok {
		if nested := parseObject(inner); nested != nil {
			return nested
		}
	}
	return obj
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

func asInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(t)
		return n
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	default:
		return 0
	}
}

func asInt64(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	case json.Number:
		n, _ := t.Int64()
		return n
	default:
		return 0
	}
}

func parseTransition(line rawLine) (Transition, bool) {
	obj := parseObject(line.Text)
	if obj == nil || asString(obj["msg"]) != "transition" {
		return Transition{}, false
	}
	if asString(obj["from"]) != "green" || asString(obj["to"]) != "red" {
		return Transition{}, false
	}
	deadline := asInt64(obj["deadline_ms"])
	ip := asString(obj["client_ip"])
	host := asString(obj["policy_host"])
	if deadline == 0 || ip == "" || host == "" {
		return Transition{}, false
	}
	return Transition{
		At:         line.At,
		Reason:     asString(obj["reason"]),
		Mode:       asString(obj["mode"]),
		Escalation: asString(obj["escalation"]),
		DeadlineMs: deadline,
		ClientIP:   ip,
		PolicyHost: host,
	}, true
}

func parseAccess(line rawLine) (Access, bool) {
	obj := parseObject(line.Text)
	if obj == nil || asString(obj["client_ip"]) == "" {
		return Access{}, false
	}
	when := line.At
	if ts := asString(obj["timestamp"]); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			when = parsed
		}
	}
	return Access{
		At:           when,
		Host:         asString(obj["host"]),
		Path:         asString(obj["path"]),
		Status:       asInt(obj["status"]),
		AuthDecision: asString(obj["auth_decision"]),
		ClientIP:     asString(obj["client_ip"]),
		UpstreamAddr: asString(obj["upstream_addr"]),
	}, true
}
