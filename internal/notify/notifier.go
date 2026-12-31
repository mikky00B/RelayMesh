package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// ChannelKind selects the outbound notification payload format.
type ChannelKind string

const (
	ChannelSlack    ChannelKind = "slack"
	ChannelDiscord  ChannelKind = "discord"
	ChannelTelegram ChannelKind = "telegram"
	ChannelWebhook  ChannelKind = "webhook"
)

// Alert describes a Human Gate, pull-only brief, or board activity notification.
type Alert struct {
	Kind        string `json:"kind"` // gate.triggered | wakeup.fallback_to_human | task.created | task.assigned | message.posted | task.completed | task.failed
	WorkspaceID string `json:"workspace_id"`
	TaskID      string `json:"task_id,omitempty"`
	GateID      string `json:"gate_id,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Summary     string `json:"summary"`
	ActionURL   string `json:"action_url,omitempty"`
	PromptStub  string `json:"prompt_stub,omitempty"`
}

// Notifier dispatches alerts to human escalation channels.
type Notifier interface {
	Notify(ctx context.Context, alert Alert) error
}

// MultiNotifier fans out alerts to every configured channel.
type MultiNotifier struct {
	Channels []Notifier
}

func (m MultiNotifier) Notify(ctx context.Context, alert Alert) error {
	var firstErr error
	for _, ch := range m.Channels {
		if ch == nil {
			continue
		}
		if err := ch.Notify(ctx, alert); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// WebhookNotifier sends alerts formatted for Slack, Discord, Telegram, or signed HTTP webhooks.
type WebhookNotifier struct {
	Kind           ChannelKind
	URL            string
	TelegramChatID string
	HMACSecret     string
	Client         *http.Client
}

// Notify formats and POSTs alert to the configured channel.
func (w *WebhookNotifier) Notify(ctx context.Context, alert Alert) error {
	if w.URL == "" {
		return nil
	}
	text := formatAlertText(alert)
	var body any
	switch w.Kind {
	case ChannelSlack:
		body = map[string]any{"text": text}
	case ChannelDiscord:
		body = map[string]any{"content": text}
	case ChannelTelegram:
		body = map[string]any{"chat_id": w.TelegramChatID, "text": text}
	default:
		body = alert
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if w.HMACSecret != "" {
		mac := hmac.New(sha256.New, []byte(w.HMACSecret))
		mac.Write(raw)
		req.Header.Set("X-RelayMesh-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("notify %s failed: HTTP %d", w.Kind, resp.StatusCode)
	}
	return nil
}

func formatAlertText(a Alert) string {
	base := fmt.Sprintf("[RelayMesh %s] workspace=%s task=%s reason=%s: %s", a.Kind, a.WorkspaceID, a.TaskID, a.Reason, a.Summary)
	if a.PromptStub != "" {
		base += "\nPrompt: " + a.PromptStub
	}
	if a.ActionURL != "" {
		base += "\nAction: " + a.ActionURL
	}
	return base
}
