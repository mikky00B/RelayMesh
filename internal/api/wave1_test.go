package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/notify"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestWave1RoutingValidationAndTaskActions(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "wave1.db"), "wave1")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Seed two seats in ws_team.
	if _, err := store.UpsertWorkspaceAgent(ctx, sqlite.WorkspaceAgent{
		WorkspaceID: "ws_team",
		AgentID:     "planner",
		DisplayName: "Planner Seat",
		Driver:      "mcp-generic",
		WakeMode:    "pull_mcp_only",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertWorkspaceAgent(ctx, sqlite.WorkspaceAgent{
		WorkspaceID: "ws_team",
		AgentID:     "remote-worker",
		DisplayName: "Remote Worker",
		Driver:      "custom-webhook",
		WakeMode:    "push_webhook",
		WebhookURL:  "https://example.invalid/wake",
	}); err != nil {
		t.Fatal(err)
	}

	var nudged []string
	mux := http.NewServeMux()
	NewWithConfig(store, adapters.DefaultRegistry(), Config{
		Mode: "local",
		OnNudge: func(wsID, taskID string) {
			nudged = append(nudged, wsID+":"+taskID)
		},
	}).Mount(mux)

	postJSON := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// 1. Creating a task targeting a non-existent seat must fail loudly.
	bad := postJSON("/api/v1/tasks", map[string]any{
		"workspace_id":    "ws_team",
		"title":           "Bad route",
		"goal":            "Should be rejected",
		"preferred_agent": "missing-seat",
	})
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "no seat") {
		t.Fatalf("expected 400 fail-loud seat error, got %d: %s", bad.Code, bad.Body.String())
	}

	// 2. Creating a task targeting a configured seat succeeds.
	okRes := postJSON("/api/v1/tasks", map[string]any{
		"workspace_id":    "ws_team",
		"title":           "Good route",
		"goal":            "Execute via configured seat",
		"preferred_agent": "planner",
	})
	if okRes.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", okRes.Code, okRes.Body.String())
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(okRes.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// 3. Reassign to remote-worker succeeds and updates seat.
	reassignRes := postJSON("/api/v1/tasks/"+created.TaskID+"/reassign", map[string]any{
		"workspace_id": "ws_team",
		"agent_id":     "remote-worker",
		"reason":       "move to push webhook seat",
	})
	if reassignRes.Code != http.StatusOK {
		t.Fatalf("expected reassign 200, got %d: %s", reassignRes.Code, reassignRes.Body.String())
	}
	task, err := store.GetTask(ctx, "ws_team", created.TaskID)
	if err != nil || task.AssignedAgent != "remote-worker" {
		t.Fatalf("expected assigned_agent=remote-worker, got %q err=%v", task.AssignedAgent, err)
	}

	// 4. Nudge triggers OnNudge and keeps task queued.
	nudgeRes := postJSON("/api/v1/tasks/"+created.TaskID+"/nudge", map[string]any{
		"workspace_id": "ws_team",
		"reason":       "ping seat",
	})
	if nudgeRes.Code != http.StatusOK || len(nudged) < 2 {
		t.Fatalf("expected nudge 200 & OnNudge call, got %d nudged=%v body=%s", nudgeRes.Code, nudged, nudgeRes.Body.String())
	}

	// 5. Cancel transitions task to cancelled.
	cancelRes := postJSON("/api/v1/tasks/"+created.TaskID+"/cancel", map[string]any{
		"workspace_id": "ws_team",
		"reason":       "no longer needed",
	})
	if cancelRes.Code != http.StatusOK {
		t.Fatalf("expected cancel 200, got %d: %s", cancelRes.Code, cancelRes.Body.String())
	}
	task, err = store.GetTask(ctx, "ws_team", created.TaskID)
	if err != nil || task.State != core.TaskStateCancelled {
		t.Fatalf("expected state=cancelled, got %q err=%v", task.State, err)
	}

	// 6. Persistent BriefQueue survives across instances backed by the same SQLite store.
	q1 := notify.NewPersistentBriefQueue(store)
	qb, _, err := q1.Enqueue(ctx, "ws_team", created.TaskID, "planner", "# Brief")
	if err != nil {
		t.Fatal(err)
	}
	q2 := notify.NewPersistentBriefQueue(store)
	pending := q2.ListPending("planner")
	if len(pending) != 1 || pending[0].BriefID != qb.BriefID {
		t.Fatalf("expected persisted brief %s, got %+v", qb.BriefID, pending)
	}
	if err := q2.Ack(qb.BriefID); err != nil {
		t.Fatal(err)
	}
	if len(q1.ListPending("planner")) != 0 {
		t.Fatal("expected acked brief to be hidden")
	}

	// 7. OAuth grants list & revoke work cleanly.
	if err := store.SaveOAuthClient(ctx, core.OAuthClientRecord{
		ClientID:     "rmc_test",
		ClientName:   "Test Web Client",
		RedirectURIs: []string{"https://example.invalid/cb"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveOAuthToken(ctx, core.OAuthTokenRecord{
		TokenHash:   "hash_access_1",
		Kind:        "access",
		ClientID:    "rmc_test",
		UserID:      "usr_1",
		WorkspaceID: "ws_team",
		Resource:    "https://example.invalid/mcp",
		Scopes:      []string{"mcp:tools"},
		ExpiresAt:   time.Now().Add(24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	grants, err := store.ListUserOAuthGrants(ctx, "usr_1")
	if err != nil || len(grants) != 1 || grants[0].ClientName != "Test Web Client" || grants[0].WorkspaceID != "ws_team" || grants[0].Expired {
		t.Fatalf("unexpected oauth grants: %+v err=%v", grants, err)
	}
	if err := store.RevokeUserOAuthGrant(ctx, "usr_1", "rmc_test"); err != nil {
		t.Fatal(err)
	}
	grants, err = store.ListUserOAuthGrants(ctx, "usr_1")
	if err != nil || len(grants) != 0 {
		t.Fatalf("expected 0 grants after revoke, got %+v err=%v", grants, err)
	}
}
