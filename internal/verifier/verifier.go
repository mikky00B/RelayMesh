package verifier

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

// Check describes a single deterministic verification command.
type Check struct {
	Name    string
	Command string
	Args    []string
	WorkDir string
	Timeout time.Duration
}

// Result summarizes deterministic verification outcomes.
type Result struct {
	Passed             bool                       `json:"passed"`
	Summary            string                     `json:"summary"`
	Failures           []core.VerificationFailure `json:"failures,omitempty"`
	EvidenceArtifactID string                     `json:"evidence_artifact_id"`
}

// RunChecks executes deterministic checks against a task, records the full output
// as a test_report artifact, and emits verification.started + passed/failed events.
func RunChecks(ctx context.Context, store *sqlite.Store, workspaceID, taskID, defaultWorkDir string, checks []Check) (Result, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	if len(checks) == 0 {
		return Result{Passed: true, Summary: "no verification checks configured"}, nil
	}

	names := make([]string, 0, len(checks))
	for _, c := range checks {
		names = append(names, c.Name)
	}
	startPayload, _ := json.Marshal(core.VerificationStartedPayload{
		TaskID:   taskID,
		Verifier: "verifier:local",
		Checks:   names,
	})
	if _, err := store.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorVerifier, ID: "verifier:local", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventVerificationStarted,
		Payload:     startPayload,
	}); err != nil {
		return Result{}, err
	}

	var report strings.Builder
	failures := make([]core.VerificationFailure, 0)

	for _, c := range checks {
		timeout := c.Timeout
		if timeout <= 0 {
			timeout = 2 * time.Minute
		}
		checkCtx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(checkCtx, c.Command, c.Args...)
		if c.WorkDir != "" {
			cmd.Dir = c.WorkDir
		} else if defaultWorkDir != "" {
			cmd.Dir = defaultWorkDir
		}
		out, err := cmd.CombinedOutput()
		cancel()

		fmt.Fprintf(&report, "## Check: %s\nCommand: `%s %s`\n", c.Name, c.Command, strings.Join(c.Args, " "))
		if err != nil {
			fmt.Fprintf(&report, "Status: FAIL (%v)\n```\n%s\n```\n\n", err, strings.TrimSpace(string(out)))
			details := strings.TrimSpace(string(out))
			if len(details) > 800 {
				details = details[:800] + "..."
			}
			if details == "" {
				details = err.Error()
			}
			failures = append(failures, core.VerificationFailure{Check: c.Name, Details: details})
		} else {
			fmt.Fprintf(&report, "Status: PASS\n```\n%s\n```\n\n", strings.TrimSpace(string(out)))
		}
	}

	// Save full test report artifact on the blackboard.
	artID := core.NewID("report")
	_, _ = store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		ArtifactID:  artID,
		Kind:        "test_report",
		Title:       fmt.Sprintf("Verification report for %s", taskID),
		MimeType:    "text/markdown",
		Content:     report.String(),
		Actor:       core.Actor{Kind: core.ActorVerifier, ID: "verifier:local", TrustTier: core.TrustT1Sandboxed},
	})

	if len(failures) == 0 {
		summary := fmt.Sprintf("all %d deterministic checks passed", len(checks))
		passedPayload, _ := json.Marshal(core.VerificationPassedPayload{
			TaskID:             taskID,
			Verifier:           "verifier:local",
			Summary:            summary,
			EvidenceArtifactID: artID,
		})
		if _, err := store.Append(ctx, core.EventEnvelope{
			WorkspaceID: workspaceID,
			TaskID:      taskID,
			Actor:       core.Actor{Kind: core.ActorVerifier, ID: "verifier:local", TrustTier: core.TrustT1Sandboxed},
			Type:        core.EventVerificationPassed,
			Payload:     passedPayload,
		}); err != nil {
			return Result{}, err
		}
		return Result{Passed: true, Summary: summary, EvidenceArtifactID: artID}, nil
	}

	retryEligible := false
	if task, err := store.GetTask(ctx, workspaceID, taskID); err == nil {
		maxTurns := task.Contract.Budget.MaxTurns
		if maxTurns <= 0 {
			maxTurns = core.DefaultMaxTurns
		}
		retryEligible = task.TurnCount < maxTurns
	}

	summary := fmt.Sprintf("%d of %d checks failed", len(failures), len(checks))
	failPayload, _ := json.Marshal(core.VerificationFailedPayload{
		TaskID:        taskID,
		Verifier:      "verifier:local",
		Failures:      failures,
		RetryEligible: retryEligible,
	})
	if _, err := store.Append(ctx, core.EventEnvelope{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Actor:       core.Actor{Kind: core.ActorVerifier, ID: "verifier:local", TrustTier: core.TrustT1Sandboxed},
		Type:        core.EventVerificationFailed,
		Payload:     failPayload,
	}); err != nil {
		return Result{}, err
	}
	return Result{Passed: false, Summary: summary, Failures: failures, EvidenceArtifactID: artID}, nil
}
