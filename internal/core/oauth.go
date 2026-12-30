package core

import "time"

// Workspace identifies a tenant workspace for OAuth consent and authorization.
type Workspace struct {
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
}

// OAuthClientRecord represents a persisted OAuth 2.1 dynamic client registration.
type OAuthClientRecord struct {
	ClientID     string
	ClientName   string
	RedirectURIs []string
}

// OAuthTokenRecord represents a persisted SHA-256-hashed OAuth access or refresh token.
type OAuthTokenRecord struct {
	TokenHash   string
	Kind        string // "access" | "refresh"
	ClientID    string
	UserID      string
	WorkspaceID string
	Resource    string
	Scopes      []string
	ExpiresAt   time.Time
}
