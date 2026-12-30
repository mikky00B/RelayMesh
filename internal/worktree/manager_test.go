package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "test@relaymesh.dev")
	run("config", "user.name", "RelayMesh Test")
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
	return dir
}

func TestParallelWorktreesIsolateDiffsAndCleanup(t *testing.T) {
	ctx := context.Background()
	repo := initTempRepo(t)
	mgr := NewManager(repo)

	sbCodex, err := mgr.Provision(ctx, "t_101", "codex")
	if err != nil {
		t.Fatalf("provision codex: %v", err)
	}
	sbZCode, err := mgr.Provision(ctx, "t_101", "zcode")
	if err != nil {
		t.Fatalf("provision zcode: %v", err)
	}

	// Both agents modify app.go independently and add unique files.
	if err := os.WriteFile(filepath.Join(sbCodex.Path, "app.go"), []byte("package main\n\n// codex edit\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbCodex.Path, "codex_note.txt"), []byte("from codex\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(sbZCode.Path, "app.go"), []byte("package main\n\n// zcode edit\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbZCode.Path, "zcode_note.txt"), []byte("from zcode\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffCodex, err := mgr.CaptureDiff(ctx, sbCodex.Path)
	if err != nil {
		t.Fatalf("diff codex: %v", err)
	}
	if !strings.Contains(diffCodex, "codex edit") || !strings.Contains(diffCodex, "codex_note.txt") || strings.Contains(diffCodex, "zcode edit") {
		t.Fatalf("codex diff leaked or incomplete:\n%s", diffCodex)
	}

	diffZCode, err := mgr.CaptureDiff(ctx, sbZCode.Path)
	if err != nil {
		t.Fatalf("diff zcode: %v", err)
	}
	if !strings.Contains(diffZCode, "zcode edit") || !strings.Contains(diffZCode, "zcode_note.txt") || strings.Contains(diffZCode, "codex edit") {
		t.Fatalf("zcode diff leaked or incomplete:\n%s", diffZCode)
	}

	if err := mgr.Cleanup(ctx, sbCodex.Path); err != nil {
		t.Fatalf("cleanup codex: %v", err)
	}
	if err := mgr.Cleanup(ctx, sbZCode.Path); err != nil {
		t.Fatalf("cleanup zcode: %v", err)
	}
	if _, err := os.Stat(sbCodex.Path); !os.IsNotExist(err) {
		t.Fatalf("expected codex worktree removed")
	}
	if _, err := os.Stat(sbZCode.Path); !os.IsNotExist(err) {
		t.Fatalf("expected zcode worktree removed")
	}
}

func TestPruneInactivePreservesActiveAndRecentWorktrees(t *testing.T) {
	ctx := context.Background()
	repo := initTempRepo(t)
	mgr := NewManager(repo)

	sbActive, err := mgr.Provision(ctx, "t_active", "codex")
	if err != nil {
		t.Fatalf("provision active: %v", err)
	}
	sbRecent, err := mgr.Provision(ctx, "t_recent", "zcode")
	if err != nil {
		t.Fatalf("provision recent: %v", err)
	}
	sbOld, err := mgr.Provision(ctx, "t_old", "muse")
	if err != nil {
		t.Fatalf("provision old: %v", err)
	}

	// Age both sbActive and sbOld back 2 hours; sbActive must still be preserved via activeDirNames.
	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(sbActive.Path, twoHoursAgo, twoHoursAgo); err != nil {
		t.Fatalf("chtimes active: %v", err)
	}
	if err := os.Chtimes(sbOld.Path, twoHoursAgo, twoHoursAgo); err != nil {
		t.Fatalf("chtimes old: %v", err)
	}

	listed, err := mgr.List(ctx)
	if err != nil || len(listed) != 3 {
		t.Fatalf("expected 3 worktrees listed, got %v (err=%v)", listed, err)
	}

	activeSet := map[string]bool{
		DirName("t_active", "codex"): true,
	}
	removed, err := mgr.PruneInactive(ctx, activeSet, 1*time.Hour)
	if err != nil {
		t.Fatalf("PruneInactive failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 old inactive worktree pruned, got %d", removed)
	}

	if _, err := os.Stat(sbOld.Path); !os.IsNotExist(err) {
		t.Fatalf("expected old inactive worktree removed")
	}
	if _, err := os.Stat(sbActive.Path); err != nil {
		t.Fatalf("expected active worktree preserved despite age: %v", err)
	}
	if _, err := os.Stat(sbRecent.Path); err != nil {
		t.Fatalf("expected recent inactive worktree within maxAge preserved: %v", err)
	}

	// Immediate cleanup (maxAge == 0) removes sbRecent while still preserving sbActive.
	removed2, err := mgr.PruneInactive(ctx, activeSet, 0)
	if err != nil || removed2 != 1 {
		t.Fatalf("expected maxAge=0 to prune 1 remaining inactive worktree, got removed=%d err=%v", removed2, err)
	}
	if _, err := os.Stat(sbRecent.Path); !os.IsNotExist(err) {
		t.Fatalf("expected recent inactive worktree removed when maxAge=0")
	}
	if _, err := os.Stat(sbActive.Path); err != nil {
		t.Fatalf("expected active worktree still preserved when maxAge=0: %v", err)
	}
}
