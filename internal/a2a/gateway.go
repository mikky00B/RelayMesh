package a2a

import (
	"context"
	"fmt"
	"iter"
	"net/http"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

// RelayExecutor bridges incoming Linux Foundation A2A tasks into RelayMesh as T0_UNTRUSTED tasks.
type RelayExecutor struct {
	store       *sqlite.Store
	workspaceID string
}

// Execute receives an A2A message, creates a T0_UNTRUSTED RelayMesh task, and emits an A2A response.
func (e *RelayExecutor) Execute(ctx context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		text := extractText(execCtx.Message)
		if text == "" {
			text = "A2A delegated task"
		}
		title := text
		if len(title) > 72 {
			title = title[:69] + "..."
		}

		_, taskID, err := e.store.CreateTask(ctx, sqlite.CreateTaskParams{
			WorkspaceID: e.workspaceID,
			Title:       title,
			Contract: core.HandoffContract{
				Goal: text,
			},
			Actor: core.Actor{
				Kind:      core.ActorAgent,
				ID:        "a2a:external",
				Adapter:   "@relaymesh/adapter-a2a",
				TrustTier: core.TrustT0Untrusted,
			},
		})
		if err != nil {
			yield(nil, fmt.Errorf("create RelayMesh task from A2A: %w", err))
			return
		}

		if execCtx.StoredTask == nil {
			if !yield(a2a.NewSubmittedTask(execCtx, execCtx.Message), nil) {
				return
			}
		}
		msg := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(fmt.Sprintf("RelayMesh accepted task %s in workspace %s (trust_tier=T0_UNTRUSTED)", taskID, e.workspaceID)))
		if !yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateCompleted, msg), nil) {
			return
		}
	}
}

// Cancel acknowledges an A2A task cancellation request.
func (e *RelayExecutor) Cancel(_ context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateCanceled, a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("Task cancellation recorded by RelayMesh"))), nil)
	}
}

// Gateway serves RelayMesh's A2A Agent Card and JSON-RPC endpoint.
type Gateway struct {
	card    *a2a.AgentCard
	handler http.Handler
}

// NewGateway builds an A2A Gateway rooted at baseURL (e.g. "http://127.0.0.1:4310").
func NewGateway(store *sqlite.Store, baseURL, workspaceID string) *Gateway {
	baseURL = strings.TrimRight(baseURL, "/")
	if workspaceID == "" {
		workspaceID = "default"
	}
	card := &a2a.AgentCard{
		Name:        "RelayMesh",
		Description: "Hybrid multi-agent coordination hub with event-sourced blackboard, isolated Git worktrees, and trust-tier taint enforcement.",
		Version:     "0.1.0",
		SupportedInterfaces: []*a2a.AgentInterface{
			a2a.NewAgentInterface(baseURL+"/a2a", a2a.TransportProtocolJSONRPC),
		},
		Capabilities: a2a.AgentCapabilities{
			Streaming: false,
		},
		DefaultInputModes:  []string{"text/plain", "application/json"},
		DefaultOutputModes: []string{"text/plain", "application/json"},
		Skills: []a2a.AgentSkill{
			{
				ID:          "delegate_task",
				Name:        "Delegate Task to RelayMesh Swarm",
				Description: "Submits a T0_UNTRUSTED task onto the workspace DAG for coordinated execution.",
				Tags:        []string{"multi-agent", "blackboard", "orchestration"},
			},
		},
	}

	reqHandler := a2asrv.NewHandler(&RelayExecutor{store: store, workspaceID: workspaceID})
	return &Gateway{
		card:    card,
		handler: a2asrv.NewJSONRPCHandler(reqHandler),
	}
}

// Mount wires both /.well-known/agent-card.json (v2 standard), /.well-known/agent.json (legacy alias),
// and the JSON-RPC /a2a endpoint onto mux.
func (g *Gateway) Mount(mux *http.ServeMux) {
	cardHandler := a2asrv.NewStaticAgentCardHandler(g.card)
	mux.Handle(a2asrv.WellKnownAgentCardPath, cardHandler)
	if a2asrv.WellKnownAgentCardPath != "/.well-known/agent.json" {
		mux.Handle("/.well-known/agent.json", cardHandler)
	}
	mux.Handle("/a2a", g.handler)
}

func extractText(m *a2a.Message) string {
	if m == nil {
		return ""
	}
	parts := make([]string, 0, len(m.Parts))
	for _, p := range m.Parts {
		if t := strings.TrimSpace(p.Text()); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}
