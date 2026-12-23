package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mikky00B/RelayMesh/internal/adapter"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/demo"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

// Handler exposes RelayMesh's Mission Control REST + SSE API under /api/v1/*.
type Handler struct {
	store   *sqlite.Store
	reg     *adapter.Registry
	cfg     Config
	secret  []byte
	limiter *loginLimiter
}

// New constructs a Mission Control API Handler with default local settings.
func New(store *sqlite.Store, reg *adapter.Registry) *Handler {
	return NewWithConfig(store, reg, Config{Mode: "local", DemoWorkspace: "demo"})
}

// NewWithConfig constructs a Mission Control API Handler with optional operator authentication.
func NewWithConfig(store *sqlite.Store, reg *adapter.Registry, cfg Config) *Handler {
	if cfg.Mode == "" {
		cfg.Mode = "local"
	}
	if cfg.DemoWorkspace == "" {
		cfg.DemoWorkspace = "demo"
	}
	return &Handler{
		store:   store,
		reg:     reg,
		cfg:     cfg,
		secret:  deriveSecret(cfg),
		limiter: newLoginLimiter(),
	}
}

// Mount attaches all /api/v1/* endpoints onto mux.
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/status", h.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/login", h.handleAuthLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", h.handleAuthLogout)
	mux.HandleFunc("GET /api/v1/workspaces", h.handleWorkspaces)
	mux.HandleFunc("POST /api/v1/demo/seed", h.handleSeedDemo)

	mux.HandleFunc("GET /api/v1/overview", h.handleOverview)
	mux.HandleFunc("GET /api/v1/events", h.handleEvents)
	mux.HandleFunc("GET /api/v1/artifacts/{artifact_id}/versions", h.handleArtifactVersions)
	mux.HandleFunc("GET /api/v1/taint", h.handleTaint)
	mux.HandleFunc("POST /api/v1/tasks", h.handleCreateTask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/fork", h.handleForkTask)
	mux.HandleFunc("POST /api/v1/gates/{gate_id}/resolve", h.handleResolveGate)
	mux.HandleFunc("GET /api/v1/stream", h.handleStream)
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	user, authed := h.requestUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled":   h.authEnabled(),
		"authenticated":  authed,
		"user":           user,
		"mode":           h.cfg.Mode,
		"demo_workspace": h.cfg.DemoWorkspace,
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !h.authEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": "local"})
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
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    h.signSession("operator", sessionTTL),
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": "operator"})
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
		if _, ok := h.requestUser(r); !ok {
			writeJSON(w, http.StatusOK, map[string]any{"workspaces": []string{h.cfg.DemoWorkspace}})
			return
		}
	}
	ws, err := h.store.ListWorkspaces(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": ws})
}

func (h *Handler) handleSeedDemo(w http.ResponseWriter, r *http.Request) {
	if !h.allowWrite(w, r) {
		return
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ws := req.WorkspaceID
	if ws == "" {
		ws = h.cfg.DemoWorkspace
	}
	res, err := demo.Seed(r.Context(), h.store, ws)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	if !h.allowRead(w, r) {
		return
	}
	ctx := r.Context()
	ws := wsParam(r)
	stats, _ := h.store.WorkspaceStats(ctx, ws)
	tasks, _ := h.store.ListTasks(ctx, ws)
	artifacts, _ := h.store.ListArtifacts(ctx, ws)
	leases, _ := h.store.ListActiveLeases(ctx, ws)
	openGates, _ := h.store.ListGates(ctx, ws, "open")
	resolvedGates, _ := h.store.ListGates(ctx, ws, "resolved")
	events, _ := h.store.ListEventsSince(ctx, ws, 0, 200)

	manifests := make([]adapter.Manifest, 0)
	if h.reg != nil {
		for _, a := range h.reg.All() {
			manifests = append(manifests, a.Manifest())
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"workspace_id":   ws,
		"stats":          stats,
		"tasks":          tasks,
		"artifacts":      artifacts,
		"leases":         leases,
		"open_gates":     openGates,
		"resolved_gates": resolvedGates,
		"adapters":       manifests,
		"events":         events,
	})
}

func (h *Handler) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !h.allowRead(w, r) {
		return
	}
	ws := wsParam(r)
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
	if !h.allowRead(w, r) {
		return
	}
	ws := wsParam(r)
	versions, err := h.store.ListArtifactVersions(r.Context(), ws, r.PathValue("artifact_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

func (h *Handler) handleTaint(w http.ResponseWriter, r *http.Request) {
	if !h.allowRead(w, r) {
		return
	}
	edges, err := h.store.ListTaintLineage(r.Context(), wsParam(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, edges)
}

func (h *Handler) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	if !h.allowWrite(w, r) {
		return
	}
	var req struct {
		WorkspaceID    string   `json:"workspace_id"`
		Title          string   `json:"title"`
		Goal           string   `json:"goal"`
		PreferredAgent string   `json:"preferred_agent"`
		DependsOn      []string `json:"depends_on"`
		MaxCostUSD     float64  `json:"max_cost_usd"`
		AuthorID       string   `json:"author_id"`
		TrustTier      string   `json:"trust_tier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Title == "" || req.Goal == "" {
		writeErr(w, http.StatusBadRequest, "title and goal are required")
		return
	}
	tier := core.TrustT1Sandboxed
	if req.TrustTier == string(core.TrustT0Untrusted) {
		tier = core.TrustT0Untrusted
	}
	author := req.AuthorID
	if author == "" {
		author = "human:ui"
	}
	env, taskID, err := h.store.CreateTask(r.Context(), sqlite.CreateTaskParams{
		WorkspaceID: req.WorkspaceID,
		Title:       req.Title,
		Contract: core.HandoffContract{
			Goal:           req.Goal,
			PreferredAgent: req.PreferredAgent,
			DependsOn:      req.DependsOn,
			Budget:         core.Budget{MaxCostUSD: req.MaxCostUSD},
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
	if !h.allowWrite(w, r) {
		return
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
	if req.Mode == "" {
		req.Mode = "debate"
	}
	ids, err := h.store.ForkTask(r.Context(), req.WorkspaceID, r.PathValue("task_id"), req.Mode, req.Agents, req.FromSeq, core.Actor{
		Kind: core.ActorHuman, ID: "human:ui", TrustTier: core.TrustT1Sandboxed,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"forked_task_ids": ids, "mode": req.Mode})
}

func (h *Handler) handleResolveGate(w http.ResponseWriter, r *http.Request) {
	if !h.allowWrite(w, r) {
		return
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
	if req.Decision == "" {
		req.Decision = "approve"
	}
	if req.ResolvedBy == "" {
		req.ResolvedBy = "human:ui"
	}
	if err := h.store.ResolveGate(r.Context(), req.WorkspaceID, r.PathValue("gate_id"), req.ResolvedBy, req.Decision, req.Note, ""); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gate_id": r.PathValue("gate_id"), "decision": req.Decision})
}

func (h *Handler) handleStream(w http.ResponseWriter, r *http.Request) {
	if !h.allowRead(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ws := wsParam(r)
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
