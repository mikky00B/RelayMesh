package cloudmcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// OAuthConfig configures RelayMesh Cloud's OAuth 2.1 + PKCE + RFC 9728/8414/8707 server.
type OAuthConfig struct {
	IssuerURL     string // e.g. https://hub.example.com
	ResourceURL   string // e.g. https://hub.example.com/mcp
	ResourceName  string
	Scopes        []string
	TokenTTL      time.Duration
	ExtraVerifier func(ctx context.Context, token string) (*auth.TokenInfo, error)
}

type oauthClient struct {
	ClientID     string
	ClientName   string
	RedirectURIs []string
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

type issuedToken struct {
	AccessToken string
	Resource    string
	Scopes      []string
	UserID      string
	ExpiresAt   time.Time
}

// OAuthServer implements lightweight OAuth 2.1 authorization code + PKCE (S256)
// for remote MCP clients (ChatGPT Web, Muse AI Web, etc.).
type OAuthServer struct {
	cfg OAuthConfig

	mu      sync.RWMutex
	clients map[string]oauthClient
	codes   map[string]authCode
	tokens  map[string]issuedToken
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
		cfg.TokenTTL = 1 * time.Hour
	}
	return &OAuthServer{
		cfg:     cfg,
		clients: make(map[string]oauthClient),
		codes:   make(map[string]authCode),
		tokens:  make(map[string]issuedToken),
	}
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
			"grant_types_supported":                 []string{"authorization_code"},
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
		c := oauthClient{ClientID: id, ClientName: req.ClientName, RedirectURIs: req.RedirectURIs}
		s.mu.Lock()
		s.clients[id] = c
		s.mu.Unlock()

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

		s.mu.RLock()
		c, ok := s.clients[clientID]
		s.mu.RUnlock()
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

// TokenHandler exchanges a PKCE-verified authorization code for an audience-bound bearer token.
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
		if r.FormValue("grant_type") != "authorization_code" {
			writeOAuthErr(w, "unsupported_grant_type", "only authorization_code is supported")
			return
		}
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

		tok := "rmat_" + randToken(32)
		exp := time.Now().Add(s.cfg.TokenTTL)
		s.mu.Lock()
		s.tokens[tok] = issuedToken{
			AccessToken: tok,
			Resource:    ac.Resource,
			Scopes:      ac.Scopes,
			UserID:      clientID,
			ExpiresAt:   exp,
		}
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": tok,
			"token_type":   "Bearer",
			"expires_in":   int(s.cfg.TokenTTL.Seconds()),
			"scope":        strings.Join(ac.Scopes, " "),
			"resource":     ac.Resource,
		})
	}
}

// Middleware protects the MCP endpoint with RFC 9728 WWW-Authenticate bearer checks.
func (s *OAuthServer) Middleware() func(http.Handler) http.Handler {
	verifier := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		s.mu.RLock()
		it, ok := s.tokens[token]
		s.mu.RUnlock()
		if ok && oauthex.MatchesResource([]string{it.Resource}, s.cfg.ResourceURL) {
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
