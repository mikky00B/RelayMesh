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
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestWave2ThreadComposerDecisionsAndDaemonPresence(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "wave2.db"), "wave2")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	NewWithConfig(store, adapters.DefaultRegistry(), Config{
		Mode: "local",
		LookupDaemons: func(ws string) []DaemonPresenceInfo {
			if ws == "ws_ops" {
				return []DaemonPresenceInfo{{DeviceID: "workstation-1", Workspaces: []string{"ws_ops"}, Online: true}}
			}
			return nil
		},
	}).Mount(mux)

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var r *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		} else {
			r = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// Create a task so we can post thread messages + pin decision.
	createRes := doJSON(http.MethodPost, "/api/v1/tasks", map[string]any{
		"workspace_id": "ws_ops",
		"title":        "Launch checklist",
		"goal":         "Verify end-to-end checks",
	})
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create task failed: %d %s", createRes.Code, createRes.Body.String())
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(createRes.Body.Bytes(), &created)

	// Post thread message with pin_decision=true.
	msgRes := doJSON(http.MethodPost, "/api/v1/tasks/"+created.TaskID+"/messages", map[string]any{
		"workspace_id":   "ws_ops",
		"body":           "Ship behind feature flag first",
		"pin_decision":   true,
		"decision_scope": "task",
		"rationale":      "Safe staged rollout",
	})
	if msgRes.Code != http.StatusCreated {
		t.Fatalf("post message failed: %d %s", msgRes.Code, msgRes.Body.String())
	}

	// Confirm message and pinned decision persisted.
	msgs, err := store.ListTaskMessages(ctx, "ws_ops", created.TaskID)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "Ship behind feature flag first" {
		t.Fatalf("unexpected messages: %+v err=%v", msgs, err)
	}

	// Pin an explicit workspace decision and verify overview includes both decisions + daemons.
	pinRes := doJSON(http.MethodPost, "/api/v1/decisions", map[string]any{
		"workspace_id": "ws_ops",
		"scope":        "architecture",
		"statement":    "Use PostgreSQL as primary ledger",
		"rationale":    "Strong durability",
	})
	if pinRes.Code != http.StatusCreated {
		t.Fatalf("pin decision failed: %d %s", pinRes.Code, pinRes.Body.String())
	}
	var pinned sqlite.DecisionSummary
	_ = json.Unmarshal(pinRes.Body.Bytes(), &pinned)

	ovRes := doJSON(http.MethodGet, "/api/v1/overview?workspace=ws_ops", nil)
	if ovRes.Code != http.StatusOK {
		t.Fatalf("overview failed: %d %s", ovRes.Code, ovRes.Body.String())
	}
	var ov struct {
		Decisions []sqlite.DecisionSummary `json:"decisions"`
		Daemons   []DaemonPresenceInfo     `json:"daemons"`
	}
	if err := json.Unmarshal(ovRes.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Decisions) != 2 {
		t.Fatalf("expected 2 pinned decisions, got %+v", ov.Decisions)
	}
	if len(ov.Daemons) != 1 || ov.Daemons[0].DeviceID != "workstation-1" {
		t.Fatalf("expected workstation-1 daemon presence, got %+v", ov.Daemons)
	}

	// Unpin decision and verify removal.
	unpinRes := doJSON(http.MethodDelete, "/api/v1/decisions/"+pinned.DecisionID+"?workspace=ws_ops", nil)
	if unpinRes.Code != http.StatusOK {
		t.Fatalf("unpin decision failed: %d %s", unpinRes.Code, unpinRes.Body.String())
	}
	remaining, err := store.ListDecisions(ctx, "ws_ops")
	if err != nil || len(remaining) != 1 {
		t.Fatalf("expected 1 remaining decision after unpin, got %+v err=%v", remaining, err)
	}
}
