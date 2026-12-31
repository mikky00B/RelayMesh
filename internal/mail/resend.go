package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultResendBaseURL = "https://api.resend.com"

// GateAlert carries context for a Human Gate notification email.
type GateAlert struct {
	WorkspaceID string
	TaskID      string
	GateID      string
	Reason      string
	Severity    string
	Summary     string
	ActionURL   string
}

// ActivityAlert carries context for generic task/reply/completion notification emails.
type ActivityAlert struct {
	Kind        string
	WorkspaceID string
	TaskID      string
	AgentID     string
	Title       string
	Summary     string
	ActionURL   string
}

// Mailer abstracts transactional email delivery for auth, gate alerts, and board activity.
type Mailer interface {
	SendAuthCode(ctx context.Context, toEmail, code, magicURL string, ttl time.Duration) error
	SendGateAlert(ctx context.Context, toEmail string, alert GateAlert) error
	SendActivityAlert(ctx context.Context, toEmail string, alert ActivityAlert) error
}

// ResendMailer sends transactional emails via the Resend HTTP API using Go stdlib.
type ResendMailer struct {
	APIKey     string
	From       string
	BaseURL    string
	HTTPClient *http.Client
}

// NewResendMailer constructs a ResendMailer targeting https://api.resend.com.
func NewResendMailer(apiKey, from string) *ResendMailer {
	if from == "" {
		from = "RelayMesh <auth@relaymesh.local>"
	}
	return &ResendMailer{
		APIKey:  apiKey,
		From:    from,
		BaseURL: defaultResendBaseURL,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

type resendRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html"`
	Text    string   `json:"text"`
}

type resendError struct {
	Message string `json:"message"`
	Name    string `json:"name"`
}

func (m *ResendMailer) send(ctx context.Context, reqBody resendRequest) error {
	if m.APIKey == "" {
		return errors.New("resend API key is not configured")
	}
	base := strings.TrimRight(m.BaseURL, "/")
	if base == "" {
		base = defaultResendBaseURL
	}
	client := m.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal email request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/emails", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build email request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+m.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("resend request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var apiErr resendError
	if json.Unmarshal(raw, &apiErr) == nil && apiErr.Message != "" {
		return fmt.Errorf("resend error (HTTP %d): %s", resp.StatusCode, apiErr.Message)
	}
	msg := strings.TrimSpace(string(raw))
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return fmt.Errorf("resend error (HTTP %d): %s", resp.StatusCode, msg)
}

// SendAuthCode sends a 6-digit OTP and 1-click Magic Link sign-in email.
func (m *ResendMailer) SendAuthCode(ctx context.Context, toEmail, code, magicURL string, ttl time.Duration) error {
	minutes := int(ttl.Minutes())
	if minutes <= 0 {
		minutes = 10
	}
	spacedCode := strings.Join(strings.Split(code, ""), " ")
	escCode := html.EscapeString(spacedCode)
	escURL := html.EscapeString(magicURL)
	subject := fmt.Sprintf("Your RelayMesh sign-in code: %s", code)

	textBody := fmt.Sprintf(
		"Your RelayMesh sign-in code is: %s\n\n"+
			"Or sign in with one click:\n%s\n\n"+
			"This code and link expire in %d minutes and can only be used once.\n"+
			"If you did not request this email, you can safely ignore it.\n",
		code, magicURL, minutes,
	)

	htmlBody := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:32px 16px;background-color:#09090b;color:#fafafa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <table role="presentation" cellpadding="0" cellspacing="0" width="100%%" style="max-width:480px;margin:0 auto;background-color:#111114;border:1px solid #27272a;border-radius:16px;overflow:hidden;">
    <tr>
      <td style="padding:28px 28px 8px 28px;">
        <div style="font-size:15px;font-weight:600;letter-spacing:-0.01em;color:#fafafa;">RelayMesh</div>
        <h1 style="margin:18px 0 8px 0;font-size:20px;font-weight:600;letter-spacing:-0.02em;color:#fafafa;">Sign in to Mission Control</h1>
        <p style="margin:0;font-size:13px;line-height:1.6;color:#a1a1aa;">Enter this 6-digit verification code or use the magic link below. Both expire in %d minutes.</p>
      </td>
    </tr>
    <tr>
      <td style="padding:18px 28px;">
        <div style="background-color:#09090b;border:1px solid #27272a;border-radius:12px;padding:18px 16px;text-align:center;font-family:'SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace;font-size:28px;font-weight:700;letter-spacing:0.18em;color:#fafafa;">%s</div>
      </td>
    </tr>
    <tr>
      <td style="padding:0 28px 24px 28px;text-align:center;">
        <a href="%s" style="display:inline-block;width:100%%;box-sizing:border-box;background-color:#10b981;color:#09090b;text-decoration:none;font-size:14px;font-weight:600;padding:12px 18px;border-radius:10px;">Sign in with Magic Link</a>
      </td>
    </tr>
    <tr>
      <td style="padding:16px 28px 24px 28px;border-top:1px solid #27272a;">
        <p style="margin:0;font-size:12px;line-height:1.5;color:#71717a;">This sign-in code is single-use. If you did not request it, you can safely ignore this message.</p>
      </td>
    </tr>
  </table>
</body>
</html>`, minutes, escCode, escURL)

	return m.send(ctx, resendRequest{
		From:    m.From,
		To:      []string{toEmail},
		Subject: subject,
		HTML:    htmlBody,
		Text:    textBody,
	})
}

// SendGateAlert notifies a workspace owner that autonomy paused at a Human Gate.
func (m *ResendMailer) SendGateAlert(ctx context.Context, toEmail string, alert GateAlert) error {
	reason := alert.Reason
	if reason == "" {
		reason = "approval_required"
	}
	severity := alert.Severity
	if severity == "" {
		severity = "warning"
	}
	ws := alert.WorkspaceID
	if ws == "" {
		ws = "default"
	}
	subject := fmt.Sprintf("[RelayMesh Gate] %s in %s", reason, ws)

	escReason := html.EscapeString(reason)
	escSeverity := html.EscapeString(severity)
	escWS := html.EscapeString(ws)
	escTask := html.EscapeString(alert.TaskID)
	escGate := html.EscapeString(alert.GateID)
	escSummary := html.EscapeString(alert.Summary)
	escURL := html.EscapeString(alert.ActionURL)

	textBody := fmt.Sprintf(
		"RelayMesh paused autonomy at a Human Gate.\n\n"+
			"Workspace: %s\nTask: %s\nGate: %s\nReason: %s (%s)\n\n%s\n\nReview in Mission Control:\n%s\n",
		ws, alert.TaskID, alert.GateID, reason, severity, alert.Summary, alert.ActionURL,
	)

	htmlBody := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:32px 16px;background-color:#09090b;color:#fafafa;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <table role="presentation" cellpadding="0" cellspacing="0" width="100%%" style="max-width:520px;margin:0 auto;background-color:#111114;border:1px solid #27272a;border-radius:16px;overflow:hidden;">
    <tr>
      <td style="padding:26px 28px 16px 28px;">
        <div style="font-size:14px;font-weight:600;color:#fafafa;">RelayMesh · Human Gate</div>
        <div style="display:inline-block;margin-top:14px;padding:4px 10px;border-radius:999px;background-color:rgba(245,158,11,0.15);border:1px solid rgba(245,158,11,0.45);color:#fcd34d;font-size:11px;font-weight:600;">%s · %s</div>
        <h1 style="margin:12px 0 6px 0;font-size:18px;font-weight:600;color:#fafafa;">Workspace %s requires review</h1>
        <p style="margin:0;font-size:13px;line-height:1.6;color:#d4d4d8;">%s</p>
      </td>
    </tr>
    <tr>
      <td style="padding:4px 28px 18px 28px;">
        <div style="background-color:#09090b;border:1px solid #27272a;border-radius:10px;padding:12px 14px;font-family:'SFMono-Regular',Consolas,Menlo,monospace;font-size:12px;color:#a1a1aa;line-height:1.7;">
          task: <span style="color:#fafafa;">%s</span><br>
          gate: <span style="color:#fafafa;">%s</span>
        </div>
      </td>
    </tr>
    <tr>
      <td style="padding:0 28px 26px 28px;">
        <a href="%s" style="display:inline-block;background-color:#10b981;color:#09090b;text-decoration:none;font-size:13px;font-weight:600;padding:10px 18px;border-radius:8px;">Open Gate Inbox</a>
      </td>
    </tr>
  </table>
</body>
</html>`, escReason, escSeverity, escWS, escSummary, escTask, escGate, escURL)

	return m.send(ctx, resendRequest{
		From:    m.From,
		To:      []string{toEmail},
		Subject: subject,
		HTML:    htmlBody,
		Text:    textBody,
	})
}

// SendActivityAlert sends a generic email notification for task assignment (including pull-only seats),
// task completion, or task failure.
func (m *ResendMailer) SendActivityAlert(ctx context.Context, toEmail string, alert ActivityAlert) error {
	title := strings.TrimSpace(alert.Title)
	if title == "" {
		title = alert.Kind
	}
	subject := fmt.Sprintf("[RelayMesh] %s — %s", title, alert.WorkspaceID)
	textBody := fmt.Sprintf("%s\n\nWorkspace: %s\nTask: %s\nSeat: %s\n\n%s\n\nOpen: %s\n",
		title, alert.WorkspaceID, alert.TaskID, alert.AgentID, alert.Summary, alert.ActionURL)
	esc := html.EscapeString
	seatHTML := ""
	if alert.AgentID != "" {
		seatHTML = " · Seat: <code>" + esc(alert.AgentID) + "</code>"
	}
	htmlBody := fmt.Sprintf(`<!doctype html>
<html>
<body style="background:#09090b;color:#f4f4f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;padding:24px;">
  <div style="max-width:520px;margin:0 auto;background:#111114;border:1px solid #27272a;border-radius:12px;padding:24px;">
    <div style="font-size:12px;color:#10b981;font-weight:600;margin-bottom:8px;">RelayMesh · %s</div>
    <h1 style="font-size:17px;margin:0 0 10px;color:#fafafa;">%s</h1>
    <p style="font-size:13px;color:#d4d4d8;line-height:1.5;margin:0 0 16px;">%s</p>
    <div style="font-size:12px;color:#a1a1aa;margin-bottom:18px;">
      Workspace: <code>%s</code> · Task: <code>%s</code>%s
    </div>
    <a href="%s" style="display:inline-block;background:#10b981;color:#09090b;font-weight:600;font-size:13px;text-decoration:none;padding:10px 16px;border-radius:8px;">Open Workspace</a>
  </div>
</body>
</html>`,
		esc(alert.Kind), esc(title), esc(alert.Summary),
		esc(alert.WorkspaceID), esc(alert.TaskID), seatHTML, esc(alert.ActionURL),
	)
	return m.send(ctx, resendRequest{
		From:    m.From,
		To:      []string{toEmail},
		Subject: subject,
		HTML:    htmlBody,
		Text:    textBody,
	})
}
