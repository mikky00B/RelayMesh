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
)

// TaskTokenPrefix identifies HMAC-signed supervisor-issued task tokens.
const TaskTokenPrefix = "rmtt_"

// TaskTokenClaims binds a supervisor wake-up token to a single workspace, task, and agent seat.
type TaskTokenClaims struct {
	WorkspaceID string `json:"workspace_id"`
	TaskID      string `json:"task_id"`
	AgentID     string `json:"agent_id"`
	ExpiresAt   int64  `json:"exp"`
}

// MintTaskToken creates an HMAC-SHA256-signed bearer token scoped to (workspaceID, taskID, agentID).
func MintTaskToken(secret []byte, workspaceID, taskID, agentID string, ttl time.Duration) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("task token secret is required")
	}
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(taskID) == "" || strings.TrimSpace(agentID) == "" {
		return "", errors.New("workspace_id, task_id, and agent_id are required")
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	claims := TaskTokenClaims{
		WorkspaceID: strings.TrimSpace(workspaceID),
		TaskID:      strings.TrimSpace(taskID),
		AgentID:     strings.TrimSpace(agentID),
		ExpiresAt:   time.Now().UTC().Add(ttl).Unix(),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal task token claims: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	sig := computeTaskTokenMAC(secret, encoded)
	return TaskTokenPrefix + encoded + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyTaskToken validates the HMAC signature and expiration of a task token.
func VerifyTaskToken(secret []byte, token string) (TaskTokenClaims, error) {
	if len(secret) == 0 {
		return TaskTokenClaims{}, errors.New("task token secret is not configured")
	}
	raw := strings.TrimSpace(token)
	if !strings.HasPrefix(raw, TaskTokenPrefix) {
		return TaskTokenClaims{}, errors.New("invalid task token prefix")
	}
	body := strings.TrimPrefix(raw, TaskTokenPrefix)
	parts := strings.Split(body, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return TaskTokenClaims{}, errors.New("malformed task token")
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return TaskTokenClaims{}, errors.New("invalid task token signature encoding")
	}
	wantSig := computeTaskTokenMAC(secret, parts[0])
	if !hmac.Equal(gotSig, wantSig) {
		return TaskTokenClaims{}, errors.New("invalid task token signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return TaskTokenClaims{}, errors.New("invalid task token payload encoding")
	}
	var claims TaskTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return TaskTokenClaims{}, errors.New("invalid task token payload")
	}
	if claims.WorkspaceID == "" || claims.TaskID == "" || claims.AgentID == "" {
		return TaskTokenClaims{}, errors.New("task token missing required claims")
	}
	if claims.ExpiresAt <= time.Now().UTC().Unix() {
		return TaskTokenClaims{}, errors.New("task token expired")
	}
	return claims, nil
}

func computeTaskTokenMAC(secret []byte, encodedPayload string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(TaskTokenPrefix))
	mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}
