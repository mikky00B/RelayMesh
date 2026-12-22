package a2a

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

// RemoteA2AAdapter implements adapter.AgentAdapter for any Linux Foundation A2A agent.
type RemoteA2AAdapter struct {
	manifest adapter.Manifest
	baseURL  string
	endpoint string
	client   *http.Client
}

// NewRemoteA2AAdapter creates an outbound A2A adapter targeting baseURL.
func NewRemoteA2AAdapter(id, baseURL string) *RemoteA2AAdapter {
	baseURL = strings.TrimRight(baseURL, "/")
	if id == "" {
		id = "a2a-remote"
	}
	return &RemoteA2AAdapter{
		manifest: adapter.Manifest{
			ID:               id,
			AdapterName:      "@relaymesh/adapter-a2a",
			DisplayName:      "Remote A2A Agent (" + baseURL + ")",
			Version:          "0.1.0",
			WakeMode:         adapter.WakePushA2A,
			DefaultTrustTier: core.TrustT0Untrusted,
			Capabilities:     []string{"a2a", "remote"},
		},
		baseURL:  baseURL,
		endpoint: baseURL + "/a2a",
		client:   &http.Client{Timeout: 15 * time.Second},
	}
}

func (r *RemoteA2AAdapter) Manifest() adapter.Manifest { return r.manifest }
func (r *RemoteA2AAdapter) CanWakeAutonomously() bool  { return true }
func (r *RemoteA2AAdapter) Register(_ context.Context, cfg map[string]any) (adapter.Manifest, error) {
	if u, ok := cfg["base_url"].(string); ok && u != "" {
		r.baseURL = strings.TrimRight(u, "/")
		r.endpoint = r.baseURL + "/a2a"
	}
	return r.manifest, nil
}

// Probe discovers the remote Agent Card at /.well-known/agent-card.json (falling back to /.well-known/agent.json).
func (r *RemoteA2AAdapter) Probe(ctx context.Context) (adapter.ProbeResult, error) {
	urls := []string{
		r.baseURL + "/.well-known/agent-card.json",
		r.baseURL + "/.well-known/agent.json",
	}
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := r.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var card struct {
				Name                string `json:"name"`
				SupportedInterfaces []struct {
					URL string `json:"url"`
				} `json:"supportedInterfaces"`
			}
			if json.Unmarshal(body, &card) == nil {
				if len(card.SupportedInterfaces) > 0 && card.SupportedInterfaces[0].URL != "" {
					r.endpoint = card.SupportedInterfaces[0].URL
				}
				return adapter.ProbeResult{AdapterID: r.manifest.ID, Available: true, Details: "A2A card: " + card.Name}, nil
			}
		}
		lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
	}
	return adapter.ProbeResult{AdapterID: r.manifest.ID, Available: false, Details: fmt.Sprintf("%v", lastErr)}, lastErr
}

// Wake dispatches an A2A JSON-RPC SendMessage request containing the Scoped Brief.
func (r *RemoteA2AAdapter) Wake(ctx context.Context, payload adapter.WakePayload) (adapter.WakeAck, error) {
	rpcBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      payload.WakeupID,
		"method":  "SendMessage",
		"params": map[string]any{
			"message": map[string]any{
				"messageId": core.NewID("a2amsg"),
				"role":      "ROLE_USER",
				"parts": []map[string]any{
					{"text": payload.BriefMarkdown},
				},
			},
		},
	}
	raw, err := json.Marshal(rpcBody)
	if err != nil {
		return adapter.WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(raw))
	if err != nil {
		return adapter.WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("A2A-Version", "1.0")
	resp, err := r.client.Do(req)
	if err != nil {
		return adapter.WakeAck{Accepted: false, FallbackReason: err.Error()}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return adapter.WakeAck{Accepted: false, FallbackReason: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))}, fmt.Errorf("A2A wake failed: HTTP %d", resp.StatusCode)
	}
	var rpcResp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &rpcResp) == nil && rpcResp.Error != nil {
		return adapter.WakeAck{Accepted: false, FallbackReason: rpcResp.Error.Message}, fmt.Errorf("A2A RPC error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return adapter.WakeAck{Accepted: true, RunRef: payload.WakeupID}, nil
}

func (r *RemoteA2AAdapter) Cancel(_ context.Context, _ string) error { return nil }
func (r *RemoteA2AAdapter) Teardown(_ context.Context) error         { return nil }
