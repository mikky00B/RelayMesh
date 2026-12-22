package verifier

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestRunChecksPassAndFail(t *testing.T) {
	ctx := context.Background()
	s, err := sqlite.Open(filepath.Join(t.TempDir(), "v.db"), "test-verifier")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	_, tPass, _ := s.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "default",
		Title:       "Pass task",
		Contract:    core.HandoffContract{Goal: "verify pass"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	res, err := RunChecks(ctx, s, "default", tPass, "", []Check{
		{Name: "go-version", Command: "go", Args: []string{"version"}},
	})
	if err != nil || !res.Passed || res.EvidenceArtifactID == "" {
		t.Fatalf("expected passing verification, got res=%+v err=%v", res, err)
	}
	task, _ := s.GetTask(ctx, "default", tPass)
	if task.State != core.TaskStateCompleted {
		t.Fatalf("expected task completed, got %s", task.State)
	}

	_, tFail, _ := s.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "default",
		Title:       "Fail task",
		Contract:    core.HandoffContract{Goal: "verify fail", Budget: core.Budget{MaxTurns: 1}},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	resF, err := RunChecks(ctx, s, "default", tFail, "", []Check{
		{Name: "bad-go", Command: "go", Args: []string{"--invalid-flag-xyz"}},
	})
	if err != nil || resF.Passed || len(resF.Failures) != 1 {
		t.Fatalf("expected failing verification, got res=%+v err=%v", resF, err)
	}
	art, err := s.ReadArtifact(ctx, "default", resF.EvidenceArtifactID, 0)
	if err != nil || !strings.Contains(art.Content, "Status: FAIL") {
		t.Fatalf("expected FAIL report artifact, got err=%v content=%s", err, art.Content)
	}
}
