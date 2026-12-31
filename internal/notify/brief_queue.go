package notify

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// QueuedBrief holds a Ready Brief waiting for a pull_mcp_only web agent
// (e.g. ChatGPT Web or Muse AI Web) to call workspace_brief.
type QueuedBrief struct {
	BriefID       string `json:"brief_id"`
	WorkspaceID   string `json:"workspace_id"`
	TaskID        string `json:"task_id"`
	AgentID       string `json:"agent_id"`
	PromptStub    string `json:"prompt_stub"`
	BriefMarkdown string `json:"brief_markdown,omitempty"`
	CreatedAt     string `json:"created_at"`
	Acked         bool   `json:"acked"`
	AckedAt       string `json:"acked_at,omitempty"`
}

// APITwinFallback is an optional opt-in unattended runner used when a pull-only
// web agent has no human tab available overnight.
type APITwinFallback interface {
	Invoke(ctx context.Context, brief QueuedBrief) (handled bool, err error)
}

// BriefStore persists queued pull-only briefs across relay-cloud restarts.
type BriefStore interface {
	SaveBrief(ctx context.Context, b QueuedBrief) error
	ListPendingBriefs(ctx context.Context, agentID string) ([]QueuedBrief, error)
	AckBrief(ctx context.Context, briefID string) error
}

// BriefQueue stores pending Ready Briefs for pull-only MCP web clients.
type BriefQueue struct {
	mu        sync.RWMutex
	store     BriefStore
	briefs    map[string]QueuedBrief
	order     []string
	fallbacks map[string]APITwinFallback
}

// NewBriefQueue creates an in-memory BriefQueue.
func NewBriefQueue() *BriefQueue {
	return &BriefQueue{
		briefs:    make(map[string]QueuedBrief),
		fallbacks: make(map[string]APITwinFallback),
	}
}

// NewPersistentBriefQueue creates a BriefQueue backed by store so queued briefs survive restarts.
func NewPersistentBriefQueue(store BriefStore) *BriefQueue {
	return &BriefQueue{
		store:     store,
		briefs:    make(map[string]QueuedBrief),
		fallbacks: make(map[string]APITwinFallback),
	}
}

// SetFallback registers an optional API-twin fallback for agentID.
func (q *BriefQueue) SetFallback(agentID string, twin APITwinFallback) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.fallbacks[agentID] = twin
}

// Enqueue adds a Ready Brief and invokes the opt-in APITwinFallback if registered.
func (q *BriefQueue) Enqueue(ctx context.Context, workspaceID, taskID, agentID, briefMD string) (QueuedBrief, bool, error) {
	b := QueuedBrief{
		BriefID:       core.NewID("briefq"),
		WorkspaceID:   workspaceID,
		TaskID:        taskID,
		AgentID:       agentID,
		PromptStub:    fmt.Sprintf("Call workspace_brief for workspace %q task %q as agent %q.", workspaceID, taskID, agentID),
		BriefMarkdown: briefMD,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}

	if q.store != nil {
		if err := q.store.SaveBrief(ctx, b); err != nil {
			return b, false, err
		}
	} else {
		q.mu.Lock()
		q.briefs[b.BriefID] = b
		q.order = append(q.order, b.BriefID)
		q.mu.Unlock()
	}

	q.mu.RLock()
	twin := q.fallbacks[agentID]
	q.mu.RUnlock()

	if twin != nil {
		handled, err := twin.Invoke(ctx, b)
		if err != nil {
			return b, false, err
		}
		if handled {
			_ = q.Ack(b.BriefID)
			b.Acked = true
			return b, true, nil
		}
	}
	return b, false, nil
}

// ListPending returns unacknowledged briefs for agentID (or all agents when agentID == "").
func (q *BriefQueue) ListPending(agentID string) []QueuedBrief {
	if q.store != nil {
		items, err := q.store.ListPendingBriefs(context.Background(), agentID)
		if err == nil {
			return items
		}
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]QueuedBrief, 0)
	for _, id := range q.order {
		b := q.briefs[id]
		if b.Acked {
			continue
		}
		if agentID != "" && b.AgentID != agentID {
			continue
		}
		out = append(out, b)
	}
	return out
}

// Ack marks a queued brief as acknowledged.
func (q *BriefQueue) Ack(briefID string) error {
	if q.store != nil {
		return q.store.AckBrief(context.Background(), briefID)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	b, ok := q.briefs[briefID]
	if !ok {
		return fmt.Errorf("brief %q not found", briefID)
	}
	b.Acked = true
	b.AckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	q.briefs[briefID] = b
	return nil
}
