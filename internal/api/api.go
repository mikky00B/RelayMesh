package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/demo"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

// Handler exposes RelayMesh's Mission Control REST + SSE API under /api/v1/*.
type Handler struct {
	store       *sqlite.Store
	reg         *adapter.Registry
	cfg         Config
	secret      []byte
	limiter     *loginLimiter
	codeLimiter *codeLimiter
}

// WorkspaceItem represents a workspace entry returned to the Mission Control UI.
type WorkspaceItem struct {
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	ReadOnly    bool   `json:"readonly,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// New constructs a Mission Control API Handler with default local settings.
func New(store *sqlite.Store, reg *adapter.Registry) *Handler {
	return NewWithConfig(store, reg, Config{Mode: "local", DemoWorkspace: "demo"})
}

// NewWithConfig constructs a Mission Control API Handler with optional authentication and mailer.
func NewWithConfig(store *sqlite.Store, reg *adapter.Registry, cfg Config) *Handler {
	if cfg.Mode == "" {
		cfg.Mode = "local"
	}
	if cfg.DemoWorkspace == "" {
		cfg.DemoWorkspace = "demo"
	}
	return &Handler{
		store:       store,
		reg:         reg,
		cfg:         cfg,
		secret:      deriveSecret(cfg),
		limiter:     newLoginLimiter(),
		codeLimiter: newCodeLimiter(),
	}
}

// Mount attaches all /api/v1/* endpoints onto mux.
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/status", h.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/login", h.handleAuthLogin)
	mux.HandleFunc("POST /api/v1/auth/request-code", h.handleAuthRequestCode)
	mux.HandleFunc("POST /api/v1/auth/verify-code", h.handleAuthVerifyCode)
	mux.HandleFunc("POST /api/v1/auth/logout", h.handleAuthLogout)
	mux.HandleFunc("GET /api/v1/workspaces", h.handleWorkspaces)
	mux.HandleFunc("POST /api/v1/workspaces", h.handleCreateWorkspace)
	mux.HandleFunc("POST /api/v1/demo/seed", h.handleSeedDemo)

	mux.HandleFunc("GET /api/v1/agents", h.handleListAgents)
	mux.HandleFunc("POST /api/v1/agents", h.handleUpsertAgent)
	mux.HandleFunc("DELETE /api/v1/agents/{agent_id}", h.handleDeleteAgent)

	mux.HandleFunc("GET /api/v1/tokens", h.handleListTokens)
	mux.HandleFunc("POST /api/v1/tokens", h.handleCreateToken)
	mux.HandleFunc("DELETE /api/v1/tokens/{token_id}", h.handleDeleteToken)

	mux.HandleFunc("GET /api/v1/devices", h.handleListDevices)
	mux.HandleFunc("POST /api/v1/devices", h.handleRegisterDevice)
	mux.HandleFunc("DELETE /api/v1/devices/{device_id}", h.handleDeleteDevice)

	mux.HandleFunc("GET /api/v1/oauth/grants", h.handleListOAuthGrants)
	mux.HandleFunc("DELETE /api/v1/oauth/grants/{client_id}", h.handleRevokeOAuthGrant)

	mux.HandleFunc("GET /api/v1/overview", h.handleOverview)
	mux.HandleFunc("GET /api/v1/events", h.handleEvents)
	mux.HandleFunc("GET /api/v1/artifacts/{artifact_id}/versions", h.handleArtifactVersions)
	mux.HandleFunc("GET /api/v1/taint", h.handleTaint)
	mux.HandleFunc("POST /api/v1/tasks", h.handleCreateTask)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}/messages", h.handleTaskMessages)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/messages", h.handlePostTaskMessage)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/complete", h.handleCompleteTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/retry", h.handleRetryTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/reassign", h.handleReassignTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/cancel", h.handleCancelTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/nudge", h.handleNudgeTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/fork", h.handleForkTask)
	mux.HandleFunc("GET /api/v1/decisions", h.handleListDecisions)
	mux.HandleFunc("POST /api/v1/decisions", h.handlePinDecision)
	mux.HandleFunc("DELETE /api/v1/decisions/{decision_id}", h.handleUnpinDecision)
	mux.HandleFunc("GET /api/v1/digest", h.handleDigest)
	mux.HandleFunc("GET /api/v1/members", h.handleListMembers)
	mux.HandleFunc("POST /api/v1/members/invite", h.handleInviteMember)
	mux.HandleFunc("DELETE /api/v1/members/{target_id}", h.handleRemoveMember)
	mux.HandleFunc("GET /api/v1/audit", h.handleAuditLog)
	mux.HandleFunc("GET /api/v1/export", h.handleExportWorkspace)
	mux.HandleFunc("POST /api/v1/gates/{gate_id}/resolve", h.handleResolveGate)
	mux.HandleFunc("GET /api/v1/stream", h.handleStream)
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	p, authed := h.requestPrincipal(r)
	defaultWS := "default"
	if authed && p.Role == "member" && p.UserID != "" {
		if items, err := h.store.ListUserWorkspaces(r.Context(), p.UserID); err == nil && len(items) > 0 {
			defaultWS = items[0].WorkspaceID
		} else {
			defaultWS = ""
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled":          h.authEnabled(),
		"email_auth_enabled":    h.emailAuthEnabled(),
		"password_auth_enabled": h.passwordAuthEnabled(),
		"authenticated":         authed,
		"user":                  p.User,
		"user_id":               p.UserID,
		"email":                 p.Email,
		"role":                  p.Role,
		"default_workspace":     defaultWS,
		"mode":                  h.cfg.Mode,
		"demo_workspace":        h.cfg.DemoWorkspace,
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !h.authEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": "local", "role": "admin", "default_workspace": "default"})
		return
	}
	if !h.passwordAuthEnabled() {
		writeErr(w, http.StatusBadRequest, "password sign-in is disabled; use email sign-in")
		return
	}
	ip := clientIP(r)
	if h.limiter.isBlocked(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if !h.checkPassword(req.Password) {
		h.limiter.recordFailure(ip)
		writeErr(w, http.StatusUnauthorized, "invalid operator password")
		return
	}
	h.limiter.clear(ip)
	p := sessionPrincipal{UserID: "operator", User: "operator", Role: "admin"}
	h.setSessionCookie(w, r, p)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"user":              p.User,
		"user_id":           p.UserID,
		"role":              p.Role,
		"default_workspace": "default",
	})
}

func (h *Handler) handleAuthRequestCode(w http.ResponseWriter, r *http.Request) {
	if !h.emailAuthEnabled() {
		writeErr(w, http.StatusBadRequest, "email sign-in is not configured")
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	email, ok := normalizeAndValidateEmail(req.Email)
	if !ok {
		writeErr(w, http.StatusBadRequest, "please enter a valid email address")
		return
	}
	ip := clientIP(r)
	if !h.codeLimiter.allow(ip, email) {
		writeErr(w, http.StatusTooManyRequests, "too many sign-in code requests; please wait a few minutes")
		return
	}
	code, err := generateOTP()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to generate verification code")
		return
	}
	magicToken, err := generateMagicToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to generate magic link")
		return
	}
	if _, err := h.store.CreateAuthChallenge(r.Context(), email, hashToken(code), hashToken(magicToken), authChallengeTTL); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	magicURL := h.magicLinkBaseURL(r) + "/app?magic=" + url.QueryEscape(magicToken)
	if err := h.cfg.Mailer.SendAuthCode(r.Context(), email, code, magicURL, authChallengeTTL); err != nil {
		slog.Warn("failed to send auth code email", "email", email, "err", err)
		writeErr(w, http.StatusBadGateway, "failed to send sign-in email: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"email":              email,
		"expires_in_seconds": int(authChallengeTTL.Seconds()),
	})
}

func (h *Handler) handleAuthVerifyCode(w http.ResponseWriter, r *http.Request) {
	if !h.emailAuthEnabled() {
		writeErr(w, http.StatusBadRequest, "email sign-in is not configured")
		return
	}
	ip := clientIP(r)
	if h.limiter.isBlocked(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts; try again later")
		return
	}
	var req struct {
		Email      string `json:"email"`
		Code       string `json:"code"`
		MagicToken string `json:"magic_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	var verifiedEmail string
	if tok := strings.TrimSpace(req.MagicToken); tok != "" {
		email, ok, err := h.store.VerifyMagicChallenge(r.Context(), hashToken(tok))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !ok {
			h.limiter.recordFailure(ip)
			writeErr(w, http.StatusUnauthorized, "invalid or expired magic link")
			return
		}
		verifiedEmail = email
	} else {
		email, ok := normalizeAndValidateEmail(req.Email)
		code := strings.TrimSpace(req.Code)
		if !ok || len(code) != 6 {
			writeErr(w, http.StatusBadRequest, "valid email and 6-digit code are required")
			return
		}
		valid, err := h.store.VerifyOTPChallenge(r.Context(), email, hashToken(code), maxOTPAttempts)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !valid {
			h.limiter.recordFailure(ip)
			writeErr(w, http.StatusUnauthorized, "invalid or expired verification code")
			return
		}
		verifiedEmail = email
	}

	h.limiter.clear(ip)
	user, ws, err := h.store.UpsertUserAndEnsureWorkspace(r.Context(), verifiedEmail, h.cfg.AdminEmail)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	p := sessionPrincipal{
		UserID: user.UserID,
		User:   user.DisplayName,
		Email:  user.Email,
		Role:   user.Role,
	}
	h.setSessionCookie(w, r, p)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"user":              p.User,
		"user_id":           p.UserID,
		"email":             p.Email,
		"role":              p.Role,
		"default_workspace": ws.WorkspaceID,
	})
}

func (h *Handler) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		p, ok := h.requestPrincipal(r)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{
				"workspaces": []string{h.cfg.DemoWorkspace},
				"workspace_items": []WorkspaceItem{
					{WorkspaceID: h.cfg.DemoWorkspace, Name: "Live Demo", ReadOnly: true},
				},
			})
			return
		}
		if p.Role == "member" {
			records, err := h.store.ListUserWorkspaces(r.Context(), p.UserID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			ids := make([]string, 0, len(records))
			items := make([]WorkspaceItem, 0, len(records))
			for _, rec := range records {
				ids = append(ids, rec.WorkspaceID)
				items = append(items, WorkspaceItem{
					WorkspaceID: rec.WorkspaceID,
					Name:        rec.Name,
					Role:        rec.Role,
					ReadOnly:    rec.Role == "viewer",
					CreatedAt:   rec.CreatedAt,
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{"workspaces": ids, "workspace_items": items})
			return
		}
	}
	ws, err := h.store.ListWorkspaces(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]WorkspaceItem, 0, len(ws))
	for _, id := range ws {
		items = append(items, WorkspaceItem{WorkspaceID: id, Name: id})
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": ws, "workspace_items": items})
}

func (h *Handler) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	if !h.authEnabled() {
		writeErr(w, http.StatusBadRequest, "workspace creation requires authentication")
		return
	}
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	rec, err := h.store.CreateUserWorkspace(r.Context(), p.UserID, req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, WorkspaceItem{
		WorkspaceID: rec.WorkspaceID,
		Name:        rec.Name,
		CreatedAt:   rec.CreatedAt,
	})
}

func (h *Handler) handleSeedDemo(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ws := req.WorkspaceID
	if ws == "" {
		ws = h.cfg.DemoWorkspace
	}
	if _, ok := h.allowWriteWorkspace(w, r, ws); !ok {
		return
	}
	res, err := demo.Seed(r.Context(), h.store, ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	ctx := r.Context()
	stats, _ := h.store.WorkspaceStats(ctx, ws)
	tasks, _ := h.store.ListTasks(ctx, ws)
	artifacts, _ := h.store.ListArtifacts(ctx, ws)
	leases, _ := h.store.ListActiveLeases(ctx, ws)
	openGates, _ := h.store.ListGates(ctx, ws, "open")
	resolvedGates, _ := h.store.ListGates(ctx, ws, "resolved")
	events, _ := h.store.ListEventsSince(ctx, ws, 0, 200)
	wsAgents, _ := h.store.ListWorkspaceAgents(ctx, ws)
	decisions, _ := h.store.ListDecisions(ctx, ws)
	daemons := make([]DaemonPresenceInfo, 0)
	if h.cfg.LookupDaemons != nil {
		daemons = h.cfg.LookupDaemons(ws)
	}

	manifests := make([]adapter.Manifest, 0)
	if h.reg != nil {
		for _, a := range h.reg.All() {
			manifests = append(manifests, a.Manifest())
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id":     ws,
		"stats":            stats,
		"tasks":            tasks,
		"artifacts":        artifacts,
		"leases":           leases,
		"open_gates":       openGates,
		"resolved_gates":   resolvedGates,
		"adapters":         manifests,
		"workspace_agents": wsAgents,
		"decisions":        decisions,
		"daemons":          daemons,
		"events":           events,
	})
}

func (h *Handler) handleListAgents(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	agents, err := h.store.ListWorkspaceAgents(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	manifests := make([]adapter.Manifest, 0)
	if h.reg != nil {
		for _, a := range h.reg.All() {
			manifests = append(manifests, a.Manifest())
		}
	}
	probeResults := make([]adapter.ProbeResult, 0)
	if h.cfg.Mode == "local" && h.reg != nil {
		probeResults = h.reg.ProbeAll(r.Context())
	}
	baseURL := h.magicLinkBaseURL(r)
	wsURL := strings.Replace(strings.Replace(baseURL, "https://", "wss://", 1), "http://", "ws://", 1) + "/sync/ws"
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id":     ws,
		"agents":           agents,
		"built_in_drivers": manifests,
		"probe_results":    probeResults,
		"public_url":       baseURL,
		"mcp_url":          baseURL + "/mcp",
		"sync_ws_url":      wsURL,
	})
}

func (h *Handler) handleUpsertAgent(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID  string   `json:"workspace_id"`
		AgentID      string   `json:"agent_id"`
		DisplayName  string   `json:"display_name"`
		Driver       string   `json:"driver"`
		WakeMode     string   `json:"wake_mode"`
		TrustTier    string   `json:"trust_tier"`
		RolePrompt   string   `json:"role_prompt"`
		Capabilities []string `json:"capabilities"`
		Command      string   `json:"command"`
		WebhookURL   string   `json:"webhook_url"`
		IsManager    bool     `json:"is_manager"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	if _, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID); !ok {
		return
	}
	if req.WakeMode == "" && strings.TrimSpace(req.WebhookURL) != "" {
		req.WakeMode = string(adapter.WakePushWebhook)
	}
	if req.WakeMode == "" && h.reg != nil {
		if drv, ok := h.reg.Get(req.Driver); ok {
			req.WakeMode = string(drv.Manifest().WakeMode)
			if req.TrustTier == "" {
				req.TrustTier = string(drv.Manifest().DefaultTrustTier)
			}
		}
	}
	saved, err := h.store.UpsertWorkspaceAgent(r.Context(), sqlite.WorkspaceAgent{
		WorkspaceID:  req.WorkspaceID,
		AgentID:      req.AgentID,
		DisplayName:  req.DisplayName,
		Driver:       req.Driver,
		WakeMode:     req.WakeMode,
		TrustTier:    req.TrustTier,
		RolePrompt:   req.RolePrompt,
		Capabilities: req.Capabilities,
		Command:      req.Command,
		WebhookURL:   req.WebhookURL,
		IsManager:    req.IsManager,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (h *Handler) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowWriteWorkspace(w, r, ws); !ok {
		return
	}
	if err := h.store.DeleteWorkspaceAgent(r.Context(), ws, r.PathValue("agent_id")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleListTokens(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowWriteWorkspace(w, r, ws); !ok {
		return
	}
	tokens, err := h.store.ListWorkspaceTokens(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace_id": ws, "tokens": tokens})
}

func (h *Handler) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Name        string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	raw, err := generateMagicToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	fullToken := "rmtk_" + raw
	prefix := fullToken[:12] + "…"
	rec, err := h.store.CreateWorkspaceToken(r.Context(), req.WorkspaceID, p.UserID, req.Name, prefix, hashToken(fullToken))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.store.RecordAudit(r.Context(), req.WorkspaceID, p.UserID, p.Email, "token.created", rec.TokenID, rec.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"token": fullToken, "record": rec})
}

func (h *Handler) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	p, ok := h.allowWriteWorkspace(w, r, ws)
	if !ok {
		return
	}
	tokenID := r.PathValue("token_id")
	if err := h.store.DeleteWorkspaceToken(r.Context(), ws, tokenID); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	h.store.RecordAudit(r.Context(), ws, p.UserID, p.Email, "token.revoked", tokenID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleListDevices(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	devices, err := h.store.ListUserDevices(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (h *Handler) handleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req struct {
		DeviceKey string `json:"device_key"`
		DeviceID  string `json:"device_id"`
		PubkeyB64 string `json:"pubkey_b64"`
		Label     string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	pubkey := strings.TrimSpace(req.PubkeyB64)
	if raw := strings.TrimSpace(req.DeviceKey); raw != "" {
		parts := strings.SplitN(raw, "=", 2)
		if len(parts) != 2 {
			writeErr(w, http.StatusBadRequest, "device_key must be formatted as DeviceID=Base64PublicKey")
			return
		}
		deviceID = strings.TrimSpace(parts[0])
		pubkey = strings.TrimSpace(parts[1])
	}
	rec, err := h.store.UpsertUserDevice(r.Context(), p.UserID, deviceID, pubkey, req.Label)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (h *Handler) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err := h.store.DeleteUserDevice(r.Context(), p.UserID, r.PathValue("device_id")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleEvents(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	events, err := h.store.ListEventsSince(r.Context(), ws, afterSeq, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (h *Handler) handleArtifactVersions(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	versions, err := h.store.ListArtifactVersions(r.Context(), ws, r.PathValue("artifact_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

func (h *Handler) handleTaint(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	edges, err := h.store.ListTaintLineage(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, edges)
}

func (h *Handler) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID          string   `json:"workspace_id"`
		Title                string   `json:"title"`
		Goal                 string   `json:"goal"`
		PreferredAgent       string   `json:"preferred_agent"`
		RequiredCapabilities []string `json:"required_capabilities"`
		Lane                 string   `json:"lane"`
		DependsOn            []string `json:"depends_on"`
		MaxCostUSD           float64  `json:"max_cost_usd"`
		AuthorID             string   `json:"author_id"`
		TrustTier            string   `json:"trust_tier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if req.Title == "" || req.Goal == "" {
		writeErr(w, http.StatusBadRequest, "title and goal are required")
		return
	}
	if err := h.store.ValidateSeatExists(r.Context(), req.WorkspaceID, req.PreferredAgent); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tier := core.TrustT1Sandboxed
	if req.TrustTier == string(core.TrustT0Untrusted) {
		tier = core.TrustT0Untrusted
	}
	author := req.AuthorID
	if author == "" {
		if p.Email != "" {
			author = p.Email
		} else {
			author = "human:ui"
		}
	}
	env, taskID, err := h.store.CreateTask(r.Context(), sqlite.CreateTaskParams{
		WorkspaceID: req.WorkspaceID,
		Title:       req.Title,
		Contract: core.HandoffContract{
			Goal:                 req.Goal,
			PreferredAgent:       req.PreferredAgent,
			RequiredCapabilities: req.RequiredCapabilities,
			Lane:                 strings.TrimSpace(req.Lane),
			DependsOn:            req.DependsOn,
			Budget:               core.Budget{MaxCostUSD: req.MaxCostUSD},
		},
		Actor: core.Actor{Kind: core.ActorHuman, ID: author, TrustTier: tier},
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task_id": taskID, "seq": env.Seq, "tainted": env.Taint.Tainted})
}

func (h *Handler) handleForkTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string   `json:"workspace_id"`
		Mode        string   `json:"mode"` // debate | replay
		Agents      []string `json:"agents"`
		FromSeq     int64    `json:"from_seq"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if req.Mode == "" {
		req.Mode = "debate"
	}
	author := "human:ui"
	if p.Email != "" {
		author = p.Email
	}
	ids, err := h.store.ForkTask(r.Context(), req.WorkspaceID, r.PathValue("task_id"), req.Mode, req.Agents, req.FromSeq, core.Actor{
		Kind: core.ActorHuman, ID: author, TrustTier: core.TrustT1Sandboxed,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"forked_task_ids": ids, "mode": req.Mode})
}

func (h *Handler) handleTaskMessages(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	msgs, err := h.store.ListTaskMessages(r.Context(), ws, taskID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id": ws,
		"task_id":      taskID,
		"messages":     msgs,
	})
}

func (h *Handler) handlePostTaskMessage(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID   string `json:"workspace_id"`
		Body          string `json:"body"`
		Lane          string `json:"lane"`
		AuthorID      string `json:"author_id"`
		PinDecision   bool   `json:"pin_decision"`
		DecisionScope string `json:"decision_scope"`
		Rationale     string `json:"rationale"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	body := strings.TrimSpace(req.Body)
	if taskID == "" || body == "" {
		writeErr(w, http.StatusBadRequest, "task_id and body are required")
		return
	}
	if _, err := h.store.GetTask(r.Context(), req.WorkspaceID, taskID); err != nil {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("task %q not found", taskID))
		return
	}
	author := strings.TrimSpace(req.AuthorID)
	if author == "" {
		if p.Email != "" {
			author = p.Email
		} else {
			author = "human:ui"
		}
	}
	scope := strings.TrimSpace(req.DecisionScope)
	if scope == "" {
		scope = "task"
	}
	msgID, err := h.store.PostThread(r.Context(), sqlite.ThreadPostParams{
		WorkspaceID:   req.WorkspaceID,
		ThreadID:      "thread_" + taskID,
		TaskID:        taskID,
		AuthorID:      author,
		TrustTier:     core.TrustT1Sandboxed,
		Body:          body,
		Lane:          strings.TrimSpace(req.Lane),
		PinDecision:   req.PinDecision,
		DecisionScope: scope,
		Rationale:     strings.TrimSpace(req.Rationale),
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "message_id": msgID})
}

func (h *Handler) handleListDecisions(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	decisions, err := h.store.ListDecisions(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id": ws,
		"decisions":    decisions,
	})
}

func (h *Handler) handlePinDecision(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID  string `json:"workspace_id"`
		Scope        string `json:"scope"`
		Statement    string `json:"statement"`
		Rationale    string `json:"rationale"`
		SupersedesID string `json:"supersedes_id"`
		ActorID      string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	actor := strings.TrimSpace(req.ActorID)
	if actor == "" {
		if p.Email != "" {
			actor = p.Email
		} else {
			actor = "human:ui"
		}
	}
	dec, err := h.store.PinDecision(r.Context(), req.WorkspaceID, req.Scope, req.Statement, req.Rationale, req.SupersedesID, actor)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, dec)
}

func (h *Handler) handleUnpinDecision(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	ws := wsParam(r)
	p, ok := h.allowWriteWorkspace(w, r, ws)
	if !ok {
		return
	}
	decisionID := strings.TrimSpace(r.PathValue("decision_id"))
	if decisionID == "" {
		writeErr(w, http.StatusBadRequest, "decision_id is required")
		return
	}
	actor := "human:ui"
	if p.Email != "" {
		actor = p.Email
	}
	if err := h.store.UnpinDecision(r.Context(), ws, decisionID, actor); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleDigest(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	digest, err := h.store.BuildDigest(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, digest)
}

func (h *Handler) handleListMembers(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	members, invites, err := h.store.ListWorkspaceMembers(r.Context(), ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id": ws,
		"members":      members,
		"invites":      invites,
	})
}

func (h *Handler) handleInviteMember(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Email       string `json:"email"`
		Role        string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowManageWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	actor := p.Email
	if actor == "" {
		actor = p.UserID
	}
	inv, member, err := h.store.InviteWorkspaceMember(r.Context(), req.WorkspaceID, req.Email, req.Role, actor)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.store.RecordAudit(r.Context(), req.WorkspaceID, p.UserID, p.Email, "member.invited", inv.Email, "role="+inv.Role)
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":     true,
		"invite": inv,
		"member": member,
	})
}

func (h *Handler) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	p, ok := h.allowManageWorkspace(w, r, ws)
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("target_id"))
	if targetID == "" {
		writeErr(w, http.StatusBadRequest, "target_id is required")
		return
	}
	if err := h.store.RemoveWorkspaceMemberOrInvite(r.Context(), ws, targetID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.store.RecordAudit(r.Context(), ws, p.UserID, p.Email, "member.removed", targetID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	entries, err := h.store.ListAuditLog(r.Context(), ws, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id": ws,
		"entries":      entries,
	})
}

func (h *Handler) handleCompleteTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Summary     string `json:"summary"`
		ActorID     string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	existing, err := h.store.GetTask(r.Context(), req.WorkspaceID, taskID)
	if err != nil {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("task %q not found", taskID))
		return
	}
	if existing.State == core.TaskStateCompleted || existing.State == core.TaskStateCancelled {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("task %q is already %s", taskID, existing.State))
		return
	}
	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		if p.Email != "" {
			actorID = p.Email
		} else {
			actorID = "human:ui"
		}
	}
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		summary = "Completed from Mission Control"
	}
	env, unblocked, err := h.store.CompleteTaskWithResult(r.Context(), req.WorkspaceID, taskID, actorID, summary, nil, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"event_id":           env.EventID,
		"seq":                env.Seq,
		"unblocked_task_ids": unblocked,
	})
}

func (h *Handler) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Reason      string `json:"reason"`
		ActorID     string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	if _, err := h.store.GetTask(r.Context(), req.WorkspaceID, taskID); err != nil {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("task %q not found", taskID))
		return
	}
	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		if p.Email != "" {
			actorID = p.Email
		} else {
			actorID = "human:ui"
		}
	}
	env, err := h.store.RequeueTask(r.Context(), req.WorkspaceID, taskID, actorID, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"event_id": env.EventID,
		"seq":      env.Seq,
	})
}

func (h *Handler) handleReassignTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		AgentID     string `json:"agent_id"`
		Reason      string `json:"reason"`
		ActorID     string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		if p.Email != "" {
			actorID = p.Email
		} else {
			actorID = "human:ui"
		}
	}
	env, err := h.store.ReassignTask(r.Context(), req.WorkspaceID, taskID, req.AgentID, actorID, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.cfg.OnNudge != nil {
		h.cfg.OnNudge(req.WorkspaceID, taskID)
	}
	h.store.RecordAudit(r.Context(), req.WorkspaceID, p.UserID, p.Email, "task.reassigned", taskID, "agent="+strings.ToLower(strings.TrimSpace(req.AgentID)))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"event_id": env.EventID,
		"seq":      env.Seq,
		"agent_id": strings.ToLower(strings.TrimSpace(req.AgentID)),
	})
}

func (h *Handler) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Reason      string `json:"reason"`
		ActorID     string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		if p.Email != "" {
			actorID = p.Email
		} else {
			actorID = "human:ui"
		}
	}
	env, err := h.store.CancelTask(r.Context(), req.WorkspaceID, taskID, actorID, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.cfg.OnNudge != nil {
		h.cfg.OnNudge(req.WorkspaceID, taskID)
	}
	h.store.RecordAudit(r.Context(), req.WorkspaceID, p.UserID, p.Email, "task.cancelled", taskID, req.Reason)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"event_id": env.EventID,
		"seq":      env.Seq,
	})
}

func (h *Handler) handleNudgeTask(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Reason      string `json:"reason"`
		ActorID     string `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task_id"))
	if taskID == "" {
		writeErr(w, http.StatusBadRequest, "task_id is required")
		return
	}
	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		if p.Email != "" {
			actorID = p.Email
		} else {
			actorID = "human:ui"
		}
	}
	env, err := h.store.NudgeTask(r.Context(), req.WorkspaceID, taskID, actorID, req.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.cfg.OnNudge != nil {
		h.cfg.OnNudge(req.WorkspaceID, taskID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"event_id": env.EventID,
		"seq":      env.Seq,
	})
}

func (h *Handler) handleListOAuthGrants(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	grants, err := h.store.ListUserOAuthGrants(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func (h *Handler) handleRevokeOAuthGrant(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requestPrincipal(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return
	}
	clientID := strings.TrimSpace(r.PathValue("client_id"))
	if clientID == "" {
		writeErr(w, http.StatusBadRequest, "client_id is required")
		return
	}
	if err := h.store.RevokeUserOAuthGrant(r.Context(), p.UserID, clientID); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleResolveGate(w http.ResponseWriter, r *http.Request) {
	if h.authEnabled() {
		if _, ok := h.requestPrincipal(r); !ok {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Decision    string `json:"decision"`
		ResolvedBy  string `json:"resolved_by"`
		Note        string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.WorkspaceID == "" {
		req.WorkspaceID = "default"
	}
	p, ok := h.allowWriteWorkspace(w, r, req.WorkspaceID)
	if !ok {
		return
	}
	if req.Decision == "" {
		req.Decision = "approve"
	}
	if req.ResolvedBy == "" {
		if p.Email != "" {
			req.ResolvedBy = p.Email
		} else {
			req.ResolvedBy = "human:ui"
		}
	}
	if err := h.store.ResolveGate(r.Context(), req.WorkspaceID, r.PathValue("gate_id"), req.ResolvedBy, req.Decision, req.Note, ""); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.store.RecordAudit(r.Context(), req.WorkspaceID, p.UserID, p.Email, "gate.resolved", r.PathValue("gate_id"), req.Decision)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gate_id": r.PathValue("gate_id"), "decision": req.Decision})
}

func (h *Handler) handleStream(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	_, _ = fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			events, err := h.store.ListEventsSince(r.Context(), ws, afterSeq, 50)
			if err != nil {
				continue
			}
			for _, ev := range events {
				raw, err := json.Marshal(ev)
				if err != nil {
					continue
				}
				_, _ = fmt.Fprintf(w, "id: %d\nevent: relaymesh\ndata: %s\n\n", ev.Seq, raw)
				afterSeq = ev.Seq
			}
			if len(events) > 0 {
				flusher.Flush()
			}
		}
	}
}

func (h *Handler) handleExportWorkspace(w http.ResponseWriter, r *http.Request) {
	ws := wsParam(r)
	if _, ok := h.allowReadWorkspace(w, r, ws); !ok {
		return
	}
	ctx := r.Context()
	agents, _ := h.store.ListWorkspaceAgents(ctx, ws)
	decisions, _ := h.store.ListDecisions(ctx, ws)
	tasks, _ := h.store.ListTasks(ctx, ws)
	artifacts, _ := h.store.ListArtifacts(ctx, ws)
	events, _ := h.store.ListEventsSince(ctx, ws, 0, 5000)

	safeWS := sanitizeFilenameSegment(ws)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="relaymesh-%s.json"`, safeWS))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{
		"workspace_id": ws,
		"exported_at":  time.Now().UTC().Format(time.RFC3339),
		"agents":       agents,
		"decisions":    decisions,
		"tasks":        tasks,
		"artifacts":    artifacts,
		"events":       events,
	})
}

func sanitizeFilenameSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "workspace"
	}
	return b.String()
}

func wsParam(r *http.Request) string {
	if ws := r.URL.Query().Get("workspace"); ws != "" {
		return ws
	}
	return "default"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
