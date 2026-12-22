package adapters

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

// CLIConfig configures a local CLI push driver.
type CLIConfig struct {
	Binary     string
	BaseArgs   []string
	PromptFlag string // If empty, brief markdown is piped to stdin.
}

// CLIDriver implements adapter.AgentAdapter for local headless agent CLIs.
type CLIDriver struct {
	manifest adapter.Manifest
	cfg      CLIConfig

	mu     sync.Mutex
	active map[string]context.CancelFunc
}

// NewCLIDriver constructs a CLIDriver.
func NewCLIDriver(manifest adapter.Manifest, cfg CLIConfig) *CLIDriver {
	return &CLIDriver{
		manifest: manifest,
		cfg:      cfg,
		active:   make(map[string]context.CancelFunc),
	}
}

func (d *CLIDriver) Manifest() adapter.Manifest {
	return d.manifest
}

func (d *CLIDriver) CanWakeAutonomously() bool {
	return d.manifest.WakeMode != adapter.WakePullMCPOnly
}

func (d *CLIDriver) Probe(_ context.Context) (adapter.ProbeResult, error) {
	if d.cfg.Binary == "" {
		return adapter.ProbeResult{AdapterID: d.manifest.ID, Available: false, Details: "no binary configured"}, nil
	}
	path, err := exec.LookPath(d.cfg.Binary)
	if err != nil {
		return adapter.ProbeResult{AdapterID: d.manifest.ID, Available: false, Details: fmt.Sprintf("%q not found in PATH", d.cfg.Binary)}, nil
	}
	return adapter.ProbeResult{AdapterID: d.manifest.ID, Available: true, Details: path}, nil
}

func (d *CLIDriver) Register(_ context.Context, cfg map[string]any) (adapter.Manifest, error) {
	if bin, ok := cfg["binary"].(string); ok && bin != "" {
		d.mu.Lock()
		d.cfg.Binary = bin
		d.mu.Unlock()
	}
	return d.manifest, nil
}

func (d *CLIDriver) Wake(ctx context.Context, payload adapter.WakePayload) (adapter.WakeAck, error) {
	if _, err := exec.LookPath(d.cfg.Binary); err != nil {
		return adapter.WakeAck{
			Accepted:       false,
			FallbackReason: fmt.Sprintf("binary %q not found in PATH", d.cfg.Binary),
		}, nil
	}

	timeout := time.Duration(payload.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)

	args := append([]string{}, d.cfg.BaseArgs...)
	if d.cfg.PromptFlag != "" {
		args = append(args, d.cfg.PromptFlag, payload.BriefMarkdown)
	}

	cmd := exec.CommandContext(runCtx, d.cfg.Binary, args...)
	if payload.WorktreePath != "" {
		cmd.Dir = payload.WorktreePath
	}
	cmd.Env = append(os.Environ(),
		"RELAYMESH_WORKSPACE_ID="+payload.WorkspaceID,
		"RELAYMESH_TASK_ID="+payload.TaskID,
		"RELAYMESH_WAKEUP_ID="+payload.WakeupID,
		"RELAYMESH_MCP_URL="+payload.MCPURL,
		"RELAYMESH_TOKEN="+payload.ScopedToken,
		"RELAYMESH_BRIEF_REF="+payload.BriefArtifactRef,
	)
	if d.cfg.PromptFlag == "" {
		cmd.Stdin = strings.NewReader(payload.BriefMarkdown)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return adapter.WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}

	runRef := core.NewID("run_" + d.manifest.ID)
	d.mu.Lock()
	d.active[runRef] = cancel
	d.mu.Unlock()

	go func() {
		_ = cmd.Wait()
		cancel()
		d.mu.Lock()
		delete(d.active, runRef)
		d.mu.Unlock()
	}()

	_ = ctx
	return adapter.WakeAck{Accepted: true, RunRef: runRef}, nil
}

func (d *CLIDriver) Cancel(_ context.Context, runRef string) error {
	d.mu.Lock()
	cancel, ok := d.active[runRef]
	delete(d.active, runRef)
	d.mu.Unlock()
	if ok {
		cancel()
	}
	return nil
}

func (d *CLIDriver) Teardown(_ context.Context) error {
	d.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(d.active))
	for k, c := range d.active {
		cancels = append(cancels, c)
		delete(d.active, k)
	}
	d.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	return nil
}
