package core

import "fmt"

// Default autonomy circuit-breaker limits.
const (
	DefaultMaxHops    = 6
	DefaultMaxTurns   = 15
	MaxPingPongRounds = 2
)

// HandoffDecision represents the policy engine's verdict on a handoff request.
type HandoffDecision struct {
	Allowed    bool   `json:"allowed"`
	GateReason string `json:"gate_reason,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// EvaluateHandoff enforces deterministic circuit breakers before delegating a task.
func EvaluateHandoff(hopCount, maxHops, turnCount, maxTurns, pairBounceCount int) HandoffDecision {
	if maxHops <= 0 {
		maxHops = DefaultMaxHops
	}
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}

	if hopCount > maxHops {
		return HandoffDecision{
			Allowed:    false,
			GateReason: GateReasonHopLimit,
			Summary:    fmt.Sprintf("hop count %d exceeded max_hops limit (%d)", hopCount, maxHops),
		}
	}
	if turnCount > maxTurns {
		return HandoffDecision{
			Allowed:    false,
			GateReason: GateReasonBudgetExceeded,
			Summary:    fmt.Sprintf("turn count %d exceeded max_turns limit (%d)", turnCount, maxTurns),
		}
	}
	if pairBounceCount > MaxPingPongRounds {
		return HandoffDecision{
			Allowed:    false,
			GateReason: GateReasonDeadlock,
			Summary:    fmt.Sprintf("detected ping-pong cycle (%d bounces > %d allowed) between the same agent pair", pairBounceCount, MaxPingPongRounds),
		}
	}
	return HandoffDecision{Allowed: true}
}

// PropagateTaint computes the effective taint metadata for a new event.
// Any event emitted by a T0_UNTRUSTED actor or consuming tainted upstream inputs
// inherits tainted=true and preserves deduplicated lineage sources.
func PropagateTaint(actorTier TrustTier, upstream []Taint, eventID string) Taint {
	seen := make(map[string]struct{})
	sources := make([]string, 0)
	addSource := func(src string) {
		if src == "" {
			return
		}
		if _, ok := seen[src]; !ok {
			seen[src] = struct{}{}
			sources = append(sources, src)
		}
	}

	tainted := false
	if actorTier == TrustT0Untrusted {
		tainted = true
		if eventID != "" {
			addSource(eventID)
		}
	}

	for _, u := range upstream {
		if u.Tainted {
			tainted = true
			for _, src := range u.Sources {
				addSource(src)
			}
		}
	}

	return Taint{
		Tainted: tainted,
		Sources: sources,
	}
}

// CheckTaintBoundary blocks privileged (T2) execution whenever context is tainted.
func CheckTaintBoundary(targetTier TrustTier, taint Taint) (bool, string) {
	if targetTier == TrustT2Privileged && taint.Tainted {
		return true, GateReasonTaintBoundary
	}
	return false, ""
}
