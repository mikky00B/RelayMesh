# Recipe: Hybrid Web Agent → Local Daemon

Let a pull-only **web agent** (`T0_UNTRUSTED`) write specs and triage tasks remotely while your local `relayd` executes code inside isolated Git worktrees (`T1_SANDBOXED`) — with **zero inbound port forwarding**, persistent OAuth 2.1 tokens across deploys, and deterministic `taint_boundary` gates before privileged actions (`T2_PRIVILEGED`).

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

Via Docker Compose (with PostgreSQL and persistent `relaydata:/data` volume for user accounts, device keys, MCP tokens, RBAC state, and OAuth 2.1 grants):

```bash
RESEND_API_KEY=re_... \
RELAYCLOUD_EMAIL_FROM="RelayMesh <auth@example.com>" \
RELAYCLOUD_PUBLIC_URL=https://hub.example.com \
RELAYCLOUD_AUTH_SECRET="$(openssl rand -hex 32)" \
docker compose up -d --build
```

Or directly:

```bash
./bin/relay-cloud serve \
  --addr :8080 \
  --public-url https://hub.example.com \
  --db /data/relay-cloud.db \
  --device-pubkeys "<deviceID>=<base64PubKey>"
```

`relay-cloud` exposes Streamable HTTP MCP at `/mcp` protected by persistent **OAuth 2.1 + PKCE (`S256`) + rotated `refresh_token`** (`RFC 9728`, `RFC 8414`, `RFC 8707`), as well as revocable workspace MCP bearer tokens (`rmtk_...`) generated inside **Mission Control → Agents & Connect**.

## 3. Register Your Device & Connect Local `relayd` Outbound

Sign in to `https://hub.example.com/app`, open **Agents & Connect**, paste your `<deviceID>=<base64PubKey>` output under **Register Device**, and start `relayd` with `--workspaces auto` so it automatically discovers and serves every workspace paired to your device:

```bash
./bin/relayd serve \
  --supervise \
  --repo /path/to/your-repo \
  --workspaces auto \
  --cloud-url wss://hub.example.com/sync/ws \
  --run-timeout 30m \
  --sync-e2e-key "<base64-32-byte-key>"
```

To keep `relayd` running across logins and reboots, install it as a user-level background service (Linux `systemd --user`, macOS `launchd`, or Windows Task Scheduler):

```bash
# Preview the generated unit/plist/script first
./bin/relayd service render \
  --repo /path/to/your-repo \
  --workspaces auto \
  --cloud-url wss://hub.example.com/sync/ws

# Write and enable the background service
./bin/relayd service install \
  --repo /path/to/your-repo \
  --workspaces auto \
  --cloud-url wss://hub.example.com/sync/ws
```

## 4. End-to-End Tainted Flow

1. Your **web planning agent** connects to `https://hub.example.com/mcp` via OAuth 2.1 (or a scoped `rmtk_...` token), calls `artifact_patch("spec@v1")`, and calls `task_create` (with either an explicit `preferred_agent` or `required_capabilities`).
2. RelayMesh marks `spec@v1` and derived events as `tainted: true` (`source: T0_UNTRUSTED`).
3. `relayd` pulls the synced events over its outbound WebSocket, compiles a Scoped Brief (with mandatory reporting instructions), and wakes a matching local **coding agent** seat in an isolated worktree.
4. When the run exits, `relayd` emits `wakeup.completed` (or `wakeup.failed`), captures the output summary, posts a fallback reply if needed, and transitions task state automatically.
5. When a downstream step attempts a `T2_PRIVILEGED` action carrying `T0_UNTRUSTED` lineage, RelayMesh deterministically pauses autonomy and opens a **`taint_boundary` Human Gate**.
6. You receive an alert (email to the workspace owner, or generic webhook notification) and resolve it from Mission Control or CLI:

```bash
./bin/relayd gate resolve <gate_id> --workspace <ws_id> --decision approve --note "reviewed T0 spec and local diff"
```
