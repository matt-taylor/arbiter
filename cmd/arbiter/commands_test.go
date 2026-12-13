package main

import (
	"bytes"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/domostack/arbiter/internal/packready"
	"github.com/domostack/arbiter/internal/policycache"
	"github.com/domostack/arbiter/internal/store"
	"github.com/rs/zerolog"
)

// setupDB migrates a fresh SQLite file, applies the exodus pack and points
// DATABASE_URL at it. The test runs from the repo root so runMigrations finds
// migrations/ as it does in the image's working directory.
func setupDB(t *testing.T) string {
	t.Helper()
	t.Chdir("../..")
	dbURL := "sqlite:///" + filepath.Join(t.TempDir(), "arbiter.db")
	t.Setenv("DATABASE_URL", dbURL)
	if err := runMigrations(dbURL, zerolog.Nop()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	s, err := store.NewSQLiteStore(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := packready.ApplyAtStart(s, policycache.NewCache(s, time.Minute), "config/packs/exodus.yml",
		"killswitch.domostack.dev", "gatekeeper.domostack.dev")
	if err := g.ApplyErr(); err != nil {
		t.Fatal(err)
	}
	return dbURL
}

func runBootCheck(args []string, stdin string) (int, string, string) {
	var out, errb bytes.Buffer
	code := bootCheckCommand(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestBootCheck_AllRoutedNamesHavePolicy(t *testing.T) {
	setupDB(t)
	cfg := "server { server_name gatekeeper.domostack.dev; }\nserver { server_name arbiter.domostack.dev killswitch.domostack.dev echo.domostack.dev; }\nserver { listen 8080 default_server; server_name _; }\n"
	code, out, errs := runBootCheck([]string{"--nginx-config", "-"}, cfg)
	if code != bootCheckOK {
		t.Fatalf("exit %d, out=%s err=%s", code, out, errs)
	}
	if !strings.Contains(out, "4 routed names, 0 without a policy") {
		t.Errorf("summary missing: %s", out)
	}
}

func TestBootCheck_MissingPolicyExitsNonZero(t *testing.T) {
	setupDB(t)
	code, out, _ := runBootCheck([]string{"--hosts-file", "-"}, "echo.domostack.dev\nstatus.domostack.dev\n")
	if code != bootCheckMissing {
		t.Fatalf("exit %d, want %d; out=%s", code, bootCheckMissing, out)
	}
	if !strings.Contains(out, "NO POLICY    status.domostack.dev") {
		t.Errorf("missing host not named: %s", out)
	}
}

func TestBootCheck_RegexNameFailsClosed(t *testing.T) {
	setupDB(t)
	code, out, _ := runBootCheck([]string{"--nginx-config", "-"}, "server { server_name ~^(?<app>.+)\\.domostack\\.dev$; }")
	if code != bootCheckMissing || !strings.Contains(out, "UNCHECKABLE") {
		t.Fatalf("exit %d out=%s", code, out)
	}
}

func TestBootCheck_UsageAndInputErrors(t *testing.T) {
	setupDB(t)
	for name, tc := range map[string]struct {
		args  []string
		stdin string
	}{
		"no flag":    {nil, ""},
		"both flags": {[]string{"--nginx-config", "-", "--hosts-file", "-"}, ""},
		"no names":   {[]string{"--nginx-config", "-"}, "server { server_name _; }"},
		"no file":    {[]string{"--hosts-file", "/nonexistent"}, ""},
	} {
		if code, _, _ := runBootCheck(tc.args, tc.stdin); code != bootCheckError {
			t.Errorf("%s: exit %d, want %d", name, code, bootCheckError)
		}
	}
}

func TestBootCheck_UnmigratedDatabaseIsAnError(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///"+filepath.Join(t.TempDir(), "empty.db"))
	if code, _, _ := runBootCheck([]string{"--hosts-file", "-"}, "echo.domostack.dev\n"); code != bootCheckError {
		t.Errorf("exit %d, want %d", code, bootCheckError)
	}
}

func TestHealthcheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(int(status.Load()))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	var errb bytes.Buffer
	t.Setenv("ARBITER_BIND_ADDR", "0.0.0.0:"+port) // wildcard bind is reached on loopback
	if code := healthcheckCommand(&errb); code != 0 {
		t.Errorf("ready: exit %d (%s)", code, errb.String())
	}
	status.Store(http.StatusServiceUnavailable)
	if code := healthcheckCommand(&errb); code != 1 {
		t.Errorf("not ready: exit %d", code)
	}
	t.Setenv("ARBITER_BIND_ADDR", "bad")
	if code := healthcheckCommand(&errb); code != 1 {
		t.Errorf("bad addr: exit %d", code)
	}
}
