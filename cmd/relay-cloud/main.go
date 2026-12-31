package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mikky00B/RelayMesh/internal/a2a"
	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/api"
	"github.com/mikky00B/RelayMesh/internal/cloudmcp"
	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/demo"
	"github.com/mikky00B/RelayMesh/internal/mail"
	"github.com/mikky00B/RelayMesh/internal/mcpserver"
	"github.com/mikky00B/RelayMesh/internal/notify"
	"github.com/mikky00B/RelayMesh/internal/store/postgres"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	syncpkg "github.com/mikky00B/RelayMesh/internal/sync"
	"github.com/mikky00B/RelayMesh/internal/webui"
)

type cloudStore interface {
	syncpkg.SyncStore
	ListGates(ctx context.Context, workspaceID, status string) ([]core.GateSummary, error)
	ResolveGate(ctx context.Context, workspaceID, gateID, resolvedBy, decision, note, idem string) error
	WorkspaceStats(ctx context.Context, workspaceID string) (sqlite.WorkspaceStats, error)
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	root := &cobra.Command{
		Use:   "relay-cloud",
		Short: "RelayMesh Cloud Hub — OAuth 2.1 remote MCP, WebSocket HLC sync relay, brief queue & notifier",
	}

	var addr, publicURL, dbPath, databaseURL, apiKey, uiPassword, authSecret, devicePubkeysRaw string
	var resendAPIKey, emailFrom, adminEmail string
	var allowDevSync, seedDemo bool

	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the relay-cloud HTTP/WebSocket server",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			if databaseURL == "" {
				databaseURL = os.Getenv("DATABASE_URL")
			}
			if apiKey == "" {
				apiKey = os.Getenv("RELAYCLOUD_API_KEY")
			}
			if uiPassword == "" {
				uiPassword = os.Getenv("RELAYCLOUD_UI_PASSWORD")
			}
			if uiPassword == "" {
				uiPassword = apiKey
			}
			if authSecret == "" {
				authSecret = os.Getenv("RELAYCLOUD_AUTH_SECRET")
			}
			if resendAPIKey == "" {
				resendAPIKey = os.Getenv("RESEND_API_KEY")
			}
			if emailFrom == "" {
				emailFrom = os.Getenv("RELAYCLOUD_EMAIL_FROM")
			}
			if emailFrom == "" {
				emailFrom = "RelayMesh <auth@relaymesh.local>"
			}
			if adminEmail == "" {
				adminEmail = os.Getenv("RELAYCLOUD_ADMIN_EMAIL")
			}
			var secretSource string
			switch {
			case authSecret != "":
				secretSource = authSecret
			case uiPassword != "":
				secretSource = uiPassword
			case apiKey != "":
				secretSource = apiKey
			default:
				secretSource = resendAPIKey
			}
			var mailer mail.Mailer
			if resendAPIKey != "" {
				mailer = mail.NewResendMailer(resendAPIKey, emailFrom)
				slog.Info("relay-cloud email auth enabled via Resend", "from", emailFrom)
			}
			if !seedDemo {
				if v := os.Getenv("RELAYCLOUD_SEED_DEMO"); v == "true" || v == "1" {
					seedDemo = true
				}
			}
			if devicePubkeysRaw == "" {
				devicePubkeysRaw = os.Getenv("RELAYCLOUD_DEVICE_PUBKEYS")
			}

			var store cloudStore
			var pgStore *postgres.Store
			var uiStore *sqlite.Store
			if databaseURL != "" {
				openedPG, err := postgres.Open(ctx, databaseURL, "relay-cloud")
				if err != nil {
					return err
				}
				defer openedPG.Close()
				pgStore = openedPG
				store = pgStore
				slog.Info("relay-cloud using PostgreSQL store")

				// Postgres-backed cloud mode serves MCP tools & Mission Control UI via a synced SQLite projection mirror.
				mirror, err := sqlite.Open(dbPath, "relay-cloud-mcp")
				if err != nil {
					return err
				}
				defer mirror.Close()
				uiStore = mirror
			} else {
				sqStore, err := sqlite.Open(dbPath, "relay-cloud")
				if err != nil {
					return err
				}
				defer sqStore.Close()
				store = sqStore
				uiStore = sqStore
				slog.Info("relay-cloud using SQLite dev fallback store", "db", dbPath)
			}

			var authSecretBytes []byte
			if secretSource != "" {
				authSecretBytes = []byte(secretSource)
			}
			var hub *syncpkg.Hub
			apiHandler := api.NewWithConfig(uiStore, adapters.DefaultRegistry(), api.Config{
				AuthPassword:  uiPassword,
				AuthSecret:    authSecretBytes,
				Mode:          "cloud",
				DemoWorkspace: "demo",
				PublicURL:     publicURL,
				AdminEmail:    adminEmail,
				Mailer:        mailer,
				LookupDaemons: func(workspaceID string) []api.DaemonPresenceInfo {
					if hub == nil {
						return nil
					}
					list := hub.OnlineDaemons(workspaceID)
					out := make([]api.DaemonPresenceInfo, 0, len(list))
					for _, d := range list {
						out = append(out, api.DaemonPresenceInfo{
							DeviceID:   d.DeviceID,
							Workspaces: d.Workspaces,
							LastSeenAt: d.LastSeenAt.UTC().Format(time.RFC3339),
							Online:     d.Online,
						})
					}
					return out
				},
			})

			mcpSrv := mcpserver.NewWithOptions(uiStore, mcpserver.Options{
				PublicURL:           publicURL,
				WorkspaceAuthorizer: buildCloudWorkspaceAuthorizer(uiStore, apiHandler.AuthEnabled(), publicURL),
			})
			mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
				return mcpSrv
			}, &mcp.StreamableHTTPOptions{Stateless: true})

			if seedDemo && uiStore != nil {
				res, err := demo.Seed(ctx, uiStore, "demo")
				if err != nil {
					slog.Warn("failed to seed demo workspace", "err", err)
				} else {
					slog.Info("demo workspace ready", "workspace", res.WorkspaceID, "already_seeded", res.AlreadySeeded, "events", res.EventCount)
				}
			}

			if pgStore != nil && uiStore != nil {
				pulled, pushed, recErr := reconcileStores(ctx, pgStore, pgStore.ListWorkspaces, uiStore)
				if recErr != nil {
					slog.Error("cloud dual-store startup reconciliation error",
						"pulled_from_postgres", pulled,
						"pushed_to_postgres", pushed,
						"err", recErr,
					)
				} else {
					slog.Info("cloud dual-store startup reconciliation complete",
						"pulled_from_postgres", pulled,
						"pushed_to_postgres", pushed,
					)
				}

				// Mirror Cloud Web UI, MCP, and A2A writes up to Postgres synchronously with bounded retries
				// so local relayd daemons pull them within seconds and graceful restarts never drop writes.
				uiStore.SetAfterAppendHook(func(_ context.Context, env core.EventEnvelope) {
					if err := mirrorEventWithRetry(context.Background(), pgStore, env, 3, 50*time.Millisecond); err != nil {
						slog.Error("mirror event to postgres failed after retries",
							"workspace", env.WorkspaceID,
							"event_id", env.EventID,
							"type", env.Type,
							"err", err,
						)
					}
				})
			}

			notifier := buildNotifierFromEnv()
			briefs := notify.NewPersistentBriefQueue(uiStore)
			deviceKeys := parseDevicePubKeys(devicePubkeysRaw)

			hub = syncpkg.NewHub(store, syncpkg.HubConfig{
				AllowUnverified: allowDevSync,
				ListDeviceWorkspaces: func(lCtx context.Context, deviceID string) ([]string, error) {
					if uiStore == nil {
						return nil, nil
					}
					return uiStore.ListDeviceWorkspaces(lCtx, deviceID)
				},
				LookupDeviceKey: func(deviceID string) (ed25519.PublicKey, bool) {
					if k, ok := deviceKeys[deviceID]; ok {
						return k, true
					}
					if uiStore != nil {
						lookupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
						defer cancel()
						return uiStore.LookupDevicePublicKey(lookupCtx, deviceID)
					}
					return nil, false
				},
				OnEvent: func(evCtx context.Context, env core.EventEnvelope) {
					if databaseURL != "" && uiStore != nil {
						mirrorEnv := env
						mirrorEnv.Seq = 0
						if _, err := uiStore.AppendMirror(evCtx, mirrorEnv); err != nil {
							slog.Error("mirror hub event to sqlite failed", "workspace", env.WorkspaceID, "event_id", env.EventID, "err", err)
						}
					}
					switch env.Type {
					case core.EventGateTriggered:
						var p core.GateTriggeredPayload
						if json.Unmarshal(env.Payload, &p) == nil {
							actionURL := strings.TrimRight(publicURL, "/") + "/app"
							_ = notifier.Notify(evCtx, notify.Alert{
								Kind:        core.EventGateTriggered,
								WorkspaceID: env.WorkspaceID,
								TaskID:      p.TaskID,
								GateID:      p.GateID,
								Reason:      p.Reason,
								Severity:    p.Severity,
								Summary:     p.ContextSummary,
								ActionURL:   strings.TrimRight(publicURL, "/") + "/v1/gates",
							})
							if mailer != nil && uiStore != nil {
								toEmail, _ := uiStore.WorkspaceOwnerEmail(evCtx, env.WorkspaceID)
								if toEmail == "" {
									toEmail = adminEmail
								}
								if toEmail != "" {
									alert := mail.GateAlert{
										WorkspaceID: env.WorkspaceID,
										TaskID:      p.TaskID,
										GateID:      p.GateID,
										Reason:      p.Reason,
										Severity:    p.Severity,
										Summary:     p.ContextSummary,
										ActionURL:   actionURL,
									}
									go func() {
										mailCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
										defer cancel()
										if err := mailer.SendGateAlert(mailCtx, toEmail, alert); err != nil {
											slog.Warn("failed to send gate alert email", "workspace", alert.WorkspaceID, "err", err)
										}
									}()
								}
							}
						}
					case core.EventWakeupFallbackToHuman:
						var p core.WakeupFallbackPayload
						if json.Unmarshal(env.Payload, &p) == nil {
							qb, _, _ := briefs.Enqueue(evCtx, env.WorkspaceID, p.TaskID, p.AgentID, "")
							_ = notifier.Notify(evCtx, notify.Alert{
								Kind:        core.EventWakeupFallbackToHuman,
								WorkspaceID: env.WorkspaceID,
								TaskID:      p.TaskID,
								AgentID:     p.AgentID,
								Reason:      p.Reason,
								Severity:    "info",
								Summary:     fmt.Sprintf("Pull-only brief queued for %s", p.AgentID),
								PromptStub:  qb.PromptStub,
								ActionURL:   strings.TrimRight(publicURL, "/") + "/app?workspace=" + env.WorkspaceID,
							})
						}
					default:
						if env.WorkspaceID != "demo" {
							dispatchActivityNotifications(evCtx, uiStore, notifier, mailer, adminEmail, publicURL, env)
						}
					}
				},
			})

			mux := http.NewServeMux()
			var sessionResolver func(r *http.Request) (string, []core.Workspace, bool)
			if apiHandler.AuthEnabled() {
				sessionResolver = apiHandler.ResolveSessionWorkspaces
			}
			oauth := cloudmcp.NewOAuthServer(cloudmcp.OAuthConfig{
				IssuerURL:          publicURL,
				ResourceURL:        strings.TrimRight(publicURL, "/") + "/mcp",
				ResourceName:       "RelayMesh Cloud MCP",
				Scopes:             []string{"mcp:tools"},
				Store:              uiStore,
				ResolveSessionUser: sessionResolver,
				LoginRedirectURL:   "/app",
				ExtraVerifier: func(vCtx context.Context, token string) (*auth.TokenInfo, error) {
					if uiStore == nil || !strings.HasPrefix(token, "rmtk_") {
						return nil, auth.ErrInvalidToken
					}
					sum := sha256.Sum256([]byte(token))
					rec, ok, err := uiStore.VerifyWorkspaceToken(vCtx, hex.EncodeToString(sum[:]))
					if err != nil || !ok {
						return nil, auth.ErrInvalidToken
					}
					return &auth.TokenInfo{
						Scopes:     []string{"mcp:tools"},
						Expiration: time.Now().Add(time.Hour),
						UserID:     rec.OwnerUserID,
						Extra:      map[string]any{"workspace_id": rec.WorkspaceID},
					}, nil
				},
			})
			oauth.Mount(mux, mcpHandler)
			mux.Handle("/sync/ws", hub)
			apiHandler.Mount(mux)
			a2a.NewGateway(uiStore, publicURL, "default").Mount(mux)
			mux.Handle("/", webui.Handler())

			// Health probe (public: returns liveness only, never workspace stats)
			mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := store.WorkspaceStats(r.Context(), "default"); err != nil {
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "service": "relay-cloud"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "relay-cloud"})
			})

			// Pull-only Brief Queue endpoints
			mux.HandleFunc("GET /v1/briefs/{agent_id}", requireAPIKey(apiKey, func(w http.ResponseWriter, r *http.Request) {
				agentID := r.PathValue("agent_id")
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(briefs.ListPending(agentID))
			}))
			mux.HandleFunc("POST /v1/briefs/{brief_id}/ack", requireAPIKey(apiKey, func(w http.ResponseWriter, r *http.Request) {
				if err := briefs.Ack(r.PathValue("brief_id")); err != nil {
					http.Error(w, err.Error(), http.StatusNotFound)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}))

			// Human Gate inspection & mobile resolution endpoints
			mux.HandleFunc("GET /v1/gates", requireAPIKey(apiKey, func(w http.ResponseWriter, r *http.Request) {
				ws := r.URL.Query().Get("workspace")
				status := r.URL.Query().Get("status")
				if status == "" {
					status = "open"
				}
				gates, err := store.ListGates(r.Context(), ws, status)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(gates)
			}))
			mux.HandleFunc("POST /v1/gates/{gate_id}/resolve", requireAPIKey(apiKey, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					WorkspaceID string `json:"workspace_id"`
					Decision    string `json:"decision"`
					ResolvedBy  string `json:"resolved_by"`
					Note        string `json:"note"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					http.Error(w, "invalid JSON body", http.StatusBadRequest)
					return
				}
				if req.Decision == "" {
					req.Decision = "approve"
				}
				if req.ResolvedBy == "" {
					req.ResolvedBy = "human"
				}
				if err := store.ResolveGate(r.Context(), req.WorkspaceID, r.PathValue("gate_id"), req.ResolvedBy, req.Decision, req.Note, ""); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "gate_id": r.PathValue("gate_id"), "decision": req.Decision})
			}))

			httpSrv := &http.Server{
				Addr:              addr,
				Handler:           mux,
				ReadHeaderTimeout: 10 * time.Second,
			}

			errCh := make(chan error, 1)
			go func() {
				slog.Info("relay-cloud listening", "addr", addr, "public_url", publicURL, "devices", len(deviceKeys), "dev_sync", allowDevSync)
				if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
					errCh <- err
				}
			}()

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return httpSrv.Shutdown(shutdownCtx)
			}
		},
	}

	serveCmd.Flags().StringVar(&addr, "addr", ":8080", "Listen address")
	serveCmd.Flags().StringVar(&publicURL, "public-url", "http://127.0.0.1:8080", "Public base URL for OAuth 2.1 metadata")
	serveCmd.Flags().StringVar(&dbPath, "db", "./relay-cloud.db", "SQLite path (dev fallback & MCP mirror)")
	serveCmd.Flags().StringVar(&databaseURL, "database-url", "", "PostgreSQL connection URL (or DATABASE_URL env)")
	serveCmd.Flags().StringVar(&apiKey, "api-key", "", "Bearer API key for /v1/* endpoints (or RELAYCLOUD_API_KEY env)")
	serveCmd.Flags().StringVar(&uiPassword, "ui-password", "", "Operator password for Mission Control UI (or RELAYCLOUD_UI_PASSWORD env; defaults to api-key)")
	serveCmd.Flags().StringVar(&authSecret, "auth-secret", "", "HMAC secret for session cookies (or RELAYCLOUD_AUTH_SECRET env)")
	serveCmd.Flags().StringVar(&resendAPIKey, "resend-api-key", "", "Resend API key for passwordless email sign-in and gate alerts (or RESEND_API_KEY env)")
	serveCmd.Flags().StringVar(&emailFrom, "email-from", "", "From header for outgoing emails (or RELAYCLOUD_EMAIL_FROM env)")
	serveCmd.Flags().StringVar(&adminEmail, "admin-email", "", "Email address granted admin role on sign-in (or RELAYCLOUD_ADMIN_EMAIL env)")
	serveCmd.Flags().BoolVar(&seedDemo, "seed-demo", false, "Idempotently seed the public read-only 'demo' workspace on startup (or RELAYCLOUD_SEED_DEMO=true)")
	serveCmd.Flags().StringVar(&devicePubkeysRaw, "device-pubkeys", "", "Comma-separated deviceID=base64Ed25519PubKey entries")
	serveCmd.Flags().BoolVar(&allowDevSync, "allow-dev-sync", false, "Allow unverified /sync/ws connections (local dev only)")
	root.AddCommand(serveCmd)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func dispatchActivityNotifications(
	ctx context.Context,
	uiStore *sqlite.Store,
	notifier notify.Notifier,
	mailer mail.Mailer,
	adminEmail, publicURL string,
	env core.EventEnvelope,
) {
	actionURL := strings.TrimRight(publicURL, "/") + "/app?workspace=" + env.WorkspaceID
	sendEmail := func(alert mail.ActivityAlert) {
		if mailer == nil || uiStore == nil {
			return
		}
		toEmail, _ := uiStore.WorkspaceOwnerEmail(ctx, env.WorkspaceID)
		if toEmail == "" {
			toEmail = adminEmail
		}
		if toEmail == "" {
			return
		}
		go func() {
			mailCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := mailer.SendActivityAlert(mailCtx, toEmail, alert); err != nil {
				slog.Warn("failed to send activity alert email", "kind", alert.Kind, "workspace", alert.WorkspaceID, "err", err)
			}
		}()
	}
	sendWebhook := func(alert notify.Alert) {
		if notifier == nil {
			return
		}
		go func() {
			nCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = notifier.Notify(nCtx, alert)
		}()
	}

	switch env.Type {
	case core.EventTaskCreated:
		var p core.TaskCreatedPayload
		if json.Unmarshal(env.Payload, &p) != nil || p.Contract.PreferredAgent == "" || uiStore == nil {
			return
		}
		seat, ok, err := uiStore.GetWorkspaceAgent(ctx, env.WorkspaceID, p.Contract.PreferredAgent)
		if err != nil || !ok || seat.WakeMode != "pull_mcp_only" {
			return
		}
		summary := fmt.Sprintf("Task %q assigned to pull-only seat %s (checks when opened).", p.Title, seat.AgentID)
		sendWebhook(notify.Alert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: seat.AgentID,
			Severity: "info", Summary: summary, ActionURL: actionURL,
		})
		sendEmail(mail.ActivityAlert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: seat.AgentID,
			Title: "New task for pull-only seat", Summary: summary, ActionURL: actionURL,
		})
	case core.EventTaskAssigned:
		var p core.TaskAssignedPayload
		if json.Unmarshal(env.Payload, &p) != nil || p.AgentID == "" || uiStore == nil {
			return
		}
		seat, ok, err := uiStore.GetWorkspaceAgent(ctx, env.WorkspaceID, p.AgentID)
		if err != nil || !ok || seat.WakeMode != "pull_mcp_only" {
			return
		}
		summary := fmt.Sprintf("Task %s assigned to pull-only seat %s.", p.TaskID, seat.AgentID)
		sendWebhook(notify.Alert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: seat.AgentID,
			Severity: "info", Summary: summary, ActionURL: actionURL,
		})
		sendEmail(mail.ActivityAlert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: seat.AgentID,
			Title: "Task assigned to pull-only seat", Summary: summary, ActionURL: actionURL,
		})
	case core.EventMessagePosted:
		if env.Actor.Kind != core.ActorAgent {
			return
		}
		var p core.MessagePostedPayload
		if json.Unmarshal(env.Payload, &p) != nil {
			return
		}
		summary := p.Body
		if len(summary) > 180 {
			summary = summary[:177] + "..."
		}
		sendWebhook(notify.Alert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: env.Actor.ID,
			Severity: "info", Summary: fmt.Sprintf("Reply from %s: %s", env.Actor.ID, summary), ActionURL: actionURL,
		})
	case core.EventTaskCompleted:
		var p core.TaskCompletedPayload
		if json.Unmarshal(env.Payload, &p) != nil {
			return
		}
		summary := fmt.Sprintf("Task %s completed by %s: %s", p.TaskID, env.Actor.ID, p.Summary)
		sendWebhook(notify.Alert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: env.Actor.ID,
			Severity: "info", Summary: summary, ActionURL: actionURL,
		})
		sendEmail(mail.ActivityAlert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: env.Actor.ID,
			Title: "Task completed", Summary: summary, ActionURL: actionURL,
		})
	case core.EventTaskFailed:
		var p core.TaskFailedPayload
		if json.Unmarshal(env.Payload, &p) != nil || p.Retryable {
			return
		}
		summary := fmt.Sprintf("Task %s failed (%s): %s", p.TaskID, p.ErrorCode, p.Message)
		sendWebhook(notify.Alert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: p.AgentID,
			Severity: "warning", Summary: summary, ActionURL: actionURL,
		})
		sendEmail(mail.ActivityAlert{
			Kind: env.Type, WorkspaceID: env.WorkspaceID, TaskID: p.TaskID, AgentID: p.AgentID,
			Title: "Task failed", Summary: summary, ActionURL: actionURL,
		})
	}
}

func buildCloudWorkspaceAuthorizer(uiStore *sqlite.Store, authEnabled bool, publicURL string) mcpserver.WorkspaceAuthorizer {
	reconnect := "re-approve or create a token in Agents & Connect"
	if u := strings.TrimRight(strings.TrimSpace(publicURL), "/"); u != "" {
		reconnect = fmt.Sprintf("re-approve or create a token at %s/app", u)
	}
	return func(ctx context.Context, ti *auth.TokenInfo, workspaceID string) (string, error) {
		if ti == nil || uiStore == nil {
			return workspaceID, nil
		}
		var boundWS string
		if ti.Extra != nil {
			if v, ok := ti.Extra["workspace_id"].(string); ok {
				boundWS = strings.TrimSpace(v)
			}
		}
		ws := strings.TrimSpace(workspaceID)
		if boundWS != "" {
			var allowed []string
			for _, part := range strings.Split(boundWS, ",") {
				if p := strings.TrimSpace(part); p != "" {
					allowed = append(allowed, p)
				}
			}
			if len(allowed) == 1 {
				if ws == "" {
					ws = allowed[0]
				} else if ws != allowed[0] {
					return "", fmt.Errorf("permission denied: token is scoped to workspace %q, but request asked for %q — %s", allowed[0], ws, reconnect)
				}
			} else if len(allowed) > 1 {
				if ws == "" {
					return "", fmt.Errorf("workspace_id is required; this token can access: %s", strings.Join(allowed, ", "))
				}
				ok := false
				for _, a := range allowed {
					if a == ws {
						ok = true
						break
					}
				}
				if !ok {
					return "", fmt.Errorf("permission denied: token is scoped to workspaces [%s], but request asked for %q — %s", strings.Join(allowed, ", "), ws, reconnect)
				}
			}
		}
		if !authEnabled {
			if ws == "" {
				return "default", nil
			}
			return ws, nil
		}
		userID := strings.TrimSpace(ti.UserID)
		if userID == "" {
			return "", fmt.Errorf("permission denied: token is missing user identity — %s", reconnect)
		}
		if ws == "" {
			defWS, err := uiStore.UserDefaultWorkspace(ctx, userID)
			if err != nil {
				return "", fmt.Errorf("permission denied: %w — %s", err, reconnect)
			}
			ws = defWS
		}
		ok, err := uiStore.UserCanAccessWorkspace(ctx, userID, ws)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("permission denied: workspace %q is not accessible to your account — %s", ws, reconnect)
		}
		return ws, nil
	}
}

func requireAPIKey(apiKey string, next http.HandlerFunc) http.HandlerFunc {
	if apiKey == "" {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		authHdr := r.Header.Get("Authorization")
		if authHdr != "Bearer "+apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func parseDevicePubKeys(raw string) map[string]ed25519.PublicKey {
	out := make(map[string]ed25519.PublicKey)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
		if err == nil && len(b) == ed25519.PublicKeySize {
			out[strings.TrimSpace(parts[0])] = ed25519.PublicKey(b)
		}
	}
	return out
}

func buildNotifierFromEnv() notify.Notifier {
	var channels []notify.Notifier
	if u := os.Getenv("RELAYCLOUD_SLACK_WEBHOOK"); u != "" {
		channels = append(channels, &notify.WebhookNotifier{Kind: notify.ChannelSlack, URL: u})
	}
	if u := os.Getenv("RELAYCLOUD_DISCORD_WEBHOOK"); u != "" {
		channels = append(channels, &notify.WebhookNotifier{Kind: notify.ChannelDiscord, URL: u})
	}
	if tok, chat := os.Getenv("RELAYCLOUD_TELEGRAM_BOT_TOKEN"), os.Getenv("RELAYCLOUD_TELEGRAM_CHAT_ID"); tok != "" && chat != "" {
		channels = append(channels, &notify.WebhookNotifier{
			Kind:           notify.ChannelTelegram,
			URL:            fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", tok),
			TelegramChatID: chat,
		})
	}
	if u := os.Getenv("RELAYCLOUD_WEBHOOK_URL"); u != "" {
		channels = append(channels, &notify.WebhookNotifier{
			Kind:       notify.ChannelWebhook,
			URL:        u,
			HMACSecret: os.Getenv("RELAYCLOUD_WEBHOOK_SECRET"),
		})
	}
	return notify.MultiNotifier{Channels: channels}
}
