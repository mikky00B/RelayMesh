package cloudmcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// OAuthStore persists OAuth 2.1 clients and hashed access/refresh tokens across restarts.
type OAuthStore interface {
	SaveOAuthClient(ctx context.Context, c core.OAuthClientRecord) error
	GetOAuthClient(ctx context.Context, clientID string) (core.OAuthClientRecord, bool, error)
	SaveOAuthToken(ctx context.Context, t core.OAuthTokenRecord) error
	GetOAuthToken(ctx context.Context, tokenHash string) (core.OAuthTokenRecord, bool, error)
	DeleteOAuthToken(ctx context.Context, tokenHash string) error
}

// OAuthConfig configures RelayMesh Cloud's OAuth 2.1 + PKCE + RFC 9728/8414/8707 server.
type OAuthConfig struct {
	IssuerURL          string // e.g. https://hub.example.com
	ResourceURL        string // e.g. https://hub.example.com/mcp
	ResourceName       string
	Scopes             []string
	TokenTTL           time.Duration
	RefreshTokenTTL    time.Duration
	Store              OAuthStore
	ExtraVerifier      func(ctx context.Context, token string) (*auth.TokenInfo, error)
	ResolveSessionUser func(r *http.Request) (userID string, workspaces []core.Workspace, ok bool)
	LoginRedirectURL   string
}

type authCode struct {
	Code          string
	ClientID      string
	UserID        string
	WorkspaceID   string
	RedirectURI   string
	CodeChallenge string
	Resource      string
	Scopes        []string
	ExpiresAt     time.Time
}

type consentNonce struct {
	UserID        string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	ExpiresAt     time.Time
}

// OAuthServer implements lightweight OAuth 2.1 authorization code + PKCE (S256)
// + refresh_token persistence for remote MCP clients (ChatGPT Web, Muse AI Web, etc.).
type OAuthServer struct {
	cfg OAuthConfig

	mu      sync.RWMutex
	clients map[string]core.OAuthClientRecord
	codes   map[string]authCode
	tokens  map[string]core.OAuthTokenRecord // keyed by SHA-256 token hash
	nonces  map[string]consentNonce
}

// NewOAuthServer constructs an OAuthServer.
func NewOAuthServer(cfg OAuthConfig) *OAuthServer {
	cfg.IssuerURL = strings.TrimRight(cfg.IssuerURL, "/")
	if cfg.ResourceURL == "" {
		cfg.ResourceURL = cfg.IssuerURL + "/mcp"
	}
	if cfg.ResourceName == "" {
		cfg.ResourceName = "RelayMesh Cloud MCP"
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"mcp:tools"}
	}
	if cfg.TokenTTL <= 0 {
		cfg.TokenTTL = 24 * time.Hour
	}
	if cfg.RefreshTokenTTL <= 0 {
		cfg.RefreshTokenTTL = 90 * 24 * time.Hour
	}
	if cfg.LoginRedirectURL == "" {
		cfg.LoginRedirectURL = "/app"
	}
	return &OAuthServer{
		cfg:     cfg,
		clients: make(map[string]core.OAuthClientRecord),
		codes:   make(map[string]authCode),
		tokens:  make(map[string]core.OAuthTokenRecord),
		nonces:  make(map[string]consentNonce),
	}
}

func (s *OAuthServer) saveClient(ctx context.Context, rec core.OAuthClientRecord) error {
	s.mu.Lock()
	s.clients[rec.ClientID] = rec
	s.mu.Unlock()
	if s.cfg.Store != nil {
		return s.cfg.Store.SaveOAuthClient(ctx, rec)
	}
	return nil
}

func (s *OAuthServer) lookupClient(ctx context.Context, clientID string) (core.OAuthClientRecord, bool) {
	s.mu.RLock()
	rec, ok := s.clients[clientID]
	s.mu.RUnlock()
	if ok {
		return rec, true
	}
	if s.cfg.Store != nil {
		if dbRec, found, err := s.cfg.Store.GetOAuthClient(ctx, clientID); err == nil && found {
			s.mu.Lock()
			s.clients[clientID] = dbRec
			s.mu.Unlock()
			return dbRec, true
		}
	}
	return core.OAuthClientRecord{}, false
}

func (s *OAuthServer) saveToken(ctx context.Context, rec core.OAuthTokenRecord) error {
	s.mu.Lock()
	s.tokens[rec.TokenHash] = rec
	s.mu.Unlock()
	if s.cfg.Store != nil {
		return s.cfg.Store.SaveOAuthToken(ctx, rec)
	}
	return nil
}

func (s *OAuthServer) lookupToken(ctx context.Context, tokenHash string) (core.OAuthTokenRecord, bool) {
	if s.cfg.Store != nil {
		dbRec, found, err := s.cfg.Store.GetOAuthToken(ctx, tokenHash)
		if err != nil || !found {
			return core.OAuthTokenRecord{}, false
		}
		return dbRec, true
	}
	s.mu.RLock()
	rec, ok := s.tokens[tokenHash]
	s.mu.RUnlock()
	return rec, ok
}

func (s *OAuthServer) deleteToken(ctx context.Context, tokenHash string) {
	s.mu.Lock()
	delete(s.tokens, tokenHash)
	s.mu.Unlock()
	if s.cfg.Store != nil {
		_ = s.cfg.Store.DeleteOAuthToken(ctx, tokenHash)
	}
}

func (s *OAuthServer) issueTokenPair(ctx context.Context, clientID, userID, workspaceID, resource string, scopes []string) (accessToken, refreshToken string, err error) {
	accessToken = "rmat_" + randToken(32)
	refreshToken = "rmrt_" + randToken(32)
	now := time.Now().UTC()

	if err = s.saveToken(ctx, core.OAuthTokenRecord{
		TokenHash:   sha256Hex(accessToken),
		Kind:        "access",
		ClientID:    clientID,
		UserID:      userID,
		WorkspaceID: workspaceID,
		Resource:    resource,
		Scopes:      scopes,
		ExpiresAt:   now.Add(s.cfg.TokenTTL),
	}); err != nil {
		return "", "", err
	}
	if err = s.saveToken(ctx, core.OAuthTokenRecord{
		TokenHash:   sha256Hex(refreshToken),
		Kind:        "refresh",
		ClientID:    clientID,
		UserID:      userID,
		WorkspaceID: workspaceID,
		Resource:    resource,
		Scopes:      scopes,
		ExpiresAt:   now.Add(s.cfg.RefreshTokenTTL),
	}); err != nil {
		return "", "", err
	}
	return accessToken, refreshToken, nil
}

// ProtectedResourceMetadataHandler serves RFC 9728 metadata.
func (s *OAuthServer) ProtectedResourceMetadataHandler() http.Handler {
	return auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               s.cfg.ResourceURL,
		AuthorizationServers:   []string{s.cfg.IssuerURL},
		ScopesSupported:        s.cfg.Scopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           s.cfg.ResourceName,
	})
}

// AuthServerMetadataHandler serves RFC 8414 metadata.
func (s *OAuthServer) AuthServerMetadataHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                s.cfg.IssuerURL,
			"authorization_endpoint":                s.cfg.IssuerURL + "/oauth/authorize",
			"token_endpoint":                        s.cfg.IssuerURL + "/oauth/token",
			"registration_endpoint":                 s.cfg.IssuerURL + "/oauth/register",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"},
			"scopes_supported":                      s.cfg.Scopes,
		})
	}
}

// RegisterHandler handles RFC 7591 dynamic client registration.
func (s *OAuthServer) RegisterHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ClientName   string   `json:"client_name"`
			RedirectURIs []string `json:"redirect_uris"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON body", http.StatusBadRequest)
			return
		}
		if len(req.RedirectURIs) == 0 {
			http.Error(w, "redirect_uris is required", http.StatusBadRequest)
			return
		}
		id := "rmc_" + randToken(16)
		c := core.OAuthClientRecord{ClientID: id, ClientName: req.ClientName, RedirectURIs: req.RedirectURIs}
		if err := s.saveClient(r.Context(), c); err != nil {
			http.Error(w, "failed to persist oauth client", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  c.ClientID,
			"client_name":                c.ClientName,
			"redirect_uris":              c.RedirectURIs,
			"token_endpoint_auth_method": "none",
		})
	}
}

type consentViewData struct {
	ClientName          string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	State               string
	Resource            string
	ScopeStr            string
	Scopes              []string
	Workspaces          []core.Workspace
	CSRFToken           string
}

var oauthConsentTmpl = template.Must(template.New("oauth_consent").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Authorize MCP Client — RelayMesh</title>
  <style>
    :root { color-scheme: dark; }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 1.25rem;
      background: #09090b;
      color: #f4f4f5;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      line-height: 1.5;
    }
    .card {
      width: 100%;
      max-width: 440px;
      background: #111114;
      border: 1px solid #27272a;
      border-radius: 16px;
      padding: 1.5rem;
      box-shadow: 0 24px 64px rgba(0,0,0,0.55);
    }
    .brand {
      display: flex;
      align-items: center;
      gap: 0.625rem;
      font-size: 0.8125rem;
      font-weight: 600;
      color: #a1a1aa;
      margin-bottom: 1rem;
    }
    .dot { width: 8px; height: 8px; border-radius: 999px; background: #10b981; }
    h1 { margin: 0 0 0.375rem; font-size: 1.125rem; font-weight: 600; color: #fafafa; }
    .sub { margin: 0 0 1.25rem; font-size: 0.8125rem; color: #a1a1aa; }
    .client { color: #34d399; font-weight: 600; }
    .meta {
      background: #09090b;
      border: 1px solid #27272a;
      border-radius: 10px;
      padding: 0.75rem 0.875rem;
      margin-bottom: 1rem;
      font-size: 0.75rem;
    }
    .meta-row { display: flex; justify-content: space-between; gap: 0.5rem; padding: 0.25rem 0; }
    .meta-label { color: #71717a; }
    .meta-val { color: #e4e4e7; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; word-break: break-all; text-align: right; }
    .scopes { display: flex; flex-wrap: wrap; gap: 0.375rem; margin-top: 0.375rem; }
    .scope-pill {
      display: inline-block;
      padding: 0.15rem 0.5rem;
      border-radius: 999px;
      border: 1px solid rgba(16,185,129,0.35);
      background: rgba(16,185,129,0.12);
      color: #6ee7b7;
      font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      font-size: 0.6875rem;
    }
    .field { display: flex; flex-direction: column; gap: 0.375rem; margin-bottom: 1.25rem; }
    label { font-size: 0.75rem; font-weight: 500; color: #d4d4d8; }
    select {
      width: 100%;
      min-height: 44px;
      padding: 0.625rem 0.75rem;
      border-radius: 10px;
      border: 1px solid #3f3f46;
      background: #09090b;
      color: #fafafa;
      font: inherit;
      font-size: max(0.875rem, 14px);
    }
    select:focus-visible, button:focus-visible {
      outline: 2px solid #10b981;
      outline-offset: 2px;
    }
    .hint { font-size: 0.6875rem; color: #71717a; }
    .actions { display: grid; grid-template-columns: 1fr 1fr; gap: 0.625rem; }
    button {
      min-height: 44px;
      border-radius: 10px;
      font: inherit;
      font-size: 0.8125rem;
      font-weight: 600;
      cursor: pointer;
    }
    .btn-deny {
      background: #18181b;
      border: 1px solid #3f3f46;
      color: #d4d4d8;
    }
    .btn-approve {
      background: #10b981;
      border: 1px solid #10b981;
      color: #09090b;
    }
  </style>
</head>
<body>
  <main class="card">
    <div class="brand"><span class="dot" aria-hidden="true"></span><span>RelayMesh OAuth 2.1 Consent</span></div>
    <h1 id="consent-title">Authorize <span class="client">{{.ClientName}}</span></h1>
    <p class="sub">This MCP client is requesting permission to invoke RelayMesh blackboard tools on your behalf.</p>

    <div class="meta">
      <div class="meta-row"><span class="meta-label">Client ID</span><span class="meta-val">{{.ClientID}}</span></div>
      <div class="meta-row"><span class="meta-label">MCP Resource</span><span class="meta-val">{{.Resource}}</span></div>
      <div class="meta-row">
        <span class="meta-label">Requested Scopes</span>
        <div class="scopes">{{range .Scopes}}<span class="scope-pill">{{.}}</span>{{end}}</div>
      </div>
    </div>

    <form method="POST" action="/oauth/authorize" aria-labelledby="consent-title">
      <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
      <input type="hidden" name="client_id" value="{{.ClientID}}">
      <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
      <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
      <input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
      <input type="hidden" name="state" value="{{.State}}">
      <input type="hidden" name="resource" value="{{.Resource}}">
      <input type="hidden" name="scope" value="{{.ScopeStr}}">

      <div class="field">
        <span style="font-size:0.75rem;font-weight:500;color:#d4d4d8;">Workspace Scope</span>
        <div style="display:flex;flex-direction:column;gap:0.375rem;background:#09090b;border:1px solid #27272a;border-radius:10px;padding:0.625rem 0.75rem;" aria-describedby="ws-hint">
          <label style="display:flex;align-items:center;gap:0.5rem;font-weight:500;color:#fafafa;cursor:pointer;">
            <input type="checkbox" name="workspace_all" value="1" checked>
            <span>All my workspaces</span>
          </label>
          {{range .Workspaces}}
          <label style="display:flex;align-items:center;gap:0.5rem;color:#d4d4d8;cursor:pointer;">
            <input type="checkbox" name="workspace_ids" value="{{.WorkspaceID}}">
            <span>{{if eq .Name .WorkspaceID}}{{.WorkspaceID}}{{else}}{{.Name}} ({{.WorkspaceID}}){{end}}</span>
          </label>
          {{end}}
        </div>
        <span id="ws-hint" class="hint">Check one or more specific workspaces to restrict this token, or keep "All my workspaces" enabled.</span>
      </div>

      <div class="actions">
        <button type="submit" name="decision" value="deny" class="btn-deny">Deny</button>
        <button type="submit" name="decision" value="approve" class="btn-approve">Approve Access</button>
      </div>
    </form>
  </main>
</body>
</html>`))

func (s *OAuthServer) mintConsentNonce(n consentNonce) string {
	tok := "rmcsrf_" + randToken(24)
	now := time.Now()
	s.mu.Lock()
	for k, v := range s.nonces {
		if now.After(v.ExpiresAt) {
			delete(s.nonces, k)
		}
	}
	s.nonces[tok] = n
	s.mu.Unlock()
	return tok
}

func (s *OAuthServer) consumeConsentNonce(tok, userID, clientID, redirectURI, challenge string) bool {
	if tok == "" {
		return false
	}
	s.mu.Lock()
	n, ok := s.nonces[tok]
	if ok {
		delete(s.nonces, tok)
	}
	s.mu.Unlock()
	if !ok || time.Now().After(n.ExpiresAt) {
		return false
	}
	return n.UserID == userID && n.ClientID == clientID && n.RedirectURI == redirectURI && n.CodeChallenge == challenge
}

func (s *OAuthServer) loginRedirectLocation(r *http.Request) string {
	base := s.cfg.LoginRedirectURL
	if base == "" {
		base = "/app"
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "next=" + url.QueryEscape(r.URL.RequestURI())
}

// AuthorizeHandler issues an authorization code after validating client, redirect_uri, PKCE S256, and resource indicator (RFC 8707).
// When ResolveSessionUser is configured, unauthenticated users are redirected to login and authenticated users see an interactive consent screen.
func (s *OAuthServer) AuthorizeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, "":
			s.handleAuthorizeGet(w, r)
		case http.MethodPost:
			s.handleAuthorizePost(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (s *OAuthServer) validateAuthorizeParams(ctx context.Context, clientID, redirectURI, challenge, method, resource, scopeStr string) (core.OAuthClientRecord, string, []string, int, string) {
	if method != "S256" || challenge == "" {
		return core.OAuthClientRecord{}, "", nil, http.StatusBadRequest, "PKCE S256 code_challenge is required"
	}
	if resource != "" && resource != s.cfg.ResourceURL {
		return core.OAuthClientRecord{}, "", nil, http.StatusBadRequest, "invalid resource indicator"
	}
	if resource == "" {
		resource = s.cfg.ResourceURL
	}
	c, ok := s.lookupClient(ctx, clientID)
	if !ok || !contains(c.RedirectURIs, redirectURI) {
		return core.OAuthClientRecord{}, "", nil, http.StatusBadRequest, "unknown client_id or redirect_uri"
	}
	scopes := s.cfg.Scopes
	if strings.TrimSpace(scopeStr) != "" {
		scopes = strings.Fields(scopeStr)
	}
	return c, resource, scopes, 0, ""
}

func (s *OAuthServer) issueCodeAndRedirect(w http.ResponseWriter, r *http.Request, clientID, userID, workspaceID, redirectURI, challenge, resource, state string, scopes []string) {
	code := "rmcode_" + randToken(24)
	s.mu.Lock()
	s.codes[code] = authCode{
		Code:          code,
		ClientID:      clientID,
		UserID:        userID,
		WorkspaceID:   workspaceID,
		RedirectURI:   redirectURI,
		CodeChallenge: challenge,
		Resource:      resource,
		Scopes:        scopes,
		ExpiresAt:     time.Now().Add(5 * time.Minute),
	}
	s.mu.Unlock()

	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	rq := u.Query()
	rq.Set("code", code)
	if state != "" {
		rq.Set("state", state)
	}
	u.RawQuery = rq.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *OAuthServer) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	challenge := q.Get("code_challenge")
	method := q.Get("code_challenge_method")
	state := q.Get("state")
	resource := q.Get("resource")
	scopeStr := q.Get("scope")

	c, resolvedResource, scopes, errStatus, errMsg := s.validateAuthorizeParams(
		r.Context(), clientID, redirectURI, challenge, method, resource, scopeStr,
	)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	// Dev / unit-test mode when session resolution is not configured: preserve auto-approve behavior.
	if s.cfg.ResolveSessionUser == nil {
		s.issueCodeAndRedirect(w, r, clientID, clientID, "", redirectURI, challenge, resolvedResource, state, scopes)
		return
	}

	userID, workspaces, authed := s.cfg.ResolveSessionUser(r)
	if !authed || strings.TrimSpace(userID) == "" {
		http.Redirect(w, r, s.loginRedirectLocation(r), http.StatusFound)
		return
	}

	displayClient := strings.TrimSpace(c.ClientName)
	if displayClient == "" {
		displayClient = c.ClientID
	}
	csrf := s.mintConsentNonce(consentNonce{
		UserID:        userID,
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		CodeChallenge: challenge,
		ExpiresAt:     time.Now().Add(10 * time.Minute),
	})

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	_ = oauthConsentTmpl.Execute(w, consentViewData{
		ClientName:          displayClient,
		ClientID:            clientID,
		RedirectURI:         redirectURI,
		CodeChallenge:       challenge,
		CodeChallengeMethod: method,
		State:               state,
		Resource:            resolvedResource,
		ScopeStr:            strings.Join(scopes, " "),
		Scopes:              scopes,
		Workspaces:          workspaces,
		CSRFToken:           csrf,
	})
}

func (s *OAuthServer) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ResolveSessionUser == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form body", http.StatusBadRequest)
		return
	}
	clientID := r.FormValue("client_id")
	redirectURI := r.FormValue("redirect_uri")
	challenge := r.FormValue("code_challenge")
	method := r.FormValue("code_challenge_method")
	state := r.FormValue("state")
	resource := r.FormValue("resource")
	scopeStr := r.FormValue("scope")
	csrfToken := r.FormValue("csrf_token")
	decision := r.FormValue("decision")
	selectedList := r.Form["workspace_ids"]
	selectedSingle := strings.TrimSpace(r.FormValue("workspace_id"))
	grantAll := r.FormValue("workspace_all") == "1"

	var requestedWS []string
	seenWS := make(map[string]bool)
	addWS := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" || seenWS[v] {
			return
		}
		seenWS[v] = true
		requestedWS = append(requestedWS, v)
	}
	if selectedSingle != "" {
		addWS(selectedSingle)
	}
	for _, raw := range selectedList {
		addWS(raw)
	}
	// If specific workspace boxes were checked, prefer the explicit selection even if "All" stayed checked.
	selectedWS := ""
	if len(requestedWS) > 0 {
		selectedWS = strings.Join(requestedWS, ",")
	}

	_, resolvedResource, scopes, errStatus, errMsg := s.validateAuthorizeParams(
		r.Context(), clientID, redirectURI, challenge, method, resource, scopeStr,
	)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	userID, workspaces, authed := s.cfg.ResolveSessionUser(r)
	if !authed || strings.TrimSpace(userID) == "" {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	if !s.consumeConsentNonce(csrfToken, userID, clientID, redirectURI, challenge) {
		http.Error(w, "invalid or expired consent token", http.StatusForbidden)
		return
	}

	if decision == "deny" {
		u, err := url.Parse(redirectURI)
		if err != nil {
			http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
			return
		}
		rq := u.Query()
		rq.Set("error", "access_denied")
		if state != "" {
			rq.Set("state", state)
		}
		u.RawQuery = rq.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
		return
	}

	if selectedWS == "" && !grantAll && len(workspaces) > 0 {
		http.Error(w, "select at least one workspace or check All my workspaces", http.StatusBadRequest)
		return
	}
	if selectedWS != "" {
		for _, target := range requestedWS {
			allowed := false
			for _, ws := range workspaces {
				if ws.WorkspaceID == target {
					allowed = true
					break
				}
			}
			if !allowed {
				http.Error(w, "workspace access denied", http.StatusForbidden)
				return
			}
		}
	}

	s.issueCodeAndRedirect(w, r, clientID, userID, selectedWS, redirectURI, challenge, resolvedResource, state, scopes)
}

// TokenHandler exchanges a PKCE-verified authorization code or refresh token for audience-bound tokens.
func (s *OAuthServer) TokenHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form body", http.StatusBadRequest)
			return
		}

		switch r.FormValue("grant_type") {
		case "authorization_code":
			s.handleAuthCodeGrant(w, r)
		case "refresh_token":
			s.handleRefreshTokenGrant(w, r)
		default:
			writeOAuthErr(w, "unsupported_grant_type", "only authorization_code and refresh_token are supported")
		}
	}
}

func (s *OAuthServer) handleAuthCodeGrant(w http.ResponseWriter, r *http.Request) {
	code := r.FormValue("code")
	clientID := r.FormValue("client_id")
	redirectURI := r.FormValue("redirect_uri")
	verifier := r.FormValue("code_verifier")
	resource := r.FormValue("resource")

	s.mu.Lock()
	ac, ok := s.codes[code]
	if ok {
		delete(s.codes, code) // single-use
	}
	s.mu.Unlock()

	if !ok || time.Now().After(ac.ExpiresAt) {
		writeOAuthErr(w, "invalid_grant", "invalid or expired authorization code")
		return
	}
	if ac.ClientID != clientID || ac.RedirectURI != redirectURI {
		writeOAuthErr(w, "invalid_grant", "client_id or redirect_uri mismatch")
		return
	}
	if !verifyS256(verifier, ac.CodeChallenge) {
		writeOAuthErr(w, "invalid_grant", "PKCE code_verifier mismatch")
		return
	}
	if resource != "" && resource != ac.Resource {
		writeOAuthErr(w, "invalid_target", "resource indicator does not match authorization request")
		return
	}
	if !oauthex.MatchesResource([]string{ac.Resource}, s.cfg.ResourceURL) {
		writeOAuthErr(w, "invalid_target", "resource does not match this MCP server")
		return
	}

	userID := ac.UserID
	if userID == "" {
		userID = clientID
	}
	accessTok, refreshTok, err := s.issueTokenPair(r.Context(), clientID, userID, ac.WorkspaceID, ac.Resource, ac.Scopes)
	if err != nil {
		http.Error(w, "failed to persist oauth tokens", http.StatusInternalServerError)
		return
	}

	resp := map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"token_type":    "Bearer",
		"expires_in":    int(s.cfg.TokenTTL.Seconds()),
		"scope":         strings.Join(ac.Scopes, " "),
		"resource":      ac.Resource,
	}
	if ac.WorkspaceID != "" {
		resp["workspace_id"] = ac.WorkspaceID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *OAuthServer) handleRefreshTokenGrant(w http.ResponseWriter, r *http.Request) {
	rawRefresh := r.FormValue("refresh_token")
	clientID := r.FormValue("client_id")
	if rawRefresh == "" {
		writeOAuthErr(w, "invalid_request", "refresh_token is required")
		return
	}

	hash := sha256Hex(rawRefresh)
	rec, ok := s.lookupToken(r.Context(), hash)
	if !ok || rec.Kind != "refresh" || time.Now().UTC().After(rec.ExpiresAt) {
		writeOAuthErr(w, "invalid_grant", "invalid or expired refresh_token")
		return
	}
	if clientID != "" && rec.ClientID != clientID {
		writeOAuthErr(w, "invalid_grant", "client_id mismatch")
		return
	}
	if !oauthex.MatchesResource([]string{rec.Resource}, s.cfg.ResourceURL) {
		writeOAuthErr(w, "invalid_target", "resource does not match this MCP server")
		return
	}

	// Rotate refresh token.
	s.deleteToken(r.Context(), hash)
	accessTok, refreshTok, err := s.issueTokenPair(r.Context(), rec.ClientID, rec.UserID, rec.WorkspaceID, rec.Resource, rec.Scopes)
	if err != nil {
		http.Error(w, "failed to persist oauth tokens", http.StatusInternalServerError)
		return
	}

	resp := map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"token_type":    "Bearer",
		"expires_in":    int(s.cfg.TokenTTL.Seconds()),
		"scope":         strings.Join(rec.Scopes, " "),
		"resource":      rec.Resource,
	}
	if rec.WorkspaceID != "" {
		resp["workspace_id"] = rec.WorkspaceID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// Middleware protects the MCP endpoint with RFC 9728 WWW-Authenticate bearer checks.
func (s *OAuthServer) Middleware() func(http.Handler) http.Handler {
	verifier := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		it, ok := s.lookupToken(ctx, sha256Hex(token))
		if ok && it.Kind == "access" && time.Now().UTC().Before(it.ExpiresAt) && oauthex.MatchesResource([]string{it.Resource}, s.cfg.ResourceURL) {
			extra := map[string]any{"resource": it.Resource}
			if it.WorkspaceID != "" {
				extra["workspace_id"] = it.WorkspaceID
			}
			return &auth.TokenInfo{
				Scopes:     it.Scopes,
				Expiration: it.ExpiresAt,
				UserID:     it.UserID,
				Extra:      extra,
			}, nil
		}
		if s.cfg.ExtraVerifier != nil {
			if info, err := s.cfg.ExtraVerifier(ctx, token); err == nil && info != nil {
				return info, nil
			}
		}
		return nil, auth.ErrInvalidToken
	}
	return auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: s.cfg.IssuerURL + "/.well-known/oauth-protected-resource",
		Scopes:              s.cfg.Scopes,
		ClockSkew:           10 * time.Second,
	})
}

// Mount wires RFC 9728, RFC 8414, OAuth 2.1 endpoints, and the bearer-protected MCP handler.
func (s *OAuthServer) Mount(mux *http.ServeMux, mcpHandler http.Handler) {
	mux.Handle("/.well-known/oauth-protected-resource", s.ProtectedResourceMetadataHandler())
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.AuthServerMetadataHandler())
	mux.HandleFunc("/oauth/register", s.RegisterHandler())
	mux.HandleFunc("/oauth/authorize", s.AuthorizeHandler())
	mux.HandleFunc("/oauth/token", s.TokenHandler())
	mux.Handle("/mcp", s.Middleware()(mcpHandler))
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func verifyS256(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]) == challenge
}

func randToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func writeOAuthErr(w http.ResponseWriter, code, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             code,
		"error_description": fmt.Sprintf("%s", desc),
	})
}
