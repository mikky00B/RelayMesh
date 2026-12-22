package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var unsafeNameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Sandbox represents an isolated Git worktree assigned to a single task/agent run.
type Sandbox struct {
	TaskID     string `json:"task_id"`
	AgentID    string `json:"agent_id"`
	Branch     string `json:"branch"`
	Path       string `json:"path"`
	BaseCommit string `json:"base_commit"`
}

// Manager provisions, diffs, and cleans up isolated Git worktrees under <repo>/.relaymesh/worktrees.
type Manager struct {
	RepoRoot     string
	WorktreeBase string
}

// NewManager creates a Manager rooted at repoRoot.
func NewManager(repoRoot string) *Manager {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		absRoot = repoRoot
	}
	return &Manager{
		RepoRoot:     absRoot,
		WorktreeBase: filepath.Join(absRoot, ".relaymesh", "worktrees"),
	}
}

// Provision creates an isolated checkout for (taskID, agentID) branching from HEAD.
func (m *Manager) Provision(ctx context.Context, taskID, agentID string) (Sandbox, error) {
	baseCommit, err := runGit(ctx, m.RepoRoot, "rev-parse", "HEAD")
	if err != nil {
		return Sandbox{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseCommit = strings.TrimSpace(baseCommit)

	safeTask := sanitize(taskID)
	safeAgent := sanitize(agentID)
	dirName := safeTask + "-" + safeAgent
	branch := "relaymesh/" + dirName
	wtPath := filepath.Join(m.WorktreeBase, dirName)

	if err := os.MkdirAll(m.WorktreeBase, 0o755); err != nil {
		return Sandbox{}, fmt.Errorf("create worktree base dir: %w", err)
	}

	// Remove stale directory if left over from an abrupt crash.
	if _, err := os.Stat(wtPath); err == nil {
		_, _ = runGit(ctx, m.RepoRoot, "worktree", "remove", "--force", filepath.ToSlash(wtPath))
		_ = os.RemoveAll(wtPath)
	}

	if _, err := runGit(ctx, m.RepoRoot, "worktree", "add", "-B", branch, filepath.ToSlash(wtPath), "HEAD"); err != nil {
		return Sandbox{}, fmt.Errorf("git worktree add: %w", err)
	}

	return Sandbox{
		TaskID:     taskID,
		AgentID:    agentID,
		Branch:     branch,
		Path:       wtPath,
		BaseCommit: baseCommit,
	}, nil
}

// CaptureDiff stages intent-to-add markers for untracked files inside sandboxPath
// and returns the unified git diff against HEAD.
func (m *Manager) CaptureDiff(ctx context.Context, sandboxPath string) (string, error) {
	if _, err := runGit(ctx, sandboxPath, "add", "-N", "."); err != nil {
		return "", fmt.Errorf("git add -N: %w", err)
	}
	diff, err := runGit(ctx, sandboxPath, "diff", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git diff HEAD: %w", err)
	}
	return diff, nil
}

// Cleanup removes an isolated worktree directory and prunes git worktree metadata.
func (m *Manager) Cleanup(ctx context.Context, sandboxPath string) error {
	if _, err := runGit(ctx, m.RepoRoot, "worktree", "remove", "--force", filepath.ToSlash(sandboxPath)); err != nil {
		// Fall back to direct removal if already unregistered.
		_ = os.RemoveAll(sandboxPath)
	}
	_, _ = runGit(ctx, m.RepoRoot, "worktree", "prune")
	return nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func sanitize(s string) string {
	s = unsafeNameRe.ReplaceAllString(strings.TrimSpace(s), "_")
	if s == "" {
		return "unknown"
	}
	return s
}
