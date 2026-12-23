package demo

import (
	"context"
	"fmt"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

// SeedResult summarizes the outcome of Seed.
type SeedResult struct {
	WorkspaceID   string  `json:"workspace_id"`
	AlreadySeeded bool    `json:"already_seeded"`
	Tasks         int     `json:"tasks"`
	Artifacts     int     `json:"artifacts"`
	OpenGates     int     `json:"open_gates"`
	ResolvedGates int     `json:"resolved_gates"`
	ActiveLeases  int     `json:"active_leases"`
	EventCount    int64   `json:"event_count"`
	TotalSpendUSD float64 `json:"total_spend_usd"`
}

// Seed populates workspaceID (default "demo") with a realistic, showcase-ready
// multi-agent scenario covering T0->T2 taint gating, isolated worktree diffs,
// blind debate forks, ping-pong deadlock protection, spend tracking, and an
// audited resolved gate. Safe to call repeatedly: if the workspace already has
// events, it returns AlreadySeeded=true without creating duplicate data.
func Seed(ctx context.Context, store *sqlite.Store, workspaceID string) (SeedResult, error) {
	if workspaceID == "" {
		workspaceID = "demo"
	}

	stats, err := store.WorkspaceStats(ctx, workspaceID)
	if err != nil {
		return SeedResult{}, fmt.Errorf("check workspace stats: %w", err)
	}
	if stats.EventCount > 0 {
		return summarize(ctx, store, workspaceID, true)
	}

	// ── Scenario A: T0_UNTRUSTED spec -> T1 codex patch v1..v2 -> zcode review -> taint_boundary gate
	if _, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID: workspaceID,
		ArtifactID:  "spec-ratelimit",
		Kind:        "spec",
		Title:       "Token-Bucket Rate Limiter Spec",
		MimeType:    "text/markdown",
		BaseVersion: 0,
		PatchFormat: "replace",
		Content: "# Token-Bucket Rate Limiter Spec\n\n" +
			"- Limit: **100 req/min** per client IP (burst **20**)\n" +
			"- Return HTTP `429 Too Many Requests` when depleted\n" +
			"- Emit `X-RateLimit-Remaining` on both `200` and `429` responses\n" +
			"- Guard bucket map with `sync.Mutex` for concurrent access\n" +
			"- Pass `go test -race ./...` before merge\n",
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:chatgpt-web", TrustTier: core.TrustT0Untrusted},
		IdempotencyKey: "seed-spec-ratelimit",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed spec: %w", err)
	}

	if _, err := store.PostThread(ctx, sqlite.ThreadPostParams{
		WorkspaceID:    workspaceID,
		ThreadID:       "thread_general",
		AuthorID:       "agent:chatgpt-web",
		TrustTier:      core.TrustT0Untrusted,
		Body:           "Use token-bucket rate limiter (100 req/min per IP, burst 20) returning 429 + X-RateLimit-Remaining",
		PinDecision:    true,
		DecisionScope:  "workspace",
		Rationale:      "Bounded memory overhead and predictable burst allowance",
		IdempotencyKey: "seed-decision-ratelimit",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed decision: %w", err)
	}

	_, t1, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: workspaceID,
		Title:       "Implement token-bucket rate limiter",
		Contract: core.HandoffContract{
			Goal:               "Implement HTTP middleware matching spec-ratelimit@v1 with concurrency-safe tests",
			Inputs:             []core.ArtifactRef{{ArtifactID: "spec-ratelimit", Version: 1}},
			AcceptanceCriteria: []string{"go test -race ./...", "X-RateLimit-Remaining header set"},
			PreferredAgent:     "codex",
			Budget:             core.Budget{MaxHops: 6, MaxTurns: 15, MaxCostUSD: 2.50},
		},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:chatgpt-web", TrustTier: core.TrustT0Untrusted},
		IdempotencyKey: "seed-task-t1",
	})
	if err != nil {
		return SeedResult{}, fmt.Errorf("seed t1: %w", err)
	}

	_, t2, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: workspaceID,
		Title:       "Cross-model security review",
		Contract: core.HandoffContract{
			Goal:           "Audit mutex locking, refill math, and header emission across edge cases",
			DependsOn:      []string{t1},
			PreferredAgent: "zcode",
			Budget:         core.Budget{MaxHops: 6, MaxTurns: 15, MaxCostUSD: 1.50},
		},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:antigravity", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "seed-task-t2",
	})
	if err != nil {
		return SeedResult{}, fmt.Errorf("seed t2: %w", err)
	}

	_, t3, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: workspaceID,
		Title:       "Merge patch & tag release",
		Contract: core.HandoffContract{
			Goal:           "Promote verified middleware patch to main branch and cut release tag",
			DependsOn:      []string{t2},
			PreferredAgent: "antigravity",
			Budget:         core.Budget{MaxHops: 4, MaxTurns: 8, MaxCostUSD: 1.00},
		},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:antigravity", TrustTier: core.TrustT2Privileged},
		IdempotencyKey: "seed-task-t3",
	})
	if err != nil {
		return SeedResult{}, fmt.Errorf("seed t3: %w", err)
	}

	// 24h TTL so demo workspaces keep active leases visible across screenshots
	const demoLeaseTTLMs = int64(24 * 60 * 60 * 1000)

	if _, err := store.ClaimTask(ctx, workspaceID, t1, "agent:codex", core.TrustT1Sandboxed, demoLeaseTTLMs, ".relaymesh/worktrees/ratelimit-codex", "seed-claim-t1"); err != nil {
		return SeedResult{}, fmt.Errorf("claim t1: %w", err)
	}
	if _, err := store.AcquireLease(ctx, workspaceID, "file://internal/middleware/ratelimit.go", "agent:codex", t1, core.TrustT1Sandboxed, demoLeaseTTLMs, "seed-lease-rl"); err != nil {
		return SeedResult{}, fmt.Errorf("acquire lease: %w", err)
	}

	const v1Code = `package middleware

import (
	"net/http"
	"time"
)

type Bucket struct {
	tokens int
	last   time.Time
}

type RateLimiter struct {
	buckets map[string]*Bucket
	burst   int
}

func NewRateLimiter(burst int) *RateLimiter {
	return &RateLimiter{
		buckets: make(map[string]*Bucket),
		burst:   burst,
	}
}

func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := rl.buckets[r.RemoteAddr]
		if b == nil {
			b = &Bucket{tokens: rl.burst, last: time.Now()}
			rl.buckets[r.RemoteAddr] = b
		}
		if b.tokens <= 0 {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		b.tokens--
		next.ServeHTTP(w, r)
	})
}
`
	const v2Code = `package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

type Bucket struct {
	tokens float64
	last   time.Time
}

type RateLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*Bucket
	burst      float64
	refillRate float64 // tokens/sec (100 req/min = 1.667/s)
}

func NewRateLimiter(burst int, perMinute float64) *RateLimiter {
	return &RateLimiter{
		buckets:    make(map[string]*Bucket),
		burst:      float64(burst),
		refillRate: perMinute / 60.0,
	}
}

func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rl.mu.Lock()
		now := time.Now()
		b := rl.buckets[r.RemoteAddr]
		if b == nil {
			b = &Bucket{tokens: rl.burst, last: now}
			rl.buckets[r.RemoteAddr] = b
		} else {
			elapsed := now.Sub(b.last).Seconds()
			b.tokens = min(rl.burst, b.tokens+elapsed*rl.refillRate)
			b.last = now
		}
		if b.tokens < 1 {
			rl.mu.Unlock()
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		b.tokens--
		remaining := int(b.tokens)
		rl.mu.Unlock()

		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		next.ServeHTTP(w, r)
	})
}
`

	if _, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID:    workspaceID,
		TaskID:         t1,
		ArtifactID:     "patch-ratelimit",
		Kind:           "patch",
		Title:          "middleware/ratelimit.go",
		MimeType:       "text/x-go",
		BaseVersion:    0,
		PatchFormat:    "replace",
		Content:        v1Code,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "seed-patch-v1",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed patch v1: %w", err)
	}
	if _, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID:    workspaceID,
		TaskID:         t1,
		ArtifactID:     "patch-ratelimit",
		Kind:           "patch",
		Title:          "middleware/ratelimit.go",
		MimeType:       "text/x-go",
		BaseVersion:    1,
		PatchFormat:    "replace",
		Content:        v2Code,
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "seed-patch-v2",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed patch v2: %w", err)
	}

	_, _, _ = store.RecordTaskSpend(ctx, workspaceID, t1, "agent:codex", 0.18)

	if _, err := store.RequestHandoff(ctx, sqlite.HandoffParams{
		WorkspaceID:     workspaceID,
		TaskID:          t1,
		FromAgent:       "codex",
		ToAgent:         "zcode",
		ActorTier:       core.TrustT1Sandboxed,
		TargetTrustTier: core.TrustT1Sandboxed,
		Reason:          "Ready for cross-model review",
		ArtifactRefs:    []core.ArtifactRef{{ArtifactID: "patch-ratelimit", Version: 2}},
		IdempotencyKey:  "seed-ho-t1-zcode",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed handoff 1: %w", err)
	}

	if _, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID: workspaceID,
		TaskID:      t1,
		ArtifactID:  "review-ratelimit",
		Kind:        "doc",
		Title:       "ZCode Security Review",
		MimeType:    "text/markdown",
		BaseVersion: 0,
		PatchFormat: "replace",
		Content: "# Cross-Model Review: patch-ratelimit@v2\n\n" +
			"- Verdict: **APPROVED** (T1 checks pass)\n" +
			"- `sync.Mutex` guards `buckets` map against concurrent writes\n" +
			"- Refill math capped at `burst` prevents unbounded token growth\n" +
			"- `X-RateLimit-Remaining` emitted on both `200` and `429` responses\n" +
			"- Promotion to `T2_PRIVILEGED` merge pauses on `T0_UNTRUSTED` lineage\n",
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:zcode", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "seed-review-ratelimit",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed review: %w", err)
	}

	_, _, _ = store.RecordTaskSpend(ctx, workspaceID, t1, "agent:zcode", 0.11)

	// Deterministic T0 -> T2 taint boundary gate
	if _, err := store.RequestHandoff(ctx, sqlite.HandoffParams{
		WorkspaceID:     workspaceID,
		TaskID:          t1,
		FromAgent:       "zcode",
		ToAgent:         "antigravity",
		ActorTier:       core.TrustT1Sandboxed,
		TargetTrustTier: core.TrustT2Privileged,
		Reason:          "Merge verified patch to main and tag release",
		ArtifactRefs: []core.ArtifactRef{
			{ArtifactID: "patch-ratelimit", Version: 2},
			{ArtifactID: "review-ratelimit", Version: 1},
		},
		IdempotencyKey: "seed-ho-taint-gate",
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed taint gate: %w", err)
	}

	// ── Scenario B: Blind Debate Fork on T2
	_, _, _ = store.RecordTaskSpend(ctx, workspaceID, t2, "agent:zcode", 0.07)
	if _, err := store.ForkTask(ctx, workspaceID, t2, "debate", []string{"codex", "zcode", "muse"}, 0, core.Actor{
		Kind:      core.ActorHuman,
		ID:        "human:operator",
		TrustTier: core.TrustT1Sandboxed,
	}); err != nil {
		return SeedResult{}, fmt.Errorf("seed debate fork: %w", err)
	}

	// ── Scenario C: Ping-pong deadlock gate on T4 + resolved audit gate on T3
	_, t4, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: workspaceID,
		Title:       "Harden OAuth2 PKCE token store",
		Contract: core.HandoffContract{
			Goal:           "Add strict audience validation and replay protection for authorization codes",
			PreferredAgent: "codex",
			Budget:         core.Budget{MaxHops: 6, MaxTurns: 15, MaxCostUSD: 2.00},
		},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "agent:antigravity", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "seed-task-t4",
	})
	if err != nil {
		return SeedResult{}, fmt.Errorf("seed t4: %w", err)
	}
	_, _, _ = store.RecordTaskSpend(ctx, workspaceID, t4, "agent:codex", 0.06)

	bounces := [][2]string{
		{"codex", "zcode"},
		{"zcode", "codex"},
		{"codex", "zcode"},
		{"zcode", "codex"},
		{"codex", "zcode"},
	}
	for i, pair := range bounces {
		res, err := store.RequestHandoff(ctx, sqlite.HandoffParams{
			WorkspaceID:     workspaceID,
			TaskID:          t4,
			FromAgent:       pair[0],
			ToAgent:         pair[1],
			ActorTier:       core.TrustT1Sandboxed,
			TargetTrustTier: core.TrustT1Sandboxed,
			Reason:          fmt.Sprintf("Disagreement on nonce rotation strategy (round %d)", i+1),
			IdempotencyKey:  fmt.Sprintf("seed-bounce-%d", i+1),
		})
		if err != nil {
			return SeedResult{}, fmt.Errorf("seed bounce %d: %w", i+1, err)
		}
		if !res.Allowed {
			break
		}
	}

	escGate, err := store.EscalateGate(ctx, sqlite.EscalateGateParams{
		WorkspaceID:    workspaceID,
		TaskID:         t3,
		AgentID:        "agent:antigravity",
		Reason:         "agent_requested",
		Severity:       "info",
		Summary:        "Confirm staging environment freeze window before release cut",
		IdempotencyKey: "seed-esc-resolved",
	})
	if err != nil {
		return SeedResult{}, fmt.Errorf("seed escalated gate: %w", err)
	}
	if err := store.ResolveGate(ctx, workspaceID, escGate, "human:lead", "approve", "Freeze window cleared for v0.1.0", "seed-resolve-esc"); err != nil {
		return SeedResult{}, fmt.Errorf("resolve seeded gate: %w", err)
	}

	return summarize(ctx, store, workspaceID, false)
}

func summarize(ctx context.Context, store *sqlite.Store, workspaceID string, alreadySeeded bool) (SeedResult, error) {
	stats, _ := store.WorkspaceStats(ctx, workspaceID)
	tasks, _ := store.ListTasks(ctx, workspaceID)
	artifacts, _ := store.ListArtifacts(ctx, workspaceID)
	openGates, _ := store.ListGates(ctx, workspaceID, "open")
	resolvedGates, _ := store.ListGates(ctx, workspaceID, "resolved")
	leases, _ := store.ListActiveLeases(ctx, workspaceID)
	var totalSpend float64
	for _, t := range tasks {
		totalSpend += t.CostUSD
	}
	return SeedResult{
		WorkspaceID:   workspaceID,
		AlreadySeeded: alreadySeeded,
		Tasks:         len(tasks),
		Artifacts:     len(artifacts),
		OpenGates:     len(openGates),
		ResolvedGates: len(resolvedGates),
		ActiveLeases:  len(leases),
		EventCount:    stats.EventCount,
		TotalSpendUSD: totalSpend,
	}, nil
}
