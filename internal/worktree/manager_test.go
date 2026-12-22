package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
