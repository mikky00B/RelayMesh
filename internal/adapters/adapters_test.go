package adapters

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
)

func TestDefaultRegistryAndFallback(t *testing.T) {
	reg := DefaultRegistry()
	all := reg.All()
	if len(all) != 5 {
		t.Fatalf("expected 5 built-in drivers, got %d", len(all))
	}

	if a, ok := reg.FindByCapability("code_review"); !ok || a.Manifest().ID != "zcode" {
		t.Fatalf("expected zcode for code_review, got ok=%v id=%v", ok, a)
	}

	gen, ok := reg.Get("mcp-generic")
	if !ok {
		t.Fatalf("missing mcp-generic")
	}
	if gen.CanWakeAutonomously() {
		t.Fatalf("mcp-generic must be pull-only")
	}
	ack, err := gen.Wake(context.Background(), adapter.WakePayload{TaskID: "t_1"})
	if err != nil || ack.Accepted || ack.FallbackReason != "pull_mcp_only" {
		t.Fatalf("unexpected generic ack: %+v err=%v", ack, err)
	}
}

func TestCLIDriverWakeAndCancel(t *testing.T) {
	t.Setenv("RELAYMESH_TEST_CLI", "1")
	drv := NewCLIDriver(adapter.Manifest{
		ID:       "helper-cli",
		WakeMode: adapter.WakePushCLI,
	}, CLIConfig{
		Binary:   os.Args[0],
		BaseArgs: []string{"-test.run=TestHelperCLIProcess"},
	})

	ctx := context.Background()
	probe, err := drv.Probe(ctx)
	if err != nil || !probe.Available {
		t.Fatalf("expected available probe, got %+v err=%v", probe, err)
	}
	ack, err := drv.Wake(ctx, adapter.WakePayload{
		WakeupID:      "wk_1",
		WorkspaceID:   "default",
		TaskID:        "t_1",
		BriefMarkdown: "run brief",
		TimeoutMs:     5000,
	})
	if err != nil || !ack.Accepted || ack.RunRef == "" {
		t.Fatalf("expected accepted wake, got %+v err=%v", ack, err)
	}
	if err := drv.Cancel(ctx, ack.RunRef); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	if err := drv.Teardown(ctx); err != nil {
		t.Fatalf("teardown failed: %v", err)
	}
}

func TestHelperCLIProcess(t *testing.T) {
	if os.Getenv("RELAYMESH_TEST_CLI") != "1" {
		return
	}
	time.Sleep(2 * time.Second)
}
