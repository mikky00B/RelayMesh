package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "relaymesh_session"
	sessionTTL        = 7 * 24 * time.Hour
	maxLoginFailures  = 10
	loginWindow       = 5 * time.Minute
)

// Config controls operator authentication and public read-only demo access.
type Config struct {
	AuthPassword  string
	AuthSecret    []byte
	Mode          string // "local" | "cloud"
	DemoWorkspace string // defaults to "demo"
}

type sessionClaims struct {
	User string `json:"u"`
	Exp  int64  `json:"exp"`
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

func (h *Handler) authEnabled() bool {
	return h.cfg.AuthPassword != ""
}

func (h *Handler) signSession(user string, ttl time.Duration) string {
	raw, _ := json.Marshal(sessionClaims{
		User: user,
		Exp:  time.Now().UTC().Add(ttl).Unix(),
	})
	enc := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return "rm_sess_" + enc + "." + sig
}

func (h *Handler) verifySession(val string) (string, bool) {
	if !strings.HasPrefix(val, "rm_sess_") {
		return "", false
	}
	body := strings.TrimPrefix(val, "rm_sess_")
	parts := strings.Split(body, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(got, expected) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	var claims sessionClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return "", false
	}
	if time.Now().UTC().Unix() > claims.Exp {
		return "", false
	}
	return claims.User, true
}

func (h *Handler) checkPassword(candidate string) bool {
	if candidate == "" || h.cfg.AuthPassword == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(h.cfg.AuthPassword)) == 1
}

func (h *Handler) requestUser(r *http.Request) (string, bool) {
	if !h.authEnabled() {
		return "local", true
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if user, ok := h.verifySession(c.Value); ok {
			return user, true
		}
	}
	if authHdr := r.Header.Get("Authorization"); strings.HasPrefix(authHdr, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
		if h.checkPassword(token) {
			return "operator", true
		}
	}
	return "", false
}

func (h *Handler) isPublicDemoRead(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	return r.URL.Query().Get("workspace") == h.cfg.DemoWorkspace
}

func (h *Handler) allowRead(w http.ResponseWriter, r *http.Request) bool {
	if !h.authEnabled() || h.isPublicDemoRead(r) {
		return true
	}
	if _, ok := h.requestUser(r); ok {
		return true
	}
	writeErr(w, http.StatusUnauthorized, "authentication required")
	return false
}

func (h *Handler) allowWrite(w http.ResponseWriter, r *http.Request) bool {
	if !h.authEnabled() {
		return true
	}
	if _, ok := h.requestUser(r); ok {
		return true
	}
	writeErr(w, http.StatusUnauthorized, "authentication required")
	return false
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
