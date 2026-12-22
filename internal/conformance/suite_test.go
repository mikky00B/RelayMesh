package conformance

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
)

func placeholderManifest(id string) adapter.Manifest {
	return adapter.Manifest{
		ID:               id,
		AdapterName:      "@relaymesh/adapter-" + id,
		DisplayName:      id,
		Version:          "0.1.0",
		WakeMode:         adapter.WakePushRPC,
		DefaultTrustTier: core.TrustT1Sandboxed,
	}
}

func assertReportPassed(t *testing.T, rep Report) {
	t.Helper()
	if !rep.Passed {
		for _, c := range rep.Checks {
			if !c.Passed {
				t.Errorf("check %s FAILED: %s", c.Name, c.Details)
			}
		}
		t.Fatalf("conformance failed for %s: %d/%d passed", rep.AdapterID, rep.PassedCount, rep.Total)
	}
	if rep.Total != 7 || rep.PassedCount != 7 {
		t.Fatalf("expected 7/7 checks, got %d/%d", rep.PassedCount, rep.Total)
	}
}

func TestMCPGenericAdapterConformance(t *testing.T) {
	rep := Run(context.Background(), adapters.NewMCPGenericAdapter())
	assertReportPassed(t, rep)
}

func TestTypeScriptEchoExampleConformance(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in PATH")
	}
	script := filepath.Join("..", "..", "sdks", "ts-adapter-sdk", "examples", "echo-adapter.mjs")
	plugin := adapter.NewStdioPlugin(placeholderManifest("ts-echo"), nodeBin, script)
	rep := Run(context.Background(), plugin)
	assertReportPassed(t, rep)
}

func TestPythonEchoExampleConformance(t *testing.T) {
	pyBin, err := exec.LookPath("python")
	if err != nil {
		pyBin, err = exec.LookPath("python3")
		if err != nil {
			t.Skip("python not found in PATH")
		}
	}
	script := filepath.Join("..", "..", "sdks", "py-adapter-sdk", "examples", "echo_adapter.py")
	plugin := adapter.NewStdioPlugin(placeholderManifest("py-echo"), pyBin, script)
	rep := Run(context.Background(), plugin)
	assertReportPassed(t, rep)
}
