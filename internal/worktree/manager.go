package worktree

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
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

// DirName returns the deterministic worktree directory basename for (taskID, agentID).
func DirName(taskID, agentID string) string {
	return sanitize(taskID) + "-" + sanitize(agentID)
}

// TaskDirPrefix returns the sanitized task prefix ("<safeTaskID>-") shared by all worktrees for taskID.
func TaskDirPrefix(taskID string) string {
	return sanitize(taskID) + "-"
}

// Provision creates an isolated checkout for (taskID, agentID) branching from HEAD.
func (m *Manager) Provision(ctx context.Context, taskID, agentID string) (Sandbox, error) {
	baseCommit, err := runGit(ctx, m.RepoRoot, "rev-parse", "HEAD")
	if err != nil {
		return Sandbox{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	baseCommit = strings.TrimSpace(baseCommit)

	dirName := DirName(taskID, agentID)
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

// List returns sorted worktree directory basenames currently present under m.WorktreeBase.
func (m *Manager) List(_ context.Context) ([]string, error) {
	entries, err := os.ReadDir(m.WorktreeBase)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// PruneInactive scans m.WorktreeBase, skips any directory whose basename appears in activeDirNames,
// removes any inactive worktree whose modification time is older than maxAge (or immediately if maxAge <= 0),
// and runs `git worktree prune`.
func (m *Manager) PruneInactive(ctx context.Context, activeDirNames map[string]bool, maxAge time.Duration) (removed int, err error) {
	entries, readErr := os.ReadDir(m.WorktreeBase)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return 0, nil
		}
		return 0, readErr
	}

	now := time.Now()
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if activeDirNames[name] {
			continue
		}
		if maxAge > 0 {
			info, infoErr := e.Info()
			if infoErr != nil {
				if firstErr == nil {
					firstErr = infoErr
				}
				continue
			}
			if now.Sub(info.ModTime()) < maxAge {
				continue
			}
		}
		fullPath := filepath.Join(m.WorktreeBase, name)
		if cleanErr := m.Cleanup(ctx, fullPath); cleanErr != nil {
			if firstErr == nil {
				firstErr = cleanErr
			}
			continue
		}
		removed++
	}
	_, _ = runGit(ctx, m.RepoRoot, "worktree", "prune")
	return removed, firstErr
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
