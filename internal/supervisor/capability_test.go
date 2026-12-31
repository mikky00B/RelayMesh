package supervisor

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestCapabilityBasedRouting(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "caps.db"), "caps")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Pull-only research seat and push webhook research+seo seat.
	if _, err := store.UpsertWorkspaceAgent(ctx, sqlite.WorkspaceAgent{
		WorkspaceID:  "ws_caps",
		AgentID:      "pull-researcher",
		DisplayName:  "Pull Researcher",
		Driver:       "mcp-generic",
		WakeMode:     string(adapter.WakePullMCPOnly),
		Capabilities: []string{"web_research", "seo"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertWorkspaceAgent(ctx, sqlite.WorkspaceAgent{
		WorkspaceID:  "ws_caps",
		AgentID:      "push-researcher",
		DisplayName:  "Push Researcher",
		Driver:       "custom-webhook",
		WakeMode:     string(adapter.WakePushWebhook),
		WebhookURL:   "https://example.invalid/wake",
		Capabilities: []string{"web_research", "seo", "fact_check"},
	}); err != nil {
		t.Fatal(err)
	}

	sup := New(store, adapters.DefaultRegistry(), Config{WorkspaceID: "ws_caps"})

	// Prefers push seat over pull-only seat when both satisfy required capabilities.
	adp, err := sup.resolveAdapter(ctx, core.TaskSummary{
		TaskID: "t_1",
		Contract: core.HandoffContract{
			Goal:                 "Run research",
			RequiredCapabilities: []string{"web_research", "seo"},
		},
	})
	if err != nil || adp.Manifest().ID != "push-researcher" {
		t.Fatalf("expected push-researcher, got adp=%v err=%v", adp, err)
	}

	// Fails loudly when no seat satisfies all required capabilities.
	if _, err := sup.resolveAdapter(ctx, core.TaskSummary{
		TaskID: "t_2",
		Contract: core.HandoffContract{
			Goal:                 "Generate video",
			RequiredCapabilities: []string{"video_render"},
		},
	}); err == nil || !strings.Contains(err.Error(), "video_render") {
		t.Fatalf("expected fail-loud capability error, got %v", err)
	}

	// Explicit preferred seat still overrides capability matching.
	adpExplicit, err := sup.resolveAdapter(ctx, core.TaskSummary{
		TaskID: "t_3",
		Contract: core.HandoffContract{
			Goal:                 "Explicit pull check",
			PreferredAgent:       "pull-researcher",
			RequiredCapabilities: []string{"web_research"},
		},
	})
	if err != nil || adpExplicit.Manifest().ID != "pull-researcher" {
		t.Fatalf("expected explicit pull-researcher override, got adp=%v err=%v", adpExplicit, err)
	}
}
