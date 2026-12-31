package sqlite

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// User represents a registered RelayMesh Mission Control user.
type User struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	CreatedAt   string `json:"created_at"`
	LastLoginAt string `json:"last_login_at"`
}

// WorkspaceRecord represents an owned or shared isolated workspace.
type WorkspaceRecord struct {
	WorkspaceID string `json:"workspace_id"`
	OwnerUserID string `json:"owner_user_id"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	CreatedAt   string `json:"created_at"`
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// CreateAuthChallenge stores hashed OTP and magic-link credentials for email.
func (s *Store) CreateAuthChallenge(ctx context.Context, email, otpHash, magicTokenHash string, ttl time.Duration) (string, error) {
	email = normalizeEmail(email)
	if email == "" || otpHash == "" || magicTokenHash == "" {
		return "", errors.New("email, otpHash, and magicTokenHash are required")
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	now := time.Now().UTC()
	challengeID := core.NewID("chl")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_challenges (challenge_id, email, otp_hash, magic_token_hash, expires_at, attempts, created_at)
		VALUES (?, ?, ?, ?, ?, 0, ?)`,
		challengeID, email, otpHash, magicTokenHash,
		now.Add(ttl).Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return "", fmt.Errorf("insert auth challenge: %w", err)
	}
	return challengeID, nil
}

// VerifyOTPChallenge verifies otpHash against the latest unconsumed challenge for email.
// It increments attempts on mismatch and consumes all unconsumed challenges for email on match.
func (s *Store) VerifyOTPChallenge(ctx context.Context, email, otpHash string, maxAttempts int) (bool, error) {
	email = normalizeEmail(email)
	if email == "" || otpHash == "" {
		return false, nil
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var challengeID, storedHash, expiresAt string
	var attempts int
	err = tx.QueryRowContext(ctx, `
		SELECT challenge_id, otp_hash, expires_at, attempts
		FROM auth_challenges
		WHERE email = ? AND consumed_at IS NULL
		ORDER BY created_at DESC, rowid DESC
		LIMIT 1`, email,
	).Scan(&challengeID, &storedHash, &expiresAt, &attempts)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	now := time.Now().UTC()
	exp, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil || now.After(exp) || attempts >= maxAttempts {
		return false, nil
	}

	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(otpHash)) != 1 {
		if _, err := tx.ExecContext(ctx, `UPDATE auth_challenges SET attempts = attempts + 1 WHERE challenge_id = ?`, challengeID); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, `UPDATE auth_challenges SET consumed_at = ? WHERE email = ? AND consumed_at IS NULL`, now.Format(time.RFC3339Nano), email); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// VerifyMagicChallenge consumes a valid unconsumed magic link token and returns the associated email.
func (s *Store) VerifyMagicChallenge(ctx context.Context, magicTokenHash string) (string, bool, error) {
	if magicTokenHash == "" {
		return "", false, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback() }()

	var challengeID, email, expiresAt string
	err = tx.QueryRowContext(ctx, `
		SELECT challenge_id, email, expires_at
		FROM auth_challenges
		WHERE magic_token_hash = ? AND consumed_at IS NULL`, magicTokenHash,
	).Scan(&challengeID, &email, &expiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}

	now := time.Now().UTC()
	exp, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil || now.After(exp) {
		return "", false, nil
	}

	if _, err := tx.ExecContext(ctx, `UPDATE auth_challenges SET consumed_at = ? WHERE email = ? AND consumed_at IS NULL`, now.Format(time.RFC3339Nano), email); err != nil {
		return "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return email, true, nil
}

// UpsertUserAndEnsureWorkspace creates or updates a user and ensures they own at least one personal workspace.
func (s *Store) UpsertUserAndEnsureWorkspace(ctx context.Context, email, adminEmail string) (User, WorkspaceRecord, error) {
	email = normalizeEmail(email)
	if email == "" {
		return User{}, WorkspaceRecord{}, errors.New("email cannot be empty")
	}
	desiredRole := "member"
	if adminEmail != "" && strings.EqualFold(email, strings.TrimSpace(adminEmail)) {
		desiredRole = "admin"
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, WorkspaceRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var u User
	err = tx.QueryRowContext(ctx, `
		SELECT user_id, email, display_name, role, created_at, last_login_at
		FROM users WHERE email = ?`, email,
	).Scan(&u.UserID, &u.Email, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		display := email
		if idx := strings.Index(email, "@"); idx > 0 {
			display = email[:idx]
		}
		u = User{
			UserID:      core.NewID("usr"),
			Email:       email,
			DisplayName: display,
			Role:        desiredRole,
			CreatedAt:   nowStr,
			LastLoginAt: nowStr,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users (user_id, email, display_name, role, created_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			u.UserID, u.Email, u.DisplayName, u.Role, u.CreatedAt, u.LastLoginAt,
		); err != nil {
			return User{}, WorkspaceRecord{}, fmt.Errorf("insert user: %w", err)
		}
	} else if err != nil {
		return User{}, WorkspaceRecord{}, err
	} else {
		if desiredRole == "admin" {
			u.Role = "admin"
		}
		u.LastLoginAt = nowStr
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, last_login_at = ? WHERE user_id = ?`, u.Role, u.LastLoginAt, u.UserID); err != nil {
			return User{}, WorkspaceRecord{}, err
		}
	}

	var ws WorkspaceRecord
	err = tx.QueryRowContext(ctx, `
		SELECT workspace_id, owner_user_id, name, created_at
		FROM user_workspaces
		WHERE owner_user_id = ?
		ORDER BY created_at ASC, rowid ASC
		LIMIT 1`, u.UserID,
	).Scan(&ws.WorkspaceID, &ws.OwnerUserID, &ws.Name, &ws.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		ws = WorkspaceRecord{
			WorkspaceID: core.NewID("ws"),
			OwnerUserID: u.UserID,
			Name:        "Personal",
			CreatedAt:   nowStr,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_workspaces (workspace_id, owner_user_id, name, created_at)
			VALUES (?, ?, ?, ?)`,
			ws.WorkspaceID, ws.OwnerUserID, ws.Name, ws.CreatedAt,
		); err != nil {
			return User{}, WorkspaceRecord{}, fmt.Errorf("insert personal workspace: %w", err)
		}
	} else if err != nil {
		return User{}, WorkspaceRecord{}, err
	}

	// Auto-accept any pending workspace invites addressed to this email.
	invRows, iErr := tx.QueryContext(ctx, `
		SELECT invite_id, workspace_id, role, invited_by
		FROM workspace_invites
		WHERE email = ? AND accepted_at = ''`, u.Email)
	if iErr == nil {
		type pendingInv struct{ id, ws, role, by string }
		var pend []pendingInv
		for invRows.Next() {
			var p pendingInv
			if invRows.Scan(&p.id, &p.ws, &p.role, &p.by) == nil {
				pend = append(pend, p)
			}
		}
		invRows.Close()
		for _, p := range pend {
			_, _ = tx.ExecContext(ctx, `
				INSERT INTO workspace_members (workspace_id, user_id, email, role, invited_by, created_at)
				VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT(workspace_id, user_id) DO NOTHING`,
				p.ws, u.UserID, u.Email, p.role, p.by, nowStr,
			)
			_, _ = tx.ExecContext(ctx, `UPDATE workspace_invites SET accepted_at = ? WHERE invite_id = ?`, nowStr, p.id)
		}
	}

	if err := tx.Commit(); err != nil {
		return User{}, WorkspaceRecord{}, err
	}
	return u, ws, nil
}

// CreateUserWorkspace provisions an additional isolated workspace owned by ownerUserID.
func (s *Store) CreateUserWorkspace(ctx context.Context, ownerUserID, name string) (WorkspaceRecord, error) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	name = strings.TrimSpace(name)
	if ownerUserID == "" {
		return WorkspaceRecord{}, errors.New("owner_user_id is required")
	}
	if len(name) < 1 || len(name) > 48 {
		return WorkspaceRecord{}, errors.New("workspace name must be between 1 and 48 characters")
	}
	ws := WorkspaceRecord{
		WorkspaceID: core.NewID("ws"),
		OwnerUserID: ownerUserID,
		Name:        name,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO user_workspaces (workspace_id, owner_user_id, name, created_at)
		VALUES (?, ?, ?, ?)`,
		ws.WorkspaceID, ws.OwnerUserID, ws.Name, ws.CreatedAt,
	); err != nil {
		return WorkspaceRecord{}, fmt.Errorf("insert user workspace: %w", err)
	}
	return ws, nil
}

// ListUserWorkspaces returns all workspaces owned by or shared with ownerUserID ordered by creation time.
func (s *Store) ListUserWorkspaces(ctx context.Context, ownerUserID string) ([]WorkspaceRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT workspace_id, owner_user_id, name, 'owner' AS role, created_at
		FROM user_workspaces
		WHERE owner_user_id = ?
		UNION ALL
		SELECT w.workspace_id, w.owner_user_id, w.name, m.role, w.created_at
		FROM workspace_members m
		JOIN user_workspaces w ON w.workspace_id = m.workspace_id
		WHERE m.user_id = ? AND w.owner_user_id != ?
		ORDER BY created_at ASC`, ownerUserID, ownerUserID, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkspaceRecord, 0)
	for rows.Next() {
		var ws WorkspaceRecord
		if err := rows.Scan(&ws.WorkspaceID, &ws.OwnerUserID, &ws.Name, &ws.Role, &ws.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	return out, rows.Err()
}

// IsWorkspaceOwnedBy reports whether workspaceID is owned by userID.
func (s *Store) IsWorkspaceOwnedBy(ctx context.Context, workspaceID, userID string) (bool, error) {
	if workspaceID == "" || userID == "" {
		return false, nil
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM user_workspaces WHERE workspace_id = ? AND owner_user_id = ?`,
		workspaceID, userID,
	).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// WorkspaceOwnerEmail returns the email address of workspaceID's owner, or empty string if unowned.
func (s *Store) WorkspaceOwnerEmail(ctx context.Context, workspaceID string) (string, error) {
	var email string
	err := s.db.QueryRowContext(ctx, `
		SELECT u.email
		FROM user_workspaces w
		JOIN users u ON u.user_id = w.owner_user_id
		WHERE w.workspace_id = ?`, workspaceID,
	).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return email, err
}

// GetUserByID loads a registered user by user_id.
func (s *Store) GetUserByID(ctx context.Context, userID string) (User, bool, error) {
	if strings.TrimSpace(userID) == "" {
		return User{}, false, nil
	}
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, email, display_name, role, created_at, last_login_at
		FROM users WHERE user_id = ?`, userID,
	).Scan(&u.UserID, &u.Email, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}
	return u, true, nil
}

// UserCanAccessWorkspace reports whether userID is permitted to read workspaceID.
// Built-in operator/admin principals may access any workspace; members/viewers need ownership or workspace membership.
func (s *Store) UserCanAccessWorkspace(ctx context.Context, userID, workspaceID string) (bool, error) {
	userID = strings.TrimSpace(userID)
	workspaceID = strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return false, nil
	}
	if userID == "operator" || userID == "local" {
		return true, nil
	}
	if u, found, err := s.GetUserByID(ctx, userID); err != nil {
		return false, err
	} else if found && u.Role == "admin" {
		return true, nil
	}
	_, ok, err := s.GetWorkspaceRole(ctx, workspaceID, userID)
	return ok, err
}

// UserCanWriteWorkspace reports whether userID may mutate workspaceID (rejects viewer role).
func (s *Store) UserCanWriteWorkspace(ctx context.Context, userID, workspaceID string) (bool, error) {
	userID = strings.TrimSpace(userID)
	workspaceID = strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return false, nil
	}
	if userID == "operator" || userID == "local" {
		return true, nil
	}
	if u, found, err := s.GetUserByID(ctx, userID); err != nil {
		return false, err
	} else if found && u.Role == "admin" {
		return true, nil
	}
	role, ok, err := s.GetWorkspaceRole(ctx, workspaceID, userID)
	if err != nil || !ok {
		return false, err
	}
	return role != "viewer", nil
}

// UserDefaultWorkspace resolves the primary workspace ID for userID.
func (s *Store) UserDefaultWorkspace(ctx context.Context, userID string) (string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", errors.New("user_id is required")
	}
	if userID == "operator" || userID == "local" {
		return "default", nil
	}
	items, err := s.ListUserWorkspaces(ctx, userID)
	if err != nil {
		return "", err
	}
	if len(items) > 0 {
		return items[0].WorkspaceID, nil
	}
	if u, found, err := s.GetUserByID(ctx, userID); err == nil && found && u.Role == "admin" {
		return "default", nil
	}
	return "", fmt.Errorf("no accessible workspace found for user %q", userID)
}
