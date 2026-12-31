package sync

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/mikky00B/RelayMesh/internal/core"
)

const daemonOnlineWindow = 60 * time.Second

// maxWSReadLimit raises the coder/websocket default 32 KiB frame limit so batched
// event syncs and large artifact/thread payloads never trigger StatusMessageTooBig (1009).
const maxWSReadLimit = 16 << 20 // 16 MiB

// HubConfig configures the cloud-side WebSocket HLC sync hub.
type HubConfig struct {
	LookupDeviceKey      func(deviceID string) (ed25519.PublicKey, bool)
	ListDeviceWorkspaces func(ctx context.Context, deviceID string) ([]string, error)
	AllowUnverified      bool
	MaxHandshakeSkew     time.Duration
	OnEvent              func(ctx context.Context, env core.EventEnvelope)
}

// Hub accepts outbound authenticated WebSocket connections from local relayd daemons.
type Hub struct {
	store SyncStore
	cfg   HubConfig

	mu       sync.RWMutex
	presence map[string]*DaemonPresence
}

// NewHub constructs a Hub backed by store.
func NewHub(store SyncStore, cfg HubConfig) *Hub {
	return &Hub{
		store:    store,
		cfg:      cfg,
		presence: make(map[string]*DaemonPresence),
	}
}

func (h *Hub) recordPresence(deviceID string, workspaces []string) {
	if deviceID == "" {
		return
	}
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.presence[deviceID]
	if !ok {
		p = &DaemonPresence{DeviceID: deviceID}
		h.presence[deviceID] = p
	}
	p.LastSeenAt = now
	p.Online = true
	if len(workspaces) > 0 {
		seen := make(map[string]bool, len(p.Workspaces)+len(workspaces))
		merged := make([]string, 0, len(p.Workspaces)+len(workspaces))
		for _, ws := range append(p.Workspaces, workspaces...) {
			ws = strings.TrimSpace(ws)
			if ws == "" || seen[ws] {
				continue
			}
			seen[ws] = true
			merged = append(merged, ws)
		}
		sort.Strings(merged)
		p.Workspaces = merged
	}
}

// OnlineDaemons returns daemons seen within the last 60s serving workspaceID
// (or all online daemons when workspaceID is empty).
func (h *Hub) OnlineDaemons(workspaceID string) []DaemonPresence {
	cutoff := time.Now().UTC().Add(-daemonOnlineWindow)
	wsTarget := strings.TrimSpace(workspaceID)
	h.mu.RLock()
	defer h.mu.RUnlock()

	out := make([]DaemonPresence, 0)
	for _, p := range h.presence {
		if p.LastSeenAt.Before(cutoff) {
			continue
		}
		if wsTarget != "" {
			serves := false
			for _, ws := range p.Workspaces {
				if ws == wsTarget {
					serves = true
					break
				}
			}
			if !serves {
				continue
			}
		}
		wsCopy := append([]string{}, p.Workspaces...)
		out = append(out, DaemonPresence{
			DeviceID:   p.DeviceID,
			Workspaces: wsCopy,
			LastSeenAt: p.LastSeenAt,
			Online:     true,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// ServeHTTP upgrades /sync/ws requests after verifying the Ed25519 device handshake.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deviceID := "dev-local"
	if !h.cfg.AllowUnverified {
		authHdr := r.Header.Get("Authorization")
		token := strings.TrimPrefix(authHdr, "RelayDevice ")
		if token == "" || token == authHdr {
			http.Error(w, "missing RelayDevice authorization header", http.StatusUnauthorized)
			return
		}
		if h.cfg.LookupDeviceKey == nil {
			http.Error(w, "no device key verifier configured", http.StatusUnauthorized)
			return
		}
		verifiedID, err := VerifyHandshake(token, h.cfg.LookupDeviceKey, h.cfg.MaxHandshakeSkew)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		deviceID = verifiedID
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Authenticated via Ed25519 header, not Origin cookies.
	})
	if err != nil {
		slog.Error("sync ws accept failed", "err", err)
		return
	}
	conn.SetReadLimit(maxWSReadLimit)
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	slog.Info("sync device connected", "device_id", deviceID)
	ctx := r.Context()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var frame Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			_ = writeFrame(ctx, conn, Frame{Type: "error", Error: "invalid JSON frame"})
			continue
		}
		wsID := frame.WorkspaceID
		if wsID == "" {
			wsID = "default"
		}

		switch frame.Type {
		case "ping":
			h.recordPresence(deviceID, nil)
			_ = writeFrame(ctx, conn, Frame{Type: "ack", WorkspaceID: wsID})

		case "discover":
			var wsList []string
			if h.cfg.ListDeviceWorkspaces != nil {
				discovered, err := h.cfg.ListDeviceWorkspaces(ctx, deviceID)
				if err != nil {
					_ = writeFrame(ctx, conn, Frame{Type: "error", Error: err.Error()})
					continue
				}
				wsList = discovered
			}
			h.recordPresence(deviceID, wsList)
			_ = writeFrame(ctx, conn, Frame{Type: "workspaces", DeviceID: deviceID, Workspaces: wsList})

		case "heartbeat":
			served := frame.Workspaces
			if len(served) == 0 && frame.WorkspaceID != "" {
				served = []string{frame.WorkspaceID}
			}
			h.recordPresence(deviceID, served)
			_ = writeFrame(ctx, conn, Frame{Type: "ack", DeviceID: deviceID, Workspaces: served})

		case "push":
			h.recordPresence(deviceID, []string{wsID})
			var maxSeq int64
			for _, env := range frame.Events {
				if env.WorkspaceID == "" {
					env.WorkspaceID = wsID
				}
				saved, err := h.store.Append(ctx, env)
				if err != nil {
					_ = writeFrame(ctx, conn, Frame{Type: "error", WorkspaceID: wsID, Error: err.Error()})
					maxSeq = -1
					break
				}
				if saved.Seq > maxSeq {
					maxSeq = saved.Seq
				}
				if h.cfg.OnEvent != nil {
					h.cfg.OnEvent(ctx, saved)
				}
			}
			if maxSeq >= 0 {
				_ = writeFrame(ctx, conn, Frame{Type: "ack", WorkspaceID: wsID, LastSeq: maxSeq})
			}

		case "pull":
			h.recordPresence(deviceID, []string{wsID})
			events, err := h.store.ListEventsSince(ctx, wsID, frame.AfterSeq, 200)
			if err != nil {
				_ = writeFrame(ctx, conn, Frame{Type: "error", WorkspaceID: wsID, Error: err.Error()})
				continue
			}
			lastSeq := frame.AfterSeq
			for _, e := range events {
				if e.Seq > lastSeq {
					lastSeq = e.Seq
				}
			}
			_ = writeFrame(ctx, conn, Frame{Type: "events", WorkspaceID: wsID, LastSeq: lastSeq, Events: events})

		default:
			_ = writeFrame(ctx, conn, Frame{Type: "error", WorkspaceID: wsID, Error: "unknown frame type: " + frame.Type})
		}
	}
}

func writeFrame(ctx context.Context, conn *websocket.Conn, f Frame) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, raw)
}
