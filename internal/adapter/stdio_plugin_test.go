package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

func TestStdioPluginLifecycle(t *testing.T) {
	p := NewStdioPlugin(
		Manifest{ID: "helper", AdapterName: "test-helper", DisplayName: "Helper", Version: "0.1.0", WakeMode: WakePushCLI, DefaultTrustTier: core.TrustT1Sandboxed},
		os.Args[0],
		"-test.run=TestHelperProcess",
	)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Ensure helper process activates via env var.
	t.Setenv("RELAYMESH_TEST_PLUGIN", "1")

	probe, err := p.Probe(ctx)
	if err != nil || !probe.Available {
		t.Fatalf("expected available probe, got probe=%+v err=%v", probe, err)
	}

	m, err := p.Register(ctx, map[string]any{"mode": "fast"})
	if err != nil || m.ID != "helper-plugin" {
		t.Fatalf("unexpected register manifest: %+v err=%v", m, err)
	}

	ack, err := p.Wake(ctx, WakePayload{
		WakeupID:      "wk_1",
		WorkspaceID:   "default",
		TaskID:        "t_1",
		BriefMarkdown: "do work",
	})
	if err != nil || !ack.Accepted || ack.RunRef != "run-42" {
		t.Fatalf("unexpected wake ack: %+v err=%v", ack, err)
	}

	if err := p.Cancel(ctx, ack.RunRef); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	if err := p.Teardown(ctx); err != nil {
		t.Fatalf("teardown failed: %v", err)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("RELAYMESH_TEST_PLUGIN") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req rpcRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		var result any
		switch req.Method {
		case "probe":
			result = ProbeResult{Available: true, Details: "ok"}
		case "register":
			result = Manifest{
				ID:               "helper-plugin",
				AdapterName:      "test-helper",
				DisplayName:      "Helper Plugin",
				Version:          "0.2.0",
				WakeMode:         WakePushCLI,
				DefaultTrustTier: core.TrustT1Sandboxed,
				Capabilities:     []string{"code_edit"},
			}
		case "wake":
			result = WakeAck{Accepted: true, RunRef: "run-42"}
		case "cancel":
			result = map[string]any{"cancelled": true}
		case "teardown":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"bye": true}})
			os.Exit(0)
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	os.Exit(0)
}
