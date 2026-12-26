package packready

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/domostack/arbiter/internal/pack"
	"github.com/domostack/arbiter/internal/policycache"
	"github.com/domostack/arbiter/internal/store"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/sqlite3"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "modernc.org/sqlite"
)

const (
	exodusPack = "../../config/packs/exodus.yml"
	prodPack   = "../../config/packs/arbiter.yml"
	ksHost     = "killswitch.domostack.dev"
	gkHost     = "gatekeeper.domostack.dev"
)

// newStore makes a SQLite store with the repo's real migrations applied.
func newStore(t *testing.T) (*store.SQLiteStore, *policycache.Cache, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "arbiter.db")
	migrations, err := filepath.Abs("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.New("file://"+migrations, "sqlite3://"+dbPath)
	if err != nil {
		t.Fatalf("migrate.New: %v", err)
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}
	m.Close()

	s, err := store.NewSQLiteStore("sqlite:///" + dbPath)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, policycache.NewCache(s, time.Minute), dbPath
}

func TestExodusPackFile(t *testing.T) {
	p, err := pack.ParsePackFile(exodusPack)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.Pack != "exodus" {
		t.Errorf("pack name = %q, want exodus", p.Pack)
	}
	if len(p.CommonDomains) != 1 || p.CommonDomains[0] != "domostack.dev" {
		t.Errorf("common_domains = %v, want [domostack.dev]", p.CommonDomains)
	}
	want := map[string][]string{
		"gatekeeper": {},
		"arbiter":    {"gatekeeper"},
		"killswitch": {"gatekeeper"},
		"echo":       {"gatekeeper", "killswitch"},
		"dfm":        {"gatekeeper", "killswitch"},
		"pickem":     {"gatekeeper", "killswitch"},
		"cp":         {"gatekeeper", "killswitch"},
		"lane1":      {"gatekeeper", "killswitch"},
		"lane2":      {"gatekeeper", "killswitch"},
		"lane3":      {"gatekeeper", "killswitch"},
		"lane4":      {"gatekeeper", "killswitch"},
		"lane5":      {"gatekeeper", "killswitch"},
		"lane1-api":  {"gatekeeper", "killswitch"},
		"lane2-api":  {"gatekeeper", "killswitch"},
		"lane3-api":  {"gatekeeper", "killswitch"},
		"lane4-api":  {"gatekeeper", "killswitch"},
		"lane5-api":  {"gatekeeper", "killswitch"},
	}
	if len(p.Policies) != len(want) {
		t.Fatalf("policies = %d, want %d", len(p.Policies), len(want))
	}
	for _, pol := range p.Policies {
		svcs, ok := want[pol.Key]
		if !ok {
			t.Errorf("unexpected policy %q", pol.Key)
			continue
		}
		if strings.Join(pol.RequiredServices, ",") != strings.Join(svcs, ",") {
			t.Errorf("%s required_services = %v, want %v", pol.Key, pol.RequiredServices, svcs)
		}
		if !pol.ExpandCommonDomains || pol.Subdomain != pol.Key {
			t.Errorf("%s: expand_common_domains=%v subdomain=%q", pol.Key, pol.ExpandCommonDomains, pol.Subdomain)
		}
	}
	raw, _ := os.ReadFile(exodusPack)
	for _, bad := range []string{"home.arpa", "domostack.me"} {
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, bad) {
				t.Errorf("exodus pack names %s: %q", bad, line)
			}
		}
	}
}

// A host with no policy is allowed, so every lane name needs one that requires
// Gatekeeper. The list is literal on purpose: it must not come from the pack.
func TestEveryLaneHostRequiresGatekeeper(t *testing.T) {
	s, cache, _ := newStore(t)
	g := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if err := g.ApplyErr(); err != nil {
		t.Fatalf("apply: %v", err)
	}
	for _, host := range []string{
		"lane1.domostack.dev",
		"lane2.domostack.dev",
		"lane3.domostack.dev",
		"lane4.domostack.dev",
		"lane5.domostack.dev",
		"lane1-api.domostack.dev",
		"lane2-api.domostack.dev",
		"lane3-api.domostack.dev",
		"lane4-api.domostack.dev",
		"lane5-api.domostack.dev",
	} {
		p, err := s.GetByHost(host)
		if err != nil || p == nil {
			t.Errorf("no policy for %s (err=%v)", host, err)
			continue
		}
		if !p.GatekeeperRequired {
			t.Errorf("%s does not require Gatekeeper", host)
		}
	}
}

// The production pack must not change shape because of the exodus pack.
func TestProductionPackUnchanged(t *testing.T) {
	p, err := pack.ParsePackFile(prodPack)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.Pack != "arbiter" || strings.Join(p.CommonDomains, ",") != "lan.home.arpa,domostack.me" {
		t.Errorf("production pack changed: pack=%q domains=%v", p.Pack, p.CommonDomains)
	}
}

func TestApplyAtStart_AppliesAndIsReady(t *testing.T) {
	s, cache, _ := newStore(t)
	g := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if err := g.ApplyErr(); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if g.Expected() != 17 {
		t.Errorf("expected = %d, want 17", g.Expected())
	}
	if err := g.Check(s); err != nil {
		t.Errorf("check after apply: %v", err)
	}
	all, _ := s.List()
	got := map[string]*store.HostPolicy{}
	for _, p := range all {
		got[p.Host] = p
	}
	for host, want := range map[string][2]bool{ // {killswitch, gatekeeper}
		"gatekeeper.domostack.dev": {false, false},
		"arbiter.domostack.dev":    {false, true},
		"killswitch.domostack.dev": {false, true}, // KILLSWITCH_PUBLIC_HOST: Killswitch check skipped
		"echo.domostack.dev":       {true, true},
		"dfm.domostack.dev":        {true, true},
		"pickem.domostack.dev":     {true, true},
		"cp.domostack.dev":         {true, true},
		"lane1.domostack.dev":      {true, true},
		"lane2.domostack.dev":      {true, true},
		"lane3.domostack.dev":      {true, true},
		"lane4.domostack.dev":      {true, true},
		"lane5.domostack.dev":      {true, true},
		"lane1-api.domostack.dev":  {true, true},
		"lane2-api.domostack.dev":  {true, true},
		"lane3-api.domostack.dev":  {true, true},
		"lane4-api.domostack.dev":  {true, true},
		"lane5-api.domostack.dev":  {true, true},
	} {
		p, ok := got[host]
		if !ok {
			t.Errorf("no policy for %s", host)
			continue
		}
		if p.KillswitchRequired != want[0] || p.GatekeeperRequired != want[1] {
			t.Errorf("%s: ks=%v gk=%v, want ks=%v gk=%v", host, p.KillswitchRequired, p.GatekeeperRequired, want[0], want[1])
		}
	}
	if len(all) != 17 {
		t.Errorf("policies = %d, want 17", len(all))
	}
}

func TestCheck_NotReadyWhenPolicyDeleted_ReadyAfterReapply(t *testing.T) {
	s, cache, _ := newStore(t)
	g := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if err := g.Check(s); err != nil {
		t.Fatalf("check: %v", err)
	}
	p, _ := s.GetByHost("echo.domostack.dev")
	if err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	err := g.Check(s)
	if err == nil || !strings.Contains(err.Error(), "16 of 17") || !strings.Contains(err.Error(), "echo.domostack.dev") {
		t.Fatalf("check after delete = %v, want not ready naming echo.domostack.dev", err)
	}
	// A restart re-applies the pack.
	g2 := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if err := g2.Check(s); err != nil {
		t.Errorf("check after re-apply: %v", err)
	}
}

func TestCheck_EmptyStoreNotReady(t *testing.T) {
	s, cache, _ := newStore(t)
	g := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	// Empty the table behind the gate's back, like an emptied volume.
	all, _ := s.List()
	for _, p := range all {
		s.Delete(p.ID)
	}
	if err := g.Check(s); err == nil || !strings.Contains(err.Error(), "0 of 17") {
		t.Errorf("check on empty store = %v, want 0 of 17", err)
	}
}

func TestApplyAtStart_MissingFileNotReady(t *testing.T) {
	s, cache, _ := newStore(t)
	g := ApplyAtStart(s, cache, "/nonexistent/pack.yml", ksHost, gkHost)
	if g.ApplyErr() == nil {
		t.Fatal("want apply error for a missing file")
	}
	if err := g.Check(s); err == nil {
		t.Error("check must report not ready when the pack was not applied")
	}
}

func TestApplyAtStart_CollisionNotReady(t *testing.T) {
	s, cache, _ := newStore(t)
	if _, err := s.Create(&store.HostPolicy{Host: "echo.domostack.dev"}); err != nil {
		t.Fatal(err)
	}
	g := ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if g.ApplyErr() == nil || !strings.Contains(g.ApplyErr().Error(), "unmanaged") {
		t.Fatalf("apply err = %v, want unmanaged collision", g.ApplyErr())
	}
	if err := g.Check(s); err == nil {
		t.Error("check must report not ready after a failed apply")
	}
}

// Hosts with no policy are still allowed: the gate only affects readiness.
// (Engine behaviour is covered in internal/arbiter; this asserts the pack
// does not add a catch-all row.)
func TestPackAddsNoCatchAll(t *testing.T) {
	s, cache, _ := newStore(t)
	ApplyAtStart(s, cache, exodusPack, ksHost, gkHost)
	if p, _ := s.GetByHost("unrouted.domostack.dev"); p != nil {
		t.Errorf("unexpected policy for unrouted host: %+v", p)
	}
}
