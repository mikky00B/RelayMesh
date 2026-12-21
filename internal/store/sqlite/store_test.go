package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "relayd.db"), "test-node")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestIdempotentAppend(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	env := core.EventEnvelope{
		WorkspaceID:    "default",
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "idem-1",
		Type:           core.EventMessagePosted,
		Payload:        []byte(`{"message_id":"m1","thread_id":"t1","body":"hello"}`),
	}
	first, err := s.Append(ctx, env)
	if err != nil {
		t.Fatalf("first append: %v", err)
	}
	second, err := s.Append(ctx, env)
	if err != nil {
		t.Fatalf("second append: %v", err)
	}
	if first.EventID != second.EventID || first.Seq != second.Seq {
		t.Fatalf("expected idempotent replay: first=%+v second=%+v", first, second)
	}
}

func TestArtifactVersioningAndOptimisticLock(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	v1, err := s.PatchArtifact(ctx, PatchArtifactParams{
		WorkspaceID: "default",
		ArtifactID:  "spec",
		Kind:        "spec",
		Title:       "Auth Spec",
		Content:     "v1 content",
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
	})
	if err != nil {
		t.Fatalf("create v1: %v", err)
	}
	if v1.Version != 1 || !v1.Tainted || v1.SHA256 == "" {
		t.Fatalf("unexpected v1 result: %+v", v1)
	}

	// Stale base_version must fail.
	if _, err := s.PatchArtifact(ctx, PatchArtifactParams{
		WorkspaceID: "default",
		ArtifactID:  "spec",
		BaseVersion: 0,
		Content:     "stale write",
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	}); err == nil {
		t.Fatalf("expected version conflict error")
	}

	// Valid v2 inherits taint from T0 v1.
	v2, err := s.PatchArtifact(ctx, PatchArtifactParams{
		WorkspaceID: "default",
		ArtifactID:  "spec",
		BaseVersion: 1,
		Content:     "v2 content",
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatalf("patch v2: %v", err)
	}
	if v2.Version != 2 || !v2.Tainted {
		t.Fatalf("expected tainted v2, got %+v", v2)
	}

	read, err := s.ReadArtifact(ctx, "default", "spec", 1)
	if err != nil || read.Content != "v1 content" {
		t.Fatalf("expected v1 content, got err=%v read=%+v", err, read)
	}
}

func TestLeaseExclusionAndFencingToken(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	l1, err := s.AcquireLease(ctx, "default", "file://src/auth.go", "codex", "t_1", core.TrustT1Sandboxed, 50, "l1")
	if err != nil {
		t.Fatalf("acquire l1: %v", err)
	}
	if _, err := s.AcquireLease(ctx, "default", "file://src/auth.go", "zcode", "t_2", core.TrustT1Sandboxed, 5000, "l2"); err == nil {
		t.Fatalf("expected lease conflict for zcode")
	}

	// Wait for TTL expiry and re-acquire with strictly higher fencing token.
	time.Sleep(80 * time.Millisecond)
	l3, err := s.AcquireLease(ctx, "default", "file://src/auth.go", "zcode", "t_2", core.TrustT1Sandboxed, 5000, "l3")
	if err != nil {
		t.Fatalf("re-acquire after expiry: %v", err)
	}
	if l3.FencingToken <= l1.FencingToken {
		t.Fatalf("expected increasing fencing token: l1=%d l3=%d", l1.FencingToken, l3.FencingToken)
	}
}

func TestPingPongDeadlockAndTaintBoundaryGate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	spec, err := s.PatchArtifact(ctx, PatchArtifactParams{
		WorkspaceID: "default",
		ArtifactID:  "web_spec",
		Content:     "external web research",
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
	})
	if err != nil {
		t.Fatalf("create web_spec: %v", err)
	}

	_, taskID, err := s.CreateTask(ctx, CreateTaskParams{
		WorkspaceID: "default",
		Title:       "Ship feature",
		Contract: core.HandoffContract{
			Goal:   "Implement and deploy",
			Inputs: []core.ArtifactRef{{ArtifactID: spec.ArtifactID, Version: 1}},
		},
		Actor: core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	// T2 privileged handoff consuming tainted task/artifact must pause at taint_boundary.
	res, err := s.RequestHandoff(ctx, HandoffParams{
		WorkspaceID:     "default",
		TaskID:          taskID,
		FromAgent:       "codex",
		ToAgent:         "deployer",
		ActorTier:       core.TrustT1Sandboxed,
		TargetTrustTier: core.TrustT2Privileged,
	})
	if err != nil {
		t.Fatalf("handoff err: %v", err)
	}
	if res.Allowed || res.GateReason != core.GateReasonTaintBoundary {
		t.Fatalf("expected taint_boundary gate, got %+v", res)
	}

	// Fresh untainted task hits ping-pong deadlock on 3rd bounce between codex <-> zcode.
	_, task2, err := s.CreateTask(ctx, CreateTaskParams{
		WorkspaceID: "default",
		Title:       "Refactor parser",
		Contract:    core.HandoffContract{Goal: "Clean parser"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatalf("create task2: %v", err)
	}
	for i := 0; i < 2; i++ {
		from, to := "codex", "zcode"
		if i%2 == 1 {
			from, to = "zcode", "codex"
		}
		r, err := s.RequestHandoff(ctx, HandoffParams{
			WorkspaceID: "default",
			TaskID:      task2,
			FromAgent:   from,
			ToAgent:     to,
		})
		if err != nil || !r.Allowed {
			t.Fatalf("bounce %d expected allowed, got err=%v res=%+v", i+1, err, r)
		}
	}
	blocked, err := s.RequestHandoff(ctx, HandoffParams{
		WorkspaceID: "default",
		TaskID:      task2,
		FromAgent:   "codex",
		ToAgent:     "zcode",
	})
	if err != nil || blocked.Allowed || blocked.GateReason != core.GateReasonDeadlock {
		t.Fatalf("expected deadlock on 3rd bounce, got err=%v res=%+v", err, blocked)
	}
}

func TestBriefCursorAdvances(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	_, _, _ = s.CreateTask(ctx, CreateTaskParams{
		WorkspaceID: "default",
		Title:       "Task A",
		Contract:    core.HandoffContract{Goal: "Build Task A"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "antigravity", TrustTier: core.TrustT1Sandboxed},
	})

	b1, from1, to1, err := s.BuildBrief(ctx, "default", "codex", "", true)
	if err != nil {
		t.Fatalf("brief1: %v", err)
	}
	if from1 != 0 || to1 == 0 || !strings.Contains(b1, "task.created") {
		t.Fatalf("unexpected brief1: from=%d to=%d\n%s", from1, to1, b1)
	}

	b2, from2, to2, err := s.BuildBrief(ctx, "default", "codex", "", true)
	if err != nil {
		t.Fatalf("brief2: %v", err)
	}
	if from2 != to1 || to2 != to1 || !strings.Contains(b2, "No new events") {
		t.Fatalf("expected empty delta on brief2: from=%d to=%d\n%s", from2, to2, b2)
	}
}
