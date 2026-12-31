package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/security"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	"github.com/mikky00B/RelayMesh/internal/verifier"
	"github.com/mikky00B/RelayMesh/internal/worktree"
)

const (
	defaultRunTimeout            = 30 * time.Minute
	defaultWorktreePruneInterval = 5 * time.Minute
	// DefaultWorktreeRetention is the default retention window before inactive git worktrees are auto-pruned.
	DefaultWorktreeRetention = 1 * time.Hour
)

var (
	globalWorktreesMu sync.Mutex
	globalWorktrees   = make(map[string]int)
)

func trackGlobalWorktree(wtPath string, delta int) {
	if wtPath == "" {
		return
	}
	base := filepath.Base(wtPath)
	if base == "" || base == "." {
		return
	}
	globalWorktreesMu.Lock()
	next := globalWorktrees[base] + delta
	if next <= 0 {
		delete(globalWorktrees, base)
	} else {
		globalWorktrees[base] = next
	}
	globalWorktreesMu.Unlock()
}

func snapshotGlobalWorktrees() map[string]bool {
	globalWorktreesMu.Lock()
	defer globalWorktreesMu.Unlock()
	out := make(map[string]bool, len(globalWorktrees))
	for k, v := range globalWorktrees {
		if v > 0 {
			out[k] = true
		}
	}
	return out
}

// Config configures the goroutine Wake-Up Supervisor and TTL Lease Reaper.
type Config struct {
	WorkspaceID           string
	RepoRoot              string
	MCPURL                string
	PollInterval          time.Duration
	LeaseReapInterval     time.Duration
	MaxWakeRetries        int
	RetryBaseDelay        time.Duration
	RunTimeout            time.Duration
	WorktreeRetention     time.Duration // 0 disables auto-pruning; relayd serve defaults to DefaultWorktreeRetention (1h)
	WorktreePruneInterval time.Duration
	TaskTokenSecret       []byte
	VerifierChecks        []verifier.Check
}

// InFlightRun tracks an active wake-up run until it reaches a terminal event.
type InFlightRun struct {
	TaskID      string
	WakeupID    string
	AgentID     string
	Transport   string
	RunRef      string
	Worktree    string
	StartedAt   time.Time
	DispatchSeq int64
	Cancel      context.CancelFunc
}

// Supervisor monitors runnable DAG tasks, provisions isolated Git worktrees,
// compiles Scoped Briefs, dispatches autonomous adapter wake-ups with backoff,
// tracks run lifecycles to completion/failure/timeout, and reaps expired TTL leases.
type Supervisor struct {
	store *sqlite.Store
	reg   *adapter.Registry
	wt    *worktree.Manager
	cfg   Config

	mu                sync.Mutex
	active            map[string]*InFlightRun
	lastWorktreePrune time.Time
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
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = defaultRunTimeout
	}
	if cfg.WorktreePruneInterval <= 0 {
		cfg.WorktreePruneInterval = defaultWorktreePruneInterval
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
		active: make(map[string]*InFlightRun),
	}
}

// Run starts the DAG poll loop and TTL lease reaper until ctx is cancelled.
func (s *Supervisor) Run(ctx context.Context) error {
	pollTicker := time.NewTicker(s.cfg.PollInterval)
	reapTicker := time.NewTicker(s.cfg.LeaseReapInterval)
	defer pollTicker.Stop()
	defer reapTicker.Stop()

	slog.Info("supervisor started",
		"workspace", s.cfg.WorkspaceID,
		"repo", s.cfg.RepoRoot,
		"mcp_url", s.cfg.MCPURL,
		"run_timeout", s.cfg.RunTimeout,
		"worktree_retention", s.cfg.WorktreeRetention,
	)
	for {
		select {
		case <-ctx.Done():
			slog.Info("supervisor stopping", "workspace", s.cfg.WorkspaceID)
			return nil
		case <-reapTicker.C:
			if n, err := s.store.ReapExpiredLeases(ctx, s.cfg.WorkspaceID); err != nil {
				slog.Error("lease reap failed", "err", err)
			} else if n > 0 {
				slog.Info("reaped expired leases", "count", n)
			}
			s.maybePruneWorktrees(ctx)
		case <-pollTicker.C:
			if _, err := s.StepOnce(ctx); err != nil {
				slog.Error("supervisor step failed", "err", err)
			}
		}
	}
}

// MarkDone cancels any active run monitor for taskID and clears it from the in-flight map.
func (s *Supervisor) MarkDone(taskID string) {
	s.mu.Lock()
	run := s.active[taskID]
	delete(s.active, taskID)
	s.mu.Unlock()
	if run != nil {
		trackGlobalWorktree(run.Worktree, -1)
		if run.Cancel != nil {
			run.Cancel()
		}
	}
}

// InFlightCount returns the number of tasks currently tracked in flight.
func (s *Supervisor) InFlightCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.active)
}

// InFlightRuns returns a snapshot of all currently active runs.
func (s *Supervisor) InFlightRuns() []InFlightRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]InFlightRun, 0, len(s.active))
	for _, r := range s.active {
		if r != nil {
			cp := *r
			cp.Cancel = nil
			out = append(out, cp)
		}
	}
	return out
}

func (s *Supervisor) clearIfSame(taskID string, run *InFlightRun) {
	removed := false
	s.mu.Lock()
	if s.active[taskID] == run {
		delete(s.active, taskID)
		removed = true
	}
	s.mu.Unlock()
	if removed && run != nil {
		trackGlobalWorktree(run.Worktree, -1)
	}
}

func (s *Supervisor) maybePruneWorktrees(ctx context.Context) {
	if s.wt == nil || s.cfg.WorktreeRetention <= 0 {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if !s.lastWorktreePrune.IsZero() && now.Sub(s.lastWorktreePrune) < s.cfg.WorktreePruneInterval {
		s.mu.Unlock()
		return
	}
	s.lastWorktreePrune = now
	s.mu.Unlock()

	_, _ = s.PruneWorktrees(ctx)
}

// PruneWorktrees removes inactive git worktrees older than s.cfg.WorktreeRetention while preserving
// any worktree belonging to an in-flight run or non-terminal task across all workspaces in the store.
func (s *Supervisor) PruneWorktrees(ctx context.Context) (int, error) {
	if s.wt == nil || s.cfg.WorktreeRetention <= 0 {
		return 0, nil
	}
	activeDirs := snapshotGlobalWorktrees()
	for _, r := range s.InFlightRuns() {
		if r.Worktree != "" {
			activeDirs[filepath.Base(r.Worktree)] = true
		}
		if r.TaskID != "" && r.AgentID != "" {
			activeDirs[worktree.DirName(r.TaskID, r.AgentID)] = true
		}
	}

	existingDirs, _ := s.wt.List(ctx)
	workspaces, err := s.store.ListWorkspaces(ctx)
	if err != nil || len(workspaces) == 0 {
		workspaces = []string{s.cfg.WorkspaceID}
	}
	for _, ws := range workspaces {
		tasks, tErr := s.store.ListTasks(ctx, ws)
		if tErr != nil {
			continue
		}
		for _, t := range tasks {
			if t.State == core.TaskStateCompleted || t.State == core.TaskStateFailed || t.State == core.TaskStateCancelled {
				continue
			}
			if t.AssignedAgent != "" {
				activeDirs[worktree.DirName(t.TaskID, t.AssignedAgent)] = true
			}
			if t.Contract.PreferredAgent != "" {
				activeDirs[worktree.DirName(t.TaskID, t.Contract.PreferredAgent)] = true
			}
			prefix := worktree.TaskDirPrefix(t.TaskID)
			for _, d := range existingDirs {
				if strings.HasPrefix(d, prefix) {
					activeDirs[d] = true
				}
			}
		}
	}

	removed, err := s.wt.PruneInactive(ctx, activeDirs, s.cfg.WorktreeRetention)
	if err != nil {
		slog.Warn("worktree prune encountered error", "workspace", s.cfg.WorkspaceID, "err", err)
	}
	if removed > 0 {
		slog.Info("pruned inactive git worktrees",
			"workspace", s.cfg.WorkspaceID,
			"removed", removed,
			"retention", s.cfg.WorktreeRetention,
		)
	}
	return removed, err
}

// StepOnce performs one deterministic pass: reaps expired leases and dispatches
// all newly runnable DAG tasks not currently in flight. Returns count dispatched.
func (s *Supervisor) StepOnce(ctx context.Context) (int, error) {
	if _, err := s.store.ReapExpiredLeases(ctx, s.cfg.WorkspaceID); err != nil {
		return 0, err
	}
	s.maybePruneWorktrees(ctx)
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

func (s *Supervisor) resolveAdapter(ctx context.Context, task core.TaskSummary) (adapter.AgentAdapter, error) {
	targetID := strings.ToLower(strings.TrimSpace(task.AssignedAgent))
	if targetID == "" {
		targetID = strings.ToLower(strings.TrimSpace(task.Contract.PreferredAgent))
	}

	seats, _ := s.store.ListWorkspaceAgents(ctx, s.cfg.WorkspaceID)
	if targetID != "" {
		for _, seat := range seats {
			if seat.AgentID == targetID {
				return s.buildSeatAdapter(seat)
			}
		}
		if len(seats) > 0 {
			names := make([]string, 0, len(seats))
			for _, seat := range seats {
				names = append(names, seat.AgentID)
			}
			return nil, fmt.Errorf("no seat %q exists in workspace %q (configured seats: %s) — reassign the task or add the seat in Agents & Connect", targetID, s.cfg.WorkspaceID, strings.Join(names, ", "))
		}
		if adp, ok := s.reg.Get(targetID); ok {
			return adp, nil
		}
		return nil, fmt.Errorf("no adapter %q is registered for workspace %q — register an adapter seat or reassign the task", targetID, s.cfg.WorkspaceID)
	}

	// Capability-based routing when no explicit assignee/preferred seat is set.
	if len(task.Contract.RequiredCapabilities) > 0 {
		if len(seats) > 0 {
			var pullMatch *sqlite.WorkspaceAgent
			for i := range seats {
				if hasAllCapabilities(seats[i].Capabilities, task.Contract.RequiredCapabilities) {
					if seats[i].WakeMode != string(adapter.WakePullMCPOnly) {
						return s.buildSeatAdapter(seats[i])
					}
					if pullMatch == nil {
						pullMatch = &seats[i]
					}
				}
			}
			if pullMatch != nil {
				return s.buildSeatAdapter(*pullMatch)
			}
			return nil, fmt.Errorf("no seat in workspace %q satisfies required capabilities [%s] — add capabilities in Agents & Connect or assign a seat explicitly", s.cfg.WorkspaceID, strings.Join(task.Contract.RequiredCapabilities, ", "))
		}
		for _, a := range s.reg.All() {
			if hasAllCapabilities(a.Manifest().Capabilities, task.Contract.RequiredCapabilities) {
				return a, nil
			}
		}
		return nil, fmt.Errorf("no registered adapter satisfies required capabilities [%s]", strings.Join(task.Contract.RequiredCapabilities, ", "))
	}

	// Only when no explicit assignee/preferred agent or capability filter was set, pick a default seat.
	if len(seats) > 0 {
		return s.buildSeatAdapter(seats[0])
	}
	if gen, ok := s.reg.Get("mcp-generic"); ok {
		return gen, nil
	}
	all := s.reg.All()
	if len(all) > 0 {
		return all[0], nil
	}
	return nil, fmt.Errorf("no adapters registered to run task %s", task.TaskID)
}

func hasAllCapabilities(have, need []string) bool {
	if len(need) == 0 {
		return true
	}
	set := make(map[string]bool, len(have))
	for _, c := range have {
		set[strings.ToLower(strings.TrimSpace(c))] = true
	}
	for _, req := range need {
		key := strings.ToLower(strings.TrimSpace(req))
		if key != "" && !set[key] {
			return false
		}
	}
	return true
}

func (s *Supervisor) buildSeatAdapter(seat sqlite.WorkspaceAgent) (adapter.AgentAdapter, error) {
	manifest := adapter.Manifest{
		ID:                seat.AgentID,
		DisplayName:       seat.DisplayName,
		WakeMode:          adapter.WakeMode(seat.WakeMode),
		DefaultTrustTier:  core.TrustTier(seat.TrustTier),
		Capabilities:      seat.Capabilities,
		SupportsWorktrees: seat.WakeMode == string(adapter.WakePushCLI) || seat.WakeMode == string(adapter.WakePushRPC),
	}
	if manifest.DisplayName == "" {
		manifest.DisplayName = seat.AgentID
	}
	if manifest.DefaultTrustTier == "" {
		manifest.DefaultTrustTier = core.TrustT0Untrusted
	}

	if seat.WebhookURL != "" || seat.WakeMode == string(adapter.WakePushWebhook) {
		return adapters.NewWebhookAdapter(manifest, seat.WebhookURL), nil
	}
	if seat.WakeMode == string(adapter.WakePullMCPOnly) {
		return adapters.NewPullSeatAdapter(manifest), nil
	}
	if seat.Command != "" {
		return adapters.NewCustomCommandAdapter(manifest, seat.Command)
	}
	if base, ok := s.reg.Get(seat.Driver); ok {
		return adapters.CloneWithSeat(base, seat.AgentID, seat.DisplayName), nil
	}
	if base, ok := s.reg.Get(seat.AgentID); ok {
		return adapters.CloneWithSeat(base, seat.AgentID, seat.DisplayName), nil
	}
	return nil, fmt.Errorf("seat %q references unknown driver %q without a command or webhook_url", seat.AgentID, seat.Driver)
}

func (s *Supervisor) dispatchTask(ctx context.Context, task core.TaskSummary) error {
	adp, err := s.resolveAdapter(ctx, task)
	if err != nil {
		target := task.AssignedAgent
		if target == "" {
			target = task.Contract.PreferredAgent
		}
		_ = s.store.RecordWakeupFailed(ctx, s.cfg.WorkspaceID, core.WakeupFailedPayload{
			WakeupID:      core.NewID("wk"),
			AgentID:       target,
			TaskID:        task.TaskID,
			Reason:        "seat_not_found",
			OutputSummary: err.Error(),
		})
		_ = s.store.FailTask(ctx, s.cfg.WorkspaceID, task.TaskID, "system:supervisor", "seat_not_found", err.Error(), false, "")
		return err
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
		s.active[task.TaskID] = &InFlightRun{
			TaskID:    task.TaskID,
			WakeupID:  wakeupID,
			AgentID:   manifest.ID,
			Transport: string(manifest.WakeMode),
			RunRef:    "pull_notified",
			StartedAt: time.Now().UTC(),
		}
		s.mu.Unlock()
		return nil
	}

	timeout := s.cfg.RunTimeout
	if task.Contract.Budget.TimeoutMs > 0 {
		timeout = time.Duration(task.Contract.Budget.TimeoutMs) * time.Millisecond
	}
	dispatchSeq := s.store.MaxSeq(ctx, s.cfg.WorkspaceID)

	scopedToken := ""
	if len(s.cfg.TaskTokenSecret) > 0 {
		if tok, err := security.MintTaskToken(s.cfg.TaskTokenSecret, s.cfg.WorkspaceID, task.TaskID, manifest.ID, timeout+5*time.Minute); err == nil {
			scopedToken = tok
		}
	}
	payload := adapter.WakePayload{
		WakeupID:         wakeupID,
		WorkspaceID:      s.cfg.WorkspaceID,
		TaskID:           task.TaskID,
		BriefMarkdown:    briefMD,
		BriefArtifactRef: briefRef,
		WorktreePath:     wtPath,
		MCPURL:           s.cfg.MCPURL,
		ScopedToken:      scopedToken,
		TimeoutMs:        timeout.Milliseconds(),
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
			monitorCtx, cancel := context.WithTimeout(context.Background(), timeout)
			run := &InFlightRun{
				TaskID:      task.TaskID,
				WakeupID:    wakeupID,
				AgentID:     manifest.ID,
				Transport:   string(manifest.WakeMode),
				RunRef:      ack.RunRef,
				Worktree:    wtPath,
				StartedAt:   time.Now().UTC(),
				DispatchSeq: dispatchSeq,
				Cancel:      cancel,
			}
			s.mu.Lock()
			s.active[task.TaskID] = run
			s.mu.Unlock()
			trackGlobalWorktree(wtPath, 1)
			go s.monitorRun(monitorCtx, adp, run)
			return nil
		}
	}

	if wtPath != "" && s.wt != nil {
		// Wake failed/fell back before any run started; clean up unused worktree immediately so it never leaks.
		_ = s.wt.Cleanup(ctx, wtPath)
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
	s.active[task.TaskID] = &InFlightRun{
		TaskID:    task.TaskID,
		WakeupID:  wakeupID,
		AgentID:   manifest.ID,
		Transport: string(manifest.WakeMode),
		RunRef:    "fallback_notified",
		StartedAt: time.Now().UTC(),
	}
	s.mu.Unlock()
	return nil
}

func (s *Supervisor) monitorRun(ctx context.Context, adp adapter.AgentAdapter, run *InFlightRun) {
	defer func() {
		if run.Cancel != nil {
			run.Cancel()
		}
		s.clearIfSame(run.TaskID, run)
	}()

	if mon, ok := adp.(adapter.RunMonitor); ok {
		outcome, err := mon.WaitRun(ctx, run.RunRef)
		if errors.Is(err, adapter.ErrRunStatusUnsupported) {
			s.pollBlackboardRun(ctx, adp, run)
			return
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || outcome.Status == "timed_out" {
			_ = adp.Cancel(context.Background(), run.RunRef)
			outcome.RunRef = run.RunRef
			outcome.Status = "timed_out"
			outcome.Reason = "timeout"
			if outcome.DurationMs <= 0 {
				outcome.DurationMs = time.Since(run.StartedAt).Milliseconds()
			}
			s.finalizeRun(run, outcome)
			return
		}
		if errors.Is(ctx.Err(), context.Canceled) && outcome.Status != "completed" && outcome.Status != "failed" {
			// Explicitly cleared via MarkDone (e.g. task completed externally or verifier ran).
			return
		}
		if outcome.RunRef == "" {
			outcome.RunRef = run.RunRef
		}
		if outcome.DurationMs <= 0 {
			outcome.DurationMs = time.Since(run.StartedAt).Milliseconds()
		}
		if err != nil && outcome.Status == "" {
			outcome.Status = "failed"
			outcome.Reason = err.Error()
		}
		s.finalizeRun(run, outcome)
		return
	}

	s.pollBlackboardRun(ctx, adp, run)
}

func (s *Supervisor) pollBlackboardRun(ctx context.Context, adp adapter.AgentAdapter, run *InFlightRun) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			dur := time.Since(run.StartedAt).Milliseconds()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				_ = adp.Cancel(context.Background(), run.RunRef)
				s.finalizeRun(run, adapter.RunOutcome{
					RunRef:     run.RunRef,
					Status:     "timed_out",
					Reason:     "timeout",
					DurationMs: dur,
				})
			}
			return
		case <-ticker.C:
			task, err := s.store.GetTask(context.Background(), s.cfg.WorkspaceID, run.TaskID)
			if err != nil {
				continue
			}
			switch task.State {
			case core.TaskStateCompleted:
				s.finalizeRun(run, adapter.RunOutcome{
					RunRef:     run.RunRef,
					Status:     "completed",
					ExitCode:   0,
					DurationMs: time.Since(run.StartedAt).Milliseconds(),
				})
				return
			case core.TaskStateFailed, core.TaskStateCancelled:
				s.finalizeRun(run, adapter.RunOutcome{
					RunRef:     run.RunRef,
					Status:     "failed",
					Reason:     "task_" + task.State,
					DurationMs: time.Since(run.StartedAt).Milliseconds(),
				})
				return
			}
		}
	}
}

func (s *Supervisor) finalizeRun(run *InFlightRun, outcome adapter.RunOutcome) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer func() {
		if run.Worktree != "" {
			now := time.Now()
			_ = os.Chtimes(run.Worktree, now, now)
		}
	}()

	if outcome.Status == "completed" {
		summary := outcome.OutputSummary
		if summary == "" {
			summary = "agent run completed"
		}
		_ = s.store.RecordWakeupCompleted(ctx, s.cfg.WorkspaceID, core.WakeupCompletedPayload{
			WakeupID:      run.WakeupID,
			AgentID:       run.AgentID,
			TaskID:        run.TaskID,
			RunRef:        run.RunRef,
			Transport:     run.Transport,
			ExitCode:      outcome.ExitCode,
			DurationMs:    outcome.DurationMs,
			OutputSummary: outcome.OutputSummary,
		})

		task, err := s.store.GetTask(ctx, s.cfg.WorkspaceID, run.TaskID)
		if err != nil {
			return
		}
		if task.State == core.TaskStateQueued || task.State == core.TaskStateRunning || task.State == core.TaskStateLeased {
			if outcome.OutputSummary != "" {
				hasActivity, _ := s.store.HasAgentActivitySince(ctx, s.cfg.WorkspaceID, run.TaskID, run.AgentID, run.DispatchSeq)
				if !hasActivity {
					_, _ = s.store.PostThread(ctx, sqlite.ThreadPostParams{
						WorkspaceID: s.cfg.WorkspaceID,
						TaskID:      run.TaskID,
						AuthorID:    run.AgentID,
						TrustTier:   core.TrustT1Sandboxed,
						Body:        outcome.OutputSummary,
						IdempotencyKey: "sup-reply:" + run.WakeupID,
					})
				}
			}
			if len(s.cfg.VerifierChecks) > 0 {
				_, _ = verifier.RunChecks(ctx, s.store, s.cfg.WorkspaceID, run.TaskID, run.Worktree, s.cfg.VerifierChecks)
			} else {
				_ = s.store.CompleteTask(ctx, s.cfg.WorkspaceID, run.TaskID, run.AgentID, summary, nil, "sup-complete:"+run.WakeupID)
			}
		}
		return
	}

	reason := outcome.Reason
	if reason == "" {
		reason = outcome.Status
	}
	if reason == "" {
		reason = "failed"
	}
	_ = s.store.RecordWakeupFailed(ctx, s.cfg.WorkspaceID, core.WakeupFailedPayload{
		WakeupID:      run.WakeupID,
		AgentID:       run.AgentID,
		TaskID:        run.TaskID,
		RunRef:        run.RunRef,
		Transport:     run.Transport,
		Reason:        reason,
		ExitCode:      outcome.ExitCode,
		DurationMs:    outcome.DurationMs,
		OutputSummary: outcome.OutputSummary,
		Retryable:     false,
	})

	task, err := s.store.GetTask(ctx, s.cfg.WorkspaceID, run.TaskID)
	if err != nil {
		return
	}
	if task.State == core.TaskStateQueued || task.State == core.TaskStateRunning || task.State == core.TaskStateLeased {
		msg := outcome.OutputSummary
		if msg == "" {
			msg = reason
		} else if !containsText(msg, reason) {
			msg = reason + ": " + msg
		}
		_ = s.store.FailTask(ctx, s.cfg.WorkspaceID, run.TaskID, run.AgentID, reason, msg, false, "sup-fail:"+run.WakeupID)
	}
}

func containsText(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (haystack == needle || func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	}())
}
