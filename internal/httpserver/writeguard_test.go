package httpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domostack/arbiter/internal/config"
	"github.com/domostack/arbiter/internal/store"
	"github.com/domostack/arbiter/internal/telemetry"
	"github.com/rs/zerolog"
)

// N14 write guard tests. Addresses follow the exodus edge (nginx-repo
// exodus-edge/compose.yaml): nginx is 10.77.0.10 on the `arbiter` network; any
// other caller on that network (for example the BP evaluator) has another address.
const (
	nginxPeer = "10.77.0.10:41234"
	otherPeer = "10.77.0.12:41234" // same network, not nginx
)

func guardedServer(t *testing.T, peers string) (http.Handler, store.Store) {
	t.Helper()
	handlers, dbStore, _ := setupTestHandlersDB(t)
	p, _, err := WritePeersOrDefault(peers) // same as main.go
	if err != nil {
		t.Fatalf("WritePeersOrDefault: %v", err)
	}
	srv := NewServer("127.0.0.1:0", handlers.engine, handlers.cache, dbStore, zerolog.Nop(),
		"", "", "", "", telemetry.NoopPublisher{}, nil, config.TelemetryAPIConfig{}, nil,
		WriteGuard{Peers: p})
	return srv.httpServer.Handler, dbStore
}

type call struct {
	method, path, body, peer, scopes, realIP string
	headers                                  map[string]string // set after the defaults; "" deletes
}

func do(h http.Handler, c call) *httptest.ResponseRecorder {
	var body *bytes.Reader
	if c.body != "" {
		body = bytes.NewReader([]byte(c.body))
	} else {
		body = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(c.method, c.path, body)
	req.RemoteAddr = c.peer
	req.Header.Set("Content-Type", "application/json")
	if c.scopes != "" {
		req.Header.Set("X-Identity-Scopes", c.scopes)
	}
	if c.realIP != "" {
		req.Header.Set("X-Real-IP", c.realIP)
		req.Header.Set("X-Forwarded-For", c.realIP)
	}
	req.Host = "arbiter.domostack.dev" // nginx sets Host $host
	for k, v := range c.headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func policyWrites(id int64) []call {
	return []call{
		{method: http.MethodPost, path: "/api/v1/policies", body: `{"host":"new.example.com","gatekeeper_required":true}`},
		{method: http.MethodPatch, path: fmt.Sprintf("/api/v1/policies/%d", id), body: `{"host":"echo.domostack.dev","gatekeeper_required":false}`},
		{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id)},
	}
}

func assertUnchanged(t *testing.T, dbStore store.Store, id int64) {
	t.Helper()
	got, err := dbStore.GetByID(id)
	if err != nil || got == nil {
		t.Fatalf("policy %d gone after refused writes: %v", id, err)
	}
	if !got.KillswitchRequired {
		t.Fatalf("policy %d changed after refused writes: %+v", id, got)
	}
	all, _ := dbStore.List()
	if len(all) != 1 {
		t.Fatalf("want 1 policy after refused writes, got %d", len(all))
	}
}

func assertRefusedJSON(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403; body %s", w.Code, w.Body.String())
	}
	// The screens show the JSON "error" field in a toast (PoliciesPage.tsx).
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !strings.Contains(body["error"], want) {
		t.Fatalf("body %q: want JSON error containing %q", w.Body.String(), want)
	}
}

// A signed-in identity without arbiter:policies:admin, through nginx, cannot change policies.
func TestWriteGuard_NonAdminViaNginxRefused(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")

	for _, scopes := range []string{"", "arbiter:policies:read,arbiter:overview:read", "arbiter:policies:administrator"} {
		for _, c := range policyWrites(id) {
			c.peer, c.scopes = nginxPeer, scopes
			assertRefusedJSON(t, do(h, c), PolicyAdminScope)
		}
	}
	assertUnchanged(t, dbStore, id)
}

// A caller that is not nginx cannot change policies, even with a forged admin scope
// and forged X-Real-IP / X-Forwarded-For naming nginx.
func TestWriteGuard_NonNginxCallerRefused(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")

	for _, realIP := range []string{"", "10.77.0.10"} {
		for _, c := range policyWrites(id) {
			c.peer, c.scopes, c.realIP = otherPeer, PolicyAdminScope, realIP
			assertRefusedJSON(t, do(h, c), "edge proxy")
		}
	}
	assertUnchanged(t, dbStore, id)
}

// With no write peers configured, writes are accepted from loopback only: genesis
// (nginx on 127.0.0.1) keeps working; exodus's nginx (10.77.0.10) is refused.
func TestWriteGuard_EmptyPeersDefaultsToLoopback(t *testing.T) {
	for _, peer := range []string{"127.0.0.1:5000", "[::1]:5000"} {
		h, dbStore := guardedServer(t, "")
		id := insertTestPolicy(t, dbStore, "echo.domostack.dev")
		w := do(h, call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id), peer: peer, scopes: PolicyAdminScope})
		if w.Code != http.StatusNoContent {
			t.Fatalf("admin DELETE from %s with peers unset: status %d, want 204; body %s", peer, w.Code, w.Body.String())
		}
	}
	h, dbStore := guardedServer(t, "")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")
	for _, c := range policyWrites(id) {
		c.peer, c.scopes = nginxPeer, PolicyAdminScope
		assertRefusedJSON(t, do(h, c), "edge proxy")
	}
	// Loopback still needs the admin scope.
	for _, c := range policyWrites(id) {
		c.peer = "127.0.0.1:5000"
		assertRefusedJSON(t, do(h, c), PolicyAdminScope)
	}
	assertUnchanged(t, dbStore, id)
}

func TestWritePeersOrDefault(t *testing.T) {
	for _, s := range []string{"", " ", " , "} {
		p, def, err := WritePeersOrDefault(s)
		if err != nil || !def || len(p) != 2 {
			t.Fatalf("%q: %v %v %v", s, p, def, err)
		}
	}
	p, def, err := WritePeersOrDefault("10.77.0.10")
	if err != nil || def || len(p) != 1 {
		t.Fatalf("set: %v %v %v", p, def, err)
	}
	if _, _, err := WritePeersOrDefault("nope"); err == nil {
		t.Fatal("bad value accepted")
	}
}

// An admin through nginx can still create, update and delete: the screens keep working.
func TestWriteGuard_AdminViaNginxAllowed(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")
	scopes := "arbiter:policies:read, " + PolicyAdminScope + ",arbiter:overview:read"

	wants := []int{http.StatusCreated, http.StatusOK, http.StatusNoContent}
	for i, c := range policyWrites(id) {
		c.peer, c.scopes = nginxPeer, scopes
		if w := do(h, c); w.Code != wants[i] {
			t.Fatalf("%s %s: status %d, want %d; body %s", c.method, c.path, w.Code, wants[i], w.Body.String())
		}
	}
	if got, _ := dbStore.GetByID(id); got != nil {
		t.Fatalf("policy %d still present after admin delete", id)
	}
}

// A pack policy is still refused with 409 for an admin (arbiter#1 is unchanged).
func TestWriteGuard_AdminDeletePackPolicyStill409(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	sq := dbStore.(*store.SQLiteStore)
	tx, err := sq.BeginTx()
	if err != nil {
		t.Fatal(err)
	}
	pack, key, ver := "exodus", "echo", 1
	if err := sq.CreateManagedPolicyTx(tx, &store.HostPolicy{
		Host: "echo.domostack.dev", GatekeeperRequired: true, Managed: true,
		ManagedPack: &pack, ManagedKey: &key, ManagedVersion: &ver,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	p, err := dbStore.GetByHost("echo.domostack.dev")
	if err != nil || p == nil {
		t.Fatalf("pack policy not created: %v", err)
	}
	w := do(h, call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", p.ID), peer: nginxPeer, scopes: PolicyAdminScope})
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409; body %s", w.Code, w.Body.String())
	}
}

// Reads stay open to any caller: the apply script and setup checks GET
// /api/v1/policies from nginx with no identity, the BP evaluator GETs
// /api/v1/behavioral-policy, and the healthcheck GETs /readyz. test/check
// changes nothing and stays open.
func TestWriteGuard_ReadsAndTesterUnguarded(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	insertTestPolicy(t, dbStore, "echo.domostack.dev")

	for _, peer := range []string{nginxPeer, otherPeer, "127.0.0.1:5000"} {
		for _, c := range []call{
			{method: http.MethodGet, path: "/api/v1/policies"},
			{method: http.MethodGet, path: "/api/v1/policies/1"},
			{method: http.MethodGet, path: "/api/v1/behavioral-policy"},
			{method: http.MethodGet, path: "/api/v1/effective?host=echo.domostack.dev"},
			{method: http.MethodGet, path: "/readyz"},
			{method: http.MethodPost, path: "/api/v1/test/check", body: `{"host":"echo.domostack.dev","method":"GET","uri":"/"}`},
		} {
			c.peer = peer
			if w := do(h, c); w.Code == http.StatusForbidden || w.Code >= 500 && c.path != "/api/v1/test/check" {
				t.Fatalf("%s %s from %s: status %d; body %s", c.method, c.path, peer, w.Code, w.Body.String())
			}
		}
	}
	// The apply script parses the list as JSON.
	w := do(h, call{method: http.MethodGet, path: "/api/v1/policies", peer: nginxPeer})
	var list []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("GET /api/v1/policies: %d %s", w.Code, w.Body.String())
	}
}

// block-ip: a non-nginx caller is refused before the forged Killswitch scope is read.
func TestWriteGuard_BlockIPNonNginxRefused(t *testing.T) {
	handlers, dbStore, _ := setupTestHandlersDB(t)
	handlers.ksBaseURL = "http://127.0.0.1:1" // never reached
	p, _ := ParseWritePeers("10.77.0.10")
	srv := NewServer("127.0.0.1:0", handlers.engine, handlers.cache, dbStore, zerolog.Nop(),
		"", "", "", "", telemetry.NoopPublisher{}, nil, config.TelemetryAPIConfig{}, nil,
		WriteGuard{Peers: p})
	body := `{"ip":"203.0.113.9","expires_at":"2099-01-01T00:00:00Z","reason":"x"}`
	w := do(srv.httpServer.Handler, call{method: http.MethodPost, path: "/api/v1/killswitch/block-ip",
		body: body, peer: otherPeer, scopes: "killswitch:rules:admin"})
	assertRefusedJSON(t, w, "edge proxy")
}

func TestParseWritePeers(t *testing.T) {
	p, err := ParseWritePeers(" 10.77.0.10, 127.0.0.1 ,10.77.0.8/29,::1")
	if err != nil || len(p) != 4 {
		t.Fatalf("got %v %v", p, err)
	}
	g := WriteGuard{Peers: p}
	for addr, want := range map[string]bool{
		"10.77.0.10:1": true, "10.77.0.13:1": true, "10.77.0.16:1": false,
		"127.0.0.1:1": true, "[::1]:1": true, "[::ffff:10.77.0.10]:1": true, "garbage": false,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = addr
		var got bool
		CapturePeer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = g.peerAllowed(r) })).
			ServeHTTP(httptest.NewRecorder(), req)
		if got != want {
			t.Errorf("%s: got %v want %v", addr, got, want)
		}
	}
	if _, err := ParseWritePeers("10.77.0.300"); err == nil {
		t.Fatal("bad address accepted")
	}
}

// CSRF: a page on a sibling subdomain (same-site, so the Lax session cookie is sent)
// gets the admin's real scopes from nginx. Its writes must still be refused.
func TestWriteGuard_CrossSiteWritesRefused(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")
	sibling := map[string]string{"Origin": "https://lane1.domostack.dev", "Sec-Fetch-Site": "same-site"}

	cases := []struct {
		name string
		c    call
		want int
	}{
		// The no-preflight form: a "simple" POST with a text/plain body.
		{"text/plain create", call{method: http.MethodPost, path: "/api/v1/policies",
			body: `{"host":"evil.example.com"}`, headers: map[string]string{"Content-Type": "text/plain"}}, http.StatusUnsupportedMediaType},
		{"form create", call{method: http.MethodPost, path: "/api/v1/policies",
			body: `{"host":"evil.example.com"}`, headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}, http.StatusUnsupportedMediaType},
		{"no content type create", call{method: http.MethodPost, path: "/api/v1/policies",
			body: `{"host":"evil.example.com"}`, headers: map[string]string{"Content-Type": ""}}, http.StatusUnsupportedMediaType},
		{"sibling origin create", call{method: http.MethodPost, path: "/api/v1/policies",
			body: `{"host":"evil.example.com"}`, headers: sibling}, http.StatusForbidden},
		{"sibling origin patch", call{method: http.MethodPatch, path: fmt.Sprintf("/api/v1/policies/%d", id),
			body: `{"host":"echo.domostack.dev","killswitch_required":false}`, headers: sibling}, http.StatusForbidden},
		{"sibling origin delete", call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id), headers: sibling}, http.StatusForbidden},
		{"same-site fetch, no origin", call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id),
			headers: map[string]string{"Sec-Fetch-Site": "same-site"}}, http.StatusForbidden},
		{"cross-site fetch", call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id),
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}, http.StatusForbidden},
		{"block-ip text/plain", call{method: http.MethodPost, path: "/api/v1/killswitch/block-ip",
			body: `{"ip":"203.0.113.9"}`, scopes: "killswitch:rules:admin", headers: map[string]string{"Content-Type": "text/plain"}}, http.StatusUnsupportedMediaType},
		{"block-ip sibling origin", call{method: http.MethodPost, path: "/api/v1/killswitch/block-ip",
			body: `{"ip":"203.0.113.9"}`, scopes: "killswitch:rules:admin", headers: sibling}, http.StatusForbidden},
	}
	for _, tc := range cases {
		tc.c.peer = nginxPeer
		if tc.c.scopes == "" {
			tc.c.scopes = PolicyAdminScope
		}
		if w := do(h, tc.c); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d; body %s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
	assertUnchanged(t, dbStore, id)
}

// The screen as a browser sends it: same origin, JSON on POST/PATCH; axios sends no
// Content-Type on a DELETE without a body. All of it must still work for an admin.
func TestWriteGuard_ScreenSameOriginAllowed(t *testing.T) {
	h, dbStore := guardedServer(t, "10.77.0.10")
	id := insertTestPolicy(t, dbStore, "echo.domostack.dev")
	browser := func(extra map[string]string) map[string]string {
		m := map[string]string{"Origin": "https://arbiter.domostack.dev", "Sec-Fetch-Site": "same-origin"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	steps := []struct {
		c    call
		want int
	}{
		{call{method: http.MethodPost, path: "/api/v1/policies", body: `{"host":"new.example.com"}`,
			headers: browser(map[string]string{"Content-Type": "application/json;charset=utf-8"})}, http.StatusCreated},
		{call{method: http.MethodPatch, path: fmt.Sprintf("/api/v1/policies/%d", id),
			body: `{"host":"echo.domostack.dev","killswitch_required":false}`, headers: browser(nil)}, http.StatusOK},
		{call{method: http.MethodDelete, path: fmt.Sprintf("/api/v1/policies/%d", id),
			headers: browser(map[string]string{"Content-Type": ""})}, http.StatusNoContent},
	}
	for _, st := range steps {
		st.c.peer, st.c.scopes, st.c.realIP = nginxPeer, PolicyAdminScope, "203.0.113.9"
		if w := do(h, st.c); w.Code != st.want {
			t.Fatalf("%s %s: status %d, want %d; body %s", st.c.method, st.c.path, w.Code, st.want, w.Body.String())
		}
	}
}
