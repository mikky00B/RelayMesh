package sqlite

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"path/filepath"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/core"
)

func TestWorkspaceAgentsDevicesTokensAndHook(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "agents.db"), "agents-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Hook fires on normal Append/CreateTask, not on AppendMirror
	var hooked []string
	store.SetAfterAppendHook(func(_ context.Context, env core.EventEnvelope) {
		hooked = append(hooked, env.EventID)
	})
	env1, _, err := store.CreateTask(ctx, CreateTaskParams{
		WorkspaceID: "ws_1",
		Title:       "Hook test",
		Contract:    core.HandoffContract{Goal: "Check hook"},
		Actor:       core.Actor{Kind: core.ActorHuman, ID: "human", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 1 || hooked[0] != env1.EventID {
		t.Fatalf("expected hook to fire once for %s, got %+v", env1.EventID, hooked)
	}
	if _, err := store.AppendMirror(ctx, core.EventEnvelope{
		WorkspaceID:    "ws_1",
		IdempotencyKey: "mirror-1",
		Actor:          core.Actor{Kind: core.ActorSystem, ID: "sync", TrustTier: core.TrustT1Sandboxed},
		Type:           core.EventMessagePosted,
		Payload:        []byte(`{"message_id":"m1","thread_id":"t1","body":"mirrored"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(hooked) != 1 {
		t.Fatalf("expected AppendMirror NOT to fire hook, got %d", len(hooked))
	}

	// Workspace agent CRUD
	agent, err := store.UpsertWorkspaceAgent(ctx, WorkspaceAgent{
		WorkspaceID:  "ws_1",
		AgentID:      "codex",
		DisplayName:  "OpenAI Codex",
		Driver:       "codex",
		WakeMode:     "push_cli",
		TrustTier:    string(core.TrustT1Sandboxed),
		RolePrompt:   "Implement backend features and run tests",
		Capabilities: []string{"code_edit", "run_tests"},
	})
	if err != nil {
		t.Fatalf("UpsertWorkspaceAgent: %v", err)
	}
	if agent.AgentID != "codex" {
		t.Fatalf("unexpected agent: %+v", agent)
	}
	agents, err := store.ListWorkspaceAgents(ctx, "ws_1")
	if err != nil || len(agents) != 1 {
		t.Fatalf("expected 1 agent, got %d err=%v", len(agents), err)
	}
	if err := store.DeleteWorkspaceAgent(ctx, "ws_1", "codex"); err != nil {
		t.Fatalf("DeleteWorkspaceAgent: %v", err)
	}

	// Device CRUD & cross-user hijack protection
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	if _, err := store.UpsertUserDevice(ctx, "usr_a", "laptop-1", "not-a-key", "Bad"); err == nil {
		t.Fatal("expected invalid base64 key to fail")
	}
	if _, err := store.UpsertUserDevice(ctx, "usr_a", "laptop-1", pubB64, "Workstation"); err != nil {
		t.Fatalf("UpsertUserDevice: %v", err)
	}
	if _, err := store.UpsertUserDevice(ctx, "usr_b", "laptop-1", pubB64, "Hijack"); err == nil {
		t.Fatal("expected cross-user device hijack to fail")
	}
	gotPub, ok := store.LookupDevicePublicKey(ctx, "laptop-1")
	if !ok || !gotPub.Equal(pub) {
		t.Fatal("LookupDevicePublicKey mismatch")
	}
	if err := store.DeleteUserDevice(ctx, "usr_a", "laptop-1"); err != nil {
		t.Fatal(err)
	}

	// Workspace tokens CRUD & verification
	tok, err := store.CreateWorkspaceToken(ctx, "ws_1", "usr_a", "ChatGPT Web", "rmtk_abc1", "hash-abc")
	if err != nil {
		t.Fatal(err)
	}
	verified, ok, err := store.VerifyWorkspaceToken(ctx, "hash-abc")
	if err != nil || !ok || verified.WorkspaceID != "ws_1" || verified.LastUsedAt == "" {
		t.Fatalf("VerifyWorkspaceToken failed: %+v ok=%v err=%v", verified, ok, err)
	}
	if err := store.DeleteWorkspaceToken(ctx, "ws_1", tok.TokenID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.VerifyWorkspaceToken(ctx, "hash-abc"); err != nil || ok {
		t.Fatalf("expected revoked token to fail, got ok=%v err=%v", ok, err)
	}
}
