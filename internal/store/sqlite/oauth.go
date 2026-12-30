package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// SaveOAuthClient persists a dynamically registered OAuth 2.1 client.
func (s *Store) SaveOAuthClient(ctx context.Context, c core.OAuthClientRecord) error {
	if c.ClientID == "" || len(c.RedirectURIs) == 0 {
		return errors.New("client_id and redirect_uris are required")
	}
	urisJSON, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO oauth_clients (client_id, client_name, redirect_uris_json, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(client_id) DO UPDATE SET
			client_name = excluded.client_name,
			redirect_uris_json = excluded.redirect_uris_json`,
		c.ClientID, c.ClientName, string(urisJSON), nowStr,
	)
	if err != nil {
		return fmt.Errorf("save oauth client: %w", err)
	}
	return nil
}

// GetOAuthClient loads a persisted OAuth 2.1 client by client_id.
func (s *Store) GetOAuthClient(ctx context.Context, clientID string) (core.OAuthClientRecord, bool, error) {
	var rec core.OAuthClientRecord
	var urisJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT client_id, client_name, redirect_uris_json
		FROM oauth_clients
		WHERE client_id = ?`, clientID,
	).Scan(&rec.ClientID, &rec.ClientName, &urisJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return core.OAuthClientRecord{}, false, nil
	}
	if err != nil {
		return core.OAuthClientRecord{}, false, err
	}
	if err := json.Unmarshal([]byte(urisJSON), &rec.RedirectURIs); err != nil {
		return core.OAuthClientRecord{}, false, err
	}
	return rec, true, nil
}

// SaveOAuthToken stores a SHA-256-hashed OAuth access or refresh token.
func (s *Store) SaveOAuthToken(ctx context.Context, t core.OAuthTokenRecord) error {
	if t.TokenHash == "" || t.Kind == "" {
		return errors.New("token_hash and kind are required")
	}
	scopes := t.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO oauth_tokens (token_hash, token_kind, client_id, user_id, workspace_id, resource, scopes_json, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(token_hash) DO UPDATE SET
			token_kind = excluded.token_kind,
			client_id = excluded.client_id,
			user_id = excluded.user_id,
			workspace_id = excluded.workspace_id,
			resource = excluded.resource,
			scopes_json = excluded.scopes_json,
			expires_at = excluded.expires_at`,
		t.TokenHash, t.Kind, t.ClientID, t.UserID, t.WorkspaceID, t.Resource, string(scopesJSON),
		t.ExpiresAt.UTC().Format(time.RFC3339Nano), nowStr,
	)
	if err != nil {
		return fmt.Errorf("save oauth token: %w", err)
	}
	return nil
}

// GetOAuthToken loads a persisted OAuth token record by SHA-256 hash.
func (s *Store) GetOAuthToken(ctx context.Context, tokenHash string) (core.OAuthTokenRecord, bool, error) {
	var rec core.OAuthTokenRecord
	var scopesJSON, expiresAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT token_hash, token_kind, client_id, user_id, COALESCE(workspace_id, ''), resource, scopes_json, expires_at
		FROM oauth_tokens
		WHERE token_hash = ?`, tokenHash,
	).Scan(&rec.TokenHash, &rec.Kind, &rec.ClientID, &rec.UserID, &rec.WorkspaceID, &rec.Resource, &scopesJSON, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return core.OAuthTokenRecord{}, false, nil
	}
	if err != nil {
		return core.OAuthTokenRecord{}, false, err
	}
	_ = json.Unmarshal([]byte(scopesJSON), &rec.Scopes)
	exp, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil {
		return core.OAuthTokenRecord{}, false, err
	}
	rec.ExpiresAt = exp
	return rec, true, nil
}

// DeleteOAuthToken deletes a persisted OAuth token record (e.g. during refresh rotation).
func (s *Store) DeleteOAuthToken(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE token_hash = ?`, tokenHash)
	return err
}

// PruneExpiredOAuthTokens removes expired OAuth access/refresh tokens.
func (s *Store) PruneExpiredOAuthTokens(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE expires_at <= ?`, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
