package mail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResendMailerSendAuthCode(t *testing.T) {
	var gotAuth string
	var gotBody resendRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"email_123"}`))
	}))
	defer srv.Close()

	m := NewResendMailer("test_key_abc", "RelayMesh <auth@example.com>")
	m.BaseURL = srv.URL

	err := m.SendAuthCode(context.Background(), "alice@example.com", "482910", "https://example.com/app?magic=tok123", 10*time.Minute)
	if err != nil {
		t.Fatalf("SendAuthCode failed: %v", err)
	}
	if gotAuth != "Bearer test_key_abc" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	if gotBody.From != "RelayMesh <auth@example.com>" {
		t.Fatalf("unexpected from: %q", gotBody.From)
	}
	if len(gotBody.To) != 1 || gotBody.To[0] != "alice@example.com" {
		t.Fatalf("unexpected to: %+v", gotBody.To)
	}
	if !strings.Contains(gotBody.Subject, "482910") {
		t.Fatalf("expected OTP in subject, got %q", gotBody.Subject)
	}
	if !strings.Contains(gotBody.HTML, "4 8 2 9 1 0") || !strings.Contains(gotBody.HTML, "https://example.com/app?magic=tok123") {
		t.Fatalf("expected spaced OTP and magic URL in HTML body")
	}
	if !strings.Contains(gotBody.Text, "482910") || !strings.Contains(gotBody.Text, "https://example.com/app?magic=tok123") {
		t.Fatalf("expected OTP and magic URL in text body")
	}
}

func TestResendMailerSendGateAlertAndErrorHandling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":"domain is not verified"}`))
	}))
	defer srv.Close()

	m := NewResendMailer("super_secret_key", "RelayMesh <auth@example.com>")
	m.BaseURL = srv.URL

	err := m.SendGateAlert(context.Background(), "owner@example.com", GateAlert{
		WorkspaceID: "ws_123",
		TaskID:      "task_1",
		GateID:      "gate_1",
		Reason:      "taint_boundary",
		Severity:    "high",
		Summary:     "Promotion paused for review <script>",
		ActionURL:   "https://example.com/app",
	})
	if err == nil {
		t.Fatal("expected error for 403 response")
	}
	if !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "domain is not verified") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), "super_secret_key") {
		t.Fatalf("error leaked API key: %v", err)
	}
}
