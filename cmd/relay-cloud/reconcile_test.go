package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestReconcileStoresBidirectionalAndIdempotent(t *testing.T) {
	ctx := context.Background()

	// Use two independent SQLite stores to simulate the Postgres <-> SQLite dual-store pair.
	fakePG, err := sqlite.Open(filepath.Join(t.TempDir(), "fake_pg.db"), "fake-pg")
	if err != nil {
		t.Fatalf("open fakePG: %v", err)
	}
	defer fakePG.Close()

	uiStore, err := sqlite.Open(filepath.Join(t.TempDir(), "ui_mirror.db"), "ui-mirror")
	if err != nil {
		t.Fatalf("open uiStore: %v", err)
	}
	defer uiStore.Close()

	// Ensure reconcileStores never triggers uiStore's afterAppend hook (which would echo back).
	var hookCalls atomic.Int32
	uiStore.SetAfterAppendHook(func(_ context.Context, _ core.EventEnvelope) {
		hookCalls.Add(1)
	})

	// Seed events only in fakePG (simulating events pushed over /sync/ws while uiStore missed them).
	if _, _, err := fakePG.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_pg_only",
		TaskID:      "t_from_pg_1",
		Title:       "From Postgres 1",
		Contract:    core.HandoffContract{Goal: "Sync down to UI"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fakePG.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_shared",
		TaskID:      "t_shared_pg",
		Title:       "Shared PG Task",
		Contract:    core.HandoffContract{Goal: "Reconcile shared workspace"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "zcode", TrustTier: core.TrustT1Sandboxed},
	}); err != nil {
		t.Fatal(err)
	}

	// Seed events only in uiStore (simulating UI/MCP writes missed by Postgres during a transient outage).
	uiStore.SetAfterAppendHook(nil)
	if _, _, err := uiStore.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_ui_only",
		TaskID:      "t_from_ui_1",
		Title:       "From UI 1",
		Contract:    core.HandoffContract{Goal: "Push up to Postgres"},
		Actor:       core.Actor{Kind: core.ActorHuman, ID: "alice", TrustTier: core.TrustT1Sandboxed},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := uiStore.PostThread(ctx, sqlite.ThreadPostParams{
		WorkspaceID: "ws_shared",
		TaskID:      "t_shared_pg",
		AuthorID:    "alice",
		Body:        "Message written on Cloud UI",
	}); err != nil {
		t.Fatal(err)
	}
	uiStore.SetAfterAppendHook(func(_ context.Context, _ core.EventEnvelope) {
		hookCalls.Add(1)
	})

	// 1. First reconciliation: pulls 2 events from fakePG -> uiStore and pushes 2 events from uiStore -> fakePG.
	pulled, pushed, err := reconcileStores(ctx, fakePG, fakePG.ListWorkspaces, uiStore)
	if err != nil {
		t.Fatalf("reconcileStores failed: %v", err)
	}
	if pulled != 2 || pushed != 2 {
		t.Fatalf("expected pulled=2 pushed=2, got pulled=%d pushed=%d", pulled, pushed)
	}
	if hookCalls.Load() != 0 {
		t.Fatalf("expected 0 afterAppend hook calls during reconciliation, got %d", hookCalls.Load())
	}

	// Verify projections exist in both stores across all 3 workspaces.
	if _, err := uiStore.GetTask(ctx, "ws_pg_only", "t_from_pg_1"); err != nil {
		t.Fatalf("expected t_from_pg_1 projected in uiStore: %v", err)
	}
	if _, err := fakePG.GetTask(ctx, "ws_ui_only", "t_from_ui_1"); err != nil {
		t.Fatalf("expected t_from_ui_1 projected in fakePG: %v", err)
	}
	sharedPG, _ := fakePG.ListEventsSince(ctx, "ws_shared", 0, 100)
	sharedUI, _ := uiStore.ListEventsSince(ctx, "ws_shared", 0, 100)
	if len(sharedPG) != 2 || len(sharedUI) != 2 {
		t.Fatalf("expected 2 events in ws_shared in both stores, got pg=%d ui=%d", len(sharedPG), len(sharedUI))
	}

	// 2. Second reconciliation must be strictly idempotent (0 pulled, 0 pushed, no duplicate events).
	pulled2, pushed2, err := reconcileStores(ctx, fakePG, fakePG.ListWorkspaces, uiStore)
	if err != nil {
		t.Fatalf("second reconcileStores failed: %v", err)
	}
	if pulled2 != 0 || pushed2 != 0 {
		t.Fatalf("expected idempotent 0/0 on second run, got pulled=%d pushed=%d", pulled2, pushed2)
	}
	sharedPG2, _ := fakePG.ListEventsSince(ctx, "ws_shared", 0, 100)
	sharedUI2, _ := uiStore.ListEventsSince(ctx, "ws_shared", 0, 100)
	if len(sharedPG2) != 2 || len(sharedUI2) != 2 {
		t.Fatalf("expected event count unchanged at 2, got pg=%d ui=%d", len(sharedPG2), len(sharedUI2))
	}
}

type flakySyncStore struct {
	*sqlite.Store
	failuresRemaining int32
	attempts          atomic.Int32
}

func (f *flakySyncStore) Append(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error) {
	n := f.attempts.Add(1)
	if n <= atomic.LoadInt32(&f.failuresRemaining) {
		return core.EventEnvelope{}, errors.New("simulated transient postgres connection reset")
	}
	return f.Store.Append(ctx, env)
}

func TestMirrorEventWithRetryRecoversTransientFailure(t *testing.T) {
	ctx := context.Background()
	backing, err := sqlite.Open(filepath.Join(t.TempDir(), "flaky.db"), "flaky")
	if err != nil {
		t.Fatal(err)
	}
	defer backing.Close()

	flaky := &flakySyncStore{Store: backing, failuresRemaining: 2}
	env := core.EventEnvelope{
		EventID:        core.NewEventID(),
		WorkspaceID:    "ws_retry",
		Actor:          core.Actor{Kind: core.ActorHuman, ID: "alice", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "idem_retry_1",
		Type:           core.EventMessagePosted,
		Payload:        []byte(`{"message_id":"msg_1","thread_id":"thread_general","body":"hello"}`),
	}

	if err := mirrorEventWithRetry(ctx, flaky, env, 3, 2*time.Millisecond); err != nil {
		t.Fatalf("expected retry to succeed on 3rd attempt, got err=%v", err)
	}
	if flaky.attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", flaky.attempts.Load())
	}
	evs, err := backing.ListEventsSince(ctx, "ws_retry", 0, 10)
	if err != nil || len(evs) != 1 {
		t.Fatalf("expected 1 mirrored event persisted, got len=%d err=%v", len(evs), err)
	}
}
