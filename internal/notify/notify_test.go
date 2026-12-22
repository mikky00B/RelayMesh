package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeTwin struct {
	called bool
}

func (f *fakeTwin) Invoke(_ context.Context, _ QueuedBrief) (bool, error) {
	f.called = true
	return true, nil
}

func TestBriefQueueAndAPITwinFallback(t *testing.T) {
	q := NewBriefQueue()
	b, handled, err := q.Enqueue(context.Background(), "default", "t_104", "chatgpt-web", "brief body")
	if err != nil || handled || !strings.Contains(b.PromptStub, "t_104") {
		t.Fatalf("unexpected enqueue: brief=%+v handled=%v err=%v", b, handled, err)
	}
	pending := q.ListPending("chatgpt-web")
	if len(pending) != 1 || pending[0].BriefID != b.BriefID {
		t.Fatalf("expected 1 pending brief, got %+v", pending)
	}
	if err := q.Ack(b.BriefID); err != nil {
		t.Fatalf("ack failed: %v", err)
	}
	if len(q.ListPending("chatgpt-web")) != 0 {
		t.Fatalf("expected 0 pending after ack")
	}

	twin := &fakeTwin{}
	q.SetFallback("muse-web", twin)
	_, handled2, err := q.Enqueue(context.Background(), "default", "t_105", "muse-web", "overnight")
	if err != nil || !handled2 || !twin.called {
		t.Fatalf("expected API twin fallback handled, got handled=%v called=%v err=%v", handled2, twin.called, err)
	}
}

func TestWebhookNotifierFormatsAndHMAC(t *testing.T) {
	var gotBody []byte
	var gotSig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotSig = r.Header.Get("X-RelayMesh-Signature")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	alert := Alert{
		Kind:        "gate.triggered",
		WorkspaceID: "default",
		TaskID:      "t_9",
		GateID:      "gate_1",
		Reason:      "taint_boundary",
		Summary:     "Merge blocked awaiting human review",
	}

	// Generic signed webhook
	n := &WebhookNotifier{Kind: ChannelWebhook, URL: srv.URL, HMACSecret: "super-secret"}
	if err := n.Notify(context.Background(), alert); err != nil {
		t.Fatalf("webhook notify: %v", err)
	}
	mac := hmac.New(sha256.New, []byte("super-secret"))
	mac.Write(gotBody)
	expectedSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig != expectedSig {
		t.Fatalf("HMAC mismatch: got=%q want=%q", gotSig, expectedSig)
	}

	// Slack
	if err := (&WebhookNotifier{Kind: ChannelSlack, URL: srv.URL}).Notify(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	var slack map[string]any
	_ = json.Unmarshal(gotBody, &slack)
	if !strings.Contains(slack["text"].(string), "taint_boundary") {
		t.Fatalf("unexpected slack payload: %s", string(gotBody))
	}

	// Discord
	if err := (&WebhookNotifier{Kind: ChannelDiscord, URL: srv.URL}).Notify(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	var discord map[string]any
	_ = json.Unmarshal(gotBody, &discord)
	if !strings.Contains(discord["content"].(string), "gate.triggered") {
		t.Fatalf("unexpected discord payload: %s", string(gotBody))
	}

	// Telegram
	if err := (&WebhookNotifier{Kind: ChannelTelegram, URL: srv.URL, TelegramChatID: "12345"}).Notify(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	var tg map[string]any
	_ = json.Unmarshal(gotBody, &tg)
	if tg["chat_id"] != "12345" {
		t.Fatalf("unexpected telegram payload: %s", string(gotBody))
	}
}
