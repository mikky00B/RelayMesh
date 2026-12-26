package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// StdioPlugin adapts an external polyglot executable speaking newline-delimited
// JSON-RPC 2.0 over stdin/stdout (see schemas/adapter-rpc.schema.json).
type StdioPlugin struct {
	manifest Manifest
	command  string
	args     []string

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	nextID atomic.Int64
}

// NewStdioPlugin constructs a StdioPlugin backed by command+args.
func NewStdioPlugin(manifest Manifest, command string, args ...string) *StdioPlugin {
	return &StdioPlugin{
		manifest: manifest,
		command:  command,
		args:     args,
	}
}

func (p *StdioPlugin) Manifest() Manifest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.manifest
}

func (p *StdioPlugin) CanWakeAutonomously() bool {
	return p.Manifest().WakeMode != WakePullMCPOnly
}

func (p *StdioPlugin) ensureStartedLocked() error {
	if p.cmd != nil && p.cmd.Process != nil {
		return nil
	}
	cmd := exec.Command(p.command, p.args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("plugin stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("plugin stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutPipe.Close()
		return fmt.Errorf("start plugin %q: %w", p.command, err)
	}
	p.cmd = cmd
	p.stdin = stdin
	p.stdout = bufio.NewReaderSize(stdoutPipe, 1024*1024)
	return nil
}

func (p *StdioPlugin) call(ctx context.Context, method string, params, out any) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureStartedLocked(); err != nil {
		return err
	}

	reqID := p.nextID.Add(1)
	raw, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	if _, err := p.stdin.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("write rpc %s: %w", method, err)
	}

	type readRes struct {
		line []byte
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		line, err := p.stdout.ReadBytes('\n')
		ch <- readRes{line: line, err: err}
	}()

	var line []byte
	select {
	case <-ctx.Done():
		return fmt.Errorf("rpc %s timed out: %w", method, ctx.Err())
	case res := <-ch:
		if res.err != nil {
			return fmt.Errorf("read rpc %s: %w", method, res.err)
		}
		line = res.line
	}

	var resp rpcResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("decode rpc %s response: %w", method, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("plugin rpc %s error (%d): %s", method, resp.Error.Code, resp.Error.Message)
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("decode rpc %s result: %w", method, err)
		}
	}
	return nil
}

func (p *StdioPlugin) Probe(ctx context.Context) (ProbeResult, error) {
	var res ProbeResult
	if err := p.call(ctx, "probe", map[string]any{}, &res); err != nil {
		return ProbeResult{AdapterID: p.manifest.ID, Available: false, Details: err.Error()}, err
	}
	res.AdapterID = p.manifest.ID
	return res, nil
}

func (p *StdioPlugin) Register(ctx context.Context, cfg map[string]any) (Manifest, error) {
	var m Manifest
	if err := p.call(ctx, "register", cfg, &m); err != nil {
		return Manifest{}, err
	}
	if m.ID != "" {
		p.mu.Lock()
		p.manifest = m
		p.mu.Unlock()
	}
	return m, nil
}

func (p *StdioPlugin) Wake(ctx context.Context, payload WakePayload) (WakeAck, error) {
	var ack WakeAck
	if err := p.call(ctx, "wake", payload, &ack); err != nil {
		return WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}
	return ack, nil
}

func (p *StdioPlugin) Cancel(ctx context.Context, runRef string) error {
	return p.call(ctx, "cancel", map[string]any{"run_ref": runRef}, nil)
}

// WaitRun polls the plugin's JSON-RPC run_status method until the run reaches a
// terminal state or ctx expires. Returns ErrRunStatusUnsupported when the plugin
// does not implement run_status (JSON-RPC method not found).
func (p *StdioPlugin) WaitRun(ctx context.Context, runRef string) (RunOutcome, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		var outcome RunOutcome
		err := p.call(ctx, "run_status", map[string]any{"run_ref": runRef}, &outcome)
		if err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "-32601") || strings.Contains(msg, "method not found") || strings.Contains(msg, "unknown method") {
				return RunOutcome{}, ErrRunStatusUnsupported
			}
			if ctx.Err() != nil {
				return RunOutcome{RunRef: runRef, Status: "timed_out", Reason: "timeout"}, ctx.Err()
			}
			return RunOutcome{RunRef: runRef, Status: "failed", Reason: err.Error()}, err
		}
		if outcome.RunRef == "" {
			outcome.RunRef = runRef
		}
		switch outcome.Status {
		case "completed", "failed", "timed_out", "cancelled":
			return outcome, nil
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return RunOutcome{RunRef: runRef, Status: "timed_out", Reason: "timeout"}, ctx.Err()
			}
			return RunOutcome{RunRef: runRef, Status: "cancelled", Reason: "cancelled"}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (p *StdioPlugin) Teardown(ctx context.Context) error {
	_ = p.call(ctx, "teardown", map[string]any{}, nil)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		waitErr := p.cmd.Wait()
		p.cmd = nil
		if waitErr != nil && !errors.Is(waitErr, io.EOF) {
			return nil
		}
	}
	return nil
}
