package httpserver

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/domostack/arbiter/internal/config"
	"github.com/domostack/arbiter/internal/store"
	"github.com/domostack/arbiter/internal/telemetry"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"
)

func TestBehavioralPolicySnapshot(t *testing.T) {
	handlers, dbStore, dbPath := setupTestHandlersDB(t)

	capacity := 12
	if _, err := dbStore.Create(&store.HostPolicy{
		Host:               "doublefloor.me",
		KillswitchRequired: true,
		GatekeeperRequired: true,
		Notes:              stringPtr("secret-note"),
		BehavioralMode:     "enforce",
	}); err != nil {
		t.Fatalf("create enforce: %v", err)
	}
	if _, err := dbStore.Create(&store.HostPolicy{
		Host:           "df.domostack.me",
		BehavioralMode: "",
		Capacity:       &capacity,
	}); err != nil {
		t.Fatalf("create capacity: %v", err)
	}
	if _, err := dbStore.Create(&store.HostPolicy{
		Host:           "www.example.com",
		BehavioralMode: "disabled",
	}); err != nil {
		t.Fatalf("create www: %v", err)
	}

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer rawDB.Close()
	if _, err := rawDB.Exec(`UPDATE host_policies SET behavioral_mode = 'block' WHERE host = 'www.example.com'`); err != nil {
		t.Fatalf("seed unknown mode: %v", err)
	}
	handlers.cache.Invalidate()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/behavioral-policy", strings.NewReader("not-json"))
	w := httptest.NewRecorder()
	handlers.HandleBehavioralPolicy(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}

	body := w.Body.String()
	for _, forbidden := range []string{"killswitch", "gatekeeper", "notes", "secret", "queue_messages", "queue_bytes", "managed_pack"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("snapshot contains %q: %s", forbidden, body)
		}
	}

	var doc struct {
		V     int `json:"v"`
		Hosts []struct {
			PolicyHost string `json:"policy_host"`
			Mode       string `json:"mode"`
			Capacity   *int   `json:"capacity"`
			LeakNum    *int   `json:"leak_num"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if doc.V != 1 {
		t.Fatalf("v = %d", doc.V)
	}
	if len(doc.Hosts) != 3 {
		t.Fatalf("hosts = %+v", doc.Hosts)
	}

	byHost := map[string]struct {
		mode     string
		capacity *int
	}{}
	for _, host := range doc.Hosts {
		byHost[host.PolicyHost] = struct {
			mode     string
			capacity *int
		}{host.Mode, host.Capacity}
	}
	if _, ok := byHost["pickem.example"]; ok {
		t.Fatal("missing host was invented")
	}
	if byHost["doublefloor.me"].mode != "enforce" || byHost["doublefloor.me"].capacity != nil {
		t.Fatalf("doublefloor = %+v", byHost["doublefloor.me"])
	}
	if byHost["df.domostack.me"].mode != "shadow" || byHost["df.domostack.me"].capacity == nil || *byHost["df.domostack.me"].capacity != 12 {
		t.Fatalf("df = %+v", byHost["df.domostack.me"])
	}
	if byHost["df.domostack.me"].mode == "shadow" && byHost["doublefloor.me"].mode != "enforce" {
		t.Fatal("hosts were aliased")
	}
	if byHost["example.com"].mode != "block" {
		t.Fatalf("unknown mode was rewritten: %+v", byHost["example.com"])
	}
	if byHost["example.com"].capacity != nil {
		t.Fatal("unknown-mode host gained a default override")
	}
}

func TestBehavioralPolicyEmptyHosts(t *testing.T) {
	handlers, _, _ := setupTestHandlersDB(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/behavioral-policy", nil)
	w := httptest.NewRecorder()
	handlers.HandleBehavioralPolicy(w, req)
	if !strings.Contains(w.Body.String(), `"hosts":[]`) && !strings.Contains(w.Body.String(), `"hosts": []`) {
		t.Fatalf("empty hosts: %s", w.Body.String())
	}
}

func TestBehavioralPolicyRouteIsGetOnly(t *testing.T) {
	handlers, dbStore, _ := setupTestHandlersDB(t)
	logger := zerolog.Nop()
	server := NewServer(
		"127.0.0.1:0",
		handlers.engine,
		handlers.cache,
		dbStore,
		logger,
		"",
		"",
		"",
		"",
		telemetry.NoopPublisher{},
		nil,
		config.TelemetryAPIConfig{},
		nil,
		WriteGuard{},
	)

	get := httptest.NewRequest(http.MethodGet, "/api/v1/behavioral-policy", nil)
	getW := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(getW, get)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET status %d", getW.Code)
	}

	post := httptest.NewRequest(http.MethodPost, "/api/v1/behavioral-policy", bytes.NewReader([]byte(`{"mode":"enforce"}`)))
	postW := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(postW, post)
	if postW.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d body %s", postW.Code, postW.Body.String())
	}
}

func TestUpdatePolicyRejectsUnknownMode(t *testing.T) {
	handlers, dbStore := setupTestHandlers(t)
	id := insertTestPolicy(t, dbStore, "example.com")

	body := []byte(`{"behavioral_mode":"block"}`)
	req := withPolicyID(httptest.NewRequest(http.MethodPatch, "/api/v1/policies/1", bytes.NewReader(body)), id)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handlers.HandleUpdatePolicy(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	stored, err := dbStore.GetByID(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.BehavioralMode != "shadow" {
		t.Fatalf("mode changed to %q", stored.BehavioralMode)
	}
}

func TestManagedPolicyModeUpdate(t *testing.T) {
	handlers, _, dbPath := setupTestHandlersDB(t)
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer rawDB.Close()
	res, err := rawDB.Exec(`INSERT INTO host_policies (host, killswitch_required, gatekeeper_required, notes, created_at, updated_at, managed, managed_pack) VALUES ('pack.example', 1, 0, 'pack notes', 't', 't', 1, 'edge')`)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	id, _ := res.LastInsertId()
	handlers.cache.Invalidate()

	modeBody := []byte(`{"behavioral_mode":"enforce"}`)
	req := withPolicyID(httptest.NewRequest(http.MethodPatch, "/api/v1/policies/1", bytes.NewReader(modeBody)), id)
	w := httptest.NewRecorder()
	handlers.HandleUpdatePolicy(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("mode status %d body %s", w.Code, w.Body.String())
	}

	packBody := []byte(`{"host":"pack.example","killswitch_required":false,"behavioral_mode":"disabled"}`)
	req = withPolicyID(httptest.NewRequest(http.MethodPatch, "/api/v1/policies/1", bytes.NewReader(packBody)), id)
	w = httptest.NewRecorder()
	handlers.HandleUpdatePolicy(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("pack edit status %d", w.Code)
	}

	stored, err := handlers.store.GetByID(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.BehavioralMode != "enforce" || !stored.KillswitchRequired {
		t.Fatalf("stored mode=%s killswitch=%v", stored.BehavioralMode, stored.KillswitchRequired)
	}
}
