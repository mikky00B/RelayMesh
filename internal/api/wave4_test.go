package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

type stubProbeAdapter struct {
	id        string
	available bool
	details   string
}

func (s stubProbeAdapter) Manifest() adapter.Manifest {
	return adapter.Manifest{
		ID:               s.id,
		AdapterName:      s.id,
		DisplayName:      s.id,
		Version:          "0.1.0",
		WakeMode:         adapter.WakePushCLI,
		DefaultTrustTier: core.TrustT1Sandboxed,
	}
}
func (s stubProbeAdapter) Probe(context.Context) (adapter.ProbeResult, error) {
	return adapter.ProbeResult{AdapterID: s.id, Available: s.available, Details: s.details}, nil
}
func (s stubProbeAdapter) Register(context.Context, map[string]any) (adapter.Manifest, error) {
	return s.Manifest(), nil
}
func (s stubProbeAdapter) CanWakeAutonomously() bool { return true }
func (s stubProbeAdapter) Wake(context.Context, adapter.WakePayload) (adapter.WakeAck, error) {
	return adapter.WakeAck{Accepted: false}, nil
}
func (s stubProbeAdapter) Cancel(context.Context, string) error { return nil }
func (s stubProbeAdapter) Teardown(context.Context) error       { return nil }

func TestWave4LocalProbesAndWorkspaceExport(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "wave4.db"), "wave4")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := adapter.NewRegistry()
	if err := reg.Add(stubProbeAdapter{id: "stub-cli", available: true, details: "found in PATH"}); err != nil {
		t.Fatal(err)
	}

	// Local mode returns probe_results and allows export.
	localMux := http.NewServeMux()
	NewWithConfig(store, reg, Config{Mode: "local", DemoWorkspace: "demo"}).Mount(localMux)

	_, err = store.UpsertWorkspaceAgent(ctx, sqlite.WorkspaceAgent{
		WorkspaceID: "ws_exp",
		AgentID:     "worker-1",
		DisplayName: "Worker 1",
		Driver:      "stub-cli",
		WakeMode:    string(adapter.WakePushCLI),
		TrustTier:   string(core.TrustT1Sandboxed),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PinDecision(ctx, "ws_exp", "architecture", "Ship v0.1.0", "First tagged release", "", "human:ui"); err != nil {
		t.Fatal(err)
	}

	agentsRR := httptest.NewRecorder()
	localMux.ServeHTTP(agentsRR, httptest.NewRequest(http.MethodGet, "/api/v1/agents?workspace=ws_exp", nil))
	if agentsRR.Code != http.StatusOK {
		t.Fatalf("local agents expected 200, got %d: %s", agentsRR.Code, agentsRR.Body.String())
	}
	var agentsPayload struct {
		ProbeResults []adapter.ProbeResult `json:"probe_results"`
	}
	if err := json.Unmarshal(agentsRR.Body.Bytes(), &agentsPayload); err != nil {
		t.Fatal(err)
	}
	if len(agentsPayload.ProbeResults) != 1 || agentsPayload.ProbeResults[0].AdapterID != "stub-cli" || !agentsPayload.ProbeResults[0].Available {
		t.Fatalf("expected probe_results with stub-cli available, got %+v", agentsPayload.ProbeResults)
	}

	expRR := httptest.NewRecorder()
	localMux.ServeHTTP(expRR, httptest.NewRequest(http.MethodGet, "/api/v1/export?workspace=ws_exp", nil))
	if expRR.Code != http.StatusOK {
		t.Fatalf("local export expected 200, got %d: %s", expRR.Code, expRR.Body.String())
	}
	if disp := expRR.Header().Get("Content-Disposition"); !strings.Contains(disp, `relaymesh-ws_exp.json`) {
		t.Fatalf("unexpected Content-Disposition: %q", disp)
	}
	var exported struct {
		WorkspaceID string `json:"workspace_id"`
		ExportedAt  string `json:"exported_at"`
		Agents      []any  `json:"agents"`
		Decisions   []any  `json:"decisions"`
		Events      []any  `json:"events"`
	}
	if err := json.Unmarshal(expRR.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if exported.WorkspaceID != "ws_exp" || exported.ExportedAt == "" || len(exported.Agents) != 1 || len(exported.Decisions) != 1 || len(exported.Events) == 0 {
		t.Fatalf("unexpected export payload: %+v", exported)
	}

	// Cloud mode omits probes and enforces auth on export.
	owner, ws, err := store.UpsertUserAndEnsureWorkspace(ctx, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	outsider, _, err := store.UpsertUserAndEnsureWorkspace(ctx, "outsider@example.com", "")
	if err != nil {
		t.Fatal(err)
	}

	cloudHandler := NewWithConfig(store, reg, Config{
		AuthPassword:  "test-admin-password",
		AuthSecret:    []byte("wave4-test-secret-key-32-bytes!!"),
		Mode:          "cloud",
		DemoWorkspace: "demo",
	})
	cloudMux := http.NewServeMux()
	cloudHandler.Mount(cloudMux)

	cookieFor := func(p sessionPrincipal) *http.Cookie {
		rr := httptest.NewRecorder()
		cloudHandler.setSessionCookie(rr, httptest.NewRequest(http.MethodGet, "/", nil), p)
		return rr.Result().Cookies()[0]
	}
	ownerCookie := cookieFor(sessionPrincipal{UserID: owner.UserID, User: owner.DisplayName, Email: owner.Email, Role: "member"})
	outsiderCookie := cookieFor(sessionPrincipal{UserID: outsider.UserID, User: outsider.DisplayName, Email: outsider.Email, Role: "member"})

	// Unauthenticated export blocked (403).
	unauthRR := httptest.NewRecorder()
	cloudMux.ServeHTTP(unauthRR, httptest.NewRequest(http.MethodGet, "/api/v1/export?workspace="+ws.WorkspaceID, nil))
	if unauthRR.Code != http.StatusForbidden && unauthRR.Code != http.StatusUnauthorized {
		t.Fatalf("unauth export expected 401/403, got %d", unauthRR.Code)
	}

	// Outsider export blocked (403).
	outReq := httptest.NewRequest(http.MethodGet, "/api/v1/export?workspace="+ws.WorkspaceID, nil)
	outReq.AddCookie(outsiderCookie)
	outRR := httptest.NewRecorder()
	cloudMux.ServeHTTP(outRR, outReq)
	if outRR.Code != http.StatusForbidden {
		t.Fatalf("outsider export expected 403, got %d: %s", outRR.Code, outRR.Body.String())
	}

	// Owner cloud agents returns empty probe_results; owner export succeeds.
	ownAgentsReq := httptest.NewRequest(http.MethodGet, "/api/v1/agents?workspace="+ws.WorkspaceID, nil)
	ownAgentsReq.AddCookie(ownerCookie)
	ownAgentsRR := httptest.NewRecorder()
	cloudMux.ServeHTTP(ownAgentsRR, ownAgentsReq)
	if ownAgentsRR.Code != http.StatusOK {
		t.Fatalf("owner cloud agents expected 200, got %d", ownAgentsRR.Code)
	}
	var cloudAgents struct {
		ProbeResults []adapter.ProbeResult `json:"probe_results"`
	}
	if err := json.Unmarshal(ownAgentsRR.Body.Bytes(), &cloudAgents); err != nil {
		t.Fatal(err)
	}
	if len(cloudAgents.ProbeResults) != 0 {
		t.Fatalf("expected empty probe_results in cloud mode, got %+v", cloudAgents.ProbeResults)
	}

	ownExpReq := httptest.NewRequest(http.MethodGet, "/api/v1/export?workspace="+ws.WorkspaceID, nil)
	ownExpReq.AddCookie(ownerCookie)
	ownExpRR := httptest.NewRecorder()
	cloudMux.ServeHTTP(ownExpRR, ownExpReq)
	if ownExpRR.Code != http.StatusOK {
		t.Fatalf("owner export expected 200, got %d: %s", ownExpRR.Code, ownExpRR.Body.String())
	}
}
