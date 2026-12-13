package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/domostack/arbiter/internal/bootcheck"
	"github.com/domostack/arbiter/internal/config"
	"github.com/domostack/arbiter/internal/store"
)

// Exit codes of boot-check.
const (
	bootCheckOK      = 0 // every routed name has a policy
	bootCheckMissing = 1 // at least one routed name has no policy, or cannot be checked
	bootCheckError   = 2 // usage, input or database error; nothing was proven
)

// bootCheckCommand runs `arbiter boot-check`.
//
//	arbiter boot-check --nginx-config <file|->   # text of `openresty -T`
//	arbiter boot-check --hosts-file <file|->     # one host per line
//
// It reads policies from DATABASE_URL (the same SQLite file the server uses)
// and runs no migrations. It exits non-zero if any routed name lacks a policy.
func bootCheckCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("boot-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var nginxConfig, hostsFile string
	fs.StringVar(&nginxConfig, "nginx-config", "", "nginx config dump (`openresty -T` output); - for stdin")
	fs.StringVar(&hostsFile, "hosts-file", "", "file with one routed host per line; - for stdin")
	if err := fs.Parse(args); err != nil {
		return bootCheckError
	}
	if (nginxConfig == "") == (hostsFile == "") {
		fmt.Fprintln(stderr, "boot-check: give exactly one of --nginx-config or --hosts-file")
		return bootCheckError
	}

	src, parse := nginxConfig, bootcheck.ParseNginxConfig
	if hostsFile != "" {
		src, parse = hostsFile, bootcheck.ParseList
	}
	in := stdin
	if src != "-" {
		f, err := os.Open(src)
		if err != nil {
			fmt.Fprintf(stderr, "boot-check: %v\n", err)
			return bootCheckError
		}
		defer f.Close()
		in = f
	}
	names, err := parse(in)
	if err != nil {
		fmt.Fprintf(stderr, "boot-check: read input: %v\n", err)
		return bootCheckError
	}
	if len(names) == 0 {
		fmt.Fprintln(stderr, "boot-check: no server_name found in the input; nothing checked")
		return bootCheckError
	}

	cfg, err := config.LoadMinimal()
	if err != nil {
		fmt.Fprintf(stderr, "boot-check: %v\n", err)
		return bootCheckError
	}
	dbStore, err := store.NewSQLiteStore(cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(stderr, "boot-check: open policy store: %v\n", err)
		return bootCheckError
	}
	defer dbStore.Close()

	results, err := bootcheck.Check(names, func(host string) (bool, error) {
		p, err := dbStore.GetByHost(host)
		return p != nil, err
	})
	if err != nil {
		fmt.Fprintf(stderr, "boot-check: %v\n", err)
		return bootCheckError
	}

	for _, r := range results {
		switch r.Status {
		case bootcheck.StatusOK:
			fmt.Fprintf(stdout, "ok           %s\n", r.Name)
		case bootcheck.StatusNoPolicy:
			fmt.Fprintf(stdout, "NO POLICY    %s (looked up %s)\n", r.Name, r.PolicyHost)
		case bootcheck.StatusUncheckable:
			fmt.Fprintf(stdout, "UNCHECKABLE  %s (regex or wildcard name)\n", r.Name)
		}
	}
	failed := bootcheck.Failed(results)
	fmt.Fprintf(stdout, "boot-check: %d routed names, %d without a policy\n", len(results), failed)
	if failed > 0 {
		return bootCheckMissing
	}
	return bootCheckOK
}

// healthcheckCommand runs `arbiter healthcheck`, for the image's
// HEALTHCHECK: GET /readyz on ARBITER_BIND_ADDR, exit 0 only on 200.
// A wildcard bind address (":9191", "0.0.0.0:9191") is reached on loopback.
func healthcheckCommand(stderr io.Writer) int {
	addr := os.Getenv("ARBITER_BIND_ADDR")
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck: ARBITER_BIND_ADDR %q: %v\n", addr, err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		fmt.Fprintf(stderr, "healthcheck: /readyz %d %s\n", resp.StatusCode, body)
		return 1
	}
	return 0
}
