package conformance

import (
	"context"
	"fmt"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

const defaultCheckTimeout = 10 * time.Second

// CheckResult captures the outcome of a single black-box conformance check.
type CheckResult struct {
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	Details    string `json:"details,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

// Report summarizes a full conformance run against one AgentAdapter.
type Report struct {
	AdapterID   string        `json:"adapter_id"`
	Passed      bool          `json:"passed"`
	Total       int           `json:"total"`
	PassedCount int           `json:"passed_count"`
	Checks      []CheckResult `json:"checks"`
}

// Run executes the 7 standard RelayMesh adapter conformance checks:
// manifest_valid, probe_responsive, register_roundtrip, wake_contract,
// wake_idempotency, cancel_safe, teardown_clean.
func Run(ctx context.Context, adp adapter.AgentAdapter) Report {
	report := Report{
		AdapterID: adp.Manifest().ID,
		Checks:    make([]CheckResult, 0, 7),
	}

	var firstAck adapter.WakeAck
	wakeupID := fmt.Sprintf("conf-wake-%d", time.Now().UTC().UnixNano())
	payload := adapter.WakePayload{
		WakeupID:      wakeupID,
		WorkspaceID:   "conformance-ws",
		TaskID:        "conformance-task",
		BriefMarkdown: "# Conformance Check\nEcho back a valid WakeAck.",
		TimeoutMs:     5000,
	}

	runCheck := func(name string, fn func(c context.Context) (string, error)) {
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, defaultCheckTimeout)
		defer cancel()
		details, err := fn(cctx)
		res := CheckResult{
			Name:       name,
			Passed:     err == nil,
			Details:    details,
			DurationMs: time.Since(start).Milliseconds(),
		}
		if err != nil {
			res.Details = err.Error()
		}
		report.Checks = append(report.Checks, res)
		report.Total++
		if res.Passed {
			report.PassedCount++
		}
	}

	// 1. manifest_valid (checked against registered/initial manifest)
	runCheck("manifest_valid", func(_ context.Context) (string, error) {
		m := adp.Manifest()
		if err := validateManifest(m); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s v%s (%s, %s)", m.ID, m.Version, m.WakeMode, m.DefaultTrustTier), nil
	})

	// 2. probe_responsive
	runCheck("probe_responsive", func(c context.Context) (string, error) {
		res, err := adp.Probe(c)
		if err != nil {
			return "", fmt.Errorf("probe error: %w", err)
		}
		if !res.Available && res.Details == "" {
			return "", fmt.Errorf("probe returned available=false without details")
		}
		return fmt.Sprintf("available=%v %s", res.Available, res.Details), nil
	})

	// 3. register_roundtrip
	runCheck("register_roundtrip", func(c context.Context) (string, error) {
		m, err := adp.Register(c, map[string]any{"conformance": true})
		if err != nil {
			return "", fmt.Errorf("register error: %w", err)
		}
		if err := validateManifest(m); err != nil {
			return "", fmt.Errorf("registered manifest invalid: %w", err)
		}
		report.AdapterID = m.ID
		return fmt.Sprintf("registered %s (%s)", m.AdapterName, m.WakeMode), nil
	})

	// 4. wake_contract
	runCheck("wake_contract", func(c context.Context) (string, error) {
		ack, err := adp.Wake(c, payload)
		if err != nil {
			return "", fmt.Errorf("wake error: %w", err)
		}
		firstAck = ack
		if ack.Accepted {
			if ack.RunRef == "" {
				return "", fmt.Errorf("accepted=true requires non-empty run_ref")
			}
			return fmt.Sprintf("accepted=true run_ref=%s", ack.RunRef), nil
		}
		if ack.FallbackReason == "" {
			return "", fmt.Errorf("accepted=false requires non-empty fallback_reason")
		}
		return fmt.Sprintf("accepted=false fallback_reason=%s", ack.FallbackReason), nil
	})

	// 5. wake_idempotency
	runCheck("wake_idempotency", func(c context.Context) (string, error) {
		ack2, err := adp.Wake(c, payload)
		if err != nil {
			return "", fmt.Errorf("duplicate wake error: %w", err)
		}
		if ack2.Accepted != firstAck.Accepted {
			return "", fmt.Errorf("non-idempotent accepted: first=%v second=%v", firstAck.Accepted, ack2.Accepted)
		}
		if ack2.Accepted && ack2.RunRef != firstAck.RunRef {
			return "", fmt.Errorf("non-idempotent run_ref: first=%q second=%q", firstAck.RunRef, ack2.RunRef)
		}
		return "duplicate wakeup_id returned consistent result", nil
	})

	// 6. cancel_safe
	runCheck("cancel_safe", func(c context.Context) (string, error) {
		if firstAck.Accepted && firstAck.RunRef != "" {
			if err := adp.Cancel(c, firstAck.RunRef); err != nil {
				return "", fmt.Errorf("cancel active run_ref failed: %w", err)
			}
		}
		if err := adp.Cancel(c, "conformance-nonexistent-run"); err != nil {
			return "", fmt.Errorf("cancel unknown run_ref failed: %w", err)
		}
		return "active and unknown run_ref cancelled cleanly", nil
	})

	// 7. teardown_clean
	runCheck("teardown_clean", func(c context.Context) (string, error) {
		if err := adp.Teardown(c); err != nil {
			return "", fmt.Errorf("teardown error: %w", err)
		}
		return "teardown completed cleanly", nil
	})

	report.Passed = report.Total > 0 && report.PassedCount == report.Total
	return report
}

func validateManifest(m adapter.Manifest) error {
	if m.ID == "" {
		return fmt.Errorf("manifest.id is required")
	}
	if m.AdapterName == "" {
		return fmt.Errorf("manifest.adapter_name is required")
	}
	if m.DisplayName == "" {
		return fmt.Errorf("manifest.display_name is required")
	}
	if m.Version == "" {
		return fmt.Errorf("manifest.version is required")
	}
	switch m.WakeMode {
	case adapter.WakePushRPC, adapter.WakePushCLI, adapter.WakePushA2A, adapter.WakePullMCPOnly:
	default:
		return fmt.Errorf("invalid manifest.wake_mode %q", m.WakeMode)
	}
	switch m.DefaultTrustTier {
	case core.TrustT0Untrusted, core.TrustT1Sandboxed, core.TrustT2Privileged:
	default:
		return fmt.Errorf("invalid manifest.default_trust_tier %q", m.DefaultTrustTier)
	}
	return nil
}
