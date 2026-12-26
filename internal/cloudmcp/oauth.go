package cloudmcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	IssuerURL       string // e.g. https://hub.example.com
	ResourceURL     string // e.g. https://hub.example.com/mcp
	ResourceName    string
	Scopes          []string
	TokenTTL        time.Duration
	RefreshTokenTTL time.Duration
	Store           OAuthStore
	ExtraVerifier   func(ctx context.Context, token string) (*auth.TokenInfo, error)
}

type authCode struct {
	Code          string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Resource      string
	Scopes        []string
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
	return &OAuthServer{
		cfg:     cfg,
		clients: make(map[string]core.OAuthClientRecord),
		codes:   make(map[string]authCode),
		tokens:  make(map[string]core.OAuthTokenRecord),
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
	s.mu.RLock()
	rec, ok := s.tokens[tokenHash]
	s.mu.RUnlock()
	if ok {
		return rec, true
	}
	if s.cfg.Store != nil {
		if dbRec, found, err := s.cfg.Store.GetOAuthToken(ctx, tokenHash); err == nil && found {
			s.mu.Lock()
			s.tokens[tokenHash] = dbRec
			s.mu.Unlock()
			return dbRec, true
		}
	}
	return core.OAuthTokenRecord{}, false
}

func (s *OAuthServer) deleteToken(ctx context.Context, tokenHash string) {
	s.mu.Lock()
	delete(s.tokens, tokenHash)
	s.mu.Unlock()
	if s.cfg.Store != nil {
		_ = s.cfg.Store.DeleteOAuthToken(ctx, tokenHash)
	}
}

func (s *OAuthServer) issueTokenPair(ctx context.Context, clientID, userID, resource string, scopes []string) (accessToken, refreshToken string, err error) {
	accessToken = "rmat_" + randToken(32)
	refreshToken = "rmrt_" + randToken(32)
	now := time.Now().UTC()

	if err = s.saveToken(ctx, core.OAuthTokenRecord{
		TokenHash: sha256Hex(accessToken),
		Kind:      "access",
		ClientID:  clientID,
		UserID:    userID,
		Resource:  resource,
		Scopes:    scopes,
		ExpiresAt: now.Add(s.cfg.TokenTTL),
	}); err != nil {
		return "", "", err
	}
	if err = s.saveToken(ctx, core.OAuthTokenRecord{
		TokenHash: sha256Hex(refreshToken),
		Kind:      "refresh",
		ClientID:  clientID,
		UserID:    userID,
		Resource:  resource,
		Scopes:    scopes,
		ExpiresAt: now.Add(s.cfg.RefreshTokenTTL),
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

// AuthorizeHandler issues an authorization code after validating client, redirect_uri, PKCE S256, and resource indicator (RFC 8707).
func (s *OAuthServer) AuthorizeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		clientID := q.Get("client_id")
		redirectURI := q.Get("redirect_uri")
		challenge := q.Get("code_challenge")
		method := q.Get("code_challenge_method")
		state := q.Get("state")
		resource := q.Get("resource")
		scopeStr := q.Get("scope")

		if method != "S256" || challenge == "" {
			http.Error(w, "PKCE S256 code_challenge is required", http.StatusBadRequest)
			return
		}
		if resource != "" && resource != s.cfg.ResourceURL {
			http.Error(w, "invalid resource indicator", http.StatusBadRequest)
			return
		}
		if resource == "" {
			resource = s.cfg.ResourceURL
		}

		c, ok := s.lookupClient(r.Context(), clientID)
		if !ok || !contains(c.RedirectURIs, redirectURI) {
			http.Error(w, "unknown client_id or redirect_uri", http.StatusBadRequest)
			return
		}

		scopes := s.cfg.Scopes
		if strings.TrimSpace(scopeStr) != "" {
			scopes = strings.Fields(scopeStr)
		}

		code := "rmcode_" + randToken(24)
		s.mu.Lock()
		s.codes[code] = authCode{
			Code:          code,
			ClientID:      clientID,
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

	accessTok, refreshTok, err := s.issueTokenPair(r.Context(), clientID, clientID, ac.Resource, ac.Scopes)
	if err != nil {
		http.Error(w, "failed to persist oauth tokens", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"token_type":    "Bearer",
		"expires_in":    int(s.cfg.TokenTTL.Seconds()),
		"scope":         strings.Join(ac.Scopes, " "),
		"resource":      ac.Resource,
	})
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
	accessTok, refreshTok, err := s.issueTokenPair(r.Context(), rec.ClientID, rec.UserID, rec.Resource, rec.Scopes)
	if err != nil {
		http.Error(w, "failed to persist oauth tokens", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"token_type":    "Bearer",
		"expires_in":    int(s.cfg.TokenTTL.Seconds()),
		"scope":         strings.Join(rec.Scopes, " "),
		"resource":      rec.Resource,
	})
}

// Middleware protects the MCP endpoint with RFC 9728 WWW-Authenticate bearer checks.
func (s *OAuthServer) Middleware() func(http.Handler) http.Handler {
	verifier := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		it, ok := s.lookupToken(ctx, sha256Hex(token))
		if ok && it.Kind == "access" && time.Now().UTC().Before(it.ExpiresAt) && oauthex.MatchesResource([]string{it.Resource}, s.cfg.ResourceURL) {
			return &auth.TokenInfo{
				Scopes:     it.Scopes,
				Expiration: it.ExpiresAt,
				UserID:     it.UserID,
				Extra:      map[string]any{"resource": it.Resource},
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
