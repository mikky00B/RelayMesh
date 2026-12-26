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

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
