package cloudmcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/mcpserver"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestOAuth21PKCEAndProtectedRemoteMCP(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "cloud.db"), "cloud-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mcpSrv := mcpserver.New(store)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	oauth := NewOAuthServer(OAuthConfig{
		IssuerURL:    srv.URL,
		ResourceURL:  srv.URL + "/mcp",
		ResourceName: "RelayMesh Test Cloud",
		Scopes:       []string{"mcp:tools"},
		TokenTTL:     10 * time.Minute,
	})
	oauth.Mount(mux, mcpHandler)

	// 1. RFC 9728 discovery
	res, err := http.Get(srv.URL + "/.well-known/oauth-protected-resource")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("RFC 9728 failed: status=%d err=%v", res.StatusCode, err)
	}
	var prm map[string]any
	_ = json.NewDecoder(res.Body).Decode(&prm)
	res.Body.Close()
	if prm["resource"] != srv.URL+"/mcp" {
		t.Fatalf("unexpected resource metadata: %+v", prm)
	}

	// 2. Unauthenticated POST /mcp must return 401 with WWW-Authenticate resource_metadata
	unauthReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewBufferString(`{}`))
	unauthRes, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	unauthRes.Body.Close()
	if unauthRes.StatusCode != http.StatusUnauthorized || !strings.Contains(unauthRes.Header.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("expected 401 + resource_metadata, got status=%d www=%q", unauthRes.StatusCode, unauthRes.Header.Get("WWW-Authenticate"))
	}

	// 3. Dynamic Client Registration
	regBody := `{"client_name":"chatgpt-web","redirect_uris":["https://chatgpt.com/oauth/callback"]}`
	regRes, err := http.Post(srv.URL+"/oauth/register", "application/json", strings.NewReader(regBody))
	if err != nil || regRes.StatusCode != http.StatusCreated {
		t.Fatalf("register failed: status=%d err=%v", regRes.StatusCode, err)
	}
	var regOut struct {
		ClientID string `json:"client_id"`
	}
	_ = json.NewDecoder(regRes.Body).Decode(&regOut)
	regRes.Body.Close()

	// 4. Authorize with PKCE S256 + RFC 8707 resource
	verifier := "relaymesh-test-pkce-verifier-1234567890"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	noRedirect := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	authURL := srv.URL + "/oauth/authorize?" + url.Values{
		"client_id":             {regOut.ClientID},
		"redirect_uri":          {"https://chatgpt.com/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {srv.URL + "/mcp"},
		"state":                 {"xyz"},
	}.Encode()
	authRes, err := noRedirect.Get(authURL)
	if err != nil || authRes.StatusCode != http.StatusFound {
		t.Fatalf("authorize failed: status=%d err=%v", authRes.StatusCode, err)
	}
	loc, _ := url.Parse(authRes.Header.Get("Location"))
	code := loc.Query().Get("code")
	authRes.Body.Close()

	// 5. Wrong PKCE verifier rejected
	badTok, _ := http.PostForm(srv.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {regOut.ClientID},
		"redirect_uri":  {"https://chatgpt.com/oauth/callback"},
		"code_verifier": {"wrong"},
		"resource":      {srv.URL + "/mcp"},
	})
	if badTok.StatusCode == http.StatusOK {
		t.Fatalf("expected wrong PKCE verifier rejected")
	}
	badTok.Body.Close()

	// 6. Fresh code -> valid token exchange
	authRes2, _ := noRedirect.Get(authURL)
	loc2, _ := url.Parse(authRes2.Header.Get("Location"))
	code2 := loc2.Query().Get("code")
	authRes2.Body.Close()

	tokRes, err := http.PostForm(srv.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code2},
		"client_id":     {regOut.ClientID},
		"redirect_uri":  {"https://chatgpt.com/oauth/callback"},
		"code_verifier": {verifier},
		"resource":      {srv.URL + "/mcp"},
	})
	if err != nil || tokRes.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(tokRes.Body)
		t.Fatalf("token exchange failed: status=%d body=%s err=%v", tokRes.StatusCode, string(b), err)
	}
	var tokOut struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(tokRes.Body).Decode(&tokOut)
	tokRes.Body.Close()

	// 7. Call Streamable HTTP /mcp with valid bearer token
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			req.Header.Set("Authorization", "Bearer "+tokOut.AccessToken)
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "chatgpt-web", Version: "1.0.0"}, nil)
	cs, err := mcpClient.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("authenticated MCP connect failed: %v", err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 12 {
		t.Fatalf("expected 12 tools over OAuth MCP, got err=%v count=%d", err, len(tools.Tools))
	}
}

func TestExtraVerifierWorkspaceBearerToken(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "extra.db"), "extra-test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mcpSrv := mcpserver.New(store)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	oauth := NewOAuthServer(OAuthConfig{
		IssuerURL:   srv.URL,
		ResourceURL: srv.URL + "/mcp",
		Scopes:      []string{"mcp:tools"},
		ExtraVerifier: func(_ context.Context, token string) (*auth.TokenInfo, error) {
			if token == "rmtk_valid_ws_token" {
				return &auth.TokenInfo{
					Scopes:     []string{"mcp:tools"},
					Expiration: time.Now().Add(time.Hour),
					UserID:     "usr_1",
				}, nil
			}
			return nil, auth.ErrInvalidToken
		},
	})
	oauth.Mount(mux, mcpHandler)

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			req.Header.Set("Authorization", "Bearer rmtk_valid_ws_token")
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "workspace-token-client", Version: "1.0.0"}, nil)
	cs, err := mcpClient.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("workspace bearer token MCP connect failed: %v", err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 12 {
		t.Fatalf("expected 12 tools over workspace bearer token, got err=%v count=%d", err, len(tools.Tools))
	}
}

func TestOAuthPersistenceAcrossRestartAndRefreshToken(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "oauth_persist.db"), "oauth-persist")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mcpSrv := mcpserver.New(store)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	// Server #1: register client and run PKCE authorization_code flow.
	mux1 := http.NewServeMux()
	srv1 := httptest.NewServer(mux1)
	defer srv1.Close()

	oauth1 := NewOAuthServer(OAuthConfig{
		IssuerURL:   srv1.URL,
		ResourceURL: srv1.URL + "/mcp",
		Scopes:      []string{"mcp:tools"},
		TokenTTL:    10 * time.Minute,
		Store:       store,
	})
	oauth1.Mount(mux1, mcpHandler)

	regRes, err := http.Post(srv1.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"chatgpt-web","redirect_uris":["https://chatgpt.com/oauth/callback"]}`))
	if err != nil || regRes.StatusCode != http.StatusCreated {
		t.Fatalf("register failed: %d %v", regRes.StatusCode, err)
	}
	var regOut struct {
		ClientID string `json:"client_id"`
	}
	_ = json.NewDecoder(regRes.Body).Decode(&regOut)
	regRes.Body.Close()

	verifier := "persist-pkce-verifier-1234567890"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	noRedirect := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	authRes, err := noRedirect.Get(srv1.URL + "/oauth/authorize?" + url.Values{
		"client_id":             {regOut.ClientID},
		"redirect_uri":          {"https://chatgpt.com/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {srv1.URL + "/mcp"},
	}.Encode())
	if err != nil || authRes.StatusCode != http.StatusFound {
		t.Fatalf("authorize failed: %d %v", authRes.StatusCode, err)
	}
	loc, _ := url.Parse(authRes.Header.Get("Location"))
	code := loc.Query().Get("code")
	authRes.Body.Close()

	tokRes, err := http.PostForm(srv1.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {regOut.ClientID},
		"redirect_uri":  {"https://chatgpt.com/oauth/callback"},
		"code_verifier": {verifier},
		"resource":      {srv1.URL + "/mcp"},
	})
	if err != nil || tokRes.StatusCode != http.StatusOK {
		t.Fatalf("token exchange failed: %d %v", tokRes.StatusCode, err)
	}
	var tokOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.NewDecoder(tokRes.Body).Decode(&tokOut)
	tokRes.Body.Close()
	if tokOut.AccessToken == "" || tokOut.RefreshToken == "" {
		t.Fatalf("expected access_token and refresh_token, got %+v", tokOut)
	}

	// Server #2: brand-new OAuthServer instance backed by same SQLite DB (simulating deploy/restart).
	mux2 := http.NewServeMux()
	srv2 := httptest.NewServer(mux2)
	defer srv2.Close()

	oauth2 := NewOAuthServer(OAuthConfig{
		IssuerURL:   srv2.URL,
		ResourceURL: srv1.URL + "/mcp", // matches original resource audience
		Scopes:      []string{"mcp:tools"},
		TokenTTL:    10 * time.Minute,
		Store:       store,
	})
	oauth2.Mount(mux2, mcpHandler)

	// 1. Original access_token still works after restart!
	connectWith := func(tok string) error {
		hc := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				req.Header.Set("Authorization", "Bearer "+tok)
				return http.DefaultTransport.RoundTrip(req)
			}),
		}
		mc := mcp.NewClient(&mcp.Implementation{Name: "persist-test", Version: "1.0.0"}, nil)
		cs, err := mc.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint:   srv2.URL + "/mcp",
			HTTPClient: hc,
		}, nil)
		if err != nil {
			return err
		}
		defer cs.Close()
		tools, err := cs.ListTools(context.Background(), nil)
		if err != nil || len(tools.Tools) != 12 {
			return io.ErrUnexpectedEOF
		}
		return nil
	}

	if err := connectWith(tokOut.AccessToken); err != nil {
		t.Fatalf("persisted access_token failed after restart: %v", err)
	}

	// 2. Refresh token rotates cleanly on Server #2.
	refRes, err := http.PostForm(srv2.URL+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokOut.RefreshToken},
		"client_id":     {regOut.ClientID},
	})
	if err != nil || refRes.StatusCode != http.StatusOK {
		t.Fatalf("refresh_token failed: %d %v", refRes.StatusCode, err)
	}
	var refOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.NewDecoder(refRes.Body).Decode(&refOut)
	refRes.Body.Close()
	if refOut.AccessToken == "" || refOut.RefreshToken == "" || refOut.RefreshToken == tokOut.RefreshToken {
		t.Fatalf("expected rotated refresh_token, got %+v", refOut)
	}

	if err := connectWith(refOut.AccessToken); err != nil {
		t.Fatalf("refreshed access_token failed: %v", err)
	}

	// 3. Reusing old rotated refresh token must fail with 400.
	reuseRes, err := http.PostForm(srv2.URL+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokOut.RefreshToken},
		"client_id":     {regOut.ClientID},
	})
	if err != nil || reuseRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 reusing rotated refresh token, got %d %v", reuseRes.StatusCode, err)
	}
	reuseRes.Body.Close()
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOAuthSessionConsentLoginRedirectAndWorkspaceBinding(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "oauth_consent.db"), "oauth-consent")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	alice, wsAlice1, err := store.UpsertUserAndEnsureWorkspace(ctx, "alice@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	wsAlice2, err := store.CreateUserWorkspace(ctx, alice.UserID, "Alice Second")
	if err != nil {
		t.Fatal(err)
	}
	_, wsBob, err := store.UpsertUserAndEnsureWorkspace(ctx, "bob@example.com", "")
	if err != nil {
		t.Fatal(err)
	}

	mcpSrv := mcpserver.NewWithOptions(store, mcpserver.Options{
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
			if err != nil || !ok {
				return "", auth.ErrInvalidToken
			}
			return ws, nil
		},
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	var activeUser string
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	oauth := NewOAuthServer(OAuthConfig{
		IssuerURL:        srv.URL,
		ResourceURL:      srv.URL + "/mcp",
		Scopes:           []string{"mcp:tools"},
		TokenTTL:         10 * time.Minute,
		Store:            store,
		LoginRedirectURL: "/app",
		ResolveSessionUser: func(_ *http.Request) (string, []core.Workspace, bool) {
			if activeUser == "" {
				return "", nil, false
			}
			return activeUser, []core.Workspace{
				{WorkspaceID: wsAlice1.WorkspaceID, Name: wsAlice1.Name},
				{WorkspaceID: wsAlice2.WorkspaceID, Name: wsAlice2.Name},
			}, true
		},
	})
	oauth.Mount(mux, mcpHandler)

	// Register client
	regRes, err := http.Post(srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"ChatGPT Web","redirect_uris":["https://chatgpt.com/oauth/callback"]}`))
	if err != nil || regRes.StatusCode != http.StatusCreated {
		t.Fatalf("register failed: %d %v", regRes.StatusCode, err)
	}
	var regOut struct {
		ClientID string `json:"client_id"`
	}
	_ = json.NewDecoder(regRes.Body).Decode(&regOut)
	regRes.Body.Close()

	verifier := "consent-pkce-verifier-1234567890"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	authQuery := url.Values{
		"client_id":             {regOut.ClientID},
		"redirect_uri":          {"https://chatgpt.com/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {srv.URL + "/mcp"},
		"state":                 {"st_123"},
	}.Encode()
	authPath := "/oauth/authorize?" + authQuery

	noRedirect := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}

	// 1. Unauthenticated GET /oauth/authorize -> 302 redirect to /app?next=%2Foauth%2Fauthorize...
	unauthRes, err := noRedirect.Get(srv.URL + authPath)
	if err != nil || unauthRes.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 redirect to login, got %d %v", unauthRes.StatusCode, err)
	}
	loginLoc := unauthRes.Header.Get("Location")
	unauthRes.Body.Close()
	parsedLogin, err := url.Parse(loginLoc)
	if err != nil || parsedLogin.Path != "/app" || parsedLogin.Query().Get("next") != authPath {
		t.Fatalf("unexpected login redirect location %q (expected next=%q)", loginLoc, authPath)
	}

	// 2. Authenticated GET /oauth/authorize -> 200 HTML consent page with csrf_token & workspace options
	activeUser = alice.UserID
	consentRes, err := noRedirect.Get(srv.URL + authPath)
	if err != nil || consentRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 consent page, got %d %v", consentRes.StatusCode, err)
	}
	htmlBytes, _ := io.ReadAll(consentRes.Body)
	consentRes.Body.Close()
	htmlBody := string(htmlBytes)
	if !strings.Contains(htmlBody, "ChatGPT Web") || !strings.Contains(htmlBody, wsAlice2.WorkspaceID) {
		t.Fatalf("consent HTML missing client name or workspaces:\n%s", htmlBody)
	}

	// Extract csrf_token from hidden input
	const marker = `name="csrf_token" value="`
	idx := strings.Index(htmlBody, marker)
	if idx < 0 {
		t.Fatalf("csrf_token input not found in consent HTML")
	}
	rest := htmlBody[idx+len(marker):]
	csrfToken := rest[:strings.IndexByte(rest, '"')]

	// 3. Attempting POST with another user's workspace (wsBob) is rejected with 403
	badForm := url.Values{
		"csrf_token":            {csrfToken},
		"client_id":             {regOut.ClientID},
		"redirect_uri":          {"https://chatgpt.com/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {srv.URL + "/mcp"},
		"state":                 {"st_123"},
		"workspace_id":          {wsBob.WorkspaceID},
		"decision":              {"approve"},
	}
	badPost, err := noRedirect.PostForm(srv.URL+"/oauth/authorize", badForm)
	if err != nil || badPost.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 selecting unowned workspace, got %d %v", badPost.StatusCode, err)
	}
	badPost.Body.Close()

	// 4. Fresh GET + valid POST binding specifically to wsAlice2
	consentRes2, _ := noRedirect.Get(srv.URL + authPath)
	b2, _ := io.ReadAll(consentRes2.Body)
	consentRes2.Body.Close()
	rest2 := string(b2)[strings.Index(string(b2), marker)+len(marker):]
	csrfToken2 := rest2[:strings.IndexByte(rest2, '"')]

	okForm := url.Values{
		"csrf_token":            {csrfToken2},
		"client_id":             {regOut.ClientID},
		"redirect_uri":          {"https://chatgpt.com/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {srv.URL + "/mcp"},
		"state":                 {"st_123"},
		"workspace_id":          {wsAlice2.WorkspaceID},
		"decision":              {"approve"},
	}
	approveRes, err := noRedirect.PostForm(srv.URL+"/oauth/authorize", okForm)
	if err != nil || approveRes.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 callback redirect on approve, got %d %v", approveRes.StatusCode, err)
	}
	cbLoc, _ := url.Parse(approveRes.Header.Get("Location"))
	approveRes.Body.Close()
	code := cbLoc.Query().Get("code")
	if code == "" || cbLoc.Query().Get("state") != "st_123" {
		t.Fatalf("missing code or state in callback: %s", cbLoc)
	}

	// Exchange code for tokens and verify UserID + WorkspaceID persisted & enforced
	tokRes, err := http.PostForm(srv.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {regOut.ClientID},
		"redirect_uri":  {"https://chatgpt.com/oauth/callback"},
		"code_verifier": {verifier},
		"resource":      {srv.URL + "/mcp"},
	})
	if err != nil || tokRes.StatusCode != http.StatusOK {
		t.Fatalf("token exchange failed: %d %v", tokRes.StatusCode, err)
	}
	var tokOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		WorkspaceID  string `json:"workspace_id"`
	}
	_ = json.NewDecoder(tokRes.Body).Decode(&tokOut)
	tokRes.Body.Close()
	if tokOut.WorkspaceID != wsAlice2.WorkspaceID {
		t.Fatalf("expected token response workspace_id=%s, got %q", wsAlice2.WorkspaceID, tokOut.WorkspaceID)
	}

	dbRec, found, err := store.GetOAuthToken(ctx, sha256Hex(tokOut.AccessToken))
	if err != nil || !found || dbRec.UserID != alice.UserID || dbRec.WorkspaceID != wsAlice2.WorkspaceID {
		t.Fatalf("expected persisted OAuth token bound to user=%s ws=%s, got found=%v rec=%+v err=%v",
			alice.UserID, wsAlice2.WorkspaceID, found, dbRec, err)
	}

	// Connect MCP client with bound OAuth access token:
	// - empty workspace_id defaults to wsAlice2
	// - wsAlice1 (even though owned by Alice!) and wsBob are rejected because token is scoped to wsAlice2
	hc := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.Header.Set("Authorization", "Bearer "+tokOut.AccessToken)
			return http.DefaultTransport.RoundTrip(clone)
		}),
	}
	mc := mcp.NewClient(&mcp.Implementation{Name: "chatgpt-web", Version: "1.0.0"}, nil)
	cs, err := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatalf("MCP connect failed: %v", err)
	}
	defer cs.Close()

	createRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"task_id":   "t_oauth_bound",
			"title":     "Consent-bound task",
			"goal":      "Lands in wsAlice2",
			"author_id": "chatgpt-web",
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("expected task_create to succeed in bound workspace, got err=%v res=%+v", err, createRes)
	}
	if _, err := store.GetTask(ctx, wsAlice2.WorkspaceID, "t_oauth_bound"); err != nil {
		t.Fatalf("expected task in %s: %v", wsAlice2.WorkspaceID, err)
	}

	crossRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "workspace_brief",
		Arguments: map[string]any{
			"workspace_id": wsBob.WorkspaceID,
			"agent_id":     "chatgpt-web",
		},
	})
	if err == nil && (crossRes == nil || !crossRes.IsError) {
		t.Fatalf("expected cross-tenant MCP call to %s to be rejected", wsBob.WorkspaceID)
	}
}
