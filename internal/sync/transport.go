package sync

import (
	"context"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// DaemonPresence tracks a connected relayd daemon and the workspaces it serves.
type DaemonPresence struct {
	DeviceID   string    `json:"device_id"`
	Workspaces []string  `json:"workspaces"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Online     bool      `json:"online"`
}

// SyncStore is implemented by both sqlite.Store and postgres.Store.
type SyncStore interface {
	Append(ctx context.Context, env core.EventEnvelope) (core.EventEnvelope, error)
	ListEventsSince(ctx context.Context, workspaceID string, afterSeq int64, limit int) ([]core.EventEnvelope, error)
	GetSyncCursor(ctx context.Context, peerID, workspaceID string) (pushedSeq, pulledSeq int64, err error)
	SetSyncCursor(ctx context.Context, peerID, workspaceID string, pushedSeq, pulledSeq int64) error
}

// SyncTransport abstracts the hybrid daemon-to-cloud transport so WebSocket HLC sync
// can later be swapped for embedded NATS JetStream Leaf Nodes without changing core logic.
type SyncTransport interface {
	SyncOnce(ctx context.Context) (pushed, pulled int, err error)
	Run(ctx context.Context) error
}

// Frame is the JSON wire envelope sent over the outbound WebSocket sync connection.
type Frame struct {
	Type        string               `json:"type"` // push | ack | pull | events | ping | discover | workspaces | heartbeat | error
	WorkspaceID string               `json:"workspace_id,omitempty"`
	Workspaces  []string             `json:"workspaces,omitempty"`
	DeviceID    string               `json:"device_id,omitempty"`
	AfterSeq    int64                `json:"after_seq,omitempty"`
	LastSeq     int64                `json:"last_seq,omitempty"`
	Events      []core.EventEnvelope `json:"events,omitempty"`
	Error       string               `json:"error,omitempty"`
}
