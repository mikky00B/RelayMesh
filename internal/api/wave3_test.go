package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestWave3RBACInvitesAuditDigestAndLanes(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "wave3.db"), "wave3")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Create owner and personal workspace.
	owner, ws, err := store.UpsertUserAndEnsureWorkspace(ctx, "owner@example.com", "")
	if err != nil {
		t.Fatal(err)
	}

	// Pending invite for a brand-new user with viewer role.
	inv, immediate, err := store.InviteWorkspaceMember(ctx, ws.WorkspaceID, "viewer@example.com", "viewer", owner.Email)
	if err != nil || immediate != nil || inv.AcceptedAt != "" {
		t.Fatalf("expected pending invite, got inv=%+v imm=%+v err=%v", inv, immediate, err)
	}

	// When viewer@example.com signs up, invite auto-accepts with viewer role.
	viewer, _, err := store.UpsertUserAndEnsureWorkspace(ctx, "viewer@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	role, hasAccess, err := store.GetWorkspaceRole(ctx, ws.WorkspaceID, viewer.UserID)
	if err != nil || !hasAccess || role != "viewer" {
		t.Fatalf("expected viewer role after auto-accept, got role=%q access=%v err=%v", role, hasAccess, err)
	}
	canRead, _ := store.UserCanAccessWorkspace(ctx, viewer.UserID, ws.WorkspaceID)
	canWrite, _ := store.UserCanWriteWorkspace(ctx, viewer.UserID, ws.WorkspaceID)
	if !canRead || canWrite {
		t.Fatalf("expected viewer canRead=true canWrite=false, got read=%v write=%v", canRead, canWrite)
	}

	// Test HTTP endpoints with auth enabled using signed session cookies.
	handler := NewWithConfig(store, adapters.DefaultRegistry(), Config{
		AuthPassword:  "test-admin-password",
		AuthSecret:    []byte("wave3-test-secret-key-32-bytes!!"),
		Mode:          "cloud",
		DemoWorkspace: "demo",
	})
	mux := http.NewServeMux()
	handler.Mount(mux)

	cookieFor := func(p sessionPrincipal) *http.Cookie {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		handler.setSessionCookie(rr, req, p)
		return rr.Result().Cookies()[0]
	}
	ownerCookie := cookieFor(sessionPrincipal{UserID: owner.UserID, User: owner.DisplayName, Email: owner.Email, Role: "member"})
	viewerCookie := cookieFor(sessionPrincipal{UserID: viewer.UserID, User: viewer.DisplayName, Email: viewer.Email, Role: "member"})

	call := func(method, path string, body any, ck *http.Cookie) *httptest.ResponseRecorder {
		var r *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		} else {
			r = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
		if ck != nil {
			req.AddCookie(ck)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// Viewer can read overview, cannot create tasks or invite members.
	if rr := call(http.MethodGet, "/api/v1/overview?workspace="+ws.WorkspaceID, nil, viewerCookie); rr.Code != http.StatusOK {
		t.Fatalf("viewer overview expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if rr := call(http.MethodPost, "/api/v1/tasks", map[string]any{
		"workspace_id": ws.WorkspaceID,
		"title":        "Blocked",
		"goal":         "Viewer must not write",
	}, viewerCookie); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer create task expected 403, got %d: %s", rr.Code, rr.Body.String())
	}
	if rr := call(http.MethodPost, "/api/v1/members/invite", map[string]any{
		"workspace_id": ws.WorkspaceID,
		"email":        "other@example.com",
		"role":         "member",
	}, viewerCookie); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer invite expected 403, got %d: %s", rr.Code, rr.Body.String())
	}

	// Owner creates manager seat + task with lane + message with lane + checks digest & audit log.
	if rr := call(http.MethodPost, "/api/v1/agents", map[string]any{
		"workspace_id": ws.WorkspaceID,
		"agent_id":     "lead-planner",
		"display_name": "Lead Planner",
		"driver":       "mcp-generic",
		"is_manager":   true,
	}, ownerCookie); rr.Code != http.StatusCreated {
		t.Fatalf("create manager seat failed: %d %s", rr.Code, rr.Body.String())
	}

	createRes := call(http.MethodPost, "/api/v1/tasks", map[string]any{
		"workspace_id": ws.WorkspaceID,
		"title":        "SEO audit",
		"goal":         "Check metadata",
		"lane":         "research",
	}, ownerCookie)
	if createRes.Code != http.StatusCreated {
		t.Fatalf("owner create task failed: %d %s", createRes.Code, createRes.Body.String())
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(createRes.Body.Bytes(), &created)

	if rr := call(http.MethodPost, "/api/v1/tasks/"+created.TaskID+"/messages", map[string]any{
		"workspace_id": ws.WorkspaceID,
		"body":         "Collected top keywords",
		"lane":         "seo",
	}, ownerCookie); rr.Code != http.StatusCreated {
		t.Fatalf("post lane message failed: %d %s", rr.Code, rr.Body.String())
	}
	msgs, err := store.ListTaskMessages(ctx, ws.WorkspaceID, created.TaskID)
	if err != nil || len(msgs) != 1 || msgs[0].Lane != "seo" {
		t.Fatalf("expected message lane=seo, got %+v err=%v", msgs, err)
	}

	digestRes := call(http.MethodGet, "/api/v1/digest?workspace="+ws.WorkspaceID, nil, ownerCookie)
	if digestRes.Code != http.StatusOK || !strings.Contains(digestRes.Body.String(), "lead-planner") || !strings.Contains(digestRes.Body.String(), "Standup Digest") {
		t.Fatalf("unexpected digest: %d %s", digestRes.Code, digestRes.Body.String())
	}

	// Owner removes viewer member -> audit log records action and viewer loses access.
	if rr := call(http.MethodDelete, "/api/v1/members/"+viewer.UserID+"?workspace="+ws.WorkspaceID, nil, ownerCookie); rr.Code != http.StatusOK {
		t.Fatalf("remove viewer failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := call(http.MethodGet, "/api/v1/overview?workspace="+ws.WorkspaceID, nil, viewerCookie); rr.Code != http.StatusForbidden {
		t.Fatalf("removed viewer expected 403, got %d", rr.Code)
	}
	auditRes := call(http.MethodGet, "/api/v1/audit?workspace="+ws.WorkspaceID, nil, ownerCookie)
	if auditRes.Code != http.StatusOK || !strings.Contains(auditRes.Body.String(), "member.removed") {
		t.Fatalf("expected member.removed in audit log, got %d %s", auditRes.Code, auditRes.Body.String())
	}
}
