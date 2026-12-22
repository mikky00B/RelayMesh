package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// ScopedClaims encodes the authority granted to a single agent wake-up run.
type ScopedClaims struct {
	Subject     string         `json:"sub"`
	WorkspaceID string         `json:"ws"`
	TaskID      string         `json:"tid"`
	TrustTier   core.TrustTier `json:"tier"`
	Scopes      []string       `json:"scp,omitempty"`
	ExpiresAt   int64          `json:"exp"`
}

// TokenManager issues and validates HMAC-SHA256 short-lived per-task tokens.
type TokenManager struct {
	secret []byte
}

// NewTokenManager constructs a TokenManager with secret (must be non-empty).
func NewTokenManager(secret []byte) (*TokenManager, error) {
	if len(secret) == 0 {
		return nil, errors.New("token manager secret cannot be empty")
	}
	return &TokenManager{secret: append([]byte{}, secret...)}, nil
}

// Issue mints a signed token bound to (workspaceID, taskID, subject).
func (m *TokenManager) Issue(claims ScopedClaims, ttl time.Duration) (string, error) {
	if claims.Subject == "" || claims.WorkspaceID == "" || claims.TaskID == "" {
		return "", errors.New("subject, workspace_id, and task_id are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	if claims.TrustTier == "" {
		claims.TrustTier = core.TrustT1Sandboxed
	}
	claims.ExpiresAt = time.Now().UTC().Add(ttl).Unix()
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(encoded))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return "rmt_" + encoded + "." + sig, nil
}

// Verify validates signature, expiration, workspace, and task scope.
func (m *TokenManager) Verify(token, expectedWorkspace, expectedTask string) (ScopedClaims, error) {
	if !strings.HasPrefix(token, "rmt_") {
		return ScopedClaims{}, errors.New("invalid token prefix")
	}
	body := strings.TrimPrefix(token, "rmt_")
	parts := strings.Split(body, ".")
	if len(parts) != 2 {
		return ScopedClaims{}, errors.New("malformed scoped token")
	}
	encoded, sigStr := parts[0], parts[1]
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(encoded))
	expectedSig := mac.Sum(nil)
	gotSig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil || !hmac.Equal(gotSig, expectedSig) {
		return ScopedClaims{}, errors.New("invalid token signature")
	}

	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return ScopedClaims{}, errors.New("invalid token payload encoding")
	}
	var claims ScopedClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return ScopedClaims{}, fmt.Errorf("decode token claims: %w", err)
	}
	if time.Now().UTC().Unix() > claims.ExpiresAt {
		return ScopedClaims{}, errors.New("scoped token expired")
	}
	if expectedWorkspace != "" && claims.WorkspaceID != expectedWorkspace {
		return ScopedClaims{}, fmt.Errorf("token workspace %q does not match %q", claims.WorkspaceID, expectedWorkspace)
	}
	if expectedTask != "" && claims.TaskID != expectedTask {
		return ScopedClaims{}, fmt.Errorf("token task %q does not match %q", claims.TaskID, expectedTask)
	}
	return claims, nil
}
