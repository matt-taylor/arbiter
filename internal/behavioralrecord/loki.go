package behavioralrecord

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

// Loki reads query_range. Windows longer than 6 hours are the caller's mistake.
type Loki struct {
	Base   string
	Client *http.Client
}

func (l Loki) client() *http.Client {
	if l.Client != nil {
		return l.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

type lokiResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Values [][]string `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// QueryRange returns log lines in [start, end). A non-200 is a hole, not an empty window.
func (l Loki) QueryRange(ctx context.Context, query string, start, end time.Time, limit int) (QueryResult, []rawLine, error) {
	if end.Sub(start) > maxPoll {
		return QueryResult{}, nil, fmt.Errorf("loki window %s exceeds 6h", end.Sub(start))
	}
	u, err := url.Parse(strings.TrimRight(l.Base, "/") + "/loki/api/v1/query_range")
	if err != nil {
		return QueryResult{Err: err}, nil, err
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	q.Set("limit", strconv.Itoa(limit))
	q.Set("direction", "forward")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return QueryResult{Err: err}, nil, err
	}
	resp, err := l.client().Do(req)
	if err != nil {
		return QueryResult{Err: err}, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return QueryResult{Status: resp.StatusCode, Err: err}, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return QueryResult{Status: resp.StatusCode, Err: fmt.Errorf("loki %d: %s", resp.StatusCode, trim(body))}, nil, fmt.Errorf("loki %d", resp.StatusCode)
	}
	var parsed lokiResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return QueryResult{Status: resp.StatusCode, Err: err}, nil, err
	}
	var lines []rawLine
	for _, stream := range parsed.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) < 2 {
				continue
			}
			ns, err := strconv.ParseInt(pair[0], 10, 64)
			if err != nil {
				continue
			}
			lines = append(lines, rawLine{At: time.Unix(0, ns).UTC(), Text: pair[1]})
		}
	}
	return QueryResult{Status: http.StatusOK, Lines: len(lines)}, lines, nil
}

type rawLine struct {
	At   time.Time
	Text string
}

func trim(b []byte) string {
	s := string(b)
	if len(s) > 180 {
		return s[:180]
	}
	return s
}

func logqlQuote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
