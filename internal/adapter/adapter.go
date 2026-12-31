package adapter

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// ErrRunStatusUnsupported indicates an adapter cannot report terminal run outcomes.
var ErrRunStatusUnsupported = errors.New("adapter does not support run status monitoring")

// WakeMode describes how relayd delivers wake-ups to an agent harness.
type WakeMode string

const (
	WakePushRPC     WakeMode = "push_rpc"
	WakePushCLI     WakeMode = "push_cli"
	WakePushA2A     WakeMode = "push_a2a"
	WakePushWebhook WakeMode = "push_webhook"
	WakePullMCPOnly WakeMode = "pull_mcp_only"
)

// Manifest declares static identity and capabilities for an adapter driver.
type Manifest struct {
	ID                string         `json:"id"`
	AdapterName       string         `json:"adapter_name"`
	DisplayName       string         `json:"display_name"`
	Version           string         `json:"version"`
	WakeMode          WakeMode       `json:"wake_mode"`
	DefaultTrustTier  core.TrustTier `json:"default_trust_tier"`
	Capabilities      []string       `json:"capabilities,omitempty"`
	SupportsWorktrees bool           `json:"supports_worktrees"`
	SupportsStreaming bool           `json:"supports_streaming"`
	MaxContextTokens  int            `json:"max_context_tokens,omitempty"`
}

// ProbeResult reports whether the target agent harness is usable on this host.
type ProbeResult struct {
	AdapterID string `json:"adapter_id"`
	Available bool   `json:"available"`
	Details   string `json:"details,omitempty"`
}

// WakePayload is passed to AgentAdapter.Wake when a task unlocks.
type WakePayload struct {
	WakeupID         string `json:"wakeup_id"`
	WorkspaceID      string `json:"workspace_id"`
	TaskID           string `json:"task_id"`
	BriefMarkdown    string `json:"brief_markdown"`
	BriefArtifactRef string `json:"brief_artifact_ref,omitempty"`
	WorktreePath     string `json:"worktree_path,omitempty"`
	MCPURL           string `json:"mcp_url,omitempty"`
	ScopedToken      string `json:"scoped_token,omitempty"`
	TimeoutMs        int64  `json:"timeout_ms,omitempty"`
}

// WakeAck confirms whether the adapter accepted the wake-up.
type WakeAck struct {
	Accepted       bool   `json:"accepted"`
	RunRef         string `json:"run_ref,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`
}

// ProgressEvent reports optional streaming updates from a running agent.
type ProgressEvent struct {
	RunRef     string  `json:"run_ref"`
	Status     string  `json:"status"`
	Summary    string  `json:"summary"`
	TokensUsed int     `json:"tokens_used,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
}

// RunOutcome describes the terminal result of an autonomous adapter run.
type RunOutcome struct {
	RunRef        string `json:"run_ref"`
	Status        string `json:"status"` // completed | failed | timed_out | cancelled
	Reason        string `json:"reason,omitempty"`
	ExitCode      int    `json:"exit_code"`
	DurationMs    int64  `json:"duration_ms"`
	OutputSummary string `json:"output_summary,omitempty"`
}

// RunMonitor is an optional interface implemented by adapters that can report
// terminal completion/failure outcomes for accepted wake-up runs.
type RunMonitor interface {
	WaitRun(ctx context.Context, runRef string) (RunOutcome, error)
}

// AgentAdapter is the pluggable contract implemented by built-in Go drivers
// and external polyglot stdio JSON-RPC plugins.
type AgentAdapter interface {
	Manifest() Manifest
	Probe(ctx context.Context) (ProbeResult, error)
	Register(ctx context.Context, cfg map[string]any) (Manifest, error)
	CanWakeAutonomously() bool
	Wake(ctx context.Context, payload WakePayload) (WakeAck, error)
	Cancel(ctx context.Context, runRef string) error
	Teardown(ctx context.Context) error
}

// Registry is a thread-safe directory of registered AgentAdapter drivers.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]AgentAdapter
}

// NewRegistry creates an empty Registry.
func NewRegistry() *Registry {
	return &Registry{adapters: make(map[string]AgentAdapter)}
}

// Add registers an adapter keyed by Manifest().ID.
func (r *Registry) Add(a AgentAdapter) error {
	if a == nil {
		return fmt.Errorf("adapter cannot be nil")
	}
	id := a.Manifest().ID
	if id == "" {
		return fmt.Errorf("adapter manifest ID cannot be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[id] = a
	return nil
}

// Get looks up an adapter by ID.
func (r *Registry) Get(id string) (AgentAdapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[id]
	return a, ok
}

// FindByCapability returns the first adapter advertising cap.
func (r *Registry) FindByCapability(cap string) (AgentAdapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, id := range r.sortedIDsLocked() {
		a := r.adapters[id]
		for _, c := range a.Manifest().Capabilities {
			if c == cap {
				return a, true
			}
		}
	}
	return nil, false
}

// All returns all registered adapters sorted by ID.
func (r *Registry) All() []AgentAdapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := r.sortedIDsLocked()
	out := make([]AgentAdapter, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.adapters[id])
	}
	return out
}

// ProbeAll probes every registered adapter and returns results sorted by ID.
func (r *Registry) ProbeAll(ctx context.Context) []ProbeResult {
	adapters := r.All()
	out := make([]ProbeResult, 0, len(adapters))
	for _, a := range adapters {
		res, err := a.Probe(ctx)
		res.AdapterID = a.Manifest().ID
		if err != nil {
			res.Available = false
			res.Details = err.Error()
		}
		out = append(out, res)
	}
	return out
}

func (r *Registry) sortedIDsLocked() []string {
	ids := make([]string, 0, len(r.adapters))
	for id := range r.adapters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
