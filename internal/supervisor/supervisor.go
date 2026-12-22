package supervisor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	"github.com/mikky00B/RelayMesh/internal/worktree"
)

// Config configures the goroutine Wake-Up Supervisor and TTL Lease Reaper.
type Config struct {
	WorkspaceID       string
	RepoRoot          string
	MCPURL            string
	PollInterval      time.Duration
	LeaseReapInterval time.Duration
	MaxWakeRetries    int
	RetryBaseDelay    time.Duration
}

// Supervisor monitors runnable DAG tasks, provisions isolated Git worktrees,
// compiles Scoped Briefs, dispatches autonomous adapter wake-ups with backoff,
// and reaps expired TTL leases.
type Supervisor struct {
	store *sqlite.Store
	reg   *adapter.Registry
	wt    *worktree.Manager
	cfg   Config

	mu     sync.Mutex
	active map[string]string // task_id -> run_ref (or "pull_notified")
}

// New constructs a Supervisor. If cfg.RepoRoot is non-empty, a worktree.Manager is initialized.
func New(store *sqlite.Store, reg *adapter.Registry, cfg Config) *Supervisor {
	if cfg.WorkspaceID == "" {
		cfg.WorkspaceID = "default"
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 1 * time.Second
	}
	if cfg.LeaseReapInterval <= 0 {
		cfg.LeaseReapInterval = 5 * time.Second
	}
	if cfg.MaxWakeRetries <= 0 {
		cfg.MaxWakeRetries = 3
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = 200 * time.Millisecond
	}
	var wtMgr *worktree.Manager
	if cfg.RepoRoot != "" {
		wtMgr = worktree.NewManager(cfg.RepoRoot)
	}
	return &Supervisor{
		store:  store,
		reg:    reg,
		wt:     wtMgr,
		cfg:    cfg,
		active: make(map[string]string),
	}
}

// Run starts the DAG poll loop and TTL lease reaper until ctx is cancelled.
func (s *Supervisor) Run(ctx context.Context) error {
	pollTicker := time.NewTicker(s.cfg.PollInterval)
	reapTicker := time.NewTicker(s.cfg.LeaseReapInterval)
	defer pollTicker.Stop()
	defer reapTicker.Stop()

	slog.Info("supervisor started", "workspace", s.cfg.WorkspaceID, "repo", s.cfg.RepoRoot, "mcp_url", s.cfg.MCPURL)
	for {
		select {
		case <-ctx.Done():
			slog.Info("supervisor stopping")
			return nil
		case <-reapTicker.C:
			if n, err := s.store.ReapExpiredLeases(ctx, s.cfg.WorkspaceID); err != nil {
				slog.Error("lease reap failed", "err", err)
			} else if n > 0 {
				slog.Info("reaped expired leases", "count", n)
			}
		case <-pollTicker.C:
			if _, err := s.StepOnce(ctx); err != nil {
				slog.Error("supervisor step failed", "err", err)
			}
		}
	}
}

// MarkDone clears a task from the in-flight dispatch map so it can be cleanly finished or re-dispatched.
func (s *Supervisor) MarkDone(taskID string) {
	s.mu.Lock()
	delete(s.active, taskID)
	s.mu.Unlock()
}

// StepOnce performs one deterministic pass: reaps expired leases and dispatches
// all newly runnable DAG tasks not currently in flight. Returns count dispatched.
func (s *Supervisor) StepOnce(ctx context.Context) (int, error) {
	if _, err := s.store.ReapExpiredLeases(ctx, s.cfg.WorkspaceID); err != nil {
		return 0, err
	}
	runnable, err := s.store.ListRunnableTasks(ctx, s.cfg.WorkspaceID)
	if err != nil {
		return 0, err
	}

	dispatched := 0
	for _, task := range runnable {
		s.mu.Lock()
		_, busy := s.active[task.TaskID]
		s.mu.Unlock()
		if busy {
			continue
		}

		if err := s.dispatchTask(ctx, task); err != nil {
			slog.Error("dispatch task failed", "task_id", task.TaskID, "err", err)
			continue
		}
		dispatched++
	}
	return dispatched, nil
}

func (s *Supervisor) resolveAdapter(task core.TaskSummary) adapter.AgentAdapter {
	candidates := []string{task.AssignedAgent, task.Contract.PreferredAgent}
	for _, id := range candidates {
		if id == "" {
			continue
		}
		if adp, ok := s.reg.Get(id); ok {
			return adp
		}
	}
	if gen, ok := s.reg.Get("mcp-generic"); ok {
		return gen
	}
	all := s.reg.All()
	if len(all) > 0 {
		return all[0]
	}
	return nil
}

func (s *Supervisor) dispatchTask(ctx context.Context, task core.TaskSummary) error {
	adp := s.resolveAdapter(task)
	if adp == nil {
		return fmt.Errorf("no adapters registered to run task %s", task.TaskID)
	}
	manifest := adp.Manifest()

	briefMD, _, _, err := s.store.BuildBrief(ctx, s.cfg.WorkspaceID, manifest.ID, task.TaskID, true)
	if err != nil {
		return fmt.Errorf("compile brief: %w", err)
	}

	briefArtID := "brief_" + task.TaskID
	var briefVer int
	if existing, err := s.store.ReadArtifact(ctx, s.cfg.WorkspaceID, briefArtID, 0); err == nil {
		briefVer = existing.Version
	}
	briefArt, err := s.store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID: s.cfg.WorkspaceID,
		TaskID:      task.TaskID,
		ArtifactID:  briefArtID,
		Kind:        "doc",
		Title:       fmt.Sprintf("Scoped Brief for %s (%s)", task.TaskID, manifest.ID),
		BaseVersion: briefVer,
		Content:     briefMD,
		Actor:       core.Actor{Kind: core.ActorSystem, ID: "system:supervisor", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		return fmt.Errorf("save brief artifact: %w", err)
	}
	briefRef := fmt.Sprintf("%s@v%d", briefArt.ArtifactID, briefArt.Version)

	wtPath := ""
	if s.wt != nil && manifest.SupportsWorktrees && adp.CanWakeAutonomously() {
		sb, err := s.wt.Provision(ctx, task.TaskID, manifest.ID)
		if err != nil {
			return fmt.Errorf("provision worktree: %w", err)
		}
		wtPath = sb.Path
	}

	wakeupID := core.NewID("wk")
	if err := s.store.RecordWakeupDispatched(ctx, s.cfg.WorkspaceID, core.WakeupDispatchedPayload{
		WakeupID:        wakeupID,
		AgentID:         manifest.ID,
		TaskID:          task.TaskID,
		Adapter:         manifest.AdapterName,
		Transport:       string(manifest.WakeMode),
		BriefArtifactID: briefRef,
	}); err != nil {
		return err
	}

	if !adp.CanWakeAutonomously() {
		_ = s.store.RecordWakeupFallback(ctx, s.cfg.WorkspaceID, core.WakeupFallbackPayload{
			WakeupID:            wakeupID,
			AgentID:             manifest.ID,
			TaskID:              task.TaskID,
			Reason:              "pull_mcp_only",
			NotificationChannel: "human_inbox",
		})
		s.mu.Lock()
		s.active[task.TaskID] = "pull_notified"
		s.mu.Unlock()
		return nil
	}

	payload := adapter.WakePayload{
		WakeupID:         wakeupID,
		WorkspaceID:      s.cfg.WorkspaceID,
		TaskID:           task.TaskID,
		BriefMarkdown:    briefMD,
		BriefArtifactRef: briefRef,
		WorktreePath:     wtPath,
		MCPURL:           s.cfg.MCPURL,
		ScopedToken:      core.NewID("tok"),
		TimeoutMs:        task.Contract.Budget.TimeoutMs,
	}

	var lastAck adapter.WakeAck
	var lastErr error
	delay := s.cfg.RetryBaseDelay
	for attempt := 0; attempt < s.cfg.MaxWakeRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
				delay *= 2
			}
		}
		ack, err := adp.Wake(ctx, payload)
		lastAck = ack
		lastErr = err
		if err == nil && ack.Accepted {
			_ = s.store.RecordWakeupAcked(ctx, s.cfg.WorkspaceID, task.TaskID, core.WakeupAckedPayload{
				WakeupID: wakeupID,
				AgentID:  manifest.ID,
				Accepted: true,
				RunRef:   ack.RunRef,
			})
			s.mu.Lock()
			s.active[task.TaskID] = ack.RunRef
			s.mu.Unlock()
			return nil
		}
	}

	reason := lastAck.FallbackReason
	if reason == "" && lastErr != nil {
		reason = lastErr.Error()
	}
	if reason == "" {
		reason = "wake_rejected"
	}
	_ = s.store.RecordWakeupFallback(ctx, s.cfg.WorkspaceID, core.WakeupFallbackPayload{
		WakeupID:            wakeupID,
		AgentID:             manifest.ID,
		TaskID:              task.TaskID,
		Reason:              reason,
		NotificationChannel: "human_inbox",
	})
	s.mu.Lock()
	s.active[task.TaskID] = "fallback_notified"
	s.mu.Unlock()
	return nil
}
