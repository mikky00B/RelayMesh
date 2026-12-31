package sync

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
)

func TestDeviceHandshakeSignAndVerify(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "device.json")
	pub, priv, err := LoadOrCreateDeviceKey(keyPath)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	// Reloading returns identical keypair.
	pub2, _, err := LoadOrCreateDeviceKey(keyPath)
	if err != nil || string(pub) != string(pub2) {
		t.Fatalf("expected persisted key match")
	}

	lookup := func(id string) (ed25519.PublicKey, bool) {
		if id == "laptop-1" {
			return pub, true
		}
		return nil, false
	}

	tok := SignHandshake("laptop-1", priv, time.Now())
	id, err := VerifyHandshake(tok, lookup, 5*time.Minute)
	if err != nil || id != "laptop-1" {
		t.Fatalf("expected verified laptop-1, got id=%q err=%v", id, err)
	}

	// Tampered signature must fail.
	if _, err := VerifyHandshake(tok+"x", lookup, 5*time.Minute); err == nil {
		t.Fatalf("expected tampered token rejected")
	}

	// Expired timestamp must fail.
	old := SignHandshake("laptop-1", priv, time.Now().Add(-10*time.Minute))
	if _, err := VerifyHandshake(old, lookup, 5*time.Minute); err == nil {
		t.Fatalf("expected expired token rejected")
	}
}

func TestE2EEnvelopeEncryptDecrypt(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	wrong := make([]byte, 32)
	_, _ = rand.Read(wrong)

	orig := core.EventEnvelope{
		EventID: "evt_1",
		Payload: []byte(`{"secret":"top-secret-diff"}`),
	}
	enc, err := EncryptEnvelope(orig, key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if strings.Contains(string(enc.Payload), "top-secret-diff") {
		t.Fatalf("plaintext leaked in encrypted payload")
	}
	if _, err := DecryptEnvelope(enc, wrong); err == nil {
		t.Fatalf("expected wrong key decryption failure")
	}
	dec, err := DecryptEnvelope(enc, key)
	if err != nil || string(dec.Payload) != string(orig.Payload) {
		t.Fatalf("round-trip mismatch: err=%v payload=%s", err, string(dec.Payload))
	}
}

func TestOutboundWebSocketHLCSyncEndToEnd(t *testing.T) {
	ctx := context.Background()
	localStore, err := sqlite.Open(filepath.Join(t.TempDir(), "local.db"), "relayd-local")
	if err != nil {
		t.Fatal(err)
	}
	defer localStore.Close()

	cloudStore, err := sqlite.Open(filepath.Join(t.TempDir(), "cloud.db"), "relay-cloud")
	if err != nil {
		t.Fatal(err)
	}
	defer cloudStore.Close()

	pub, priv, err := LoadOrCreateDeviceKey(filepath.Join(t.TempDir(), "dev.json"))
	if err != nil {
		t.Fatal(err)
	}

	hub := NewHub(cloudStore, HubConfig{
		LookupDeviceKey: func(id string) (ed25519.PublicKey, bool) {
			if id == "dev-1" {
				return pub, true
			}
			return nil, false
		},
	})
	srv := httptest.NewServer(hub)
	defer srv.Close()

	// Offline local event before first sync.
	_, _, err = localStore.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID:    "default",
		TaskID:         "t_local_1",
		Title:          "Local offline task",
		Contract:       core.HandoffContract{Goal: "Built offline"},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "local-t1",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cloud-side ChatGPT Web event.
	_, _, err = cloudStore.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID:    "default",
		TaskID:         "t_cloud_1",
		Title:          "Cloud spec task",
		Contract:       core.HandoffContract{Goal: "Spec from ChatGPT Web"},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
		IdempotencyKey: "cloud-t1",
	})
	if err != nil {
		t.Fatal(err)
	}

	client := NewClient(localStore, ClientConfig{
		CloudWSURL:  srv.URL,
		PeerID:      "cloud-hub",
		WorkspaceID: "default",
		DeviceID:    "dev-1",
		PrivateKey:  priv,
	})

	pushed, pulled, err := client.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("sync 1 failed: %v", err)
	}
	if pushed != 1 || pulled != 2 { // cloud has t_cloud_1 + pushed t_local_1 (idempotent!)
		t.Fatalf("unexpected sync counts: pushed=%d pulled=%d", pushed, pulled)
	}

	// Confirm both tasks exist on both stores.
	if _, err := cloudStore.GetTask(ctx, "default", "t_local_1"); err != nil {
		t.Fatalf("cloud missing t_local_1: %v", err)
	}
	if _, err := localStore.GetTask(ctx, "default", "t_cloud_1"); err != nil {
		t.Fatalf("local missing t_cloud_1: %v", err)
	}

	// Second sync must produce zero duplicates and zero unnecessary pushes.
	pushed2, pulled2, err := client.SyncOnce(ctx)
	if err != nil || pushed2 != 0 || pulled2 != 0 {
		t.Fatalf("expected idempotent second sync (0,0), got pushed=%d pulled=%d err=%v", pushed2, pulled2, err)
	}
}

func TestOutboundWebSocketLargeFrameSync(t *testing.T) {
	ctx := context.Background()
	localStore, err := sqlite.Open(filepath.Join(t.TempDir(), "local.db"), "relayd-local")
	if err != nil {
		t.Fatal(err)
	}
	defer localStore.Close()

	cloudStore, err := sqlite.Open(filepath.Join(t.TempDir(), "cloud.db"), "relay-cloud")
	if err != nil {
		t.Fatal(err)
	}
	defer cloudStore.Close()

	hub := NewHub(cloudStore, HubConfig{AllowUnverified: true})
	srv := httptest.NewServer(hub)
	defer srv.Close()

	// Payloads well above coder/websocket's default 32 KiB read limit.
	largeLocalGoal := strings.Repeat("L", 128<<10)
	largeCloudGoal := strings.Repeat("C", 128<<10)

	if _, _, err := localStore.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID:    "default",
		TaskID:         "t_large_local",
		Title:          "Large local task",
		Contract:       core.HandoffContract{Goal: largeLocalGoal},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "codex", TrustTier: core.TrustT1Sandboxed},
		IdempotencyKey: "large-local-1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cloudStore.CreateTask(ctx, sqlite.CreateTaskParams{
		WorkspaceID:    "default",
		TaskID:         "t_large_cloud",
		Title:          "Large cloud task",
		Contract:       core.HandoffContract{Goal: largeCloudGoal},
		Actor:          core.Actor{Kind: core.ActorAgent, ID: "chatgpt-web", TrustTier: core.TrustT0Untrusted},
		IdempotencyKey: "large-cloud-1",
	}); err != nil {
		t.Fatal(err)
	}

	client := NewClient(localStore, ClientConfig{
		CloudWSURL:  srv.URL,
		PeerID:      "cloud-hub",
		WorkspaceID: "default",
	})

	pushed, pulled, err := client.SyncOnce(ctx)
	if err != nil {
		t.Fatalf("large frame sync failed: %v", err)
	}
	if pushed != 1 || pulled != 2 {
		t.Fatalf("unexpected sync counts: pushed=%d pulled=%d", pushed, pulled)
	}
	gotCloud, err := cloudStore.GetTask(ctx, "default", "t_large_local")
	if err != nil || gotCloud.Contract.Goal != largeLocalGoal {
		t.Fatalf("cloud large task mismatch: err=%v len=%d", err, len(gotCloud.Contract.Goal))
	}
	gotLocal, err := localStore.GetTask(ctx, "default", "t_large_cloud")
	if err != nil || gotLocal.Contract.Goal != largeCloudGoal {
		t.Fatalf("local large task mismatch: err=%v len=%d", err, len(gotLocal.Contract.Goal))
	}
}

func TestDiscoverWorkspacesAndDaemonPresence(t *testing.T) {
	ctx := context.Background()
	localStore, err := sqlite.Open(filepath.Join(t.TempDir(), "local.db"), "relayd-local")
	if err != nil {
		t.Fatal(err)
	}
	defer localStore.Close()

	cloudStore, err := sqlite.Open(filepath.Join(t.TempDir(), "cloud.db"), "relay-cloud")
	if err != nil {
		t.Fatal(err)
	}
	defer cloudStore.Close()

	hub := NewHub(cloudStore, HubConfig{
		AllowUnverified: true,
		ListDeviceWorkspaces: func(_ context.Context, _ string) ([]string, error) {
			return []string{"ws_one", "ws_two"}, nil
		},
	})
	srv := httptest.NewServer(hub)
	defer srv.Close()

	client := NewClient(localStore, ClientConfig{
		CloudWSURL: srv.URL,
		PeerID:     "cloud-hub",
	})

	discovered, err := client.DiscoverWorkspaces(ctx)
	if err != nil {
		t.Fatalf("DiscoverWorkspaces: %v", err)
	}
	if len(discovered) != 2 || discovered[0] != "ws_one" || discovered[1] != "ws_two" {
		t.Fatalf("unexpected discovered workspaces: %v", discovered)
	}

	if err := client.SendHeartbeat(ctx, []string{"ws_one", "ws_two"}); err != nil {
		t.Fatalf("SendHeartbeat: %v", err)
	}

	online := hub.OnlineDaemons("ws_two")
	if len(online) != 1 || online[0].DeviceID != "dev-local" || !online[0].Online {
		t.Fatalf("unexpected online daemons for ws_two: %+v", online)
	}
	if len(hub.OnlineDaemons("ws_other")) != 0 {
		t.Fatal("expected no online daemon for ws_other")
	}
}
