package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	"github.com/mikky00B/RelayMesh/internal/verifier"
)

// ServerName and ServerVersion identify relayd in MCP handshakes.
const (
	ServerName    = "relaymesh-relayd"
	ServerVersion = "0.1.0"
)

// WorkspaceAuthorizer validates whether tokenInfo may access workspaceID and returns
// the resolved workspace ID (for example, defaulting an empty workspaceID to the user's primary workspace).
type WorkspaceAuthorizer func(ctx context.Context, tokenInfo *auth.TokenInfo, workspaceID string) (resolvedWorkspaceID string, err error)

// Options configures optional hooks for the MCP server (e.g. deterministic verification checks and workspace tenant scoping).
type Options struct {
	VerifierChecks      []verifier.Check
	RepoRoot            string
	PublicURL           string
	WorkspaceAuthorizer WorkspaceAuthorizer
}

// New creates a configured MCP server exposing all 12 RelayMesh tools.
func New(store *sqlite.Store) *mcp.Server {
	return NewWithOptions(store, Options{})
}

// NewWithOptions creates a configured MCP server with optional verification and workspace authorization hooks.
func NewWithOptions(store *sqlite.Store, opts Options) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{
		Name:    ServerName,
		Version: ServerVersion,
	}, nil)

	registerBriefTool(s, store, opts)
	registerTaskCreateTool(s, store, opts)
	registerTaskClaimTool(s, store, opts)
	registerTaskCompleteTool(s, store, opts)
	registerTaskFailTool(s, store, opts)
	registerArtifactReadTool(s, store, opts)
	registerArtifactPatchTool(s, store, opts)
	registerLeaseAcquireTool(s, store, opts)
	registerLeaseReleaseTool(s, store, opts)
	registerHandoffRequestTool(s, store, opts)
	registerGateEscalateTool(s, store, opts)
	registerThreadPostTool(s, store, opts)

	return s
}

func splitWorkspaceScopes(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		ws := strings.TrimSpace(part)
		if ws == "" || seen[ws] {
			continue
		}
		seen[ws] = true
		out = append(out, ws)
	}
	return out
}

func reconnectHint(publicURL string) string {
	u := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if u == "" {
		return "re-approve or create a token in Agents & Connect"
	}
	return fmt.Sprintf("re-approve or create a token at %s/app", u)
}

func authorizeWorkspace(ctx context.Context, req *mcp.CallToolRequest, opts Options, requestedWS string) (string, error) {
	var ti *auth.TokenInfo
	if req != nil && req.Extra != nil && req.Extra.TokenInfo != nil {
		ti = req.Extra.TokenInfo
	}
	if ti == nil {
		ti = auth.TokenInfoFromContext(ctx)
	}
	if ti == nil {
		return requestedWS, nil
	}

	ws := strings.TrimSpace(requestedWS)
	var boundWS string
	if ti.Extra != nil {
		if v, ok := ti.Extra["workspace_id"].(string); ok {
			boundWS = strings.TrimSpace(v)
		}
	}
	allowed := splitWorkspaceScopes(boundWS)
	if len(allowed) == 1 {
		if ws == "" {
			ws = allowed[0]
		} else if ws != allowed[0] {
			return "", fmt.Errorf("permission denied: token is scoped to workspace %q, but request asked for %q — %s", allowed[0], ws, reconnectHint(opts.PublicURL))
		}
	} else if len(allowed) > 1 {
		if ws == "" {
			return "", fmt.Errorf("workspace_id is required; this token can access: %s", strings.Join(allowed, ", "))
		}
		matched := false
		for _, a := range allowed {
			if a == ws {
				matched = true
				break
			}
		}
		if !matched {
			return "", fmt.Errorf("permission denied: token is scoped to workspaces [%s], but request asked for %q — %s", strings.Join(allowed, ", "), ws, reconnectHint(opts.PublicURL))
		}
	}
	if opts.WorkspaceAuthorizer != nil {
		resolved, err := opts.WorkspaceAuthorizer(ctx, ti, ws)
		if err != nil {
			return "", err
		}
		return resolved, nil
	}
	return ws, nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func trustTierOrDefault(raw string) core.TrustTier {
	switch core.TrustTier(raw) {
	case core.TrustT0Untrusted:
		return core.TrustT0Untrusted
	case core.TrustT2Privileged:
		return core.TrustT2Privileged
	default:
		return core.TrustT1Sandboxed
	}
}

// 1. workspace_brief
type BriefInput struct {
	WorkspaceID   string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	AgentID       string `json:"agent_id" jsonschema:"Calling agent identifier (e.g. codex, zcode, antigravity)"`
	TaskID        string `json:"task_id,omitempty" jsonschema:"Optional task ID to focus the brief"`
	AdvanceCursor bool   `json:"advance_cursor,omitempty" jsonschema:"If true, advances agent cursor past returned events"`
}

type BriefOutput struct {
	Brief         string `json:"brief"`
	CursorFromSeq int64  `json:"cursor_from_seq"`
	CursorToSeq   int64  `json:"cursor_to_seq"`
}

func registerBriefTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "workspace_brief",
		Description: "Compile a compact, scoped context brief (task contract, pinned decisions, artifact versions, active leases, open gates, and unread event delta since your last cursor).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in BriefInput) (*mcp.CallToolResult, BriefOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, BriefOutput{}, err
		}
		in.WorkspaceID = ws
		brief, from, to, err := store.BuildBrief(ctx, in.WorkspaceID, in.AgentID, in.TaskID, in.AdvanceCursor)
		if err != nil {
			return nil, BriefOutput{}, err
		}
		return textResult(brief), BriefOutput{Brief: brief, CursorFromSeq: from, CursorToSeq: to}, nil
	})
}

// 2. task_create
type TaskCreateInput struct {
	WorkspaceID        string             `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID             string             `json:"task_id,omitempty" jsonschema:"Optional explicit task ID"`
	Title              string             `json:"title" jsonschema:"Short task title"`
	Goal               string             `json:"goal" jsonschema:"Clear objective for the task"`
	Constraints        []string           `json:"constraints,omitempty" jsonschema:"Hard constraints agents must follow"`
	AcceptanceCriteria []string           `json:"acceptance_criteria,omitempty" jsonschema:"Verification criteria to mark done"`
	DependsOn            []string           `json:"depends_on,omitempty" jsonschema:"Task IDs that must complete before this task"`
	RequiredCapabilities []string           `json:"required_capabilities,omitempty" jsonschema:"Optional capability tags for automatic routing when preferred_agent is omitted"`
	Lane                 string             `json:"lane,omitempty" jsonschema:"Optional subagent lane tag (e.g. research, review, security)"`
	Inputs               []core.ArtifactRef `json:"inputs,omitempty" jsonschema:"Input artifact references"`
	PreferredAgent     string             `json:"preferred_agent,omitempty" jsonschema:"Suggested agent ID to execute the task"`
	Branch             string             `json:"branch,omitempty" jsonschema:"Optional git branch/worktree label"`
	MaxHops            int                `json:"max_hops,omitempty" jsonschema:"Max agent-to-agent hops (default 6)"`
	MaxTurns           int                `json:"max_turns,omitempty" jsonschema:"Max task turns (default 15)"`
	AuthorID           string             `json:"author_id" jsonschema:"Creator agent or human ID"`
	TrustTier          string             `json:"trust_tier,omitempty" jsonschema:"T0_UNTRUSTED | T1_SANDBOXED | T2_PRIVILEGED"`
	IdempotencyKey     string             `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type TaskCreateOutput struct {
	TaskID  string `json:"task_id"`
	EventID string `json:"event_id"`
	Seq     int64  `json:"seq"`
	Tainted bool   `json:"tainted"`
}

func registerTaskCreateTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "task_create",
		Description: "Create a DAG task node with a structured Handoff Contract and automatic taint propagation from referenced input artifacts.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TaskCreateInput) (*mcp.CallToolResult, TaskCreateOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, TaskCreateOutput{}, err
		}
		in.WorkspaceID = ws
		if err := store.ValidateSeatExists(ctx, in.WorkspaceID, in.PreferredAgent); err != nil {
			return nil, TaskCreateOutput{}, err
		}
		env, taskID, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
			WorkspaceID: in.WorkspaceID,
			TaskID:      in.TaskID,
			Title:       in.Title,
			Contract: core.HandoffContract{
				Goal:               in.Goal,
				Inputs:             in.Inputs,
				Constraints:        in.Constraints,
				AcceptanceCriteria: in.AcceptanceCriteria,
				DependsOn:            in.DependsOn,
				RequiredCapabilities: in.RequiredCapabilities,
				Lane:                 in.Lane,
				PreferredAgent:       in.PreferredAgent,
				Branch:             in.Branch,
				Budget: core.Budget{
					MaxHops:  in.MaxHops,
					MaxTurns: in.MaxTurns,
				},
			},
			Actor: core.Actor{
				Kind:      core.ActorAgent,
				ID:        in.AuthorID,
				TrustTier: trustTierOrDefault(in.TrustTier),
			},
			IdempotencyKey: in.IdempotencyKey,
		})
		if err != nil {
			return nil, TaskCreateOutput{}, err
		}
		out := TaskCreateOutput{TaskID: taskID, EventID: env.EventID, Seq: env.Seq, Tainted: env.Taint.Tainted}
		return textResult(fmt.Sprintf("Created task %s (seq %d, tainted=%v)", taskID, env.Seq, env.Taint.Tainted)), out, nil
	})
}

// 3. task_claim
type TaskClaimInput struct {
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID         string `json:"task_id" jsonschema:"Task ID to claim"`
	AgentID        string `json:"agent_id" jsonschema:"Claiming agent ID"`
	TrustTier      string `json:"trust_tier,omitempty" jsonschema:"T0_UNTRUSTED | T1_SANDBOXED | T2_PRIVILEGED"`
	TTLMs          int64  `json:"ttl_ms,omitempty" jsonschema:"Lease TTL in milliseconds (default 120000)"`
	WorktreePath   string `json:"worktree_path,omitempty" jsonschema:"Isolated git worktree path if used"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

func registerTaskClaimTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "task_claim",
		Description: "Atomically claim a queued task, acquire a task lease with a monotonic fencing token, and transition the task to running.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TaskClaimInput) (*mcp.CallToolResult, core.LeaseAcquiredPayload, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, core.LeaseAcquiredPayload{}, err
		}
		in.WorkspaceID = ws
		lease, err := store.ClaimTask(ctx, in.WorkspaceID, in.TaskID, in.AgentID, trustTierOrDefault(in.TrustTier), in.TTLMs, in.WorktreePath, in.IdempotencyKey)
		if err != nil {
			return nil, core.LeaseAcquiredPayload{}, err
		}
		return textResult(fmt.Sprintf("Claimed task %s (lease %s, fence %d)", in.TaskID, lease.LeaseID, lease.FencingToken)), lease, nil
	})
}

// 11. task_complete
type TaskCompleteInput struct {
	WorkspaceID    string             `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID         string             `json:"task_id" jsonschema:"Task ID to mark completed"`
	AgentID        string             `json:"agent_id" jsonschema:"Completing agent ID"`
	Summary        string             `json:"summary" jsonschema:"Concise completion summary"`
	ArtifactRefs   []core.ArtifactRef `json:"artifact_refs,omitempty" jsonschema:"Optional output artifact references"`
	IdempotencyKey string             `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type TaskCompleteOutput struct {
	TaskID           string   `json:"task_id"`
	State            string   `json:"state"`
	UnblockedTaskIDs []string `json:"unblocked_task_ids,omitempty"`
}

func registerTaskCompleteTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "task_complete",
		Description: "Mark a task completed, run verification hooks if configured, release its lease, and unblock dependent tasks in the DAG.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TaskCompleteInput) (*mcp.CallToolResult, TaskCompleteOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, TaskCompleteOutput{}, err
		}
		in.WorkspaceID = ws
		if in.TaskID == "" || in.AgentID == "" || in.Summary == "" {
			return nil, TaskCompleteOutput{}, fmt.Errorf("task_id, agent_id, and summary are required")
		}
		if len(opts.VerifierChecks) > 0 {
			vRes, err := verifier.RunChecks(ctx, store, in.WorkspaceID, in.TaskID, opts.RepoRoot, opts.VerifierChecks)
			if err != nil {
				return nil, TaskCompleteOutput{}, err
			}
			if !vRes.Passed {
				return textResult(fmt.Sprintf("Verification failed for %s: %s (report %s)", in.TaskID, vRes.Summary, vRes.EvidenceArtifactID)),
					TaskCompleteOutput{TaskID: in.TaskID, State: core.TaskStateFailed}, nil
			}
		}
		if err := store.CompleteTask(ctx, in.WorkspaceID, in.TaskID, in.AgentID, in.Summary, in.ArtifactRefs, in.IdempotencyKey); err != nil {
			return nil, TaskCompleteOutput{}, err
		}
		runnable, _ := store.ListRunnableTasks(ctx, in.WorkspaceID)
		unblocked := make([]string, 0)
		for _, t := range runnable {
			for _, dep := range t.DependsOn {
				if dep == in.TaskID {
					unblocked = append(unblocked, t.TaskID)
					break
				}
			}
		}
		out := TaskCompleteOutput{TaskID: in.TaskID, State: core.TaskStateCompleted, UnblockedTaskIDs: unblocked}
		return textResult(fmt.Sprintf("Completed task %s (unblocked %d dependent task(s))", in.TaskID, len(unblocked))), out, nil
	})
}

// 12. task_fail
type TaskFailInput struct {
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID         string `json:"task_id" jsonschema:"Task ID to mark failed"`
	AgentID        string `json:"agent_id" jsonschema:"Reporting agent ID"`
	ErrorCode      string `json:"error_code,omitempty" jsonschema:"Short machine-readable error code (default agent_error)"`
	Summary        string `json:"summary" jsonschema:"Failure reason and diagnostic summary"`
	Retryable      bool   `json:"retryable,omitempty" jsonschema:"If true, requeues the task for retry instead of terminal failure"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type TaskFailOutput struct {
	TaskID    string `json:"task_id"`
	State     string `json:"state"`
	Retryable bool   `json:"retryable"`
}

func registerTaskFailTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "task_fail",
		Description: "Mark a task failed (or requeue it when retryable=true), append task.failed, and release its lease.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TaskFailInput) (*mcp.CallToolResult, TaskFailOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, TaskFailOutput{}, err
		}
		in.WorkspaceID = ws
		if in.TaskID == "" || in.AgentID == "" || in.Summary == "" {
			return nil, TaskFailOutput{}, fmt.Errorf("task_id, agent_id, and summary are required")
		}
		code := in.ErrorCode
		if code == "" {
			code = "agent_error"
		}
		if err := store.FailTask(ctx, in.WorkspaceID, in.TaskID, in.AgentID, code, in.Summary, in.Retryable, in.IdempotencyKey); err != nil {
			return nil, TaskFailOutput{}, err
		}
		nextState := core.TaskStateFailed
		if in.Retryable {
			nextState = core.TaskStateQueued
		}
		out := TaskFailOutput{TaskID: in.TaskID, State: nextState, Retryable: in.Retryable}
		return textResult(fmt.Sprintf("Recorded failure for task %s (state=%s, retryable=%v)", in.TaskID, nextState, in.Retryable)), out, nil
	})
}

// 4. artifact_read
type ArtifactReadInput struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	ArtifactID  string `json:"artifact_id" jsonschema:"Artifact ID to read"`
	Version     int    `json:"version,omitempty" jsonschema:"Specific version number (0 or omitted for latest)"`
}

func registerArtifactReadTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "artifact_read",
		Description: "Read a versioned Living Artifact (@vN or latest) along with SHA-256 hash and taint status.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactReadInput) (*mcp.CallToolResult, sqlite.ArtifactResult, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, sqlite.ArtifactResult{}, err
		}
		in.WorkspaceID = ws
		res, err := store.ReadArtifact(ctx, in.WorkspaceID, in.ArtifactID, in.Version)
		if err != nil {
			return nil, sqlite.ArtifactResult{}, err
		}
		return textResult(res.Content), res, nil
	})
}

// 5. artifact_patch
type ArtifactPatchInput struct {
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID         string `json:"task_id,omitempty" jsonschema:"Associated task ID"`
	ArtifactID     string `json:"artifact_id,omitempty" jsonschema:"Artifact ID (auto-generated on create if omitted)"`
	Kind           string `json:"kind,omitempty" jsonschema:"spec | patch | doc | json | test_report"`
	Title          string `json:"title,omitempty" jsonschema:"Human-readable artifact title"`
	MimeType       string `json:"mime_type,omitempty" jsonschema:"MIME type (default text/markdown)"`
	BaseVersion    int    `json:"base_version,omitempty" jsonschema:"Expected latest version for optimistic concurrency (0 on create)"`
	PatchFormat    string `json:"patch_format,omitempty" jsonschema:"replace | unified_diff | json_patch"`
	Content        string `json:"content" jsonschema:"Full content or patch payload"`
	AuthorID       string `json:"author_id" jsonschema:"Author agent or human ID"`
	TrustTier      string `json:"trust_tier,omitempty" jsonschema:"T0_UNTRUSTED | T1_SANDBOXED | T2_PRIVILEGED"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

func registerArtifactPatchTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "artifact_patch",
		Description: "Create v1 or append vN+1 of a versioned Living Artifact with optimistic concurrency (base_version), SHA-256 integrity hash, and sticky taint propagation.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactPatchInput) (*mcp.CallToolResult, sqlite.ArtifactResult, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, sqlite.ArtifactResult{}, err
		}
		in.WorkspaceID = ws
		res, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
			WorkspaceID: in.WorkspaceID,
			TaskID:      in.TaskID,
			ArtifactID:  in.ArtifactID,
			Kind:        in.Kind,
			Title:       in.Title,
			MimeType:    in.MimeType,
			BaseVersion: in.BaseVersion,
			PatchFormat: in.PatchFormat,
			Content:     in.Content,
			Actor: core.Actor{
				Kind:      core.ActorAgent,
				ID:        in.AuthorID,
				TrustTier: trustTierOrDefault(in.TrustTier),
			},
			IdempotencyKey: in.IdempotencyKey,
		})
		if err != nil {
			return nil, sqlite.ArtifactResult{}, err
		}
		return textResult(fmt.Sprintf("Saved %s@v%d (sha256=%s, tainted=%v)", res.ArtifactID, res.Version, res.SHA256[:12], res.Tainted)), res, nil
	})
}

// 6. lease_acquire
type LeaseAcquireInput struct {
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	ResourceURI    string `json:"resource_uri" jsonschema:"Resource URI (e.g. file://src/auth.go)"`
	HolderID       string `json:"holder_id" jsonschema:"Agent ID acquiring the lease"`
	TaskID         string `json:"task_id" jsonschema:"Associated task ID"`
	TrustTier      string `json:"trust_tier,omitempty" jsonschema:"T0_UNTRUSTED | T1_SANDBOXED | T2_PRIVILEGED"`
	TTLMs          int64  `json:"ttl_ms,omitempty" jsonschema:"TTL in milliseconds (default 120000)"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

func registerLeaseAcquireTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "lease_acquire",
		Description: "Acquire a TTL-based advisory lease on a file path or resource URI, returning a monotonic fencing token.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in LeaseAcquireInput) (*mcp.CallToolResult, core.LeaseAcquiredPayload, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, core.LeaseAcquiredPayload{}, err
		}
		in.WorkspaceID = ws
		lease, err := store.AcquireLease(ctx, in.WorkspaceID, in.ResourceURI, in.HolderID, in.TaskID, trustTierOrDefault(in.TrustTier), in.TTLMs, in.IdempotencyKey)
		if err != nil {
			return nil, core.LeaseAcquiredPayload{}, err
		}
		return textResult(fmt.Sprintf("Acquired lease on %s (fence %d, expires %s)", lease.ResourceURI, lease.FencingToken, lease.ExpiresAt)), lease, nil
	})
}

// 7. lease_release
type LeaseReleaseInput struct {
	WorkspaceID    string `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	ResourceURI    string `json:"resource_uri" jsonschema:"Resource URI to release"`
	HolderID       string `json:"holder_id" jsonschema:"Agent ID owning the lease"`
	Reason         string `json:"reason,omitempty" jsonschema:"done | abort | handoff"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type LeaseReleaseOutput struct {
	Released    bool   `json:"released"`
	ResourceURI string `json:"resource_uri"`
}

func registerLeaseReleaseTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "lease_release",
		Description: "Release an active advisory lease owned by the calling agent.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in LeaseReleaseInput) (*mcp.CallToolResult, LeaseReleaseOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, LeaseReleaseOutput{}, err
		}
		in.WorkspaceID = ws
		if err := store.ReleaseLease(ctx, in.WorkspaceID, in.ResourceURI, in.HolderID, in.Reason, in.IdempotencyKey); err != nil {
			return nil, LeaseReleaseOutput{}, err
		}
		return textResult(fmt.Sprintf("Released lease on %s", in.ResourceURI)), LeaseReleaseOutput{Released: true, ResourceURI: in.ResourceURI}, nil
	})
}

// 8. handoff_request
type HandoffRequestInput struct {
	WorkspaceID     string             `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID          string             `json:"task_id" jsonschema:"Task ID being handed off"`
	FromAgent       string             `json:"from_agent" jsonschema:"Sending agent ID"`
	ToAgent         string             `json:"to_agent" jsonschema:"Target agent ID"`
	ActorTier       string             `json:"actor_tier,omitempty" jsonschema:"Sending agent trust tier"`
	TargetTrustTier string             `json:"target_trust_tier,omitempty" jsonschema:"Target agent/action trust tier (blocks T2 if tainted)"`
	Reason          string             `json:"reason,omitempty" jsonschema:"Short reason for handoff"`
	ArtifactRefs    []core.ArtifactRef `json:"artifact_refs,omitempty" jsonschema:"Referenced artifacts"`
	IdempotencyKey  string             `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

func registerHandoffRequestTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "handoff_request",
		Description: "Delegate the next step of a task to another agent. Automatically enforces max_hops, max_turns, ping-pong deadlock detection, and T2 taint boundary gates.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HandoffRequestInput) (*mcp.CallToolResult, sqlite.HandoffResult, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, sqlite.HandoffResult{}, err
		}
		in.WorkspaceID = ws
		res, err := store.RequestHandoff(ctx, sqlite.HandoffParams{
			WorkspaceID:     in.WorkspaceID,
			TaskID:          in.TaskID,
			FromAgent:       in.FromAgent,
			ToAgent:         in.ToAgent,
			ActorTier:       trustTierOrDefault(in.ActorTier),
			TargetTrustTier: core.TrustTier(in.TargetTrustTier),
			Reason:          in.Reason,
			ArtifactRefs:    in.ArtifactRefs,
			IdempotencyKey:  in.IdempotencyKey,
		})
		if err != nil {
			return nil, sqlite.HandoffResult{}, err
		}
		if !res.Allowed {
			return textResult(fmt.Sprintf("Handoff paused at Human Gate %s (%s): %s", res.GateID, res.GateReason, res.Summary)), res, nil
		}
		return textResult(fmt.Sprintf("Handoff accepted -> %s (hop %d)", in.ToAgent, res.HopCount)), res, nil
	})
}

// 9. gate_escalate
type GateEscalateInput struct {
	WorkspaceID    string   `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	TaskID         string   `json:"task_id" jsonschema:"Task ID to pause"`
	AgentID        string   `json:"agent_id" jsonschema:"Calling agent ID"`
	Reason         string   `json:"reason,omitempty" jsonschema:"budget_exceeded | hop_limit | taint_boundary | destructive_action | deadlock | agent_requested"`
	Severity       string   `json:"severity,omitempty" jsonschema:"info | warning | critical"`
	Summary        string   `json:"summary" jsonschema:"Clear explanation of why human input is needed"`
	Options        []string `json:"options,omitempty" jsonschema:"Suggested human decisions"`
	IdempotencyKey string   `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type GateEscalateOutput struct {
	GateID string `json:"gate_id"`
}

func registerGateEscalateTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "gate_escalate",
		Description: "Pause autonomous execution on a task and open a structured Human-on-the-Loop Gate.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GateEscalateInput) (*mcp.CallToolResult, GateEscalateOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, GateEscalateOutput{}, err
		}
		in.WorkspaceID = ws
		gateID, err := store.EscalateGate(ctx, sqlite.EscalateGateParams{
			WorkspaceID:    in.WorkspaceID,
			TaskID:         in.TaskID,
			AgentID:        in.AgentID,
			Reason:         in.Reason,
			Severity:       in.Severity,
			Summary:        in.Summary,
			Options:        in.Options,
			IdempotencyKey: in.IdempotencyKey,
		})
		if err != nil {
			return nil, GateEscalateOutput{}, err
		}
		return textResult(fmt.Sprintf("Opened Human Gate %s on task %s", gateID, in.TaskID)), GateEscalateOutput{GateID: gateID}, nil
	})
}

// 10. thread_post
type ThreadPostInput struct {
	WorkspaceID    string             `json:"workspace_id,omitempty" jsonschema:"Workspace ID (defaults to 'default')"`
	ThreadID       string             `json:"thread_id,omitempty" jsonschema:"Thread ID (default thread_general)"`
	TaskID         string             `json:"task_id,omitempty" jsonschema:"Optional linked task ID"`
	AuthorID       string             `json:"author_id" jsonschema:"Posting agent or human ID"`
	TrustTier      string             `json:"trust_tier,omitempty" jsonschema:"T0_UNTRUSTED | T1_SANDBOXED | T2_PRIVILEGED"`
	Body           string             `json:"body" jsonschema:"Concise coordination message or decision statement"`
	Lane           string             `json:"lane,omitempty" jsonschema:"Optional subagent lane tag attributing this reply"`
	Mentions       []string           `json:"mentions,omitempty" jsonschema:"Mentioned agent IDs"`
	ArtifactRefs   []core.ArtifactRef `json:"artifact_refs,omitempty" jsonschema:"Referenced artifacts"`
	PinDecision    bool               `json:"pin_decision,omitempty" jsonschema:"If true, pins this body as a durable decision"`
	DecisionScope  string             `json:"decision_scope,omitempty" jsonschema:"workspace | thread | task"`
	Rationale      string             `json:"rationale,omitempty" jsonschema:"Rationale if pin_decision is true"`
	IdempotencyKey string             `json:"idempotency_key,omitempty" jsonschema:"Optional idempotency key"`
}

type ThreadPostOutput struct {
	MessageID string `json:"message_id"`
}

func registerThreadPostTool(s *mcp.Server, store *sqlite.Store, opts Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "thread_post",
		Description: "Post a concise coordination note referencing artifacts, optionally pinning it as a durable decision.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ThreadPostInput) (*mcp.CallToolResult, ThreadPostOutput, error) {
		ws, err := authorizeWorkspace(ctx, req, opts, in.WorkspaceID)
		if err != nil {
			return nil, ThreadPostOutput{}, err
		}
		in.WorkspaceID = ws
		msgID, err := store.PostThread(ctx, sqlite.ThreadPostParams{
			WorkspaceID:    in.WorkspaceID,
			ThreadID:       in.ThreadID,
			TaskID:         in.TaskID,
			AuthorID:       in.AuthorID,
			TrustTier:      trustTierOrDefault(in.TrustTier),
			Body:           in.Body,
			Lane:           in.Lane,
			Mentions:       in.Mentions,
			ArtifactRefs:   in.ArtifactRefs,
			PinDecision:    in.PinDecision,
			DecisionScope:  in.DecisionScope,
			Rationale:      in.Rationale,
			IdempotencyKey: in.IdempotencyKey,
		})
		if err != nil {
			return nil, ThreadPostOutput{}, err
		}
		return textResult(fmt.Sprintf("Posted message %s (pinned=%v)", msgID, in.PinDecision)), ThreadPostOutput{MessageID: msgID}, nil
	})
}
