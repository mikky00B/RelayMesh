package adapters

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
)

func TestWebhookAdapterWake(t *testing.T) {
	var gotAuth, gotWakeup string
	var gotPayload adapter.WakePayload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotWakeup = r.Header.Get("X-RelayMesh-Wakeup-ID")
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if gotPayload.TaskID == "fail_me" {
			http.Error(w, "downstream busy", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true, "run_ref": "remote_run_42"})
	}))
	defer srv.Close()

	adp := NewWebhookAdapter(adapter.Manifest{
		ID:               "remote-bot",
		DisplayName:      "Remote Bot",
		DefaultTrustTier: core.TrustT1Sandboxed,
	}, srv.URL)

	if !adp.CanWakeAutonomously() {
		t.Fatal("expected webhook adapter to support autonomous wake")
	}

	ack, err := adp.Wake(context.Background(), adapter.WakePayload{
		WakeupID:    "wk_1",
		WorkspaceID: "ws_1",
		TaskID:      "task_ok",
		ScopedToken: "rmtt_test_token",
	})
	if err != nil {
		t.Fatalf("Wake: %v", err)
	}
	if !ack.Accepted || ack.RunRef != "remote_run_42" {
		t.Fatalf("unexpected ack: %+v", ack)
	}
	if gotAuth != "Bearer rmtt_test_token" || gotWakeup != "wk_1" || gotPayload.TaskID != "task_ok" {
		t.Fatalf("unexpected request: auth=%q wakeup=%q task=%q", gotAuth, gotWakeup, gotPayload.TaskID)
	}

	if _, err := adp.Wake(context.Background(), adapter.WakePayload{TaskID: "fail_me"}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("expected HTTP 503 error, got %v", err)
	}
}

func TestPullSeatAndCloneWithSeatAndCustomCommand(t *testing.T) {
	pull := NewPullSeatAdapter(adapter.Manifest{
		ID:          "web-reviewer",
		DisplayName: "Web Reviewer",
	})
	if pull.CanWakeAutonomously() {
		t.Fatal("pull seat should not wake autonomously")
	}
	if pull.Manifest().ID != "web-reviewer" || pull.Manifest().WakeMode != adapter.WakePullMCPOnly {
		t.Fatalf("unexpected pull manifest: %+v", pull.Manifest())
	}

	cloned := CloneWithSeat(NewMCPGenericAdapter(), "custom-seat", "Custom Seat")
	if cloned.Manifest().ID != "custom-seat" || cloned.Manifest().DisplayName != "Custom Seat" {
		t.Fatalf("unexpected cloned manifest: %+v", cloned.Manifest())
	}

	parts := splitCommandLine(`python3 -u "my agent/runner.py" --mode fast`)
	if len(parts) != 5 || parts[2] != "my agent/runner.py" {
		t.Fatalf("unexpected splitCommandLine result: %#v", parts)
	}

	custom, err := NewCustomCommandAdapter(adapter.Manifest{
		ID:       "custom-cli",
		WakeMode: adapter.WakePushCLI,
	}, `echo "hello world"`)
	if err != nil {
		t.Fatalf("NewCustomCommandAdapter: %v", err)
	}
	if !custom.CanWakeAutonomously() || custom.Manifest().ID != "custom-cli" {
		t.Fatalf("unexpected custom adapter manifest: %+v", custom.Manifest())
	}
}
