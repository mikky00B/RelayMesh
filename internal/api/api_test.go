package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestMissionControlRESTWorkflow(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "api.db"), "api-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	New(store, adapters.DefaultRegistry()).Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Create task
	res, err := http.Post(srv.URL+"/api/v1/tasks", "application/json", bytes.NewBufferString(`{"title":"Build UI","goal":"Ship DAG view","preferred_agent":"codex"}`))
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("create task failed: status=%d err=%v", res.StatusCode, err)
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()

	// Fork debate branches
	forkRes, err := http.Post(srv.URL+"/api/v1/tasks/"+created.TaskID+"/fork", "application/json", bytes.NewBufferString(`{"mode":"debate","agents":["codex","zcode"]}`))
	if err != nil || forkRes.StatusCode != http.StatusCreated {
		t.Fatalf("fork failed: status=%d err=%v", forkRes.StatusCode, err)
	}
	forkRes.Body.Close()

	// Escalate and resolve gate
	gateID, err := store.EscalateGate(context.Background(), sqlite.EscalateGateParams{
		WorkspaceID: "default", TaskID: created.TaskID, AgentID: "codex", Summary: "Need approval",
	})
	if err != nil {
		t.Fatal(err)
	}
	resGate, err := http.Post(srv.URL+"/api/v1/gates/"+gateID+"/resolve", "application/json", bytes.NewBufferString(`{"decision":"approve","note":"ok"}`))
	if err != nil || resGate.StatusCode != http.StatusOK {
		t.Fatalf("resolve gate failed: status=%d err=%v", resGate.StatusCode, err)
	}
	resGate.Body.Close()

	// Overview includes all 3 tasks (1 source + 2 debate forks) and resolved gate
	ovRes, err := http.Get(srv.URL + "/api/v1/overview")
	if err != nil || ovRes.StatusCode != http.StatusOK {
		t.Fatalf("overview failed: status=%d err=%v", ovRes.StatusCode, err)
	}
	var ov struct {
		Tasks         []core.TaskSummary `json:"tasks"`
		ResolvedGates []core.GateSummary `json:"resolved_gates"`
	}
	_ = json.NewDecoder(ovRes.Body).Decode(&ov)
	ovRes.Body.Close()
	if len(ov.Tasks) != 3 || len(ov.ResolvedGates) != 1 {
		t.Fatalf("unexpected overview: tasks=%d resolved_gates=%d", len(ov.Tasks), len(ov.ResolvedGates))
	}
}
