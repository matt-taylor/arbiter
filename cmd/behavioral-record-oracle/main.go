// Command behavioral-record-oracle reads Nginx access lines and classifies them
// on its own. It does not import the writer.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	fromFlag := flag.String("from", "", "RFC3339 start")
	toFlag := flag.String("to", "", "RFC3339 end")
	loki := flag.String("loki", "http://192.168.4.27:3100", "Loki base URL")
	out := flag.String("out", "", "write the fresh read JSON here")
	compare := flag.Bool("compare", false, "compare a fresh-read file to MariaDB")
	oracle := flag.String("oracle", "", "fresh-read JSON for --compare")
	dsn := flag.String("dsn", os.Getenv("BP_WRITER_DB_DSN"), "MariaDB DSN for --compare")
	flag.Parse()

	if *compare {
		if err := compareDB(*dsn, *oracle); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("match passed")
		return
	}

	from, err := time.Parse(time.RFC3339, *fromFlag)
	if err != nil {
		fatal(err)
	}
	to, err := time.Parse(time.RFC3339, *toFlag)
	if err != nil {
		fatal(err)
	}
	cases, missing, err := freshRead(context.Background(), *loki, from, to)
	if err != nil {
		fatal(err)
	}
	payload := readFile{Cases: cases, Missing: missing, ReadAt: time.Now().UTC()}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fatal(err)
	}
	if *out == "" {
		os.Stdout.Write(raw)
		os.Stdout.Write([]byte("\n"))
	} else if err := os.WriteFile(*out, append(raw, '\n'), 0o644); err != nil {
		fatal(err)
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "blank cases: %d\n", len(missing))
		os.Exit(2)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

type readFile struct {
	ReadAt  time.Time    `json:"read_at"`
	Cases   []oracleCase `json:"cases"`
	Missing []string     `json:"missing"`
}

type oracleCase struct {
	Anchor          string         `json:"anchor"`
	Service         string         `json:"service"`
	ClientIP        string         `json:"client_ip"`
	Node            string         `json:"node"`
	ActivatedAt     time.Time      `json:"activated_at"`
	Attempts        int            `json:"attempts"`
	FirstWouldBlock *int           `json:"first_would_block"`
	WouldBlock      int            `json:"would_block"`
	ArbiterDeny     int            `json:"arbiter_deny"`
	Killswitch      int            `json:"killswitch"`
	Other           int            `json:"other"`
	Hours           map[string]int `json:"hours"`
}

func freshRead(ctx context.Context, lokiURL string, from, to time.Time) ([]oracleCase, []string, error) {
	transitions, err := loadTransitions(ctx, lokiURL, from, to)
	if err != nil {
		return nil, nil, err
	}
	var found []classified
	for _, tr := range transitions {
		if proofHost(tr.Host) {
			continue
		}
		lines, err := loadAccess(ctx, lokiURL, tr)
		if err != nil {
			return nil, nil, err
		}
		got := classifyFresh(tr, lines)
		if got == nil {
			continue
		}
		found = append(found, *got)
	}
	var out []oracleCase
	var missing []string
	for _, anchor := range anchors {
		match := matchAnchor(anchor, found)
		if match == nil {
			missing = append(missing, anchor.Label)
			continue
		}
		item := toOracle(anchor.Label, *match)
		if item.ClientIP == "" || item.Service == "" || item.Node == "" || item.FirstWouldBlock == nil {
			missing = append(missing, anchor.Label)
		}
		out = append(out, item)
	}
	return out, missing, nil
}

func toOracle(label string, c classified) oracleCase {
	hours := map[string]int{}
	for k, n := range c.Hours {
		hours[k] = n
	}
	return oracleCase{
		Anchor: label, Service: c.Service, ClientIP: c.IP, Node: c.Node,
		ActivatedAt: c.Activated, Attempts: c.Attempts, FirstWouldBlock: c.First,
		WouldBlock: c.Would, ArbiterDeny: c.Deny, Killswitch: c.Kill, Other: c.Other,
		Hours: hours,
	}
}

func matchAnchor(a anchor, found []classified) *classified {
	var best *classified
	bestGap := 3 * time.Minute
	for i := range found {
		if found[i].Service != a.Service {
			continue
		}
		gap := found[i].Activated.Sub(a.At)
		if gap < 0 {
			gap = -gap
		}
		if gap <= bestGap {
			bestGap = gap
			best = &found[i]
		}
	}
	return best
}
