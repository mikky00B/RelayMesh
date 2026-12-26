package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestClockMonotonicAndObserve(t *testing.T) {
	c := NewClock("node-a")
	fixed := time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)
	c.nowFn = func() time.Time { return fixed }

	h1 := c.Next()
	h2 := c.Next()
	if !(h2 > h1) {
		t.Fatalf("expected HLC monotonic increase: h1=%s h2=%s", h1, h2)
	}

	future := "2026-12-21T07:05:00.000000000Z#0003#node-b"
	if err := c.Observe(future); err != nil {
		t.Fatalf("observe failed: %v", err)
	}
	h3 := c.Next()
	if !(h3 > future) {
		t.Fatalf("expected HLC after observe to exceed remote: remote=%s h3=%s", future, h3)
	}
}

func TestEvaluateHandoffCircuitBreakers(t *testing.T) {
	if d := EvaluateHandoff(2, 6, 3, 15, 1); !d.Allowed {
		t.Fatalf("expected allowed handoff, got %+v", d)
	}
	if d := EvaluateHandoff(7, 6, 3, 15, 1); d.Allowed || d.GateReason != GateReasonHopLimit {
		t.Fatalf("expected hop_limit block, got %+v", d)
	}
	if d := EvaluateHandoff(2, 6, 16, 15, 1); d.Allowed || d.GateReason != GateReasonBudgetExceeded {
		t.Fatalf("expected budget_exceeded block, got %+v", d)
	}
	if d := EvaluateHandoff(2, 6, 3, 15, 3); d.Allowed || d.GateReason != GateReasonDeadlock {
		t.Fatalf("expected deadlock block, got %+v", d)
	}
}

func TestTaintPropagationAndBoundary(t *testing.T) {
	t0 := PropagateTaint(TrustT0Untrusted, nil, "evt_web_1")
	if !t0.Tainted || len(t0.Sources) != 1 || t0.Sources[0] != "evt_web_1" {
		t.Fatalf("expected tainted T0 source, got %+v", t0)
	}

	derived := PropagateTaint(TrustT1Sandboxed, []Taint{t0, t0}, "evt_codex_2")
	if !derived.Tainted || len(derived.Sources) != 1 {
		t.Fatalf("expected deduplicated inherited taint, got %+v", derived)
	}

	if blocked, _ := CheckTaintBoundary(TrustT1Sandboxed, derived); blocked {
		t.Fatalf("T1 sandboxed action should not be blocked by taint boundary")
	}
	if blocked, reason := CheckTaintBoundary(TrustT2Privileged, derived); !blocked || reason != GateReasonTaintBoundary {
		t.Fatalf("expected T2 taint_boundary block, got blocked=%v reason=%s", blocked, reason)
	}
}

func TestCompileBriefIncludesTaintWarning(t *testing.T) {
	brief := CompileBrief(BriefInput{
		WorkspaceID:   "default",
		AgentID:       "codex",
		CursorFromSeq: 1,
		CursorToSeq:   2,
		Task: &TaskSummary{
			TaskID:  "t_1",
			Title:   "Implement auth",
			State:   TaskStateRunning,
			Tainted: true,
			Contract: HandoffContract{
				Goal: "Build OAuth 2.1 callback",
			},
		},
		UnreadEvents: []EventEnvelope{
			{
				Seq:     2,
				Type:    EventArtifactCreated,
				Actor:   Actor{Kind: ActorAgent, ID: "chatgpt-web", TrustTier: TrustT0Untrusted},
				Taint:   Taint{Tainted: true, Sources: []string{"evt_1"}},
				Payload: json.RawMessage(`{"artifact_id":"spec"}`),
			},
		},
	})
	if !strings.Contains(brief, "TAINT WARNING") {
		t.Fatalf("expected taint warning in brief:\n%s", brief)
	}
	if !strings.Contains(brief, "Build OAuth 2.1 callback") {
		t.Fatalf("expected goal in brief:\n%s", brief)
	}
}

func TestCompileBriefAlwaysIncludesReportingInstructions(t *testing.T) {
	many := make([]EventEnvelope, 0, 80)
	for i := 1; i <= 80; i++ {
		many = append(many, EventEnvelope{
			Seq:     int64(i),
			Type:    EventMessagePosted,
			Actor:   Actor{Kind: ActorAgent, ID: "muse-manager", TrustTier: TrustT1Sandboxed},
			Payload: json.RawMessage(`{"body":"` + strings.Repeat("x", 200) + `"}`),
		})
	}
	brief := CompileBrief(BriefInput{
		WorkspaceID:   "ws_test",
		AgentID:       "antigravity",
		CursorFromSeq: 0,
		CursorToSeq:   80,
		MaxChars:      1200,
		Task: &TaskSummary{
			TaskID: "task_123",
			Title:  "Presence check",
			State:  TaskStateQueued,
			Contract: HandoffContract{
				Goal: "Confirm presence",
			},
		},
		UnreadEvents: many,
	})
	for _, want := range []string{"Reporting Instructions (Required)", "thread_post", "artifact_patch", "task_complete", "task_fail", "ws_test", "task_123", "antigravity"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("expected %q in truncated brief:\n%s", want, brief)
		}
	}
}
