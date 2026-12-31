package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// WorkspaceMember represents a user with access to a workspace and their RBAC role.
type WorkspaceMember struct {
	WorkspaceID string `json:"workspace_id"`
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	Role        string `json:"role"` // owner | admin | member | viewer
	InvitedBy   string `json:"invited_by,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// WorkspaceInvite represents a pending email invitation to join a workspace.
type WorkspaceInvite struct {
	InviteID    string `json:"invite_id"`
	WorkspaceID string `json:"workspace_id"`
	Email       string `json:"email"`
	Role        string `json:"role"` // admin | member | viewer
	InvitedBy   string `json:"invited_by"`
	CreatedAt   string `json:"created_at"`
	AcceptedAt  string `json:"accepted_at,omitempty"`
}

// AuditEntry captures who approved, dispatched, reassigned, revoked, or invited what inside a workspace.
type AuditEntry struct {
	AuditID     string `json:"audit_id"`
	WorkspaceID string `json:"workspace_id"`
	ActorID     string `json:"actor_id"`
	ActorEmail  string `json:"actor_email,omitempty"`
	Action      string `json:"action"`
	Target      string `json:"target,omitempty"`
	Detail      string `json:"detail,omitempty"`
	CreatedAt   string `json:"created_at"`
}

func validInviteRole(role string) bool {
	switch role {
	case "admin", "member", "viewer":
		return true
	default:
		return false
	}
}

// GetWorkspaceRole returns userID's effective role inside workspaceID ("owner", "admin", "member", or "viewer").
func (s *Store) GetWorkspaceRole(ctx context.Context, workspaceID, userID string) (string, bool, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	userID = strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return "", false, nil
	}
	var ownerID string
	err := s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM user_workspaces WHERE workspace_id = ?`, workspaceID).Scan(&ownerID)
	if err == nil && ownerID == userID {
		return "owner", true, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	var role string
	err = s.db.QueryRowContext(ctx, `
		SELECT role FROM workspace_members WHERE workspace_id = ? AND user_id = ?`,
		workspaceID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return role, true, nil
}

// InviteWorkspaceMember creates a pending invite for email. If a user with that email already exists,
// membership is granted immediately and accepted_at is stamped.
func (s *Store) InviteWorkspaceMember(ctx context.Context, workspaceID, email, role, invitedBy string) (WorkspaceInvite, *WorkspaceMember, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	email = normalizeEmail(email)
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = "member"
	}
	if workspaceID == "" || email == "" || !strings.Contains(email, "@") {
		return WorkspaceInvite{}, nil, errors.New("valid workspace_id and email are required")
	}
	if !validInviteRole(role) {
		return WorkspaceInvite{}, nil, errors.New("role must be admin, member, or viewer")
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	inv := WorkspaceInvite{
		InviteID:    core.NewID("inv"),
		WorkspaceID: workspaceID,
		Email:       email,
		Role:        role,
		InvitedBy:   strings.TrimSpace(invitedBy),
		CreatedAt:   now,
	}

	var existingUID string
	uErr := s.db.QueryRowContext(ctx, `SELECT user_id FROM users WHERE email = ?`, email).Scan(&existingUID)
	var member *WorkspaceMember
	if uErr == nil && existingUID != "" {
		inv.AcceptedAt = now
		m := WorkspaceMember{
			WorkspaceID: workspaceID,
			UserID:      existingUID,
			Email:       email,
			Role:        role,
			InvitedBy:   inv.InvitedBy,
			CreatedAt:   now,
		}
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO workspace_members (workspace_id, user_id, email, role, invited_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(workspace_id, user_id) DO UPDATE SET role = excluded.role`,
			m.WorkspaceID, m.UserID, m.Email, m.Role, m.InvitedBy, m.CreatedAt,
		); err != nil {
			return WorkspaceInvite{}, nil, fmt.Errorf("upsert workspace member: %w", err)
		}
		member = &m
	} else if uErr != nil && !errors.Is(uErr, sql.ErrNoRows) {
		return WorkspaceInvite{}, nil, uErr
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO workspace_invites (invite_id, workspace_id, email, role, invited_by, created_at, accepted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		inv.InviteID, inv.WorkspaceID, inv.Email, inv.Role, inv.InvitedBy, inv.CreatedAt, inv.AcceptedAt,
	); err != nil {
		return WorkspaceInvite{}, nil, fmt.Errorf("insert workspace invite: %w", err)
	}
	return inv, member, nil
}

// ListWorkspaceMembers returns the workspace owner, accepted members, and pending invites.
func (s *Store) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMember, []WorkspaceInvite, error) {
	members := make([]WorkspaceMember, 0)
	var ownerID, ownerEmail, ownerCreated string
	err := s.db.QueryRowContext(ctx, `
		SELECT w.owner_user_id, COALESCE(u.email, ''), w.created_at
		FROM user_workspaces w
		LEFT JOIN users u ON u.user_id = w.owner_user_id
		WHERE w.workspace_id = ?`, workspaceID,
	).Scan(&ownerID, &ownerEmail, &ownerCreated)
	if err == nil && ownerID != "" {
		members = append(members, WorkspaceMember{
			WorkspaceID: workspaceID,
			UserID:      ownerID,
			Email:       ownerEmail,
			Role:        "owner",
			CreatedAt:   ownerCreated,
		})
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT workspace_id, user_id, email, role, COALESCE(invited_by, ''), created_at
		FROM workspace_members
		WHERE workspace_id = ?
		ORDER BY created_at ASC`, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m WorkspaceMember
		if err := rows.Scan(&m.WorkspaceID, &m.UserID, &m.Email, &m.Role, &m.InvitedBy, &m.CreatedAt); err != nil {
			return nil, nil, err
		}
		if m.UserID == ownerID {
			continue
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	invRows, err := s.db.QueryContext(ctx, `
		SELECT invite_id, workspace_id, email, role, invited_by, created_at, COALESCE(accepted_at, '')
		FROM workspace_invites
		WHERE workspace_id = ? AND accepted_at = ''
		ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	defer invRows.Close()

	invites := make([]WorkspaceInvite, 0)
	for invRows.Next() {
		var inv WorkspaceInvite
		if err := invRows.Scan(&inv.InviteID, &inv.WorkspaceID, &inv.Email, &inv.Role, &inv.InvitedBy, &inv.CreatedAt, &inv.AcceptedAt); err != nil {
			return nil, nil, err
		}
		invites = append(invites, inv)
	}
	return members, invites, invRows.Err()
}

// RemoveWorkspaceMemberOrInvite removes a workspace member by user_id or a pending invite by invite_id.
func (s *Store) RemoveWorkspaceMemberOrInvite(ctx context.Context, workspaceID, targetID string) error {
	targetID = strings.TrimSpace(targetID)
	if strings.HasPrefix(targetID, "inv_") {
		res, err := s.db.ExecContext(ctx, `DELETE FROM workspace_invites WHERE workspace_id = ? AND invite_id = ?`, workspaceID, targetID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("invite %q not found", targetID)
		}
		return nil
	}
	var ownerID string
	_ = s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM user_workspaces WHERE workspace_id = ?`, workspaceID).Scan(&ownerID)
	if ownerID != "" && ownerID == targetID {
		return errors.New("cannot remove workspace owner")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspace_members WHERE workspace_id = ? AND user_id = ?`, workspaceID, targetID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("member %q not found", targetID)
	}
	return nil
}

// RecordAudit appends an immutable team action entry to workspace_audit_log.
func (s *Store) RecordAudit(ctx context.Context, workspaceID, actorID, actorEmail, action, target, detail string) {
	if s == nil || workspaceID == "" || action == "" {
		return
	}
	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO workspace_audit_log (audit_id, workspace_id, actor_id, actor_email, action, target, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		core.NewID("aud"), workspaceID, actorID, actorEmail, action, target, detail, time.Now().UTC().Format(time.RFC3339Nano),
	)
}

// ListAuditLog returns the newest limit audit entries for workspaceID.
func (s *Store) ListAuditLog(ctx context.Context, workspaceID string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT audit_id, workspace_id, actor_id, COALESCE(actor_email, ''), action, COALESCE(target, ''), COALESCE(detail, ''), created_at
		FROM workspace_audit_log
		WHERE workspace_id = ?
		ORDER BY created_at DESC
		LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AuditEntry, 0)
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.AuditID, &a.WorkspaceID, &a.ActorID, &a.ActorEmail, &a.Action, &a.Target, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
