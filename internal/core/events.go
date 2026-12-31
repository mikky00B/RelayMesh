package core

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

// ActorKind identifies who emitted an event.
type ActorKind string

const (
	ActorHuman    ActorKind = "human"
	ActorAgent    ActorKind = "agent"
	ActorSystem   ActorKind = "system"
	ActorVerifier ActorKind = "verifier"
)

// TrustTier defines the privilege boundary inspired by CaMeL / Lethal Trifecta defenses.
type TrustTier string

const (
	TrustT0Untrusted  TrustTier = "T0_UNTRUSTED"
	TrustT1Sandboxed  TrustTier = "T1_SANDBOXED"
	TrustT2Privileged TrustTier = "T2_PRIVILEGED"
)

// Event types across all 6 RelayMesh event families.
const (
	// Identity & Presence
	EventAgentRegistered          = "agent.registered"
	EventAgentHeartbeat           = "agent.heartbeat"
	EventAgentCapabilitiesUpdated = "agent.capabilities_updated"

	// Task Lifecycle & Structured Handoffs
	EventTaskCreated          = "task.created"
	EventTaskAssigned         = "task.assigned"
	EventTaskStarted          = "task.started"
	EventTaskHandoffRequested = "task.handoff_requested"
	EventTaskCompleted        = "task.completed"
	EventTaskFailed           = "task.failed"
	EventTaskCancelled        = "task.cancelled"
	EventTaskForked           = "task.forked"
	EventTaskSpendRecorded    = "task.spend_recorded"

	// Concurrency & Advisory Leases
	EventLeaseAcquired = "lease.acquired"
	EventLeaseRenewed  = "lease.renewed"
	EventLeaseReleased = "lease.released"
	EventLeaseExpired  = "lease.expired"

	// Blackboard & Living Artifacts
	EventArtifactCreated = "artifact.created"
	EventArtifactPatched = "artifact.patched"
	EventDecisionPinned   = "decision.pinned"
	EventDecisionUnpinned = "decision.unpinned"
	EventMessagePosted    = "message.posted"

	// Verification & Human Gates
	EventVerificationStarted = "verification.started"
	EventVerificationPassed  = "verification.passed"
	EventVerificationFailed  = "verification.failed"
	EventGateTriggered       = "gate.triggered"
	EventGateResolved        = "gate.resolved"

	// Wake-Up Delivery
	EventWakeupDispatched      = "wakeup.dispatched"
	EventWakeupAcked           = "wakeup.acked"
	EventWakeupCompleted       = "wakeup.completed"
	EventWakeupFailed          = "wakeup.failed"
	EventWakeupFallbackToHuman = "wakeup.fallback_to_human"
)

// Gate reasons emitted when autonomy pauses for human-on-the-loop review.
const (
	GateReasonBudgetExceeded    = "budget_exceeded"
	GateReasonHopLimit          = "hop_limit"
	GateReasonTaintBoundary     = "taint_boundary"
	GateReasonDestructiveAction = "destructive_action"
	GateReasonDeadlock          = "deadlock"
	GateReasonAgentRequested    = "agent_requested"
)

// Task states in the materialized tasks_view projection.
const (
	TaskStateQueued        = "queued"
	TaskStateLeased        = "leased"
	TaskStateRunning       = "running"
	TaskStateVerifying     = "verifying"
	TaskStateInputRequired = "input_required"
	TaskStateCompleted     = "completed"
	TaskStateFailed        = "failed"
	TaskStateCancelled     = "cancelled"
)

// Actor identifies the emitter and privilege level of an event.
type Actor struct {
	Kind      ActorKind `json:"kind"`
	ID        string    `json:"id"`
	Adapter   string    `json:"adapter,omitempty"`
	TrustTier TrustTier `json:"trust_tier"`
}

// Taint captures whether an event/artifact derives from untrusted external inputs.
type Taint struct {
	Tainted bool     `json:"tainted"`
	Sources []string `json:"sources"`
}

// ArtifactRef points to a specific version of a living artifact.
type ArtifactRef struct {
	ArtifactID string `json:"artifact_id"`
	Version    int    `json:"version,omitempty"`
}

// Budget bounds autonomous execution for a task.
type Budget struct {
	MaxHops    int     `json:"max_hops"`
	MaxTurns   int     `json:"max_turns"`
	MaxCostUSD float64 `json:"max_cost_usd,omitempty"`
	TimeoutMs  int64   `json:"timeout_ms,omitempty"`
}

// HandoffContract defines structured input/output expectations for a task.
type HandoffContract struct {
	Goal               string         `json:"goal"`
	Inputs             []ArtifactRef  `json:"inputs,omitempty"`
	Constraints        []string       `json:"constraints,omitempty"`
	AcceptanceCriteria []string       `json:"acceptance_criteria,omitempty"`
	OutputSchema       map[string]any `json:"output_schema,omitempty"`
	DependsOn            []string       `json:"depends_on,omitempty"`
	RequiredCapabilities []string       `json:"required_capabilities,omitempty"`
	Lane                 string         `json:"lane,omitempty"`
	Budget               Budget         `json:"budget"`
	PreferredAgent       string         `json:"preferred_agent,omitempty"`
	Branch               string         `json:"branch,omitempty"`
}

// EventEnvelope is the canonical immutable event record in RelayMesh.
type EventEnvelope struct {
	EventID        string          `json:"event_id"`
	Seq            int64           `json:"seq"`
	WorkspaceID    string          `json:"workspace_id"`
	ThreadID       string          `json:"thread_id,omitempty"`
	TaskID         string          `json:"task_id,omitempty"`
	TraceID        string          `json:"trace_id"`
	CausationID    string          `json:"causation_id,omitempty"`
	CorrelationID  string          `json:"correlation_id,omitempty"`
	TS             string          `json:"ts"`
	HLC            string          `json:"hlc"`
	Actor          Actor           `json:"actor"`
	Taint          Taint           `json:"taint"`
	IdempotencyKey string          `json:"idempotency_key"`
	SchemaVersion  int             `json:"schema_version"`
	Type           string          `json:"type"`
	Payload        json.RawMessage `json:"payload"`
}

// NewEventID generates a time-ordered UUIDv7 string.
func NewEventID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// NewID generates a collision-free prefixed identifier (e.g. "task_a1b2c3d4e5f6").
func NewID(prefix string) string {
	raw := strings.ReplaceAll(uuid.NewString(), "-", "")
	return prefix + "_" + raw[:12]
}

// TaskCreatedPayload is the payload for task.created.
type TaskCreatedPayload struct {
	TaskID   string          `json:"task_id"`
	Title    string          `json:"title"`
	Contract HandoffContract `json:"contract"`
}

// TaskStartedPayload is the payload for task.started.
type TaskStartedPayload struct {
	TaskID       string `json:"task_id"`
	AgentID      string `json:"agent_id"`
	WorktreePath string `json:"worktree_path,omitempty"`
	BaseCommit   string `json:"base_commit,omitempty"`
	Attempt      int    `json:"attempt"`
}

// TaskAssignedPayload is the payload for task.assigned.
type TaskAssignedPayload struct {
	TaskID        string `json:"task_id"`
	AgentID       string `json:"agent_id"`
	PreviousAgent string `json:"previous_agent,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Requeue       bool   `json:"requeue,omitempty"`
}

// TaskCancelledPayload is the payload for task.cancelled.
type TaskCancelledPayload struct {
	TaskID string `json:"task_id"`
	Reason string `json:"reason,omitempty"`
}

// TaskHandoffRequestedPayload is the payload for task.handoff_requested.
type TaskHandoffRequestedPayload struct {
	TaskID           string        `json:"task_id"`
	FromAgent        string        `json:"from_agent"`
	ToAgent          string        `json:"to_agent"`
	TargetTrustTier  TrustTier     `json:"target_trust_tier,omitempty"`
	Reason           string        `json:"reason,omitempty"`
	ArtifactRefs     []ArtifactRef `json:"artifact_refs,omitempty"`
	HopCount         int           `json:"hop_count"`
}

// LeaseAcquiredPayload is the payload for lease.acquired.
type LeaseAcquiredPayload struct {
	LeaseID      string `json:"lease_id"`
	ResourceURI  string `json:"resource_uri"`
	HolderID     string `json:"holder_id"`
	TaskID       string `json:"task_id"`
	FencingToken int64  `json:"fencing_token"`
	TTLMs        int64  `json:"ttl_ms"`
	ExpiresAt    string `json:"expires_at"`
}

// LeaseReleasedPayload is the payload for lease.released.
type LeaseReleasedPayload struct {
	LeaseID     string `json:"lease_id"`
	ResourceURI string `json:"resource_uri"`
	HolderID    string `json:"holder_id"`
	Reason      string `json:"reason"`
}

// ArtifactCreatedPayload is the payload for artifact.created.
type ArtifactCreatedPayload struct {
	ArtifactID   string `json:"artifact_id"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Version      int    `json:"version"`
	MimeType     string `json:"mime_type"`
	Content      string `json:"content"`
	SHA256       string `json:"sha256"`
}

// ArtifactPatchedPayload is the payload for artifact.patched.
type ArtifactPatchedPayload struct {
	ArtifactID  string `json:"artifact_id"`
	BaseVersion int    `json:"base_version"`
	NewVersion  int    `json:"new_version"`
	PatchFormat string `json:"patch_format"`
	Patch       string `json:"patch"`
	SHA256      string `json:"sha256"`
}

// DecisionPinnedPayload is the payload for decision.pinned.
type DecisionPinnedPayload struct {
	DecisionID   string `json:"decision_id"`
	Scope        string `json:"scope"`
	Statement    string `json:"statement"`
	Rationale    string `json:"rationale,omitempty"`
	SupersedesID string `json:"supersedes_id,omitempty"`
}

// DecisionUnpinnedPayload is the payload for decision.unpinned.
type DecisionUnpinnedPayload struct {
	DecisionID string `json:"decision_id"`
}

// MessagePostedPayload is the payload for message.posted.
type MessagePostedPayload struct {
	MessageID    string        `json:"message_id"`
	ThreadID     string        `json:"thread_id"`
	TaskID       string        `json:"task_id,omitempty"`
	Body         string        `json:"body"`
	Lane         string        `json:"lane,omitempty"`
	Mentions     []string      `json:"mentions,omitempty"`
	ArtifactRefs []ArtifactRef `json:"artifact_refs,omitempty"`
}

// GateTriggeredPayload is the payload for gate.triggered.
type GateTriggeredPayload struct {
	GateID         string   `json:"gate_id"`
	TaskID         string   `json:"task_id"`
	Reason         string   `json:"reason"`
	Severity       string   `json:"severity"`
	ContextSummary string   `json:"context_summary"`
	Options        []string `json:"options,omitempty"`
	BlockingAction string   `json:"blocking_action,omitempty"`
}

// TaskCompletedPayload is the payload for task.completed.
type TaskCompletedPayload struct {
	TaskID          string        `json:"task_id"`
	AgentID         string        `json:"agent_id"`
	Summary         string        `json:"summary"`
	OutputArtifacts []ArtifactRef `json:"output_artifacts,omitempty"`
}

// TaskFailedPayload is the payload for task.failed.
type TaskFailedPayload struct {
	TaskID    string `json:"task_id"`
	AgentID   string `json:"agent_id"`
	ErrorCode string `json:"error_code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// GateResolvedPayload is the payload for gate.resolved.
type GateResolvedPayload struct {
	GateID               string `json:"gate_id"`
	TaskID               string `json:"task_id"`
	ResolvedBy           string `json:"resolved_by"`
	Decision             string `json:"decision"`
	OverrideInstructions string `json:"override_instructions,omitempty"`
}

// VerificationFailure captures one failed deterministic check.
type VerificationFailure struct {
	Check   string `json:"check"`
	Details string `json:"details"`
}

// VerificationStartedPayload is the payload for verification.started.
type VerificationStartedPayload struct {
	TaskID   string   `json:"task_id"`
	Verifier string   `json:"verifier"`
	Checks   []string `json:"checks"`
}

// VerificationPassedPayload is the payload for verification.passed.
type VerificationPassedPayload struct {
	TaskID             string `json:"task_id"`
	Verifier           string `json:"verifier"`
	Summary            string `json:"summary"`
	EvidenceArtifactID string `json:"evidence_artifact_id,omitempty"`
}

// VerificationFailedPayload is the payload for verification.failed.
type VerificationFailedPayload struct {
	TaskID        string                `json:"task_id"`
	Verifier      string                `json:"verifier"`
	Failures      []VerificationFailure `json:"failures"`
	RetryEligible bool                  `json:"retry_eligible"`
}

// WakeupDispatchedPayload is the payload for wakeup.dispatched.
type WakeupDispatchedPayload struct {
	WakeupID        string `json:"wakeup_id"`
	AgentID         string `json:"agent_id"`
	TaskID          string `json:"task_id"`
	Adapter         string `json:"adapter"`
	Transport       string `json:"transport"`
	BriefArtifactID string `json:"brief_artifact_id,omitempty"`
}

// WakeupAckedPayload is the payload for wakeup.acked.
type WakeupAckedPayload struct {
	WakeupID       string `json:"wakeup_id"`
	AgentID        string `json:"agent_id"`
	Accepted       bool   `json:"accepted"`
	RunRef         string `json:"run_ref,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`
}

// WakeupCompletedPayload is the payload for wakeup.completed.
type WakeupCompletedPayload struct {
	WakeupID      string `json:"wakeup_id"`
	AgentID       string `json:"agent_id"`
	TaskID        string `json:"task_id"`
	RunRef        string `json:"run_ref"`
	Transport     string `json:"transport,omitempty"`
	ExitCode      int    `json:"exit_code"`
	DurationMs    int64  `json:"duration_ms"`
	OutputSummary string `json:"output_summary,omitempty"`
}

// WakeupFailedPayload is the payload for wakeup.failed.
type WakeupFailedPayload struct {
	WakeupID      string `json:"wakeup_id"`
	AgentID       string `json:"agent_id"`
	TaskID        string `json:"task_id"`
	RunRef        string `json:"run_ref,omitempty"`
	Transport     string `json:"transport,omitempty"`
	Reason        string `json:"reason"`
	ExitCode      int    `json:"exit_code"`
	DurationMs    int64  `json:"duration_ms"`
	OutputSummary string `json:"output_summary,omitempty"`
	Retryable     bool   `json:"retryable,omitempty"`
}

// WakeupFallbackPayload is the payload for wakeup.fallback_to_human.
type WakeupFallbackPayload struct {
	WakeupID            string `json:"wakeup_id"`
	AgentID             string `json:"agent_id"`
	TaskID              string `json:"task_id"`
	Reason              string `json:"reason"`
	NotificationChannel string `json:"notification_channel,omitempty"`
}

// TaskForkedPayload is the payload for task.forked (debate or time-travel replay).
type TaskForkedPayload struct {
	SourceTaskID  string   `json:"source_task_id"`
	ForkedTaskIDs []string `json:"forked_task_ids"`
	Mode          string   `json:"mode"` // debate | replay
	FromSeq       int64    `json:"from_seq,omitempty"`
	Agents        []string `json:"agents,omitempty"`
}

// TaskSpendPayload is the payload for task.spend_recorded.
type TaskSpendPayload struct {
	TaskID       string  `json:"task_id"`
	AgentID      string  `json:"agent_id"`
	CostUSD      float64 `json:"cost_usd"`
	TotalCostUSD float64 `json:"total_cost_usd"`
}
