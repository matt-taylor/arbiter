package arbiter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/domostack/arbiter/internal/downstream"
	"github.com/domostack/arbiter/internal/policycache"
	"github.com/domostack/arbiter/internal/store"
)

// mockCache is a store.Store plus the real policy cache. NewEngine requires
// *policycache.Cache, so the tests put rows in policies and read them through cache.
type mockCache struct {
	policies map[string]*store.HostPolicy
	cache    *policycache.Cache
}

func (m *mockCache) GetByHost(host string) (*store.HostPolicy, error) {
	return m.policies[host], nil
}

func (m *mockCache) GetByID(id int64) (*store.HostPolicy, error) {
	for _, p := range m.policies {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, nil
}

func (m *mockCache) List() ([]*store.HostPolicy, error) {
	policies := make([]*store.HostPolicy, 0, len(m.policies))
	for _, p := range m.policies {
		policies = append(policies, p)
	}
	return policies, nil
}

func (m *mockCache) Create(policy *store.HostPolicy) (*store.HostPolicy, error) {
	m.policies[policy.Host] = policy
	return policy, nil
}

func (m *mockCache) Update(id int64, policy *store.HostPolicy) (*store.HostPolicy, error) {
	for host, p := range m.policies {
		if p.ID == id {
			delete(m.policies, host)
			m.policies[policy.Host] = policy
			return policy, nil
		}
	}
	return nil, nil
}

func (m *mockCache) Delete(id int64) error {
	for host, p := range m.policies {
		if p.ID == id {
			delete(m.policies, host)
			return nil
		}
	}
	return nil
}

func (m *mockCache) GetManagedByPack(packName string) ([]*store.HostPolicy, error) {
	var out []*store.HostPolicy
	for _, p := range m.policies {
		if p.Managed && p.ManagedPack != nil && *p.ManagedPack == packName {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *mockCache) Close() error { return nil }

func newMockCache() *mockCache {
	m := &mockCache{
		policies: make(map[string]*store.HostPolicy),
	}
	m.cache = policycache.NewCache(m, time.Hour)
	return m
}

func TestEngine_Check_NoPolicy(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "killswitch.example.com", "gatekeeper.example.com")

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
		"X-Request-Id":      "test-request-id",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}
	if decision.Source != "none" {
		t.Errorf("expected source 'none', got '%s'", decision.Source)
	}
	if decision.TraceID != "test-request-id" {
		t.Errorf("expected trace ID 'test-request-id', got '%s'", decision.TraceID)
	}
}

func TestEngine_Check_MissingHeaders(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	headers := map[string]string{
		"X-Original-Host": "example.com",
		// Missing X-Original-URI and X-Original-Method
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", decision.Status)
	}
	if decision.Decision != "error" {
		t.Errorf("expected decision 'error', got '%s'", decision.Decision)
	}
	if decision.Reason != "missing required header" {
		t.Errorf("expected reason 'missing required header', got '%s'", decision.Reason)
	}
}

func TestEngine_Check_MissingHostHeaders(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	headers := map[string]string{
		// Missing both X-Original-Host and X-Policy-Host
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", decision.Status)
	}
	if decision.Decision != "error" {
		t.Errorf("expected decision 'error', got '%s'", decision.Decision)
	}
	if decision.Reason != "missing required header" {
		t.Errorf("expected reason 'missing required header', got '%s'", decision.Reason)
	}
	// Should report both headers as missing
	if len(decision.MissingHeaders) < 2 {
		t.Errorf("expected at least 2 missing headers, got %d", len(decision.MissingHeaders))
	}
}

func TestEngine_Check_ForcedConstraints(t *testing.T) {
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	// Killswitch is forced off for its own public host. Point it at a closed port
	// so a call would fail. Gatekeeper stays required and must answer.
	client := downstream.NewClient("http://127.0.0.1:1", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "killswitch.example.com", "gatekeeper.example.com")

	// Create a policy that requires both checks
	policy := &store.HostPolicy{
		Host:               "killswitch.example.com",
		KillswitchRequired: true,
		GatekeeperRequired: true,
	}
	cache.policies["killswitch.example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "killswitch.example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Source != "forced" {
		t.Errorf("expected source 'forced', got '%s'", decision.Source)
	}
	// Killswitch should be forced to false, so it shouldn't be called
	// Since both are forced off, should allow
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
}

func TestEngine_Check_KillswitchOnly_Allow(t *testing.T) {
	// Create mock Killswitch server
	ksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ksServer.Close()

	cache := newMockCache()
	client := downstream.NewClient(ksServer.URL, "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: true,
		GatekeeperRequired: false,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}
}

func TestEngine_Check_KillswitchOnly_Block(t *testing.T) {
	// Create mock Killswitch server that blocks
	ksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Killswitch-Rule", "test-rule")
		w.Header().Set("X-Killswitch-Reason", "Blocked by rule")
		w.Header().Set("X-Killswitch-Response-Type", "block")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ksServer.Close()

	cache := newMockCache()
	client := downstream.NewClient(ksServer.URL, "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: true,
		GatekeeperRequired: false,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusServiceUnavailable {
		t.Errorf("expected status 503, got %d", decision.Status)
	}
	if decision.Decision != "killswitch" {
		t.Errorf("expected decision 'killswitch', got '%s'", decision.Decision)
	}
	if decision.KillswitchHeaders["X-Killswitch-Rule"] != "test-rule" {
		t.Error("expected killswitch rule header")
	}
}

func TestEngine_Check_GatekeeperOnly_Unauth(t *testing.T) {
	// Create mock Gatekeeper server
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", decision.Status)
	}
	if decision.Decision != "unauth" {
		t.Errorf("expected decision 'unauth', got '%s'", decision.Decision)
	}
}

func TestEngine_Check_GatekeeperOnly_Forbid(t *testing.T) {
	// Create mock Gatekeeper server
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusForbidden {
		t.Errorf("expected status 403, got %d", decision.Status)
	}
	if decision.Decision != "forbid" {
		t.Errorf("expected decision 'forbid', got '%s'", decision.Decision)
	}
}

func TestEngine_Check_GatekeeperOnly_Allow(t *testing.T) {
	// Create mock Gatekeeper server
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Identity-Type", "user")
		w.Header().Set("X-Identity-Id", "123")
		w.Header().Set("X-Identity-User-Id", "123")
		w.Header().Set("X-Identity-Email", "user@example.com")
		w.Header().Set("X-Identity-Groups", "admin,users")
		w.Header().Set("X-Identity-Scopes", "system:admin")
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}
	if decision.IdentityHeaders["X-Identity-Type"] != "user" {
		t.Error("expected identity type header")
	}
	if decision.IdentityHeaders["X-Identity-Id"] != "123" {
		t.Error("expected identity ID header")
	}
	if decision.IdentityHeaders["X-Identity-User-Id"] != "123" {
		t.Error("expected identity user ID header")
	}
	if decision.IdentityHeaders["X-Identity-Email"] != "user@example.com" {
		t.Error("expected identity email header")
	}
	if decision.IdentityHeaders["X-Identity-Groups"] != "admin,users" {
		t.Error("expected identity groups header")
	}
	if decision.IdentityHeaders["X-Identity-Scopes"] != "system:admin" {
		t.Error("expected identity scopes header")
	}
}

func TestEngine_Check_GatekeeperOnly_ServiceIdentity(t *testing.T) {
	var receivedAuth string
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("X-Identity-Type", "service")
		w.Header().Set("X-Identity-Id", "service:echo")
		w.Header().Set("X-Identity-Scopes", "echo:read")
		w.Header().Set("X-Identity-Service-Id", "service:echo")
		w.Header().Set("X-Identity-Node-Id", "node-echo")
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
		"Authorization":     "Bearer test-token",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if receivedAuth != "Bearer test-token" {
		t.Errorf("expected Authorization forwarded, got %q", receivedAuth)
	}
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.IdentityHeaders["X-Identity-Type"] != "service" {
		t.Error("expected service identity type")
	}
	if decision.IdentityHeaders["X-Identity-Id"] != "service:echo" {
		t.Error("expected service identity ID")
	}
	if decision.IdentityHeaders["X-Identity-Service-Id"] != "service:echo" {
		t.Error("expected service ID header")
	}
	if decision.IdentityHeaders["X-Identity-User-Id"] != "" {
		t.Error("expected no user headers for service identity")
	}
}

func TestEngine_Check_GatekeeperOnly_ForwardsOriginalContentType(t *testing.T) {
	var receivedContentType string
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("X-Original-Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":         "example.com",
		"X-Original-Uri":          "/api/v1/service_tokens",
		"X-Original-Method":       "POST",
		"X-Original-Content-Type": "application/json; charset=utf-8",
		"Authorization":           "Bearer bootstrap-token",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if receivedContentType != "application/json; charset=utf-8" {
		t.Errorf("expected X-Original-Content-Type forwarded, got %q", receivedContentType)
	}
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
}

func TestEngine_Check_BothChecks(t *testing.T) {
	// Create mock servers
	ksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ksServer.Close()

	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Identity-User-Id", "123")
		w.Header().Set("X-Identity-Email", "user@example.com")
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient(ksServer.URL, gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: true,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}
	if len(decision.IdentityHeaders) == 0 {
		t.Error("expected identity headers")
	}
}

func TestEngine_Check_KillswitchBlock_NoGatekeeperCall(t *testing.T) {
	// Create mock Killswitch server that blocks
	ksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ksServer.Close()

	// Gatekeeper should not be called
	gkCalled := false
	gkServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gkCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer gkServer.Close()

	cache := newMockCache()
	client := downstream.NewClient(ksServer.URL, gkServer.URL, time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: true,
		GatekeeperRequired: true,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.Status != http.StatusServiceUnavailable {
		t.Errorf("expected status 503, got %d", decision.Status)
	}
	if gkCalled {
		t.Error("gatekeeper should not be called when killswitch blocks")
	}
}

func TestEngine_Check_TraceID_Generation(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	headers := map[string]string{
		"X-Original-Host":   "example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
		// No X-Request-Id
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if decision.TraceID == "" {
		t.Error("expected trace ID to be generated")
	}
	if len(decision.TraceID) < 10 {
		t.Error("expected trace ID to be a reasonable length")
	}
}

func TestEngine_Check_PolicyHost(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	// Create policy for policy-host.com
	policy := &store.HostPolicy{
		Host:               "policy-host.com",
		KillswitchRequired: false,
		GatekeeperRequired: false,
	}
	cache.policies["policy-host.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "original-host.com",
		"X-Policy-Host":     "policy-host.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should use policy-host.com for lookup, not original-host.com
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}
}

func TestEngine_Check_PolicyHost_NormalizeWWW(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	// Create policy for example.com (without www.)
	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: false,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "original-host.com",
		"X-Policy-Host":     "www.example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should normalize www.example.com to example.com and find the policy
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}

	// Verify www. was stripped from X-Policy-Host in headers
	if headers["X-Policy-Host"] != "example.com" {
		t.Errorf("expected X-Policy-Host to be normalized to 'example.com', got '%s'", headers["X-Policy-Host"])
	}
}

func TestEngine_Check_PolicyHost_NormalizeWWW_CaseInsensitive(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	// Create policy for example.com (without www.)
	policy := &store.HostPolicy{
		Host:               "example.com",
		KillswitchRequired: false,
		GatekeeperRequired: false,
	}
	cache.policies["example.com"] = policy

	headers := map[string]string{
		"X-Original-Host":   "original-host.com",
		"X-Policy-Host":     "WWW.example.com",
		"X-Original-Uri":    "/path",
		"X-Original-Method": "GET",
	}

	decision, err := engine.Check(context.Background(), headers)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should normalize WWW.example.com to example.com (case-insensitive)
	if decision.Status != http.StatusOK {
		t.Errorf("expected status 200, got %d", decision.Status)
	}
	if decision.Decision != "allow" {
		t.Errorf("expected decision 'allow', got '%s'", decision.Decision)
	}

	// Verify www. was stripped (preserving case of rest)
	if headers["X-Policy-Host"] != "example.com" {
		t.Errorf("expected X-Policy-Host to be normalized to 'example.com', got '%s'", headers["X-Policy-Host"])
	}
}

func TestBuildKillswitchHeaders_ForwardsCfIPCountry(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	h := engine.buildKillswitchHeaders(map[string]string{
		"X-Original-Host":   "ex.com",
		"X-Original-Uri":    "/",
		"X-Original-Method": "GET",
		"Cf-Ipcountry":      "US",
	}, "trace-1")
	if got := h["CF-IPCountry"]; got != "US" {
		t.Errorf("CF-IPCountry: want US, got %q", got)
	}
}

func TestBuildKillswitchHeaders_OmitsEmptyCfIPCountry(t *testing.T) {
	cache := newMockCache()
	client := downstream.NewClient("http://localhost:9090", "http://localhost:3000", time.Second, time.Second)
	engine := NewEngine(cache.cache, client, "", "")

	h := engine.buildKillswitchHeaders(map[string]string{
		"X-Original-Host":   "ex.com",
		"X-Original-Uri":    "/",
		"X-Original-Method": "GET",
	}, "trace-2")
	if _, ok := h["CF-IPCountry"]; ok {
		t.Errorf("expected CF-IPCountry omitted, got %q", h["CF-IPCountry"])
	}
}
