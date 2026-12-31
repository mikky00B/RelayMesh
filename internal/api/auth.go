package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
	mailpkg "github.com/mikky00B/RelayMesh/internal/mail"
)

const (
	sessionCookieName  = "relaymesh_session"
	sessionTTL         = 7 * 24 * time.Hour
	authChallengeTTL   = 10 * time.Minute
	maxOTPAttempts     = 5
	maxLoginFailures   = 10
	loginWindow        = 5 * time.Minute
	maxCodePerIP       = 10
	maxCodePerEmail    = 5
	codeRequestWindow  = 10 * time.Minute
)

// DaemonPresenceInfo summarizes a connected daemon serving a workspace for Mission Control.
type DaemonPresenceInfo struct {
	DeviceID   string   `json:"device_id"`
	Workspaces []string `json:"workspaces"`
	LastSeenAt string   `json:"last_seen_at"`
	Online     bool     `json:"online"`
}

// Config controls authentication, email sign-in, and public read-only demo access.
type Config struct {
	AuthPassword  string
	AuthSecret    []byte
	Mode          string // "local" | "cloud"
	DemoWorkspace string // defaults to "demo"
	PublicURL     string
	AdminEmail    string
	Mailer        mailpkg.Mailer
	OnNudge       func(workspaceID, taskID string)
	LookupDaemons func(workspaceID string) []DaemonPresenceInfo
}

type sessionClaims struct {
	UserID string `json:"uid,omitempty"`
	User   string `json:"u"`
	Email  string `json:"em,omitempty"`
	Role   string `json:"r,omitempty"`
	Exp    int64  `json:"exp"`
}

type sessionPrincipal struct {
	UserID string
	User   string
	Email  string
	Role   string // "admin" | "member"
}

type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: make(map[string][]time.Time)}
}

func (l *loginLimiter) isBlocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-loginWindow)
	kept := l.attempts[ip][:0]
	for _, ts := range l.attempts[ip] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	l.attempts[ip] = kept
	return len(kept) >= maxLoginFailures
}

func (l *loginLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts[ip] = append(l.attempts[ip], time.Now())
}

func (l *loginLimiter) clear(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

type codeLimiter struct {
	mu          sync.Mutex
	byIP        map[string][]time.Time
	byEmail     map[string][]time.Time
	maxPerIP    int
	maxPerEmail int
	window      time.Duration
}

func newCodeLimiter() *codeLimiter {
	return &codeLimiter{
		byIP:        make(map[string][]time.Time),
		byEmail:     make(map[string][]time.Time),
		maxPerIP:    maxCodePerIP,
		maxPerEmail: maxCodePerEmail,
		window:      codeRequestWindow,
	}
}

func (c *codeLimiter) allow(ip, email string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-c.window)

	prune := func(m map[string][]time.Time, key string) []time.Time {
		kept := m[key][:0]
		for _, ts := range m[key] {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		m[key] = kept
		return kept
	}

	ipHits := prune(c.byIP, ip)
	emailHits := prune(c.byEmail, email)
	if len(ipHits) >= c.maxPerIP || len(emailHits) >= c.maxPerEmail {
		return false
	}
	c.byIP[ip] = append(ipHits, now)
	c.byEmail[email] = append(emailHits, now)
	return true
}

func (h *Handler) authEnabled() bool {
	return h.cfg.AuthPassword != "" || h.cfg.Mailer != nil
}

// AuthEnabled reports whether session/password/email authentication is active on this Handler.
func (h *Handler) AuthEnabled() bool {
	return h.authEnabled()
}

// ResolveSessionUserID validates the request's session cookie (or operator bearer header)
// and returns the authenticated userID when present.
func (h *Handler) ResolveSessionUserID(r *http.Request) (string, bool) {
	p, ok := h.requestPrincipal(r)
	if !ok || p.UserID == "" {
		return "", false
	}
	return p.UserID, true
}

// ResolveSessionWorkspaces validates the request's session cookie (or operator bearer header)
// and returns the authenticated userID along with the workspaces they are permitted to authorize.
func (h *Handler) ResolveSessionWorkspaces(r *http.Request) (string, []core.Workspace, bool) {
	p, ok := h.requestPrincipal(r)
	if !ok || p.UserID == "" {
		return "", nil, false
	}
	if p.Role == "member" {
		recs, err := h.store.ListUserWorkspaces(r.Context(), p.UserID)
		if err != nil {
			return p.UserID, nil, true
		}
		out := make([]core.Workspace, 0, len(recs))
		for _, rec := range recs {
			out = append(out, core.Workspace{WorkspaceID: rec.WorkspaceID, Name: rec.Name})
		}
		return p.UserID, out, true
	}
	wsIDs, err := h.store.ListWorkspaces(r.Context())
	if err != nil {
		return p.UserID, []core.Workspace{{WorkspaceID: "default", Name: "default"}}, true
	}
	out := make([]core.Workspace, 0, len(wsIDs))
	for _, id := range wsIDs {
		if id == h.cfg.DemoWorkspace {
			continue
		}
		out = append(out, core.Workspace{WorkspaceID: id, Name: id})
	}
	return p.UserID, out, true
}

func (h *Handler) emailAuthEnabled() bool {
	return h.cfg.Mailer != nil
}

func (h *Handler) passwordAuthEnabled() bool {
	return h.cfg.AuthPassword != ""
}

func (h *Handler) signSession(p sessionPrincipal, ttl time.Duration) string {
	role := p.Role
	if role == "" {
		role = "member"
	}
	raw, _ := json.Marshal(sessionClaims{
		UserID: p.UserID,
		User:   p.User,
		Email:  p.Email,
		Role:   role,
		Exp:    time.Now().UTC().Add(ttl).Unix(),
	})
	enc := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return "rm_sess_" + enc + "." + sig
}

func (h *Handler) verifySession(val string) (sessionPrincipal, bool) {
	if !strings.HasPrefix(val, "rm_sess_") {
		return sessionPrincipal{}, false
	}
	body := strings.TrimPrefix(val, "rm_sess_")
	parts := strings.Split(body, ".")
	if len(parts) != 2 {
		return sessionPrincipal{}, false
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(got, expected) {
		return sessionPrincipal{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return sessionPrincipal{}, false
	}
	var claims sessionClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return sessionPrincipal{}, false
	}
	if time.Now().UTC().Unix() > claims.Exp {
		return sessionPrincipal{}, false
	}
	role := claims.Role
	userID := claims.UserID
	// Preserve backward compatibility for legacy operator password cookies.
	if role == "" {
		if claims.User == "operator" {
			role = "admin"
			if userID == "" {
				userID = "operator"
			}
		} else {
			role = "member"
		}
	}
	return sessionPrincipal{
		UserID: userID,
		User:   claims.User,
		Email:  claims.Email,
		Role:   role,
	}, true
}

func (h *Handler) checkPassword(candidate string) bool {
	if candidate == "" || h.cfg.AuthPassword == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(h.cfg.AuthPassword)) == 1
}

func (h *Handler) requestPrincipal(r *http.Request) (sessionPrincipal, bool) {
	if !h.authEnabled() {
		return sessionPrincipal{UserID: "local", User: "local", Role: "admin"}, true
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if p, ok := h.verifySession(c.Value); ok {
			return p, true
		}
	}
	if authHdr := r.Header.Get("Authorization"); strings.HasPrefix(authHdr, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
		if h.checkPassword(token) {
			return sessionPrincipal{UserID: "operator", User: "operator", Role: "admin"}, true
		}
	}
	return sessionPrincipal{}, false
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, r *http.Request, p sessionPrincipal) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    h.signSession(p, sessionTTL),
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func (h *Handler) allowReadWorkspace(w http.ResponseWriter, r *http.Request, ws string) (sessionPrincipal, bool) {
	if ws == "" {
		ws = "default"
	}
	if !h.authEnabled() {
		return sessionPrincipal{UserID: "local", User: "local", Role: "admin"}, true
	}
	if r.Method == http.MethodGet && ws == h.cfg.DemoWorkspace {
		if p, ok := h.requestPrincipal(r); ok {
			return p, true
		}
		return sessionPrincipal{}, true
	}
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return sessionPrincipal{}, false
	}
	if p.Role == "admin" {
		return p, true
	}
	owned, err := h.store.UserCanAccessWorkspace(r.Context(), p.UserID, ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return sessionPrincipal{}, false
	}
	if !owned {
		writeErr(w, http.StatusForbidden, "workspace access denied")
		return sessionPrincipal{}, false
	}
	return p, true
}

func (h *Handler) allowWriteWorkspace(w http.ResponseWriter, r *http.Request, ws string) (sessionPrincipal, bool) {
	if ws == "" {
		ws = "default"
	}
	if !h.authEnabled() {
		return sessionPrincipal{UserID: "local", User: "local", Role: "admin"}, true
	}
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return sessionPrincipal{}, false
	}
	if p.Role == "admin" {
		return p, true
	}
	if ws == h.cfg.DemoWorkspace {
		writeErr(w, http.StatusForbidden, "demo workspace is read-only")
		return sessionPrincipal{}, false
	}
	role, hasAccess, err := h.store.GetWorkspaceRole(r.Context(), ws, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return sessionPrincipal{}, false
	}
	if !hasAccess {
		writeErr(w, http.StatusForbidden, "workspace access denied")
		return sessionPrincipal{}, false
	}
	if role == "viewer" {
		writeErr(w, http.StatusForbidden, "viewer role is read-only in this workspace")
		return sessionPrincipal{}, false
	}
	return p, true
}

func (h *Handler) allowManageWorkspace(w http.ResponseWriter, r *http.Request, ws string) (sessionPrincipal, bool) {
	if ws == "" {
		ws = "default"
	}
	if !h.authEnabled() {
		return sessionPrincipal{UserID: "local", User: "local", Role: "admin"}, true
	}
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return sessionPrincipal{}, false
	}
	if p.Role == "admin" {
		return p, true
	}
	if ws == h.cfg.DemoWorkspace {
		writeErr(w, http.StatusForbidden, "demo workspace cannot be managed")
		return sessionPrincipal{}, false
	}
	role, hasAccess, err := h.store.GetWorkspaceRole(r.Context(), ws, p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return sessionPrincipal{}, false
	}
	if !hasAccess || (role != "owner" && role != "admin") {
		writeErr(w, http.StatusForbidden, "owner or admin role required to manage team members")
		return sessionPrincipal{}, false
	}
	return p, true
}

func (h *Handler) magicLinkBaseURL(r *http.Request) string {
	if h.cfg.PublicURL != "" {
		return strings.TrimRight(h.cfg.PublicURL, "/")
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func generateOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func generateMagicToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func normalizeAndValidateEmail(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || len(trimmed) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || strings.ToLower(addr.Address) != trimmed || !strings.Contains(trimmed, "@") {
		return "", false
	}
	parts := strings.Split(trimmed, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") {
		return "", false
	}
	return trimmed, true
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func deriveSecret(cfg Config) []byte {
	if len(cfg.AuthSecret) > 0 {
		return append([]byte{}, cfg.AuthSecret...)
	}
	sum := sha256.Sum256([]byte("relaymesh-ui-session-v1:" + cfg.AuthPassword))
	return sum[:]
}
