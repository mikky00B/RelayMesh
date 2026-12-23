package demo

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestSeedPopulatesAndIsIdempotent(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "demo.db"), "demo-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	res, err := Seed(context.Background(), store, "demo")
	if err != nil {
		t.Fatalf("Seed failed: %v", err)
	}
	if res.AlreadySeeded {
		t.Fatal("expected first Seed to populate fresh workspace")
	}
	if res.Tasks != 7 || res.Artifacts != 3 || res.OpenGates != 2 || res.ResolvedGates != 1 || res.ActiveLeases != 2 {
		t.Fatalf("unexpected seed counts: %+v", res)
	}
	if math.Abs(res.TotalSpendUSD-0.42) > 0.001 {
		t.Fatalf("expected total spend ~0.42, got %.4f", res.TotalSpendUSD)
	}

	res2, err := Seed(context.Background(), store, "demo")
	if err != nil {
		t.Fatalf("second Seed failed: %v", err)
	}
	if !res2.AlreadySeeded {
		t.Fatal("expected second Seed to report AlreadySeeded=true")
	}
	if res2.EventCount != res.EventCount {
		t.Fatalf("expected idempotent event count %d, got %d", res.EventCount, res2.EventCount)
	}
}
