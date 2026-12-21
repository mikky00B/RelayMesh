package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mikky00B/RelayMesh/internal/mcpserver"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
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
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the Streamable HTTP MCP server and /healthz endpoint",
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := sqlite.Open(dbPath, nodeID)
			if err != nil {
				return err
			}
			defer store.Close()

			mcpSrv := mcpserver.New(store)
			mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
				return mcpSrv
			}, &mcp.StreamableHTTPOptions{Stateless: true})

			mux := http.NewServeMux()
			mux.Handle("/mcp", mcpHandler)
			mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
				ws := r.URL.Query().Get("workspace")
				stats, err := store.WorkspaceStats(r.Context(), ws)
				w.Header().Set("Content-Type", "application/json")
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "server": mcpserver.ServerName, "version": mcpserver.ServerVersion, "stats": stats})
			})

			httpSrv := &http.Server{
				Addr:              addr,
				Handler:           mux,
				ReadHeaderTimeout: 10 * time.Second,
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			errCh := make(chan error, 1)
			go func() {
				slog.Info("relayd serve listening", "addr", addr, "db", dbPath)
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
	root.AddCommand(serveCmd)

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

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
