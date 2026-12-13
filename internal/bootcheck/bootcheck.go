// Package bootcheck finds every server_name nginx routes and reports the ones
// that have no Arbiter policy.
//
// Input is the text of `openresty -T` (or `nginx -T`) from the nginx
// container, or a plain list with one host per line. Names that cannot be
// checked against an exact policy (regex `~...` and wildcard `*` names) are
// reported as failures, so the check fails closed.
package bootcheck

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Ignored names are not routes: `_` and "" are nginx's catch-all spellings.
var ignored = map[string]bool{"_": true, `""`: true, "": true}

// ParseNginxConfig returns the distinct server_name values in an nginx config
// dump, lower case and sorted. Comments are skipped. A server_name directive
// may span lines; it ends at `;`.
func ParseNginxConfig(r io.Reader) ([]string, error) {
	var tokens []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.ReplaceAll(line, ";", " ; ")
		line = strings.ReplaceAll(line, "{", " { ")
		line = strings.ReplaceAll(line, "}", " } ")
		tokens = append(tokens, strings.Fields(line)...)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	set := map[string]bool{}
	for i := 0; i < len(tokens); i++ {
		if tokens[i] != "server_name" {
			continue
		}
		for i++; i < len(tokens) && tokens[i] != ";"; i++ {
			name := strings.ToLower(strings.Trim(tokens[i], `'`))
			if !ignored[name] {
				set[name] = true
			}
		}
	}
	return sorted(set), nil
}

// ParseList returns the distinct hosts in a list with one host per line.
// Blank lines and lines starting with `#` are skipped.
func ParseList(r io.Reader) ([]string, error) {
	set := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name := strings.ToLower(line)
		if !ignored[name] {
			set[name] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return sorted(set), nil
}

// Status of one routed name.
type Status string

const (
	StatusOK          Status = "ok"
	StatusNoPolicy    Status = "no-policy"
	StatusUncheckable Status = "uncheckable" // regex or wildcard name
)

// Result is the outcome for one routed name.
type Result struct {
	Name       string
	PolicyHost string // host looked up (www. stripped, as the engine does)
	Status     Status
}

// Lookup reports whether a policy exists for host.
type Lookup func(host string) (bool, error)

// PolicyHost mirrors Engine.Check: a leading "www." is stripped before lookup.
func PolicyHost(name string) string {
	return strings.TrimPrefix(strings.ToLower(name), "www.")
}

// Check looks up every name. It returns an error only if a lookup fails.
func Check(names []string, lookup Lookup) ([]Result, error) {
	results := make([]Result, 0, len(names))
	for _, n := range names {
		if strings.HasPrefix(n, "~") || strings.Contains(n, "*") {
			results = append(results, Result{Name: n, Status: StatusUncheckable})
			continue
		}
		h := PolicyHost(n)
		ok, err := lookup(h)
		if err != nil {
			return nil, fmt.Errorf("lookup %s: %w", h, err)
		}
		st := StatusNoPolicy
		if ok {
			st = StatusOK
		}
		results = append(results, Result{Name: n, PolicyHost: h, Status: st})
	}
	return results, nil
}

// Failed counts results that are not ok.
func Failed(results []Result) int {
	n := 0
	for _, r := range results {
		if r.Status != StatusOK {
			n++
		}
	}
	return n
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
