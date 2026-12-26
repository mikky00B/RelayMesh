package adapters

import (
	"context"
	"fmt"
	"os"
	"strings"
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
	t.Setenv("RELAYMESH_TEST_CLI", "sleep")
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

func TestCLIDriverWaitRunOutcomes(t *testing.T) {
	ctx := context.Background()

	// 1. Exit 0 with stdout summary
	t.Setenv("RELAYMESH_TEST_CLI", "ok")
	drvOK := NewCLIDriver(adapter.Manifest{ID: "helper-ok", WakeMode: adapter.WakePushCLI}, CLIConfig{
		Binary:   os.Args[0],
		BaseArgs: []string{"-test.run=TestHelperCLIProcess"},
	})
	ack, err := drvOK.Wake(ctx, adapter.WakePayload{TaskID: "t_ok", BriefMarkdown: "hi", TimeoutMs: 5000})
	if err != nil || !ack.Accepted {
		t.Fatalf("wake ok failed: %+v %v", ack, err)
	}
	out, err := drvOK.WaitRun(ctx, ack.RunRef)
	if err != nil || out.Status != "completed" || out.ExitCode != 0 || !strings.Contains(out.OutputSummary, "HELLO_FROM_CLI") {
		t.Fatalf("unexpected ok outcome: %+v err=%v", out, err)
	}

	// 2. Non-zero exit
	t.Setenv("RELAYMESH_TEST_CLI", "fail")
	drvFail := NewCLIDriver(adapter.Manifest{ID: "helper-fail", WakeMode: adapter.WakePushCLI}, CLIConfig{
		Binary:   os.Args[0],
		BaseArgs: []string{"-test.run=TestHelperCLIProcess"},
	})
	ackF, err := drvFail.Wake(ctx, adapter.WakePayload{TaskID: "t_fail", BriefMarkdown: "hi", TimeoutMs: 5000})
	if err != nil || !ackF.Accepted {
		t.Fatalf("wake fail failed: %+v %v", ackF, err)
	}
	outF, err := drvFail.WaitRun(ctx, ackF.RunRef)
	if err != nil || outF.Status != "failed" || outF.ExitCode == 0 || !strings.Contains(outF.OutputSummary, "BOOM_ERROR") {
		t.Fatalf("unexpected fail outcome: %+v err=%v", outF, err)
	}

	// 3. Timeout
	t.Setenv("RELAYMESH_TEST_CLI", "sleep")
	drvTO := NewCLIDriver(adapter.Manifest{ID: "helper-to", WakeMode: adapter.WakePushCLI}, CLIConfig{
		Binary:   os.Args[0],
		BaseArgs: []string{"-test.run=TestHelperCLIProcess"},
	})
	ackT, err := drvTO.Wake(ctx, adapter.WakePayload{TaskID: "t_to", BriefMarkdown: "hi", TimeoutMs: 250})
	if err != nil || !ackT.Accepted {
		t.Fatalf("wake timeout failed: %+v %v", ackT, err)
	}
	outT, err := drvTO.WaitRun(ctx, ackT.RunRef)
	if err != nil || outT.Status != "timed_out" || outT.Reason != "timeout" {
		t.Fatalf("unexpected timeout outcome: %+v err=%v", outT, err)
	}
}

func TestHelperCLIProcess(t *testing.T) {
	switch os.Getenv("RELAYMESH_TEST_CLI") {
	case "sleep":
		time.Sleep(3 * time.Second)
	case "ok":
		fmt.Println("HELLO_FROM_CLI")
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "BOOM_ERROR")
		os.Exit(2)
	}
}
