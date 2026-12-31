package sync

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/mikky00B/RelayMesh/internal/core"
)

// ClientConfig configures the outbound WebSocket sync client running inside relayd.
type ClientConfig struct {
	CloudWSURL   string // e.g. wss://hub.example.com/sync/ws
	PeerID       string // Cursor namespace, defaults to CloudWSURL host or "cloud"
	WorkspaceID  string
	DeviceID     string
	PrivateKey   ed25519.PrivateKey
	E2EKey       []byte // Optional 32-byte AES-256-GCM key
	SyncInterval time.Duration
	BackoffBase  time.Duration
}

// Client implements SyncTransport over an outbound TLS WebSocket with HLC delta cursors.
type Client struct {
	store SyncStore
	cfg   ClientConfig
}

// NewClient creates a new outbound WebSocket sync Client.
func NewClient(store SyncStore, cfg ClientConfig) *Client {
	if cfg.WorkspaceID == "" {
		cfg.WorkspaceID = "default"
	}
	if cfg.PeerID == "" {
		cfg.PeerID = "cloud"
	}
	if cfg.SyncInterval <= 0 {
		cfg.SyncInterval = 3 * time.Second
	}
	if cfg.BackoffBase <= 0 {
		cfg.BackoffBase = 500 * time.Millisecond
	}
	return &Client{store: store, cfg: cfg}
}

func (c *Client) dial(ctx context.Context) (*websocket.Conn, error) {
	url := c.cfg.CloudWSURL
	if strings.HasPrefix(url, "http://") {
		url = "ws://" + strings.TrimPrefix(url, "http://")
	} else if strings.HasPrefix(url, "https://") {
		url = "wss://" + strings.TrimPrefix(url, "https://")
	}
	opts := &websocket.DialOptions{}
	if len(c.cfg.PrivateKey) == ed25519.PrivateKeySize {
		tok := SignHandshake(c.cfg.DeviceID, c.cfg.PrivateKey, time.Now())
		opts.HTTPHeader = http.Header{"Authorization": []string{"RelayDevice " + tok}}
	}
	conn, _, err := websocket.Dial(ctx, url, opts)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxWSReadLimit)
	return conn, nil
}

// SyncOnce opens a connection, pushes unsent local events, pulls new remote events,
// and updates durable sync_cursors.
func (c *Client) SyncOnce(ctx context.Context) (pushed, pulled int, err error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("dial sync hub: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	return c.syncConn(ctx, conn)
}

// DiscoverWorkspaces asks the cloud hub which workspaces are paired to this device's account.
func (c *Client) DiscoverWorkspaces(ctx context.Context) ([]string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("dial sync hub: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := writeFrame(ctx, conn, Frame{Type: "discover"}); err != nil {
		return nil, err
	}
	resp, err := readFrame(ctx, conn)
	if err != nil {
		return nil, err
	}
	if resp.Type == "error" {
		return nil, fmt.Errorf("discover rejected: %s", resp.Error)
	}
	return resp.Workspaces, nil
}

// SendHeartbeat reports the workspaces this daemon is currently serving to the cloud hub.
func (c *Client) SendHeartbeat(ctx context.Context, workspaces []string) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return fmt.Errorf("dial sync hub: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := writeFrame(ctx, conn, Frame{Type: "heartbeat", Workspaces: workspaces}); err != nil {
		return err
	}
	resp, err := readFrame(ctx, conn)
	if err != nil {
		return err
	}
	if resp.Type == "error" {
		return fmt.Errorf("heartbeat rejected: %s", resp.Error)
	}
	return nil
}

func (c *Client) syncConn(ctx context.Context, conn *websocket.Conn) (pushed, pulled int, err error) {
	pushedSeq, pulledSeq, err := c.store.GetSyncCursor(ctx, c.cfg.PeerID, c.cfg.WorkspaceID)
	if err != nil {
		return 0, 0, err
	}

	// 1. Push local events strictly after last pushed local seq.
	localEvents, err := c.store.ListEventsSince(ctx, c.cfg.WorkspaceID, pushedSeq, 200)
	if err != nil {
		return 0, 0, err
	}
	newPushedSeq := pushedSeq
	if len(localEvents) > 0 {
		wireEvents := make([]core.EventEnvelope, 0, len(localEvents))
		for _, e := range localEvents {
			enc, err := EncryptEnvelope(e, c.cfg.E2EKey)
			if err != nil {
				return 0, 0, err
			}
			wireEvents = append(wireEvents, enc)
			if e.Seq > newPushedSeq {
				newPushedSeq = e.Seq
			}
		}
		if err := writeFrame(ctx, conn, Frame{
			Type:        "push",
			WorkspaceID: c.cfg.WorkspaceID,
			Events:      wireEvents,
		}); err != nil {
			return 0, 0, err
		}
		ack, err := readFrame(ctx, conn)
		if err != nil {
			return 0, 0, err
		}
		if ack.Type == "error" {
			return 0, 0, fmt.Errorf("sync push rejected: %s", ack.Error)
		}
		pushed = len(localEvents)
	}

	// 2. Pull remote events strictly after last pulled remote seq.
	if err := writeFrame(ctx, conn, Frame{
		Type:        "pull",
		WorkspaceID: c.cfg.WorkspaceID,
		AfterSeq:    pulledSeq,
	}); err != nil {
		return pushed, 0, err
	}
	resp, err := readFrame(ctx, conn)
	if err != nil {
		return pushed, 0, err
	}
	if resp.Type == "error" {
		return pushed, 0, fmt.Errorf("sync pull rejected: %s", resp.Error)
	}

	newPulledSeq := pulledSeq
	for _, remoteEnv := range resp.Events {
		if remoteEnv.Seq > newPulledSeq {
			newPulledSeq = remoteEnv.Seq
		}
		plain, err := DecryptEnvelope(remoteEnv, c.cfg.E2EKey)
		if err != nil {
			return pushed, pulled, err
		}
		// Reset remote Seq so local Append allocates monotonic local seq while preserving EventID, HLC, and IdempotencyKey.
		plain.Seq = 0
		saved, err := c.store.Append(ctx, plain)
		if err != nil {
			return pushed, pulled, err
		}
		// Advance local pushed cursor past the pulled event so we don't echo it back on the next push.
		if saved.Seq > newPushedSeq {
			newPushedSeq = saved.Seq
		}
		pulled++
	}

	if newPushedSeq != pushedSeq || newPulledSeq != pulledSeq {
		if err := c.store.SetSyncCursor(ctx, c.cfg.PeerID, c.cfg.WorkspaceID, newPushedSeq, newPulledSeq); err != nil {
			return pushed, pulled, err
		}
	}
	return pushed, pulled, nil
}

// Run maintains a persistent sync loop with exponential backoff reconnect on errors.
func (c *Client) Run(ctx context.Context) error {
	backoff := c.cfg.BackoffBase
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		pushed, pulled, err := c.SyncOnce(ctx)
		if err != nil {
			slog.Warn("sync cycle failed; retrying", "err", err, "backoff", backoff)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
			continue
		}
		backoff = c.cfg.BackoffBase
		if pushed > 0 || pulled > 0 {
			slog.Info("sync cycle completed", "pushed", pushed, "pulled", pulled, "workspace", c.cfg.WorkspaceID)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(c.cfg.SyncInterval):
		}
	}
}

func readFrame(ctx context.Context, conn *websocket.Conn) (Frame, error) {
	_, data, err := conn.Read(ctx)
	if err != nil {
		return Frame{}, err
	}
	var f Frame
	if err := json.Unmarshal(data, &f); err != nil {
		return Frame{}, err
	}
	return f, nil
}
