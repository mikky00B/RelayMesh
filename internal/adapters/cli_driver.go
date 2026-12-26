package adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

const (
	maxCapturedOutputBytes = 8192
	maxOutputSummaryChars  = 800
)

// CLIConfig configures a local CLI push driver.
type CLIConfig struct {
	Binary     string
	BaseArgs   []string
	PromptFlag string // If empty, brief markdown is piped to stdin.
}

type boundedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	origLen := len(p)
	if b.max <= 0 {
		return origLen, nil
	}
	if len(p) >= b.max {
		b.buf.Reset()
		b.buf.Write(p[len(p)-b.max:])
		return origLen, nil
	}
	overflow := b.buf.Len() + len(p) - b.max
	if overflow > 0 {
		b.buf.Next(overflow)
	}
	b.buf.Write(p)
	return origLen, nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type cliRun struct {
	cancel context.CancelFunc
	done   chan adapter.RunOutcome
}

// CLIDriver implements adapter.AgentAdapter and adapter.RunMonitor for local headless agent CLIs.
type CLIDriver struct {
	manifest adapter.Manifest
	cfg      CLIConfig

	mu   sync.Mutex
	runs map[string]*cliRun
}

// NewCLIDriver constructs a CLIDriver.
func NewCLIDriver(manifest adapter.Manifest, cfg CLIConfig) *CLIDriver {
	return &CLIDriver{
		manifest: manifest,
		cfg:      cfg,
		runs:     make(map[string]*cliRun),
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
		timeout = 30 * time.Minute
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
	outBuf := &boundedBuffer{max: maxCapturedOutputBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	startedAt := time.Now()
	if err := cmd.Start(); err != nil {
		cancel()
		return adapter.WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}

	runRef := core.NewID("run_" + d.manifest.ID)
	run := &cliRun{
		cancel: cancel,
		done:   make(chan adapter.RunOutcome, 1),
	}
	d.mu.Lock()
	d.runs[runRef] = run
	d.mu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		durationMs := time.Since(startedAt).Milliseconds()
		ctxErr := runCtx.Err()
		cancel()

		outcome := adapter.RunOutcome{
			RunRef:        runRef,
			Status:        "completed",
			ExitCode:      0,
			DurationMs:    durationMs,
			OutputSummary: summarizeOutput(outBuf.String()),
		}
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				outcome.ExitCode = exitErr.ExitCode()
			} else {
				outcome.ExitCode = -1
			}
			switch {
			case errors.Is(ctxErr, context.DeadlineExceeded):
				outcome.Status = "timed_out"
				outcome.Reason = "timeout"
			case errors.Is(ctxErr, context.Canceled):
				outcome.Status = "cancelled"
				outcome.Reason = "cancelled"
			default:
				outcome.Status = "failed"
				outcome.Reason = waitErr.Error()
			}
		}

		run.done <- outcome
		close(run.done)
	}()

	_ = ctx
	return adapter.WakeAck{Accepted: true, RunRef: runRef}, nil
}

// WaitRun waits for the spawned CLI process to exit (or ctx to expire) and returns its terminal outcome.
func (d *CLIDriver) WaitRun(ctx context.Context, runRef string) (adapter.RunOutcome, error) {
	d.mu.Lock()
	run, ok := d.runs[runRef]
	d.mu.Unlock()
	if !ok {
		return adapter.RunOutcome{}, fmt.Errorf("unknown run_ref %q", runRef)
	}

	select {
	case outcome := <-run.done:
		d.mu.Lock()
		delete(d.runs, runRef)
		d.mu.Unlock()
		return outcome, nil
	case <-ctx.Done():
		run.cancel()
		outcome := <-run.done
		d.mu.Lock()
		delete(d.runs, runRef)
		d.mu.Unlock()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			outcome.Status = "timed_out"
			outcome.Reason = "timeout"
		}
		return outcome, ctx.Err()
	}
}

func (d *CLIDriver) Cancel(_ context.Context, runRef string) error {
	d.mu.Lock()
	run, ok := d.runs[runRef]
	d.mu.Unlock()
	if ok {
		run.cancel()
	}
	return nil
}

func (d *CLIDriver) Teardown(_ context.Context) error {
	d.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(d.runs))
	for k, r := range d.runs {
		cancels = append(cancels, r.cancel)
		delete(d.runs, k)
	}
	d.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	return nil
}

func summarizeOutput(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) <= maxOutputSummaryChars {
		return s
	}
	return s[:maxOutputSummaryChars-3] + "..."
}
