package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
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

type bearerRoundTripper struct {
	token string
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}

func TestWorkspaceBoundTokenAndUserScopedAuthorization(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "scoped_mcp.db"), "scoped-mcp")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	alice, wsAlice1, err := store.UpsertUserAndEnsureWorkspace(ctx, "alice@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	wsAlice2, err := store.CreateUserWorkspace(ctx, alice.UserID, "Alice Project 2")
	if err != nil {
		t.Fatal(err)
	}
	_, wsBob, err := store.UpsertUserAndEnsureWorkspace(ctx, "bob@example.com", "")
	if err != nil {
		t.Fatal(err)
	}

	mcpSrv := NewWithOptions(store, Options{
		WorkspaceAuthorizer: func(ctx context.Context, ti *auth.TokenInfo, workspaceID string) (string, error) {
			ws := strings.TrimSpace(workspaceID)
			if ws == "" {
				defWS, err := store.UserDefaultWorkspace(ctx, ti.UserID)
				if err != nil {
					return "", err
				}
				ws = defWS
			}
			ok, err := store.UserCanAccessWorkspace(ctx, ti.UserID, ws)
			if err != nil {
				return "", err
			}
			if !ok {
				return "", fmt.Errorf("permission denied: workspace %q is not accessible to user", ws)
			}
			return ws, nil
		},
	})
	rawHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	// Also test built-in Extra["workspace_id"] enforcement on a server WITHOUT WorkspaceAuthorizer.
	builtinOnlySrv := New(store)
	builtinRawHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return builtinOnlySrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	verifier := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		switch token {
		case "tok_bound_ws_a":
			return &auth.TokenInfo{
				Scopes:     []string{"mcp:tools"},
				Expiration: time.Now().Add(time.Hour),
				UserID:     "usr_a",
				Extra:      map[string]any{"workspace_id": "ws_a"},
			}, nil
		case "tok_alice_all":
			return &auth.TokenInfo{
				Scopes:     []string{"mcp:tools"},
				Expiration: time.Now().Add(time.Hour),
				UserID:     alice.UserID,
			}, nil
		default:
			return nil, auth.ErrInvalidToken
		}
	}
	mw := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{
		Scopes: []string{"mcp:tools"},
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp-builtin", mw(builtinRawHandler))
	mux.Handle("/mcp-cloud", mw(rawHandler))
	httpSrv := httptest.NewServer(mux)
	defer httpSrv.Close()

	connect := func(endpoint, token string) *mcp.ClientSession {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
		cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   httpSrv.URL + endpoint,
			HTTPClient: &http.Client{Transport: bearerRoundTripper{token: token}},
		}, nil)
		if err != nil {
			t.Fatalf("connect %s failed: %v", endpoint, err)
		}
		return cs
	}

	// 1. Built-in workspace-bound token (Extra["workspace_id"] == "ws_a", nil WorkspaceAuthorizer)
	csBound := connect("/mcp-builtin", "tok_bound_ws_a")
	defer csBound.Close()

	// Empty workspace_id defaults to "ws_a"
	resDefault, err := csBound.CallTool(ctx, &mcp.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"task_id":   "t_ws_a_1",
			"title":     "Scoped default task",
			"goal":      "Verify default workspace binding",
			"author_id": "chatgpt-web",
		},
	})
	if err != nil || resDefault.IsError {
		t.Fatalf("expected empty workspace_id to default to ws_a, got err=%v res=%+v", err, resDefault)
	}
	if _, err := store.GetTask(ctx, "ws_a", "t_ws_a_1"); err != nil {
		t.Fatalf("expected task created in ws_a, got err=%v", err)
	}

	// Explicit matching workspace_id ("ws_a") succeeds
	resMatch, err := csBound.CallTool(ctx, &mcp.CallToolParams{
		Name: "workspace_brief",
		Arguments: map[string]any{
			"workspace_id": "ws_a",
			"agent_id":     "chatgpt-web",
		},
	})
	if err != nil || resMatch.IsError {
		t.Fatalf("expected ws_a brief to succeed, got err=%v res=%+v", err, resMatch)
	}

	// Mismatched workspace_id ("ws_b") is rejected without calling store
	resDeny, err := csBound.CallTool(ctx, &mcp.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"workspace_id": "ws_b",
			"task_id":      "t_ws_b_intrude",
			"title":        "Intrude",
			"goal":         "Should fail",
			"author_id":    "chatgpt-web",
		},
	})
	if err == nil && (resDeny == nil || !resDeny.IsError) {
		t.Fatalf("expected permission denied on ws_b, got success: %+v", resDeny)
	}
	if resDeny != nil && len(resDeny.Content) > 0 {
		txt := resDeny.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, `permission denied: token is scoped to workspace "ws_a"`) || !strings.Contains(txt, `"ws_b"`) {
			t.Fatalf("unexpected error text: %s", txt)
		}
	}
	if _, err := store.GetTask(ctx, "ws_b", "t_ws_b_intrude"); err == nil {
		t.Fatalf("task must not have been written to ws_b")
	}

	// 2. User-scoped OAuth token (Alice) via WorkspaceAuthorizer
	csAlice := connect("/mcp-cloud", "tok_alice_all")
	defer csAlice.Close()

	// Empty workspace_id defaults to Alice's primary workspace (wsAlice1)
	resAliceDef, err := csAlice.CallTool(ctx, &mcp.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"task_id":   "t_alice_primary",
			"title":     "Alice primary task",
			"goal":      "Runs in Alice primary workspace",
			"author_id": "alice-agent",
		},
	})
	if err != nil || resAliceDef.IsError {
		t.Fatalf("expected Alice default workspace task_create to succeed, got err=%v res=%+v", err, resAliceDef)
	}
	if _, err := store.GetTask(ctx, wsAlice1.WorkspaceID, "t_alice_primary"); err != nil {
		t.Fatalf("expected task in Alice primary workspace %s: %v", wsAlice1.WorkspaceID, err)
	}

	// Alice's second owned workspace succeeds
	resAlice2, err := csAlice.CallTool(ctx, &mcp.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"workspace_id": wsAlice2.WorkspaceID,
			"task_id":      "t_alice_second",
			"title":        "Alice second workspace task",
			"goal":         "Allowed",
			"author_id":    "alice-agent",
		},
	})
	if err != nil || resAlice2.IsError {
		t.Fatalf("expected Alice second workspace task_create to succeed, got err=%v res=%+v", err, resAlice2)
	}

	// Bob's workspace is strictly rejected
	resBobDeny, err := csAlice.CallTool(ctx, &mcp.CallToolParams{
		Name: "workspace_brief",
		Arguments: map[string]any{
			"workspace_id": wsBob.WorkspaceID,
			"agent_id":     "alice-agent",
		},
	})
	if err == nil && (resBobDeny == nil || !resBobDeny.IsError) {
		t.Fatalf("expected Alice token rejected on Bob workspace %s", wsBob.WorkspaceID)
	}
}
