package scaffold

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/conformance"
	"github.com/mikky00B/RelayMesh/internal/core"
)

func testManifest(id string) adapter.Manifest {
	return adapter.Manifest{
		ID:               id,
		AdapterName:      "@community/relaymesh-adapter-" + id,
		DisplayName:      id,
		Version:          "0.1.0",
		WakeMode:         adapter.WakePushRPC,
		DefaultTrustTier: core.TrustT1Sandboxed,
	}
}

func TestGenerateAdapterInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	if _, err := GenerateAdapter(dir, "../bad", "ts"); err == nil {
		t.Fatal("expected error for invalid adapter name")
	}
	if _, err := GenerateAdapter(dir, "good-name", "rust"); err == nil {
		t.Fatal("expected error for unsupported language")
	}
}

func TestGenerateAndConformTS(t *testing.T) {
	dir := t.TempDir()
	files, err := GenerateAdapter(dir, "demo-ts", "ts")
	if err != nil {
		t.Fatalf("GenerateAdapter(ts): %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not in PATH")
	}
	plugin := adapter.NewStdioPlugin(testManifest("demo-ts"), nodeBin, filepath.Join(dir, "adapter.mjs"))
	rep := conformance.Run(context.Background(), plugin)
	if !rep.Passed {
		t.Fatalf("generated TS adapter failed conformance: %+v", rep)
	}
}

func TestGenerateAndConformPy(t *testing.T) {
	dir := t.TempDir()
	files, err := GenerateAdapter(dir, "demo-py", "py")
	if err != nil {
		t.Fatalf("GenerateAdapter(py): %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}
	pyBin, err := exec.LookPath("python")
	if err != nil {
		pyBin, err = exec.LookPath("python3")
		if err != nil {
			t.Skip("python not in PATH")
		}
	}
	plugin := adapter.NewStdioPlugin(testManifest("demo-py"), pyBin, filepath.Join(dir, "adapter.py"))
	rep := conformance.Run(context.Background(), plugin)
	if !rep.Passed {
		t.Fatalf("generated Python adapter failed conformance: %+v", rep)
	}
}

func TestGenerateAndConformGo(t *testing.T) {
	dir := t.TempDir()
	files, err := GenerateAdapter(dir, "demo-go", "go")
	if err != nil {
		t.Fatalf("GenerateAdapter(go): %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
		t.Fatalf("missing main.go: %v", err)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not in PATH")
	}
	binName := "demo-go"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(dir, binName)
	cmd := exec.Command(goBin, "build", "-o", binPath, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build generated adapter failed: %v\n%s", err, string(out))
	}
	plugin := adapter.NewStdioPlugin(testManifest("demo-go"), binPath)
	rep := conformance.Run(context.Background(), plugin)
	if !rep.Passed {
		t.Fatalf("generated Go adapter failed conformance: %+v", rep)
	}
}
