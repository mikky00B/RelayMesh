package mcpserver

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestMultiAgentWorkflowOverMCP(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "relayd.db"), "test-mcp")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	srv := New(store)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer ss.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer cs.Close()

	// Verify all 12 tools are registered.
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(listed.Tools) != 12 {
		t.Fatalf("expected 12 MCP tools, got %d", len(listed.Tools))
	}

	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("call %s failed: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("call %s returned tool error: %+v", name, res.Content)
		}
		return res
	}

	// Agent A (chatgpt-web, T0_UNTRUSTED) publishes spec v1 & creates task.
	call("artifact_patch", map[string]any{
		"artifact_id": "auth_spec",
		"kind":        "spec",
		"title":       "Auth Spec",
		"content":     "Implement OAuth 2.1 PKCE callback",
		"author_id":   "chatgpt-web",
		"trust_tier":  "T0_UNTRUSTED",
	})
	call("task_create", map[string]any{
		"task_id":   "t_auth",
		"title":     "Implement auth",
		"goal":      "Build PKCE handler with tests",
		"author_id": "chatgpt-web",
		"inputs":    []map[string]any{{"artifact_id": "auth_spec", "version": 1}},
	})

	// Agent B (codex, T1_SANDBOXED) reads brief, claims task, acquires lease, patches code, hands off to zcode.
	briefB := call("workspace_brief", map[string]any{"agent_id": "codex", "task_id": "t_auth", "advance_cursor": true})
	txtB := briefB.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(txtB, "TAINT WARNING") || !strings.Contains(txtB, "auth_spec@v1") {
		t.Fatalf("unexpected codex brief:\n%s", txtB)
	}
	call("task_claim", map[string]any{"task_id": "t_auth", "agent_id": "codex"})
	call("lease_acquire", map[string]any{"resource_uri": "file://internal/auth/pkce.go", "holder_id": "codex", "task_id": "t_auth"})
	call("artifact_patch", map[string]any{
		"artifact_id":  "pkce_patch",
		"task_id":      "t_auth",
		"kind":         "patch",
		"title":        "PKCE patch",
		"content":      "diff --git a/pkce.go b/pkce.go\n+func VerifyPKCE() {}",
		"patch_format": "unified_diff",
		"author_id":    "codex",
	})
	call("handoff_request", map[string]any{
		"task_id":    "t_auth",
		"from_agent": "codex",
		"to_agent":   "zcode",
		"reason":     "Cross-model code review",
	})

	// Agent C (zcode, T1_SANDBOXED) checks brief delta, reads patch, posts pinned review decision.
	briefC := call("workspace_brief", map[string]any{"agent_id": "zcode", "task_id": "t_auth", "advance_cursor": true})
	txtC := briefC.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(txtC, "pkce_patch@v1") || !strings.Contains(txtC, "task.handoff_requested") {
		t.Fatalf("unexpected zcode brief:\n%s", txtC)
	}
	patchRes := call("artifact_read", map[string]any{"artifact_id": "pkce_patch"})
	if !strings.Contains(patchRes.Content[0].(*mcp.TextContent).Text, "VerifyPKCE") {
		t.Fatalf("unexpected patch content")
	}
	call("thread_post", map[string]any{
		"task_id":      "t_auth",
		"author_id":    "zcode",
		"body":         "Approved PKCE implementation; ready for tests.",
		"pin_decision": true,
	})

	// Create dependent task and verify task_complete unblocks it.
	call("task_create", map[string]any{
		"task_id":    "t_deploy",
		"title":      "Deploy auth",
		"goal":       "Ship OAuth handler",
		"depends_on": []string{"t_auth"},
		"author_id":  "antigravity",
	})
	completeRes := call("task_complete", map[string]any{
		"task_id":  "t_auth",
		"agent_id": "zcode",
		"summary":  "PKCE handler implemented and reviewed.",
	})
	if !strings.Contains(completeRes.Content[0].(*mcp.TextContent).Text, "unblocked 1") {
		t.Fatalf("expected task_complete to unblock dependent task, got: %s", completeRes.Content[0].(*mcp.TextContent).Text)
	}

	// Verify task_fail transitions state (terminal and retryable).
	failRes := call("task_fail", map[string]any{
		"task_id":   "t_deploy",
		"agent_id":  "antigravity",
		"summary":   "temporary network timeout",
		"retryable": true,
	})
	if !strings.Contains(failRes.Content[0].(*mcp.TextContent).Text, "state=queued") {
		t.Fatalf("expected retryable task_fail to requeue, got: %s", failRes.Content[0].(*mcp.TextContent).Text)
	}
	failTerm := call("task_fail", map[string]any{
		"task_id":   "t_deploy",
		"agent_id":  "antigravity",
		"summary":   "missing credentials",
		"retryable": false,
	})
	if !strings.Contains(failTerm.Content[0].(*mcp.TextContent).Text, "state=failed") {
		t.Fatalf("expected terminal task_fail to fail, got: %s", failTerm.Content[0].(*mcp.TextContent).Text)
	}
}
