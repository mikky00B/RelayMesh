package a2a

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestA2AGatewayAndRemoteAdapterRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "a2a.db"), "a2a-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	NewGateway(store, srv.URL, "default").Mount(mux)

	// Verify both well-known paths return the AgentCard.
	for _, path := range []string{"/.well-known/agent-card.json", "/.well-known/agent.json"} {
		res, err := http.Get(srv.URL + path)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("card %s failed: status=%d err=%v", path, res.StatusCode, err)
		}
		var card map[string]any
		_ = json.NewDecoder(res.Body).Decode(&card)
		res.Body.Close()
		if card["name"] != "RelayMesh" {
			t.Fatalf("unexpected agent card at %s: %+v", path, card)
		}
	}

	// Outbound RemoteA2AAdapter probes and sends a task into the Gateway.
	remote := NewRemoteA2AAdapter("peer-1", srv.URL)
	probe, err := remote.Probe(ctx)
	if err != nil || !probe.Available || !strings.Contains(probe.Details, "RelayMesh") {
		t.Fatalf("expected available probe, got probe=%+v err=%v", probe, err)
	}
	ack, err := remote.Wake(ctx, adapter.WakePayload{
		WakeupID:      "wk_a2a_1",
		WorkspaceID:   "default",
		TaskID:        "remote_task",
		BriefMarkdown: "Analyze distributed cache contention",
	})
	if err != nil || !ack.Accepted {
		t.Fatalf("expected accepted A2A wake, got ack=%+v err=%v", ack, err)
	}

	tasks, err := store.ListTasks(ctx, "default")
	if err != nil || len(tasks) != 1 || !tasks[0].Tainted {
		t.Fatalf("expected 1 tainted T0 task persisted from A2A, got tasks=%+v err=%v", tasks, err)
	}
}
