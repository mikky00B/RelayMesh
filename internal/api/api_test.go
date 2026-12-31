package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/mail"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestMissionControlRESTWorkflow(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "api.db"), "api-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	New(store, adapters.DefaultRegistry()).Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Create task
	res, err := http.Post(srv.URL+"/api/v1/tasks", "application/json", bytes.NewBufferString(`{"title":"Build UI","goal":"Ship DAG view","preferred_agent":"codex"}`))
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("create task failed: status=%d err=%v", res.StatusCode, err)
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&created)
	res.Body.Close()

	// Fork debate branches
	forkRes, err := http.Post(srv.URL+"/api/v1/tasks/"+created.TaskID+"/fork", "application/json", bytes.NewBufferString(`{"mode":"debate","agents":["codex","zcode"]}`))
	if err != nil || forkRes.StatusCode != http.StatusCreated {
		t.Fatalf("fork failed: status=%d err=%v", forkRes.StatusCode, err)
	}
	forkRes.Body.Close()

	// Escalate and resolve gate
	gateID, err := store.EscalateGate(context.Background(), sqlite.EscalateGateParams{
		WorkspaceID: "default", TaskID: created.TaskID, AgentID: "codex", Summary: "Need approval",
	})
	if err != nil {
		t.Fatal(err)
	}
	resGate, err := http.Post(srv.URL+"/api/v1/gates/"+gateID+"/resolve", "application/json", bytes.NewBufferString(`{"decision":"approve","note":"ok"}`))
	if err != nil || resGate.StatusCode != http.StatusOK {
		t.Fatalf("resolve gate failed: status=%d err=%v", resGate.StatusCode, err)
	}
	resGate.Body.Close()

	// Overview includes all 3 tasks (1 source + 2 debate forks) and resolved gate
	ovRes, err := http.Get(srv.URL + "/api/v1/overview")
	if err != nil || ovRes.StatusCode != http.StatusOK {
		t.Fatalf("overview failed: status=%d err=%v", ovRes.StatusCode, err)
	}
	var ov struct {
		Tasks         []core.TaskSummary `json:"tasks"`
		ResolvedGates []core.GateSummary `json:"resolved_gates"`
	}
	_ = json.NewDecoder(ovRes.Body).Decode(&ov)
	ovRes.Body.Close()
	if len(ov.Tasks) != 3 || len(ov.ResolvedGates) != 1 {
		t.Fatalf("unexpected overview: tasks=%d resolved_gates=%d", len(ov.Tasks), len(ov.ResolvedGates))
	}
}

func TestAuthLoginSessionAndDemoReadOnlyIsolation(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "auth.db"), "auth-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mux := http.NewServeMux()
	NewWithConfig(store, adapters.DefaultRegistry(), Config{
		AuthPassword:  "s3cr3t-operator",
		Mode:          "cloud",
		DemoWorkspace: "demo",
	}).Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Unauthenticated private read -> 401
	res, err := http.Get(srv.URL + "/api/v1/overview?workspace=default")
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth private overview, got %d (err=%v)", res.StatusCode, err)
	}
	res.Body.Close()

	// Unauthenticated write -> 401 (even targeting demo workspace)
	wres, err := http.Post(srv.URL+"/api/v1/tasks", "application/json", bytes.NewBufferString(`{"workspace_id":"demo","title":"Nope","goal":"Blocked"}`))
	if err != nil || wres.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth task write, got %d (err=%v)", wres.StatusCode, err)
	}
	wres.Body.Close()

	// Unauthenticated public demo read -> 200
	dres, err := http.Get(srv.URL + "/api/v1/overview?workspace=demo")
	if err != nil || dres.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for public demo read, got %d (err=%v)", dres.StatusCode, err)
	}
	dres.Body.Close()

	// Bad password -> 401
	bres, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"password":"wrong"}`))
	if err != nil || bres.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %d (err=%v)", bres.StatusCode, err)
	}
	bres.Body.Close()

	// Valid login -> sets HttpOnly session cookie
	lres, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"password":"s3cr3t-operator"}`))
	if err != nil || lres.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid login, got %d (err=%v)", lres.StatusCode, err)
	}
	cookies := lres.Cookies()
	lres.Body.Close()
	if len(cookies) == 0 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", cookies)
	}

	// Authenticated private read -> 200
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/overview?workspace=default", nil)
	req.AddCookie(cookies[0])
	ares, err := http.DefaultClient.Do(req)
	if err != nil || ares.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for auth private overview, got %d (err=%v)", ares.StatusCode, err)
	}
	ares.Body.Close()

	// Authenticated write -> 201
	wreq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/tasks", bytes.NewBufferString(`{"title":"Authed","goal":"Works"}`))
	wreq.Header.Set("Content-Type", "application/json")
	wreq.AddCookie(cookies[0])
	wares, err := http.DefaultClient.Do(wreq)
	if err != nil || wares.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for auth task write, got %d (err=%v)", wares.StatusCode, err)
	}
	wares.Body.Close()

	// Logout clears cookie
	outRes, err := http.Post(srv.URL+"/api/v1/auth/logout", "application/json", nil)
	if err != nil || outRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for logout, got %d (err=%v)", outRes.StatusCode, err)
	}
	outCookies := outRes.Cookies()
	outRes.Body.Close()
	if len(outCookies) == 0 || outCookies[0].MaxAge >= 0 {
		t.Fatalf("expected expired cookie on logout, got %+v", outCookies)
	}
}

type mockMailer struct {
	codes  map[string]string
	magics map[string]string
}

func newMockMailer() *mockMailer {
	return &mockMailer{
		codes:  make(map[string]string),
		magics: make(map[string]string),
	}
}

func (m *mockMailer) SendAuthCode(_ context.Context, toEmail, code, magicURL string, _ time.Duration) error {
	m.codes[toEmail] = code
	if u, err := url.Parse(magicURL); err == nil {
		m.magics[toEmail] = u.Query().Get("magic")
	}
	return nil
}

func (m *mockMailer) SendGateAlert(_ context.Context, _ string, _ mail.GateAlert) error {
	return nil
}

func (m *mockMailer) SendActivityAlert(_ context.Context, _ string, _ mail.ActivityAlert) error {
	return nil
}

func TestEmailOTPMagicLinkAndMultiUserIsolation(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "multi.db"), "multi-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mailer := newMockMailer()
	mux := http.NewServeMux()
	NewWithConfig(store, adapters.DefaultRegistry(), Config{
		AuthSecret:    []byte("test-signing-secret-32-bytes-ok!"),
		Mode:          "cloud",
		DemoWorkspace: "demo",
		PublicURL:     "https://relay.example.test",
		Mailer:        mailer,
	}).Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Auth status reflects email auth enabled & password auth disabled
	stRes, err := http.Get(srv.URL + "/api/v1/auth/status")
	if err != nil || stRes.StatusCode != http.StatusOK {
		t.Fatalf("auth status failed: %d %v", stRes.StatusCode, err)
	}
	var st struct {
		AuthEnabled         bool `json:"auth_enabled"`
		EmailAuthEnabled    bool `json:"email_auth_enabled"`
		PasswordAuthEnabled bool `json:"password_auth_enabled"`
	}
	_ = json.NewDecoder(stRes.Body).Decode(&st)
	stRes.Body.Close()
	if !st.AuthEnabled || !st.EmailAuthEnabled || st.PasswordAuthEnabled {
		t.Fatalf("unexpected auth status: %+v", st)
	}

	// 1. Alice requests OTP
	reqA, _ := http.Post(srv.URL+"/api/v1/auth/request-code", "application/json", bytes.NewBufferString(`{"email":"alice@example.com"}`))
	if reqA.StatusCode != http.StatusOK {
		t.Fatalf("alice request-code failed: %d", reqA.StatusCode)
	}
	reqA.Body.Close()
	aliceCode := mailer.codes["alice@example.com"]
	if len(aliceCode) != 6 {
		t.Fatalf("expected 6-digit OTP for alice, got %q", aliceCode)
	}

	// Wrong code rejected
	badRes, _ := http.Post(srv.URL+"/api/v1/auth/verify-code", "application/json", bytes.NewBufferString(`{"email":"alice@example.com","code":"000000"}`))
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong OTP, got %d", badRes.StatusCode)
	}
	badRes.Body.Close()

	// Valid OTP logs Alice in and provisions personal workspace
	okBody, _ := json.Marshal(map[string]string{"email": "alice@example.com", "code": aliceCode})
	verA, _ := http.Post(srv.URL+"/api/v1/auth/verify-code", "application/json", bytes.NewReader(okBody))
	if verA.StatusCode != http.StatusOK {
		t.Fatalf("alice verify-code failed: %d", verA.StatusCode)
	}
	aliceCookie := verA.Cookies()[0]
	var aliceAuth struct {
		Role             string `json:"role"`
		DefaultWorkspace string `json:"default_workspace"`
	}
	_ = json.NewDecoder(verA.Body).Decode(&aliceAuth)
	verA.Body.Close()
	if aliceAuth.Role != "member" || !strings.HasPrefix(aliceAuth.DefaultWorkspace, "ws_") {
		t.Fatalf("unexpected alice auth payload: %+v", aliceAuth)
	}

	// Replaying OTP fails
	replayRes, _ := http.Post(srv.URL+"/api/v1/auth/verify-code", "application/json", bytes.NewReader(okBody))
	if replayRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed OTP, got %d", replayRes.StatusCode)
	}
	replayRes.Body.Close()

	// Alice can create a task in her own workspace
	doReq := func(method, path, body string, cookie *http.Cookie) *http.Response {
		var r *http.Request
		if body != "" {
			r, _ = http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r, _ = http.NewRequest(method, srv.URL+path, nil)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	r := doReq(http.MethodPost, "/api/v1/tasks", `{"workspace_id":"`+aliceAuth.DefaultWorkspace+`","title":"Alice task","goal":"Private"}`, aliceCookie)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for alice own workspace write, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Alice can create a second isolated workspace and seed sample workflow into it
	r = doReq(http.MethodPost, "/api/v1/workspaces", `{"name":"Side Project"}`, aliceCookie)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating workspace, got %d", r.StatusCode)
	}
	var aliceWS2 WorkspaceItem
	_ = json.NewDecoder(r.Body).Decode(&aliceWS2)
	r.Body.Close()

	r = doReq(http.MethodPost, "/api/v1/demo/seed", `{"workspace_id":"`+aliceWS2.WorkspaceID+`"}`, aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 seeding alice second workspace, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Alice is blocked from default (read/write) and demo (write)
	r = doReq(http.MethodGet, "/api/v1/overview?workspace=default", "", aliceCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member reading default, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodPost, "/api/v1/tasks", `{"workspace_id":"default","title":"Nope","goal":"Forbidden"}`, aliceCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member writing default, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodPost, "/api/v1/tasks", `{"workspace_id":"demo","title":"Nope","goal":"ReadOnly"}`, aliceCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member writing demo, got %d", r.StatusCode)
	}
	r.Body.Close()

	// 2. Bob signs in via Magic Link
	reqB, _ := http.Post(srv.URL+"/api/v1/auth/request-code", "application/json", bytes.NewBufferString(`{"email":"bob@example.com"}`))
	if reqB.StatusCode != http.StatusOK {
		t.Fatalf("bob request-code failed: %d", reqB.StatusCode)
	}
	reqB.Body.Close()
	bobMagic := mailer.magics["bob@example.com"]
	if bobMagic == "" {
		t.Fatal("expected magic token for bob")
	}
	magicBody, _ := json.Marshal(map[string]string{"magic_token": bobMagic})
	verB, _ := http.Post(srv.URL+"/api/v1/auth/verify-code", "application/json", bytes.NewReader(magicBody))
	if verB.StatusCode != http.StatusOK {
		t.Fatalf("bob magic verify failed: %d", verB.StatusCode)
	}
	bobCookie := verB.Cookies()[0]
	var bobAuth struct {
		DefaultWorkspace string `json:"default_workspace"`
	}
	_ = json.NewDecoder(verB.Body).Decode(&bobAuth)
	verB.Body.Close()
	if bobAuth.DefaultWorkspace == aliceAuth.DefaultWorkspace {
		t.Fatal("expected distinct personal workspaces for Alice and Bob")
	}

	// Cross-user isolation: Bob cannot read or write Alice's workspace
	r = doReq(http.MethodGet, "/api/v1/overview?workspace="+aliceAuth.DefaultWorkspace, "", bobCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob reading alice workspace, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodGet, "/api/v1/events?workspace="+aliceAuth.DefaultWorkspace, "", bobCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob reading alice events, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodPost, "/api/v1/tasks", `{"workspace_id":"`+aliceAuth.DefaultWorkspace+`","title":"Intrude","goal":"Blocked"}`, bobCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob writing alice workspace, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Workspace lists are isolated per user
	r = doReq(http.MethodGet, "/api/v1/workspaces", "", aliceCookie)
	var aliceList struct {
		Workspaces []string `json:"workspaces"`
	}
	_ = json.NewDecoder(r.Body).Decode(&aliceList)
	r.Body.Close()
	if len(aliceList.Workspaces) != 2 {
		t.Fatalf("expected 2 workspaces for alice, got %+v", aliceList.Workspaces)
	}

	r = doReq(http.MethodGet, "/api/v1/workspaces", "", bobCookie)
	var bobList struct {
		Workspaces []string `json:"workspaces"`
	}
	_ = json.NewDecoder(r.Body).Decode(&bobList)
	r.Body.Close()
	if len(bobList.Workspaces) != 1 || bobList.Workspaces[0] != bobAuth.DefaultWorkspace {
		t.Fatalf("expected only bob's personal workspace, got %+v", bobList.Workspaces)
	}

	// Agents & Tokens CRUD + cross-user isolation
	r = doReq(http.MethodPost, "/api/v1/agents", `{"workspace_id":"`+aliceAuth.DefaultWorkspace+`","agent_id":"codex","display_name":"OpenAI Codex","driver":"codex","role_prompt":"Build backend"}`, aliceCookie)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 adding agent, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Bob cannot read or mutate Alice's tokens or mutate Alice's agents
	r = doReq(http.MethodGet, "/api/v1/tokens?workspace="+aliceAuth.DefaultWorkspace, "", bobCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob reading alice tokens, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodDelete, "/api/v1/agents/codex?workspace="+aliceAuth.DefaultWorkspace, "", bobCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob deleting alice agent, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Alice generates and revokes a scoped MCP token
	r = doReq(http.MethodPost, "/api/v1/tokens", `{"workspace_id":"`+aliceAuth.DefaultWorkspace+`","name":"ChatGPT Web"}`, aliceCookie)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating token, got %d", r.StatusCode)
	}
	var tokOut struct {
		Token  string                `json:"token"`
		Record sqlite.WorkspaceToken `json:"record"`
	}
	_ = json.NewDecoder(r.Body).Decode(&tokOut)
	r.Body.Close()
	if !strings.HasPrefix(tokOut.Token, "rmtk_") {
		t.Fatalf("unexpected token prefix: %q", tokOut.Token)
	}

	// Alice registers an Ed25519 device key
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	devKey := "laptop-a=" + base64.StdEncoding.EncodeToString(pub)
	r = doReq(http.MethodPost, "/api/v1/devices", `{"device_key":"`+devKey+`","label":"Main Laptop"}`, aliceCookie)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 registering device, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Bob cannot hijack Alice's device_id
	r = doReq(http.MethodPost, "/api/v1/devices", `{"device_key":"`+devKey+`","label":"Hijack"}`, bobCookie)
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on device hijack attempt, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Alice deletes her token and agent cleanly
	r = doReq(http.MethodDelete, "/api/v1/tokens/"+tokOut.Record.TokenID+"?workspace="+aliceAuth.DefaultWorkspace, "", aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 revoking token, got %d", r.StatusCode)
	}
	r.Body.Close()
	r = doReq(http.MethodDelete, "/api/v1/agents/codex?workspace="+aliceAuth.DefaultWorkspace, "", aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting agent, got %d", r.StatusCode)
	}
	r.Body.Close()
}

func TestTaskMessagesCompleteRetryAndWorkspaceAuth(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "tasks_inspector.db"), "inspector-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx := context.Background()
	mailer := newMockMailer()
	mux := http.NewServeMux()
	NewWithConfig(store, adapters.DefaultRegistry(), Config{
		AuthSecret:    []byte("inspector-signing-secret-32-bytes"),
		Mode:          "cloud",
		DemoWorkspace: "demo",
		PublicURL:     "https://relay.example.test",
		Mailer:        mailer,
	}).Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Seed demo task + message for public read-only verification.
	_, demoTaskID, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: "demo",
		Title:       "Demo Task",
		Contract:    core.HandoffContract{Goal: "Read-only demo check"},
		Actor:       core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostThread(ctx, sqlite.ThreadPostParams{
		WorkspaceID: "demo",
		TaskID:      demoTaskID,
		AuthorID:    "agent:codex",
		Body:        "Demo status update",
	}); err != nil {
		t.Fatal(err)
	}

	loginEmail := func(email string) (*http.Cookie, string) {
		t.Helper()
		reqRes, err := http.Post(srv.URL+"/api/v1/auth/request-code", "application/json", bytes.NewBufferString(`{"email":"`+email+`"}`))
		if err != nil || reqRes.StatusCode != http.StatusOK {
			t.Fatalf("request-code(%s) failed: status=%v err=%v", email, reqRes.StatusCode, err)
		}
		reqRes.Body.Close()
		code := mailer.codes[email]
		verBody, _ := json.Marshal(map[string]string{"email": email, "code": code})
		verRes, err := http.Post(srv.URL+"/api/v1/auth/verify-code", "application/json", bytes.NewReader(verBody))
		if err != nil || verRes.StatusCode != http.StatusOK {
			t.Fatalf("verify-code(%s) failed: status=%v err=%v", email, verRes.StatusCode, err)
		}
		var payload struct {
			DefaultWorkspace string `json:"default_workspace"`
		}
		_ = json.NewDecoder(verRes.Body).Decode(&payload)
		ck := verRes.Cookies()[0]
		verRes.Body.Close()
		return ck, payload.DefaultWorkspace
	}

	doReq := func(method, path, body string, cookie *http.Cookie) *http.Response {
		t.Helper()
		var req *http.Request
		if body != "" {
			req, _ = http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req, _ = http.NewRequest(method, srv.URL+path, nil)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	aliceCookie, aliceWS := loginEmail("alice@example.com")
	bobCookie, _ := loginEmail("bob@example.com")

	// Unauthenticated public read on demo messages succeeds (200), private fails (401).
	r := doReq(http.MethodGet, "/api/v1/tasks/"+demoTaskID+"/messages?workspace=demo", "", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for unauth demo messages read, got %d", r.StatusCode)
	}
	r.Body.Close()

	r = doReq(http.MethodGet, "/api/v1/tasks/"+demoTaskID+"/messages?workspace="+aliceWS, "", nil)
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth private messages read, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Unauthenticated complete/retry rejected with 401.
	r = doReq(http.MethodPost, "/api/v1/tasks/"+demoTaskID+"/complete", `{"workspace_id":"demo","summary":"nope"}`, nil)
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth complete, got %d", r.StatusCode)
	}
	r.Body.Close()

	r = doReq(http.MethodPost, "/api/v1/tasks/"+demoTaskID+"/retry", `{"workspace_id":"demo","reason":"nope"}`, nil)
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth retry, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Authenticated member complete/retry against read-only demo workspace rejected with 403.
	r = doReq(http.MethodPost, "/api/v1/tasks/"+demoTaskID+"/complete", `{"workspace_id":"demo","summary":"nope"}`, aliceCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member demo complete, got %d", r.StatusCode)
	}
	r.Body.Close()

	r = doReq(http.MethodPost, "/api/v1/tasks/"+demoTaskID+"/retry", `{"workspace_id":"demo","reason":"nope"}`, aliceCookie)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member demo retry, got %d", r.StatusCode)
	}
	r.Body.Close()

	// Create upstream task t1 and dependent task t2 in Alice's workspace.
	_, t1, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: aliceWS,
		Title:       "Upstream Task",
		Contract:    core.HandoffContract{Goal: "Produce artifact"},
		Actor:       core.Actor{Kind: core.ActorHuman, ID: "alice@example.com", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, t2, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID: aliceWS,
		Title:       "Downstream Task",
		Contract:    core.HandoffContract{Goal: "Verify artifact", DependsOn: []string{t1}},
		Actor:       core.Actor{Kind: core.ActorHuman, ID: "alice@example.com", TrustTier: core.TrustT1Sandboxed},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Post 2 messages on t1 and 1 message on t2; verify ordering & filtering.
	_, _ = store.PostThread(ctx, sqlite.ThreadPostParams{WorkspaceID: aliceWS, TaskID: t1, AuthorID: "agent:codex", Body: "First reply"})
	_, _ = store.PostThread(ctx, sqlite.ThreadPostParams{WorkspaceID: aliceWS, TaskID: t2, AuthorID: "agent:zcode", Body: "Other task reply"})
	_, _ = store.PostThread(ctx, sqlite.ThreadPostParams{WorkspaceID: aliceWS, TaskID: t1, AuthorID: "agent:zcode", Body: "Second reply"})

	// Cross-user Bob is rejected (403) on messages, complete, and retry.
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/tasks/" + t1 + "/messages?workspace=" + aliceWS, ""},
		{http.MethodPost, "/api/v1/tasks/" + t1 + "/complete", `{"workspace_id":"` + aliceWS + `","summary":"hijack"}`},
		{http.MethodPost, "/api/v1/tasks/" + t1 + "/retry", `{"workspace_id":"` + aliceWS + `","reason":"hijack"}`},
	} {
		resp := doReq(tc.method, tc.path, tc.body, bobCookie)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for cross-user %s %s, got %d", tc.method, tc.path, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// Alice reads t1 messages in ascending seq order.
	r = doReq(http.MethodGet, "/api/v1/tasks/"+t1+"/messages?workspace="+aliceWS, "", aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 reading t1 messages, got %d", r.StatusCode)
	}
	var msgResp struct {
		Messages []sqlite.TaskMessage `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&msgResp)
	r.Body.Close()
	if len(msgResp.Messages) != 2 ||
		msgResp.Messages[0].Body != "First reply" ||
		msgResp.Messages[1].Body != "Second reply" ||
		msgResp.Messages[0].Seq >= msgResp.Messages[1].Seq {
		t.Fatalf("unexpected task messages payload: %+v", msgResp.Messages)
	}

	// Simulate failed wake + terminal failure on t1, then retry via API.
	_ = store.RecordWakeupFailed(ctx, aliceWS, core.WakeupFailedPayload{
		WakeupID:      "wk_test1",
		AgentID:       "codex",
		TaskID:        t1,
		RunRef:        "run_123",
		Reason:        "timeout",
		DurationMs:    4500,
		OutputSummary: "timed out waiting for CLI",
	})
	_ = store.FailTask(ctx, aliceWS, t1, "codex", "timeout", "timed out waiting for CLI", false, "")

	r = doReq(http.MethodPost, "/api/v1/tasks/"+t1+"/retry", `{"workspace_id":"`+aliceWS+`","reason":"Retry after CLI fix"}`, aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 retrying failed task, got %d", r.StatusCode)
	}
	var retryResp struct {
		OK      bool   `json:"ok"`
		EventID string `json:"event_id"`
		Seq     int64  `json:"seq"`
	}
	_ = json.NewDecoder(r.Body).Decode(&retryResp)
	r.Body.Close()
	if !retryResp.OK || retryResp.EventID == "" || retryResp.Seq <= 0 {
		t.Fatalf("unexpected retry response: %+v", retryResp)
	}
	requeued, err := store.GetTask(ctx, aliceWS, t1)
	if err != nil {
		t.Fatal(err)
	}
	if requeued.State != core.TaskStateQueued || requeued.WakeStatus != "" || requeued.WakeSummary != "" || requeued.WakeRunRef != "" || requeued.WakeDurationMs != 0 {
		t.Fatalf("expected task requeued with cleared wake fields, got %+v", requeued)
	}

	// Complete t1 via API and verify dependent t2 is reported in unblocked_task_ids.
	r = doReq(http.MethodPost, "/api/v1/tasks/"+t1+"/complete", `{"workspace_id":"`+aliceWS+`","summary":"Manually verified"}`, aliceCookie)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 completing t1, got %d", r.StatusCode)
	}
	var compResp struct {
		OK               bool     `json:"ok"`
		EventID          string   `json:"event_id"`
		Seq              int64    `json:"seq"`
		UnblockedTaskIDs []string `json:"unblocked_task_ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&compResp)
	r.Body.Close()
	if !compResp.OK || compResp.EventID == "" || compResp.Seq <= retryResp.Seq {
		t.Fatalf("unexpected complete response: %+v", compResp)
	}
	if len(compResp.UnblockedTaskIDs) != 1 || compResp.UnblockedTaskIDs[0] != t2 {
		t.Fatalf("expected [%s] unblocked, got %+v", t2, compResp.UnblockedTaskIDs)
	}

	// Completing or retrying an already completed task returns 400.
	r = doReq(http.MethodPost, "/api/v1/tasks/"+t1+"/complete", `{"workspace_id":"`+aliceWS+`"}`, aliceCookie)
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 completing already-completed task, got %d", r.StatusCode)
	}
	r.Body.Close()

	r = doReq(http.MethodPost, "/api/v1/tasks/"+t1+"/retry", `{"workspace_id":"`+aliceWS+`"}`, aliceCookie)
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 retrying completed task, got %d", r.StatusCode)
	}
	r.Body.Close()
}
