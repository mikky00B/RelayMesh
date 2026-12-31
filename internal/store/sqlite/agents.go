package sqlite

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

var validAgentIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// WorkspaceAgent represents a configured agent seat inside a workspace.
type WorkspaceAgent struct {
	WorkspaceID  string   `json:"workspace_id"`
	AgentID      string   `json:"agent_id"`
	DisplayName  string   `json:"display_name"`
	Driver       string   `json:"driver"`
	WakeMode     string   `json:"wake_mode"`
	TrustTier    string   `json:"trust_tier"`
	RolePrompt   string   `json:"role_prompt"`
	Capabilities []string `json:"capabilities"`
	Command      string   `json:"command,omitempty"`
	WebhookURL   string   `json:"webhook_url,omitempty"`
	IsManager    bool     `json:"is_manager,omitempty"`
	CreatedAt    string   `json:"created_at"`
}

// UserDevice represents an Ed25519-authenticated local relayd device registered by a user.
type UserDevice struct {
	DeviceID    string `json:"device_id"`
	OwnerUserID string `json:"owner_user_id"`
	PubkeyB64   string `json:"pubkey_b64"`
	Label       string `json:"label"`
	CreatedAt   string `json:"created_at"`
	LastUsedAt  string `json:"last_used_at,omitempty"`
}

// WorkspaceToken represents a scoped bearer token for remote Streamable HTTP MCP clients.
type WorkspaceToken struct {
	TokenID     string `json:"token_id"`
	WorkspaceID string `json:"workspace_id"`
	OwnerUserID string `json:"owner_user_id"`
	Name        string `json:"name"`
	TokenPrefix string `json:"token_prefix"`
	CreatedAt   string `json:"created_at"`
	LastUsedAt  string `json:"last_used_at,omitempty"`
}

// UpsertWorkspaceAgent creates or updates an agent seat in workspace_agents.
func (s *Store) UpsertWorkspaceAgent(ctx context.Context, a WorkspaceAgent) (WorkspaceAgent, error) {
	a.WorkspaceID = strings.TrimSpace(a.WorkspaceID)
	a.AgentID = strings.ToLower(strings.TrimSpace(a.AgentID))
	a.DisplayName = strings.TrimSpace(a.DisplayName)
	a.Driver = strings.TrimSpace(a.Driver)
	a.WakeMode = strings.TrimSpace(a.WakeMode)
	a.TrustTier = strings.TrimSpace(a.TrustTier)
	a.RolePrompt = strings.TrimSpace(a.RolePrompt)
	a.Command = strings.TrimSpace(a.Command)
	a.WebhookURL = strings.TrimSpace(a.WebhookURL)

	if a.WorkspaceID == "" {
		a.WorkspaceID = "default"
	}
	if !validAgentIDRe.MatchString(a.AgentID) {
		return WorkspaceAgent{}, errors.New("agent_id must be lowercase alphanumeric, dash, or underscore (1-48 chars)")
	}
	if a.DisplayName == "" {
		a.DisplayName = a.AgentID
	}
	if a.Driver == "" {
		a.Driver = "mcp-generic"
	}
	if a.WakeMode == "" {
		a.WakeMode = "pull_mcp_only"
	}
	if a.TrustTier == "" {
		a.TrustTier = string(core.TrustT0Untrusted)
	}
	if a.Capabilities == nil {
		a.Capabilities = []string{}
	}
	if a.CreatedAt == "" {
		a.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	capsJSON, err := json.Marshal(a.Capabilities)
	if err != nil {
		return WorkspaceAgent{}, err
	}

	isMgr := 0
	if a.IsManager {
		isMgr = 1
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO workspace_agents (
			workspace_id, agent_id, display_name, driver, wake_mode, trust_tier, role_prompt, capabilities_json, command, webhook_url, is_manager, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace_id, agent_id) DO UPDATE SET
			display_name = excluded.display_name,
			driver = excluded.driver,
			wake_mode = excluded.wake_mode,
			trust_tier = excluded.trust_tier,
			role_prompt = excluded.role_prompt,
			capabilities_json = excluded.capabilities_json,
			command = excluded.command,
			webhook_url = excluded.webhook_url,
			is_manager = excluded.is_manager`,
		a.WorkspaceID, a.AgentID, a.DisplayName, a.Driver, a.WakeMode, a.TrustTier, a.RolePrompt, string(capsJSON), a.Command, a.WebhookURL, isMgr, a.CreatedAt,
	)
	if err != nil {
		return WorkspaceAgent{}, fmt.Errorf("upsert workspace agent: %w", err)
	}
	return a, nil
}

// ListWorkspaceAgents returns all configured agents for workspaceID.
func (s *Store) ListWorkspaceAgents(ctx context.Context, workspaceID string) ([]WorkspaceAgent, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT workspace_id, agent_id, display_name, driver, wake_mode, trust_tier, role_prompt, capabilities_json, COALESCE(command, ''), COALESCE(webhook_url, ''), COALESCE(is_manager, 0), created_at
		FROM workspace_agents
		WHERE workspace_id = ?
		ORDER BY created_at ASC, agent_id ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkspaceAgent, 0)
	for rows.Next() {
		var a WorkspaceAgent
		var capsJSON string
		var isMgr int
		if err := rows.Scan(&a.WorkspaceID, &a.AgentID, &a.DisplayName, &a.Driver, &a.WakeMode, &a.TrustTier, &a.RolePrompt, &capsJSON, &a.Command, &a.WebhookURL, &isMgr, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.IsManager = isMgr == 1
		_ = json.Unmarshal([]byte(capsJSON), &a.Capabilities)
		if a.Capabilities == nil {
			a.Capabilities = []string{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetWorkspaceAgent returns a single configured seat if present.
func (s *Store) GetWorkspaceAgent(ctx context.Context, workspaceID, agentID string) (WorkspaceAgent, bool, error) {
	if workspaceID == "" {
		workspaceID = "default"
	}
	agentID = strings.ToLower(strings.TrimSpace(agentID))
	var a WorkspaceAgent
	var capsJSON string
	var isMgr int
	err := s.db.QueryRowContext(ctx, `
		SELECT workspace_id, agent_id, display_name, driver, wake_mode, trust_tier, role_prompt, capabilities_json, COALESCE(command, ''), COALESCE(webhook_url, ''), COALESCE(is_manager, 0), created_at
		FROM workspace_agents
		WHERE workspace_id = ? AND agent_id = ?`, workspaceID, agentID,
	).Scan(&a.WorkspaceID, &a.AgentID, &a.DisplayName, &a.Driver, &a.WakeMode, &a.TrustTier, &a.RolePrompt, &capsJSON, &a.Command, &a.WebhookURL, &isMgr, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkspaceAgent{}, false, nil
	}
	if err != nil {
		return WorkspaceAgent{}, false, err
	}
	a.IsManager = isMgr == 1
	_ = json.Unmarshal([]byte(capsJSON), &a.Capabilities)
	if a.Capabilities == nil {
		a.Capabilities = []string{}
	}
	return a, true, nil
}

// ValidateSeatExists fails loudly when a workspace has configured seats and agentID is not one of them.
// Workspaces with zero configured seats remain backward-compatible.
func (s *Store) ValidateSeatExists(ctx context.Context, workspaceID, agentID string) error {
	target := strings.ToLower(strings.TrimSpace(agentID))
	if target == "" {
		return nil
	}
	if workspaceID == "" {
		workspaceID = "default"
	}
	seats, err := s.ListWorkspaceAgents(ctx, workspaceID)
	if err != nil {
		return err
	}
	if len(seats) == 0 {
		return nil
	}
	names := make([]string, 0, len(seats))
	for _, seat := range seats {
		if seat.AgentID == target {
			return nil
		}
		names = append(names, seat.AgentID)
	}
	return fmt.Errorf("no seat %q exists in workspace %q (configured seats: %s) — add it in Agents & Connect or pick an existing seat", target, workspaceID, strings.Join(names, ", "))
}

// DeleteWorkspaceAgent removes agentID from workspaceID.
func (s *Store) DeleteWorkspaceAgent(ctx context.Context, workspaceID, agentID string) error {
	if workspaceID == "" {
		workspaceID = "default"
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspace_agents WHERE workspace_id = ? AND agent_id = ?`, workspaceID, agentID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("agent %q not found", agentID)
	}
	return nil
}

// UpsertUserDevice validates and stores an Ed25519 device public key owned by ownerUserID.
// It rejects hijacking a device_id that is already owned by another user.
func (s *Store) UpsertUserDevice(ctx context.Context, ownerUserID, deviceID, pubkeyB64, label string) (UserDevice, error) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	deviceID = strings.TrimSpace(deviceID)
	pubkeyB64 = strings.TrimSpace(pubkeyB64)
	label = strings.TrimSpace(label)

	if ownerUserID == "" || deviceID == "" || pubkeyB64 == "" {
		return UserDevice{}, errors.New("owner_user_id, device_id, and pubkey_b64 are required")
	}
	if len(deviceID) > 128 {
		return UserDevice{}, errors.New("device_id is too long")
	}
	decoded, err := base64.StdEncoding.DecodeString(pubkeyB64)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return UserDevice{}, errors.New("invalid Ed25519 public key (expected base64-encoded 32-byte key)")
	}
	normKey := base64.StdEncoding.EncodeToString(decoded)

	var existingOwner string
	err = s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM user_devices WHERE device_id = ?`, deviceID).Scan(&existingOwner)
	if err == nil && existingOwner != ownerUserID {
		return UserDevice{}, errors.New("device_id is already registered to another account")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return UserDevice{}, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if label == "" {
		label = deviceID
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO user_devices (device_id, owner_user_id, pubkey_b64, label, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			pubkey_b64 = excluded.pubkey_b64,
			label = excluded.label`,
		deviceID, ownerUserID, normKey, label, nowStr,
	)
	if err != nil {
		return UserDevice{}, fmt.Errorf("upsert user device: %w", err)
	}
	return UserDevice{
		DeviceID:    deviceID,
		OwnerUserID: ownerUserID,
		PubkeyB64:   normKey,
		Label:       label,
		CreatedAt:   nowStr,
	}, nil
}

// ListUserDevices returns all devices registered by ownerUserID.
func (s *Store) ListUserDevices(ctx context.Context, ownerUserID string) ([]UserDevice, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device_id, owner_user_id, pubkey_b64, label, created_at, COALESCE(last_used_at, '')
		FROM user_devices
		WHERE owner_user_id = ?
		ORDER BY created_at DESC`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]UserDevice, 0)
	for rows.Next() {
		var d UserDevice
		if err := rows.Scan(&d.DeviceID, &d.OwnerUserID, &d.PubkeyB64, &d.Label, &d.CreatedAt, &d.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteUserDevice removes a device owned by ownerUserID.
func (s *Store) DeleteUserDevice(ctx context.Context, ownerUserID, deviceID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM user_devices WHERE owner_user_id = ? AND device_id = ?`, ownerUserID, deviceID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("device %q not found", deviceID)
	}
	return nil
}

// LookupDevicePublicKey looks up a registered Ed25519 public key for deviceID and stamps last_used_at.
func (s *Store) LookupDevicePublicKey(ctx context.Context, deviceID string) (ed25519.PublicKey, bool) {
	var pubB64 string
	err := s.db.QueryRowContext(ctx, `SELECT pubkey_b64 FROM user_devices WHERE device_id = ?`, deviceID).Scan(&pubB64)
	if err != nil {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, false
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE user_devices SET last_used_at = ? WHERE device_id = ?`, time.Now().UTC().Format(time.RFC3339Nano), deviceID)
	return ed25519.PublicKey(raw), true
}

// ListDeviceWorkspaces returns all workspace IDs owned by the user paired with deviceID.
func (s *Store) ListDeviceWorkspaces(ctx context.Context, deviceID string) ([]string, error) {
	var ownerUserID string
	err := s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM user_devices WHERE device_id = ?`, strings.TrimSpace(deviceID)).Scan(&ownerUserID)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT workspace_id
		FROM user_workspaces
		WHERE owner_user_id = ?
		ORDER BY created_at ASC`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var ws string
		if err := rows.Scan(&ws); err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// CreateWorkspaceToken stores a hashed workspace MCP bearer token.
func (s *Store) CreateWorkspaceToken(ctx context.Context, workspaceID, ownerUserID, name, tokenPrefix, tokenHash string) (WorkspaceToken, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "MCP Client"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	if workspaceID == "" || tokenHash == "" {
		return WorkspaceToken{}, errors.New("workspace_id and token_hash are required")
	}
	rec := WorkspaceToken{
		TokenID:     core.NewID("tok"),
		WorkspaceID: workspaceID,
		OwnerUserID: ownerUserID,
		Name:        name,
		TokenPrefix: tokenPrefix,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO workspace_tokens (token_id, workspace_id, owner_user_id, name, token_prefix, token_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.TokenID, rec.WorkspaceID, rec.OwnerUserID, rec.Name, rec.TokenPrefix, tokenHash, rec.CreatedAt,
	)
	if err != nil {
		return WorkspaceToken{}, fmt.Errorf("insert workspace token: %w", err)
	}
	return rec, nil
}

// ListWorkspaceTokens lists non-secret metadata for tokens belonging to workspaceID.
func (s *Store) ListWorkspaceTokens(ctx context.Context, workspaceID string) ([]WorkspaceToken, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT token_id, workspace_id, owner_user_id, name, token_prefix, created_at, COALESCE(last_used_at, '')
		FROM workspace_tokens
		WHERE workspace_id = ?
		ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkspaceToken, 0)
	for rows.Next() {
		var t WorkspaceToken
		if err := rows.Scan(&t.TokenID, &t.WorkspaceID, &t.OwnerUserID, &t.Name, &t.TokenPrefix, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteWorkspaceToken revokes tokenID within workspaceID.
func (s *Store) DeleteWorkspaceToken(ctx context.Context, workspaceID, tokenID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspace_tokens WHERE workspace_id = ? AND token_id = ?`, workspaceID, tokenID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("token %q not found", tokenID)
	}
	return nil
}

// VerifyWorkspaceToken matches tokenHash and updates last_used_at on success.
func (s *Store) VerifyWorkspaceToken(ctx context.Context, tokenHash string) (WorkspaceToken, bool, error) {
	var t WorkspaceToken
	err := s.db.QueryRowContext(ctx, `
		SELECT token_id, workspace_id, owner_user_id, name, token_prefix, created_at, COALESCE(last_used_at, '')
		FROM workspace_tokens
		WHERE token_hash = ?`, tokenHash,
	).Scan(&t.TokenID, &t.WorkspaceID, &t.OwnerUserID, &t.Name, &t.TokenPrefix, &t.CreatedAt, &t.LastUsedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkspaceToken{}, false, nil
		}
		return WorkspaceToken{}, false, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = s.db.ExecContext(ctx, `UPDATE workspace_tokens SET last_used_at = ? WHERE token_id = ?`, nowStr, t.TokenID)
	t.LastUsedAt = nowStr
	return t, true, nil
}
