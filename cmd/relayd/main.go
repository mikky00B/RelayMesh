package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mikky00B/RelayMesh/internal/a2a"
	"github.com/mikky00B/RelayMesh/internal/adapters"
	"github.com/mikky00B/RelayMesh/internal/api"
	"github.com/mikky00B/RelayMesh/internal/demo"
	"github.com/mikky00B/RelayMesh/internal/mcpserver"
	"github.com/mikky00B/RelayMesh/internal/scaffold"
	"github.com/mikky00B/RelayMesh/internal/security"
	"github.com/mikky00B/RelayMesh/internal/service"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	"github.com/mikky00B/RelayMesh/internal/supervisor"
	syncpkg "github.com/mikky00B/RelayMesh/internal/sync"
	"github.com/mikky00B/RelayMesh/internal/webui"
)

func main() {
	// Always log to stderr so stdio MCP stdout remains clean JSON-RPC.
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	home, _ := os.UserHomeDir()
	defaultDB := filepath.Join(home, ".relaymesh", "relayd.db")
	host, _ := os.Hostname()
	if host == "" {
		host = "relayd-local"
	}

	var dbPath string
	var nodeID string

	root := &cobra.Command{
		Use:   "relayd",
		Short: "RelayMesh local daemon — event-sourced blackboard & MCP server",
	}
	root.PersistentFlags().StringVar(&dbPath, "db", defaultDB, "Path to SQLite WAL database file")
	root.PersistentFlags().StringVar(&nodeID, "node-id", host, "Local node identifier for HLC clocks")

	root.AddCommand(&cobra.Command{
		Use:   "mcp",
		Short: "Run the RelayMesh MCP server over stdio",
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			srv := mcpserver.New(store)
			slog.Info("relayd mcp starting (stdio)", "db", dbPath, "node_id", nodeID)
			return srv.Run(cmd.Context(), &mcp.StdioTransport{})
		},
	})

	var addr string
	var supervise bool
	var seedDemo bool
	var uiPassword string
	var repoRoot string
	var serveWorkspace string
	var serveWorkspaces string
	var cloudURL string
	var deviceKeyPath string
	var syncE2EKeyB64 string
	var runTimeout time.Duration
	var worktreeRetention time.Duration
	defaultKeyPath := filepath.Join(home, ".relaymesh", "device_key.json")
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Streamable HTTP MCP server, optional wake-up supervisor, outbound cloud sync, and /healthz endpoint",
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			autoDiscover := cloudURL != "" && (strings.EqualFold(strings.TrimSpace(serveWorkspaces), "auto") || (!cmd.Flags().Changed("workspace") && !cmd.Flags().Changed("workspaces")))
			workspaces := parseWorkspaceList(serveWorkspace, serveWorkspaces)
			if autoDiscover && strings.EqualFold(strings.TrimSpace(serveWorkspaces), "auto") {
				workspaces = []string{parseWorkspaceList(serveWorkspace, "")[0]}
			}
			primaryWorkspace := workspaces[0]

			mcpSrv := mcpserver.New(store)
			mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
				return mcpSrv
			}, &mcp.StreamableHTTPOptions{Stateless: true})

			if uiPassword == "" {
				uiPassword = os.Getenv("RELAYD_UI_PASSWORD")
			}
			if seedDemo {
				if res, err := demo.Seed(cmd.Context(), store, "demo"); err != nil {
					slog.Warn("failed to seed demo workspace", "err", err)
				} else {
					slog.Info("demo workspace ready", "workspace", res.WorkspaceID, "already_seeded", res.AlreadySeeded, "events", res.EventCount)
				}
			}

			taskTokenSecret := make([]byte, 32)
			if _, err := rand.Read(taskTokenSecret); err != nil {
				return fmt.Errorf("generate task token secret: %w", err)
			}

			var supMu sync.RWMutex
			sups := make(map[string]*supervisor.Supervisor, len(workspaces))

			var wsMu sync.RWMutex
			activeWS := make(map[string]bool, len(workspaces))
			for _, ws := range workspaces {
				activeWS[ws] = true
			}
			listActiveWS := func() []string {
				wsMu.RLock()
				defer wsMu.RUnlock()
				out := make([]string, 0, len(activeWS))
				for ws := range activeWS {
					out = append(out, ws)
				}
				return out
			}

			reg := adapters.DefaultRegistry()
			mux := http.NewServeMux()
			mux.Handle("/mcp", optionalTaskTokenMiddleware(taskTokenSecret, mcpHandler))
			api.NewWithConfig(store, reg, api.Config{
				AuthPassword:  uiPassword,
				Mode:          "local",
				DemoWorkspace: "demo",
				OnNudge: func(wsID, taskID string) {
					supMu.RLock()
					sup := sups[wsID]
					supMu.RUnlock()
					if sup != nil {
						sup.MarkDone(taskID)
					}
				},
				LookupDaemons: func(wsID string) []api.DaemonPresenceInfo {
					if !supervise {
						return nil
					}
					wsMu.RLock()
					ok := activeWS[wsID]
					wsMu.RUnlock()
					if !ok {
						return nil
					}
					return []api.DaemonPresenceInfo{{
						DeviceID:   nodeID,
						Workspaces: listActiveWS(),
						LastSeenAt: time.Now().UTC().Format(time.RFC3339),
						Online:     true,
					}}
				},
			}).Mount(mux)
			a2a.NewGateway(store, "http://"+addr, primaryWorkspace).Mount(mux)
			mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := store.WorkspaceStats(r.Context(), primaryWorkspace); err != nil {
					w.WriteHeader(http.StatusServiceUnavailable)
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "service": "relayd"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":         true,
					"service":    "relayd",
					"workspaces": workspaces,
				})
			})
			mux.Handle("/", webui.Handler())

			httpSrv := &http.Server{
				Addr:              addr,
				Handler:           mux,
				ReadHeaderTimeout: 10 * time.Second,
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			startedSup := make(map[string]bool)
			startSupervisor := func(wsID string) {
				if !supervise {
					return
				}
				supMu.Lock()
				if startedSup[wsID] {
					supMu.Unlock()
					return
				}
				startedSup[wsID] = true
				sup := supervisor.New(store, reg, supervisor.Config{
					WorkspaceID:       wsID,
					RepoRoot:          repoRoot,
					MCPURL:            "http://" + addr + "/mcp",
					RunTimeout:        runTimeout,
					WorktreeRetention: worktreeRetention,
					TaskTokenSecret:   taskTokenSecret,
				})
				sups[wsID] = sup
				supMu.Unlock()
				go func() {
					_ = sup.Run(ctx)
				}()
			}

			if cloudURL == "" {
				for _, ws := range workspaces {
					startSupervisor(ws)
				}
			}

			if cloudURL != "" {
				_, priv, err := syncpkg.LoadOrCreateDeviceKey(deviceKeyPath)
				if err != nil {
					return err
				}
				e2eKey, err := syncpkg.ParseE2EKey(syncE2EKeyB64)
				if err != nil {
					return err
				}
				startedSync := make(map[string]bool)
				startSync := func(wsID string) {
					wsMu.Lock()
					if startedSync[wsID] {
						wsMu.Unlock()
						return
					}
					startedSync[wsID] = true
					activeWS[wsID] = true
					wsMu.Unlock()
					syncClient := syncpkg.NewClient(store, syncpkg.ClientConfig{
						CloudWSURL:  cloudURL,
						PeerID:      "cloud",
						WorkspaceID: wsID,
						DeviceID:    nodeID,
						PrivateKey:  priv,
						E2EKey:      e2eKey,
					})
					go func() {
						slog.Info("outbound cloud sync started",
							"cloud_url", cloudURL,
							"workspace", wsID,
							"device_id", nodeID,
							"e2e", len(e2eKey) == 32,
						)
						_ = syncClient.Run(ctx)
					}()
				}

				hbClient := syncpkg.NewClient(store, syncpkg.ClientConfig{
					CloudWSURL: cloudURL,
					PeerID:     "cloud",
					DeviceID:   nodeID,
					PrivateKey: priv,
					E2EKey:     e2eKey,
				})
				if autoDiscover {
					if discovered, dErr := hbClient.DiscoverWorkspaces(ctx); dErr != nil {
						slog.Warn("workspace auto-discovery failed; using fallback", "err", dErr, "fallback", workspaces)
					} else if len(discovered) > 0 {
						workspaces = discovered
						wsMu.Lock()
						activeWS = make(map[string]bool, len(discovered))
						for _, ws := range discovered {
							activeWS[ws] = true
						}
						wsMu.Unlock()
						slog.Info("auto-discovered paired workspaces", "workspaces", discovered)
					}
				}
				for _, ws := range workspaces {
					startSupervisor(ws)
					startSync(ws)
				}
				go func() {
					hbTicker := time.NewTicker(25 * time.Second)
					defer hbTicker.Stop()
					_ = hbClient.SendHeartbeat(ctx, listActiveWS())
					discoverTick := 0
					for {
						select {
						case <-ctx.Done():
							return
						case <-hbTicker.C:
							discoverTick++
							if autoDiscover && discoverTick%2 == 0 {
								if discovered, dErr := hbClient.DiscoverWorkspaces(ctx); dErr == nil {
									for _, ws := range discovered {
										startSupervisor(ws)
										startSync(ws)
									}
								}
							}
							_ = hbClient.SendHeartbeat(ctx, listActiveWS())
						}
					}
				}()
			}

			errCh := make(chan error, 1)
			go func() {
				slog.Info("relayd serve listening",
					"addr", addr,
					"db", dbPath,
					"workspaces", workspaces,
					"supervise", supervise,
					"cloud_sync", cloudURL != "",
				)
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
				slog.Info("relayd serve shutting down")
				return httpSrv.Shutdown(shutdownCtx)
			}
		},
	}
	serveCmd.Flags().StringVar(&addr, "addr", "127.0.0.1:4310", "Listen address for HTTP MCP server")
	serveCmd.Flags().BoolVar(&supervise, "supervise", false, "Enable background wake-up supervisor and TTL lease reaper")
	serveCmd.Flags().BoolVar(&seedDemo, "seed-demo", false, "Idempotently seed the 'demo' workspace on startup")
	serveCmd.Flags().StringVar(&uiPassword, "ui-password", "", "Optional operator password for Mission Control UI (or RELAYD_UI_PASSWORD env)")
	serveCmd.Flags().StringVar(&repoRoot, "repo", "", "Git repository root for isolated worktree sandboxes")
	serveCmd.Flags().StringVar(&serveWorkspace, "workspace", "default", "Workspace ID for supervisor/sync")
	serveCmd.Flags().StringVar(&serveWorkspaces, "workspaces", "", "Comma-separated list of workspace IDs for multi-workspace supervisor/sync (overrides --workspace when set)")
	serveCmd.Flags().StringVar(&cloudURL, "cloud-url", "", "Outbound relay-cloud WebSocket URL (e.g. wss://hub.example.com/sync/ws)")
	serveCmd.Flags().StringVar(&deviceKeyPath, "device-key", defaultKeyPath, "Path to Ed25519 device keypair JSON")
	serveCmd.Flags().StringVar(&syncE2EKeyB64, "sync-e2e-key", "", "Optional base64 32-byte AES-256-GCM key for E2E encrypted payloads")
	serveCmd.Flags().DurationVar(&runTimeout, "run-timeout", 30*time.Minute, "Max duration for an acked autonomous agent run before wakeup.failed (reason=timeout)")
	serveCmd.Flags().DurationVar(&worktreeRetention, "worktree-retention", supervisor.DefaultWorktreeRetention, "Retention duration before inactive git worktrees are auto-pruned (0 disables auto-pruning)")
	root.AddCommand(serveCmd)

	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "Manage outbound relay-cloud synchronization",
	}
	var keygenPath string
	keygenCmd := &cobra.Command{
		Use:   "keygen",
		Short: "Load or generate an Ed25519 device keypair for relay-cloud registration",
		RunE: func(_ *cobra.Command, _ []string) error {
			pub, _, err := syncpkg.LoadOrCreateDeviceKey(keygenPath)
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "%s=%s\n", nodeID, base64.StdEncoding.EncodeToString(pub))
			return nil
		},
	}
	keygenCmd.Flags().StringVar(&keygenPath, "device-key", defaultKeyPath, "Path to Ed25519 device keypair JSON")
	syncCmd.AddCommand(keygenCmd)
	root.AddCommand(syncCmd)

	adapterCmd := &cobra.Command{
		Use:   "adapter",
		Short: "Inspect and probe registered agent adapters",
	}
	adapterCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List registered adapter manifests",
		RunE: func(_ *cobra.Command, _ []string) error {
			reg := adapters.DefaultRegistry()
			all := reg.All()
			manifests := make([]any, 0, len(all))
			for _, a := range all {
				manifests = append(manifests, a.Manifest())
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(manifests)
		},
	})
	adapterCmd.AddCommand(&cobra.Command{
		Use:   "probe",
		Short: "Probe local availability for all registered adapters",
		RunE: func(cmd *cobra.Command, _ []string) error {
			reg := adapters.DefaultRegistry()
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(reg.ProbeAll(cmd.Context()))
		},
	})
	var initLang, initOut string
	adapterInitCmd := &cobra.Command{
		Use:   "init <name>",
		Short: "Scaffold a new external stdio JSON-RPC 2.0 adapter (ts|py|go)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			outDir := initOut
			if outDir == "" {
				outDir = name
			}
			files, err := scaffold.GenerateAdapter(outDir, name, initLang)
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "Created %s adapter %q in %s:\n", initLang, name, outDir)
			for _, f := range files {
				fmt.Fprintf(os.Stdout, "  - %s\n", f)
			}
			switch initLang {
			case "ts", "typescript", "js", "node":
				fmt.Fprintf(os.Stdout, "Verify with:\n  relay-conformance --cmd node --args %s\n", filepath.Join(outDir, "adapter.mjs"))
			case "py", "python":
				fmt.Fprintf(os.Stdout, "Verify with:\n  relay-conformance --cmd python --args %s\n", filepath.Join(outDir, "adapter.py"))
			case "go", "golang":
				fmt.Fprintf(os.Stdout, "Verify with:\n  cd %s && go build -o adapter . && relay-conformance --cmd ./adapter\n", outDir)
			}
			return nil
		},
	}
	adapterInitCmd.Flags().StringVar(&initLang, "lang", "ts", "Adapter language (ts|py|go)")
	adapterInitCmd.Flags().StringVar(&initOut, "out", "", "Output directory (defaults to <name>)")
	adapterCmd.AddCommand(adapterInitCmd)
	root.AddCommand(adapterCmd)

	gateCmd := &cobra.Command{
		Use:   "gate",
		Short: "Inspect and resolve human-on-the-loop gates",
	}
	var gateWS, gateStatus string
	gateListCmd := &cobra.Command{
		Use:   "list",
		Short: "List human gates",
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			gates, err := store.ListGates(cmd.Context(), gateWS, gateStatus)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(gates)
		},
	}
	gateListCmd.Flags().StringVar(&gateWS, "workspace", "default", "Workspace ID")
	gateListCmd.Flags().StringVar(&gateStatus, "status", "open", "Gate status filter (open|resolved|'')")
	gateCmd.AddCommand(gateListCmd)

	var resWS, decision, resolvedBy, note string
	gateResolveCmd := &cobra.Command{
		Use:   "resolve <gate_id>",
		Short: "Resolve an open human gate (approve|reject|edit_and_resume|abort)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			if err := store.ResolveGate(cmd.Context(), resWS, args[0], resolvedBy, decision, note, ""); err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "Resolved gate %s (%s)\n", args[0], decision)
			return nil
		},
	}
	gateResolveCmd.Flags().StringVar(&resWS, "workspace", "default", "Workspace ID")
	gateResolveCmd.Flags().StringVar(&decision, "decision", "approve", "approve | reject | edit_and_resume | abort")
	gateResolveCmd.Flags().StringVar(&resolvedBy, "by", "human", "Resolver identity")
	gateResolveCmd.Flags().StringVar(&note, "note", "", "Optional override instructions or rationale")
	gateCmd.AddCommand(gateResolveCmd)
	root.AddCommand(gateCmd)

	var workspace string
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Print blackboard statistics for a workspace",
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			stats, err := store.WorkspaceStats(cmd.Context(), workspace)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(stats)
		},
	}
	statusCmd.Flags().StringVar(&workspace, "workspace", "default", "Workspace ID")
	root.AddCommand(statusCmd)

	var svcOS, svcRepo, svcCloudURL, svcWorkspaces, svcAddr string
	var svcRunTimeout, svcWorktreeRetention time.Duration
	svcCmd := &cobra.Command{
		Use:   "service",
		Short: "Render or install relayd as a background OS service (systemd, launchd, Windows Task Scheduler)",
	}
	bindServiceFlags := func(c *cobra.Command) {
		c.Flags().StringVar(&svcOS, "os", runtime.GOOS, "Target OS (linux|darwin|windows)")
		c.Flags().StringVar(&svcRepo, "repo", "", "Git repository root for isolated worktree sandboxes")
		c.Flags().StringVar(&svcCloudURL, "cloud-url", "", "Outbound relay-cloud WebSocket URL")
		c.Flags().StringVar(&svcWorkspaces, "workspaces", "auto", "Workspace IDs or 'auto'")
		c.Flags().StringVar(&svcAddr, "addr", "127.0.0.1:4310", "Local HTTP/MCP listen address")
		c.Flags().DurationVar(&svcRunTimeout, "run-timeout", 30*time.Minute, "Max duration for an acked autonomous agent run")
		c.Flags().DurationVar(&svcWorktreeRetention, "worktree-retention", supervisor.DefaultWorktreeRetention, "Retention duration before inactive git worktrees are auto-pruned")
	}
	buildServiceConfig := func() service.Config {
		repo := svcRepo
		if repo != "" {
			if abs, err := filepath.Abs(repo); err == nil {
				repo = abs
			}
		}
		return service.Config{
			RepoRoot:          repo,
			CloudURL:          svcCloudURL,
			Workspaces:        svcWorkspaces,
			Addr:              svcAddr,
			RunTimeout:        svcRunTimeout,
			WorktreeRetention: svcWorktreeRetention,
			Supervise:         true,
		}
	}
	svcRenderCmd := &cobra.Command{
		Use:   "render",
		Short: "Print the generated OS service definition and install commands",
		RunE: func(_ *cobra.Command, _ []string) error {
			spec, err := service.Render(svcOS, buildServiceConfig())
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "# Target OS: %s\n# Service file: %s\n\n%s\n", spec.OS, spec.FilePath, spec.Content)
			fmt.Fprintln(os.Stdout, "# Install commands:")
			for _, cmdLine := range spec.InstallCommands {
				fmt.Fprintf(os.Stdout, "  %s\n", cmdLine)
			}
			if spec.Notes != "" {
				fmt.Fprintf(os.Stdout, "\n# Note: %s\n", spec.Notes)
			}
			return nil
		},
	}
	bindServiceFlags(svcRenderCmd)
	svcInstallCmd := &cobra.Command{
		Use:   "install",
		Short: "Write and enable the relayd background service for the current user",
		RunE: func(_ *cobra.Command, _ []string) error {
			spec, err := service.Install(svcOS, buildServiceConfig())
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "Installed %s service (%s)\nFile: %s\n", spec.OS, spec.ServiceName, spec.FilePath)
			if spec.Notes != "" {
				fmt.Fprintf(os.Stdout, "Note: %s\n", spec.Notes)
			}
			return nil
		},
	}
	bindServiceFlags(svcInstallCmd)
	svcCmd.AddCommand(svcRenderCmd, svcInstallCmd)
	root.AddCommand(svcCmd)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func optionalTaskTokenMiddleware(secret []byte, next http.Handler) http.Handler {
	verifier := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		claims, err := security.VerifyTaskToken(secret, token)
		if err != nil {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{
			Scopes:     []string{"mcp:tools"},
			Expiration: time.Unix(claims.ExpiresAt, 0),
			UserID:     claims.AgentID,
			Extra: map[string]any{
				"workspace_id": claims.WorkspaceID,
				"task_id":      claims.TaskID,
				"agent_id":     claims.AgentID,
			},
		}, nil
	}
	protected := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{
		Scopes: []string{"mcp:tools"},
	})(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(authHdr, "Bearer "+security.TaskTokenPrefix) {
			protected.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func parseWorkspaceList(single, multi string) []string {
	if strings.TrimSpace(multi) != "" {
		seen := make(map[string]bool)
		out := make([]string, 0)
		for _, part := range strings.Split(multi, ",") {
			ws := strings.TrimSpace(part)
			if ws == "" || seen[ws] {
				continue
			}
			seen[ws] = true
			out = append(out, ws)
		}
		if len(out) > 0 {
			return out
		}
	}
	single = strings.TrimSpace(single)
	if single != "" {
		return []string{single}
	}
	return []string{"default"}
}
