package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

// WebhookAdapter delivers autonomous wake-ups over HTTP POST to a remote agent endpoint.
type WebhookAdapter struct {
	manifest   adapter.Manifest
	webhookURL string
	client     *http.Client
}

// NewWebhookAdapter constructs an HTTP webhook push adapter for remote/custom agent seats.
func NewWebhookAdapter(manifest adapter.Manifest, webhookURL string) adapter.AgentAdapter {
	manifest.WakeMode = adapter.WakePushWebhook
	if manifest.AdapterName == "" {
		manifest.AdapterName = "@relaymesh/adapter-webhook"
	}
	if manifest.Version == "" {
		manifest.Version = "0.1.0"
	}
	return &WebhookAdapter{
		manifest:   manifest,
		webhookURL: strings.TrimSpace(webhookURL),
		client:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (w *WebhookAdapter) Manifest() adapter.Manifest { return w.manifest }

func (w *WebhookAdapter) Probe(_ context.Context) (adapter.ProbeResult, error) {
	if w.webhookURL == "" {
		return adapter.ProbeResult{AdapterID: w.manifest.ID, Available: false, Details: "webhook_url is empty"}, nil
	}
	return adapter.ProbeResult{AdapterID: w.manifest.ID, Available: true, Details: "webhook endpoint configured"}, nil
}

func (w *WebhookAdapter) Register(_ context.Context, cfg map[string]any) (adapter.Manifest, error) {
	if u, ok := cfg["webhook_url"].(string); ok && strings.TrimSpace(u) != "" {
		w.webhookURL = strings.TrimSpace(u)
	}
	return w.manifest, nil
}

func (w *WebhookAdapter) CanWakeAutonomously() bool { return w.webhookURL != "" }

func (w *WebhookAdapter) Wake(ctx context.Context, payload adapter.WakePayload) (adapter.WakeAck, error) {
	if w.webhookURL == "" {
		return adapter.WakeAck{Accepted: false, FallbackReason: "webhook_url not configured"}, nil
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return adapter.WakeAck{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.webhookURL, bytes.NewReader(body))
	if err != nil {
		return adapter.WakeAck{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RelayMesh-Wakeup-ID", payload.WakeupID)
	req.Header.Set("X-RelayMesh-Workspace-ID", payload.WorkspaceID)
	req.Header.Set("X-RelayMesh-Task-ID", payload.TaskID)
	if payload.ScopedToken != "" {
		req.Header.Set("Authorization", "Bearer "+payload.ScopedToken)
	}

	resp, err := w.client.Do(req)
	if err != nil {
		return adapter.WakeAck{}, fmt.Errorf("webhook wake failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if msg != "" {
			return adapter.WakeAck{}, fmt.Errorf("webhook returned HTTP %d: %s", resp.StatusCode, msg)
		}
		return adapter.WakeAck{}, fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Accepted *bool  `json:"accepted"`
		RunRef   string `json:"run_ref"`
		Reason   string `json:"fallback_reason"`
	}
	_ = json.Unmarshal(respBody, &parsed)
	if parsed.Accepted != nil && !*parsed.Accepted {
		return adapter.WakeAck{Accepted: false, FallbackReason: parsed.Reason}, nil
	}
	runRef := strings.TrimSpace(parsed.RunRef)
	if runRef == "" {
		runRef = fmt.Sprintf("run_%s_%s", w.manifest.ID, payload.WakeupID)
	}
	return adapter.WakeAck{Accepted: true, RunRef: runRef}, nil
}

func (w *WebhookAdapter) Cancel(_ context.Context, _ string) error { return nil }
func (w *WebhookAdapter) Teardown(_ context.Context) error         { return nil }

// NewPullSeatAdapter wraps a pull_mcp_only adapter stamped with a specific seat's manifest identity.
func NewPullSeatAdapter(manifest adapter.Manifest) adapter.AgentAdapter {
	manifest.WakeMode = adapter.WakePullMCPOnly
	if manifest.AdapterName == "" {
		manifest.AdapterName = "@relaymesh/adapter-mcp-generic"
	}
	if manifest.Version == "" {
		manifest.Version = "0.1.0"
	}
	if manifest.DefaultTrustTier == "" {
		manifest.DefaultTrustTier = core.TrustT0Untrusted
	}
	return &MCPGenericAdapter{manifest: manifest}
}

// NewCustomCommandAdapter builds a CLI or stdio JSON-RPC adapter from a user-provided command line.
func NewCustomCommandAdapter(manifest adapter.Manifest, command string) (adapter.AgentAdapter, error) {
	parts := splitCommandLine(command)
	if len(parts) == 0 {
		return nil, fmt.Errorf("custom command for seat %q is empty", manifest.ID)
	}
	if manifest.Version == "" {
		manifest.Version = "0.1.0"
	}
	if manifest.AdapterName == "" {
		manifest.AdapterName = "@relaymesh/adapter-custom"
	}
	if manifest.WakeMode == adapter.WakePushRPC {
		return adapter.NewStdioPlugin(manifest, parts[0], parts[1:]...), nil
	}
	manifest.WakeMode = adapter.WakePushCLI
	return NewCLIDriver(manifest, CLIConfig{
		Binary:   parts[0],
		BaseArgs: parts[1:],
	}), nil
}

type seatOverrideAdapter struct {
	base     adapter.AgentAdapter
	manifest adapter.Manifest
}

// CloneWithSeat wraps base so wake events, briefs, and worktrees use seatID/displayName.
func CloneWithSeat(base adapter.AgentAdapter, seatID, displayName string) adapter.AgentAdapter {
	m := base.Manifest()
	if strings.TrimSpace(seatID) != "" {
		m.ID = strings.TrimSpace(seatID)
	}
	if strings.TrimSpace(displayName) != "" {
		m.DisplayName = strings.TrimSpace(displayName)
	}
	return &seatOverrideAdapter{base: base, manifest: m}
}

func (s *seatOverrideAdapter) Manifest() adapter.Manifest             { return s.manifest }
func (s *seatOverrideAdapter) Probe(ctx context.Context) (adapter.ProbeResult, error) {
	res, err := s.base.Probe(ctx)
	res.AdapterID = s.manifest.ID
	return res, err
}
func (s *seatOverrideAdapter) Register(ctx context.Context, cfg map[string]any) (adapter.Manifest, error) {
	_, err := s.base.Register(ctx, cfg)
	return s.manifest, err
}
func (s *seatOverrideAdapter) CanWakeAutonomously() bool { return s.base.CanWakeAutonomously() }
func (s *seatOverrideAdapter) Wake(ctx context.Context, payload adapter.WakePayload) (adapter.WakeAck, error) {
	return s.base.Wake(ctx, payload)
}
func (s *seatOverrideAdapter) Cancel(ctx context.Context, runRef string) error {
	return s.base.Cancel(ctx, runRef)
}
func (s *seatOverrideAdapter) Teardown(ctx context.Context) error { return s.base.Teardown(ctx) }
func (s *seatOverrideAdapter) WaitRun(ctx context.Context, runRef string) (adapter.RunOutcome, error) {
	if mon, ok := s.base.(adapter.RunMonitor); ok {
		return mon.WaitRun(ctx, runRef)
	}
	return adapter.RunOutcome{}, adapter.ErrRunStatusUnsupported
}

func splitCommandLine(raw string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped := false

	for _, r := range strings.TrimSpace(raw) {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
