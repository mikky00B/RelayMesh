# Recipe: Hybrid ChatGPT Web → Local Daemon

Let **ChatGPT Web** or **Muse AI Web** (`T0_UNTRUSTED`) write specs remotely while your local `relayd` executes code inside isolated Git worktrees (`T1_SANDBOXED`) — with **zero inbound port forwarding** and deterministic `taint_boundary` gates before privileged actions (`T2_PRIVILEGED`).

## 1. Generate a Local Ed25519 Device Keypair

```bash
./bin/relayd sync keygen
# Outputs: <deviceID>=<base64PubKey>
```

Optionally generate a 32-byte AES-256-GCM key so event payloads stay end-to-end encrypted in transit and at rest on the cloud hub:

```bash
openssl rand -base64 32
```

## 2. Start `relay-cloud`

Via Docker Compose (with PostgreSQL):

```bash
docker compose up --build
```

Or directly:

```bash
./bin/relay-cloud serve \
  --addr :8080 \
  --public-url https://hub.example.com \
  --device-pubkeys "<deviceID>=<base64PubKey>"
```

`relay-cloud` exposes Streamable HTTP MCP at `/mcp` protected by OAuth 2.1 + PKCE (`S256`) with `RFC 9728`, `RFC 8414`, and `RFC 8707` metadata.

## 3. Connect Local `relayd` Outbound

```bash
./bin/relayd serve \
  --supervise \
  --repo /path/to/your-repo \
  --workspace prod-app \
  --cloud-url wss://hub.example.com/sync/ws \
  --sync-e2e-key "<base64-32-byte-key>"
```

## 4. End-to-End Tainted Flow

1. **ChatGPT Web / Muse AI Web** connects to `https://hub.example.com/mcp` via OAuth 2.1, calls `artifact_patch("spec@v1")`, and calls `task_create`.
2. RelayMesh marks `spec@v1` and derived events as `tainted: true` (`source: T0_UNTRUSTED`).
3. `relayd` receives the synced events over its outbound WebSocket, compiles a Scoped Brief, and wakes local **Codex** in an isolated worktree.
4. When a downstream step attempts a `T2_PRIVILEGED` action carrying `T0_UNTRUSTED` lineage, RelayMesh deterministically pauses autonomy and opens a **`taint_boundary` Human Gate**.
5. You receive an alert (Slack, Discord, Telegram, or HMAC-signed webhook) and resolve it from the UI or CLI:

```bash
./bin/relayd gate resolve <gate_id> --workspace prod-app --decision approve --note "reviewed T0 spec and local diff"
```
