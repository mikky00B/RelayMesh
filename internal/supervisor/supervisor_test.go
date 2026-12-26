package supervisor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	"github.com/mikky00B/RelayMesh/internal/verifier"
	"github.com/mikky00B/RelayMesh/internal/worktree"
)

type fakePushAdapter struct {
	manifest adapter.Manifest
	onWake   func(ctx context.Context, p adapter.WakePayload) (adapter.WakeAck, error)
}

func (f *fakePushAdapter) Manifest() adapter.Manifest                          { return f.manifest }
func (f *fakePushAdapter) Probe(_ context.Context) (adapter.ProbeResult, error) {
	return adapter.ProbeResult{AdapterID: f.manifest.ID, Available: true}, nil
}
func (f *fakePushAdapter) Register(_ context.Context, _ map[string]any) (adapter.Manifest, error) {
	return f.manifest, nil
}
func (f *fakePushAdapter) CanWakeAutonomously() bool { return f.manifest.WakeMode != adapter.WakePullMCPOnly }
func (f *fakePushAdapter) Wake(ctx context.Context, p adapter.WakePayload) (adapter.WakeAck, error) {
	return f.onWake(ctx, p)
}
func (f *fakePushAdapter) Cancel(_ context.Context, _ string) error { return nil }
func (f *fakePushAdapter) Teardown(_ context.Context) error         { return nil }

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "test@relaymesh.dev")
	run("config", "user.name", "RelayMesh Test")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "initial commit")
	return dir
}

func TestPhase1EndToEndAutonomousDAGAndTaintGate(t *testing.T) {
	ctx := context.Background()
	repo := initRepo(t)
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "sup.db"), "sup-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	wtMgr := worktree.NewManager(repo)
	reg := adapter.NewRegistry()

	var codexWorktree string
	var zcodeWoken bool

	_ = reg.Add(&fakePushAdapter{
		manifest: adapter.Manifest{
			ID: "codex", AdapterName: "fake-codex", DisplayName: "Codex", Version: "0.1.0",
			WakeMode: adapter.WakePushCLI, DefaultTrustTier: core.TrustT1Sandboxed, SupportsWorktrees: true,
		},
		onWake: func(ctx context.Context, p adapter.WakePayload) (adapter.WakeAck, error) {
			codexWorktree = p.WorktreePath
			if codexWorktree == "" {
				t.Errorf("expected isolated worktree path for codex")
			}
			// Simulate Codex modifying file in its isolated worktree.
			if err := os.WriteFile(filepath.Join(codexWorktree, "main.go"), []byte("package main\n\n// implemented by codex\nfunc main() {}\n"), 0o644); err != nil {
				return adapter.WakeAck{}, err
			}
			diff, err := wtMgr.CaptureDiff(ctx, codexWorktree)
			if err != nil {
				return adapter.WakeAck{}, err
			}
			if _, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
				WorkspaceID: "default", TaskID: p.TaskID, ArtifactID: "patch_t1",
				Kind: "patch", PatchFormat: "unified_diff", Content: diff,
				Actor: core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
			}); err != nil {
				return adapter.WakeAck{}, err
			}
			return adapter.WakeAck{Accepted: true, RunRef: "run-codex-1"}, nil
		},
	})

	_ = reg.Add(&fakePushAdapter{
		manifest: adapter.Manifest{
			ID: "zcode", AdapterName: "fake-zcode", DisplayName: "ZCode", Version: "0.1.0",
			WakeMode: adapter.WakePushCLI, DefaultTrustTier: core.TrustT1Sandboxed, SupportsWorktrees: true,
		},
		onWake: func(_ context.Context, p adapter.WakePayload) (adapter.WakeAck, error) {
			zcodeWoken = true
			if !strings.Contains(p.BriefMarkdown, "TAINT WARNING") {
				t.Errorf("expected taint warning in zcode brief:\n%s", p.BriefMarkdown)
			}
			return adapter.WakeAck{Accepted: true, RunRef: "run-zcode-1"}, nil
		},
	})

	sup := New(store, reg, Config{
		WorkspaceID:    "default",
		RepoRoot:       repo,
		MCPURL:         "http://127.0.0.1:4310/mcp",
		MaxWakeRetries: 2,
		RetryBaseDelay: 5 * time.Millisecond,
	})

	// 1. Untrusted T0 web spec seeds Task 1 (codex) -> Task 2 (zcode, depends_on Task 1).
	spec, err := store.PatchArtifact(ctx, sqlite.PatchArtifactParams{
		WorkspaceID: "default", ArtifactID: "web_spec", Kind: "spec", Content: "Add auth callback",
		Actor: core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, t1, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "default", TaskID: "t_code", Title: "Implement feature",
		Contract: core.HandoffContract{
			Goal:           "Edit main.go in worktree",
			Inputs:         []core.ArtifactRef{{ArtifactID: spec.ArtifactID, Version: 1}},
			PreferredAgent: "codex",
		},
		Actor: core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, t2, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "default", TaskID: "t_review", Title: "Cross-model review",
		Contract: core.HandoffContract{
			Goal:           "Review patch_t1",
			DependsOn:      []string{t1},
			Inputs:         []core.ArtifactRef{{ArtifactID: spec.ArtifactID, Version: 1}},
			PreferredAgent: "zcode",
		},
		Actor: core.Actor{Kind: core.ActorAgent, ID: "antigravity", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. First supervisor pass wakes ONLY t_code (t_review blocked by DAG dependency).
	n, err := sup.StepOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 dispatched task, got n=%d err=%v", n, err)
	}
	if zcodeWoken {
		t.Fatalf("zcode must not wake before t_code completes")
	}

	// 3. Deterministic verifier passes on t_code's worktree -> moves t_code to completed.
	vRes, err := verifier.RunChecks(ctx, store, "default", t1, codexWorktree, []verifier.Check{
		{Name: "go-version", Command: "go", Args: []string{"version"}},
	})
	if err != nil || !vRes.Passed {
		t.Fatalf("expected verifier pass, got res=%+v err=%v", vRes, err)
	}
	sup.MarkDone(t1)

	// 4. Second supervisor pass automatically unlocks t_review and wakes zcode.
	n2, err := sup.StepOnce(ctx)
	if err != nil || n2 != 1 || !zcodeWoken {
		t.Fatalf("expected t_review unlocked and zcode woken, got n=%d woken=%v err=%v", n2, zcodeWoken, err)
	}

	// 5. Attempting a T2 privileged merge handoff pauses at taint_boundary gate.
	hRes, err := store.RequestHandoff(ctx, sqlite.HandoffParams{
		WorkspaceID: "default", TaskID: t2, FromAgent: "zcode", ToAgent: "merger",
		ActorTier: core.TrustT1Sandboxed, TargetTrustTier: core.TrustT2Privileged,
	})
	if err != nil || hRes.Allowed || hRes.GateReason != core.GateReasonTaintBoundary {
		t.Fatalf("expected taint_boundary gate, got res=%+v err=%v", hRes, err)
	}

	// 6. Human resolves gate via ResolveGate -> task returns to queued.
	if err := store.ResolveGate(ctx, "default", hRes.GateID, "owner", "approve", "verified diff manually", ""); err != nil {
		t.Fatalf("resolve gate: %v", err)
	}
	got, _ := store.GetTask(ctx, "default", t2)
	if got.State != core.TaskStateQueued {
		t.Fatalf("expected t_review queued after approve, got %s", got.State)
	}

	// Clean up created worktree.
	_ = wtMgr.Cleanup(ctx, codexWorktree)
}

type fakeMonitorAdapter struct {
	fakePushAdapter
	waitFn   func(ctx context.Context, runRef string) (adapter.RunOutcome, error)
	cancelFn func(runRef string)
}

func (f *fakeMonitorAdapter) WaitRun(ctx context.Context, runRef string) (adapter.RunOutcome, error) {
	return f.waitFn(ctx, runRef)
}

func (f *fakeMonitorAdapter) Cancel(_ context.Context, runRef string) error {
	if f.cancelFn != nil {
		f.cancelFn(runRef)
	}
	return nil
}

func waitFor(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestSupervisorRunTrackingCompletionAndDependentUnlock(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "sup_comp.db"), "sup-comp")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := adapter.NewRegistry()
	_ = reg.Add(&fakeMonitorAdapter{
		fakePushAdapter: fakePushAdapter{
			manifest: adapter.Manifest{
				ID: "antigravity", AdapterName: "fake-agy", DisplayName: "Antigravity", Version: "0.1.0",
				WakeMode: adapter.WakePushRPC, DefaultTrustTier: core.TrustT1Sandboxed,
			},
			onWake: func(_ context.Context, p adapter.WakePayload) (adapter.WakeAck, error) {
				if !strings.Contains(p.BriefMarkdown, "Reporting Instructions (Required)") {
					t.Errorf("expected reporting instructions in brief")
				}
				return adapter.WakeAck{Accepted: true, RunRef: "run_agy_" + p.TaskID}, nil
			},
		},
		waitFn: func(_ context.Context, runRef string) (adapter.RunOutcome, error) {
			time.Sleep(25 * time.Millisecond)
			return adapter.RunOutcome{
				RunRef:        runRef,
				Status:        "completed",
				ExitCode:      0,
				DurationMs:    25,
				OutputSummary: "PONG — Antigravity is online",
			}, nil
		},
	})

	sup := New(store, reg, Config{WorkspaceID: "ws_1", RetryBaseDelay: 5 * time.Millisecond})
	_, t1, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_1", TaskID: "t_1", Title: "Wake test",
		Contract: core.HandoffContract{Goal: "Say PONG", PreferredAgent: "antigravity"},
		Actor:    core.Actor{Kind: core.ActorAgent, ID: "muse-manager", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, t2, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_1", TaskID: "t_2", Title: "Follow-up task",
		Contract: core.HandoffContract{Goal: "Depends on t_1", DependsOn: []string{t1}, PreferredAgent: "antigravity"},
		Actor:    core.Actor{Kind: core.ActorAgent, ID: "muse-manager", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}

	if n, err := sup.StepOnce(ctx); err != nil || n != 1 {
		t.Fatalf("expected 1 dispatched task, got n=%d err=%v", n, err)
	}
	waitFor(t, 2*time.Second, func() bool {
		got, err := store.GetTask(ctx, "ws_1", t1)
		return err == nil && got.State == core.TaskStateCompleted && got.WakeStatus == "completed" && sup.InFlightCount() == 0
	})

	// Verify event lifecycle and fallback thread_post captured output summary
	events, err := store.ListEventsSince(ctx, "ws_1", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		seen[ev.Type] = true
	}
	for _, req := range []string{core.EventWakeupDispatched, core.EventWakeupAcked, core.EventWakeupCompleted, core.EventMessagePosted, core.EventTaskCompleted} {
		if !seen[req] {
			t.Fatalf("missing event %q in %+v", req, seen)
		}
	}

	// Dependent task t_2 should now be unblocked and dispatched
	if n2, err := sup.StepOnce(ctx); err != nil || n2 != 1 {
		t.Fatalf("expected dependent task t_2 dispatched, got n=%d err=%v", n2, err)
	}
	waitFor(t, 2*time.Second, func() bool {
		got, err := store.GetTask(ctx, "ws_1", t2)
		return err == nil && got.State == core.TaskStateCompleted && sup.InFlightCount() == 0
	})
}

func TestSupervisorRunTrackingFailureAndTimeout(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "sup_fail.db"), "sup-fail")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cancelled := false
	reg := adapter.NewRegistry()
	_ = reg.Add(&fakeMonitorAdapter{
		fakePushAdapter: fakePushAdapter{
			manifest: adapter.Manifest{
				ID: "failer", AdapterName: "fake-failer", DisplayName: "Failer", Version: "0.1.0",
				WakeMode: adapter.WakePushCLI, DefaultTrustTier: core.TrustT1Sandboxed,
			},
			onWake: func(_ context.Context, p adapter.WakePayload) (adapter.WakeAck, error) {
				return adapter.WakeAck{Accepted: true, RunRef: "run_fail_" + p.TaskID}, nil
			},
		},
		waitFn: func(wctx context.Context, runRef string) (adapter.RunOutcome, error) {
			if strings.Contains(runRef, "t_to") {
				<-wctx.Done()
				return adapter.RunOutcome{}, wctx.Err()
			}
			return adapter.RunOutcome{
				RunRef:        runRef,
				Status:        "failed",
				Reason:        "exit status 1",
				ExitCode:      1,
				DurationMs:    12,
				OutputSummary: "stderr boom",
			}, nil
		},
		cancelFn: func(runRef string) {
			if strings.Contains(runRef, "t_to") {
				cancelled = true
			}
		},
	})

	sup := New(store, reg, Config{WorkspaceID: "ws_f", RunTimeout: 120 * time.Millisecond, RetryBaseDelay: 5 * time.Millisecond})

	_, tFail, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_f", TaskID: "t_fail", Title: "Failing run",
		Contract: core.HandoffContract{Goal: "Crash", PreferredAgent: "failer"},
		Actor:    core.Actor{Kind: core.ActorHuman, ID: "owner", TrustTier: core.TrustT1Sandboxed},
	})
	_, tTO, _ := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "ws_f", TaskID: "t_to", Title: "Timed out run",
		Contract: core.HandoffContract{Goal: "Hang forever", PreferredAgent: "failer"},
		Actor:    core.Actor{Kind: core.ActorHuman, ID: "owner", TrustTier: core.TrustT1Sandboxed},
	})

	if _, err := sup.StepOnce(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		f, err1 := store.GetTask(ctx, "ws_f", tFail)
		to, err2 := store.GetTask(ctx, "ws_f", tTO)
		return err1 == nil && err2 == nil &&
			f.State == core.TaskStateFailed && f.WakeStatus == "failed" &&
			to.State == core.TaskStateFailed && to.WakeStatus == "timed_out" &&
			sup.InFlightCount() == 0
	})
	if !cancelled {
		t.Fatal("expected Cancel to be called on timed-out run")
	}
}
