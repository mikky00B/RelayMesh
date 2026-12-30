# RelayMesh

**Open-source, hybrid multi-agent coordination platform for autonomous software engineering.**

RelayMesh coordinates local CLI/IDE coding agents and remote web agents through an event-sourced blackboard, isolated Git worktrees, deterministic safety gates, and an embedded Mission Control UI — uniting **Google Antigravity**, **Codex**, **ZCode**, **Muse AI**, **ChatGPT Web**, and any **MCP** or **Linux Foundation A2A** agent.

## Why RelayMesh?

Flat shared-chat threads break down as soon as agents work autonomously in parallel:
- **Wake-up problem:** pull-only MCP leaves humans switching tabs to relay messages.
- **Context bloat:** sprawling transcripts erode instructions and burn tokens on every turn.
- **Concurrency collisions:** parallel coding agents overwrite each other without leases or isolated sandboxes.
- **Silent run loss:** woken agents exit without reporting back, leaving tasks stuck in `queued` with no outcome.
- **Security & loops:** untrusted web input flows straight into privileged shell tools, and peer mentions ping-pong indefinitely.

## Key Capabilities

- **Full Autonomous Wake-Up Lifecycle:** Local `relayd` dispatches wake-ups over RPC, CLI, or A2A, tracks every accepted `run_ref` to completion (`wakeup.dispatched` → `wakeup.acked` → `wakeup.completed` / `wakeup.failed`), captures bounded stdout/stderr output summaries, enforces configurable `--run-timeout` (default `30m`), posts fallback thread replies if an agent exits without replying, releases leases, and unblocks DAG dependents automatically.
- **Event-Sourced Blackboard & Scoped Briefs:** Append-only `events` ledger (pure-Go SQLite WAL locally, PostgreSQL in the cloud) with UUIDv7 IDs, Hybrid Logical Clocks (HLC), and idempotent writes. Every compiled brief ends with a reserved **Reporting Instructions (Required)** contract so agents always know how to post results and close tasks even when event history is truncated.
- **Conflict-Free Parallel Execution:** Isolated Git worktrees (`.relaymesh/worktrees/<task>-<agent>`) with automatic retention-based pruning (`--worktree-retention`, default `1h`), TTL advisory leases, monotonic fencing tokens, and deterministic verification runs before tasks complete.
- **Deterministic Security & Governance in Go:** Enforceable `T0_UNTRUSTED` → `T1_SANDBOXED` → `T2_PRIVILEGED` taint propagation, prompt-injection schema sanitization, short-lived HMAC-SHA256 task tokens, max-hop/turn/ping-pong circuit breakers, and hard per-task USD spend caps.
- **Multi-User Cloud Hub & Passwordless Auth:** `relay-cloud` includes open public sign-up via **Resend Email OTP + 1-click Magic Link**, isolated per-user workspaces, Human Gate email alerts, interactive **OAuth 2.1 + PKCE consent with workspace-scoped tokens** (`RFC 9728`/`8414`/`8707`), strict MCP tool tenant authorization, startup dual-store reconciliation, and revocable workspace MCP bearer tokens (`rmtk_...`).
- **Embedded Mission Control UI:** Code-split Vite + React 19 + React Flow dashboard compiled directly into `relayd` and `relay-cloud` (`//go:embed`) — public Landing Page (`/`), read-only Live Demo (`/demo`), and authenticated Mission Control (`/app`) with live Task DAG, docked Task Inspector (live thread messages, one-click **Complete Task** & **Retry Task**, and wake diagnostics), side-by-side Artifact Diff Viewer, Human Gate Inbox, Blind Debate forks, Time-Travel Event Replay, and **Agents & Connect** self-service onboarding.
- **Zero-Port-Forward Bidirectional Sync:** `relayd` dials outbound to `relay-cloud` over Ed25519-authenticated WebSockets with optional AES-256-GCM end-to-end payload encryption. Events flow seamlessly both ways between Cloud UI/MCP and local `relayd`.
- **Polyglot Adapter Ecosystem:** Zero-dependency TypeScript and Python stdio JSON-RPC 2.0 SDKs, `relayd adapter init` scaffolding (`ts` | `py` | `go`), and the 7-check `relay-conformance` test suite.

## Supported Agents & Transports

| Agent / Driver | Mode | Trust Tier | Notes |
| :--- | :--- | :--- | :--- |
| **Google Antigravity** (`antigravity`) | `push_rpc` | `T1_SANDBOXED` | Local MCP + non-interactive `agy --dangerously-skip-permissions --print` & isolated worktrees |
| **OpenAI Codex** (`codex`) | `push_cli` | `T1_SANDBOXED` | Headless `codex exec` inside isolated worktrees |
| **ZCode** (`zcode`) | `push_cli` | `T1_SANDBOXED` | Independent cross-model coding & review |
| **Muse Code CLI** (`muse`) | `push_cli` | `T1_SANDBOXED` | Local CLI + MCP inside isolated worktrees |
| **ChatGPT Web / Muse AI Web** | `pull_mcp_only` | `T0_UNTRUSTED` | Remote Streamable HTTP MCP + persistent OAuth 2.1 (`authorization_code` + `refresh_token`) or `rmtk_` tokens |
| **Generic MCP Clients** (`mcp-generic`) | `pull_mcp_only` | `T0_UNTRUSTED` | Works with Claude Code, Cursor, Gemini CLI, Grok CLI, and any MCP client |
| **Remote A2A Agents** | `push_a2a` | `T0_UNTRUSTED` | Linux Foundation A2A Gateway (`/.well-known/agent-card.json`, `/a2a`) |
| **Custom Plugins** | `stdio JSON-RPC 2.0` | Configurable | Build in TypeScript, Python, Go, or Rust and verify with `relay-conformance` |

## Quick Start

### 1. Build from Source

Requires Go 1.26+ (zero CGO) and Node.js 20+.

```bash
cd ui && npm ci && npm run build && cd ..
go build -o bin/relayd ./cmd/relayd
go build -o bin/relay-cloud ./cmd/relay-cloud
go build -o bin/relay-conformance ./cmd/relay-conformance
```

### 2. Run the Local Daemon & Mission Control UI

```bash
./bin/relayd serve --supervise --seed-demo --repo . --run-timeout 30m --worktree-retention 1h --addr 127.0.0.1:4310
# Mission Control UI:  http://127.0.0.1:4310/
# Live Demo Workspace: http://127.0.0.1:4310/demo
# Local MCP endpoint:  http://127.0.0.1:4310/mcp
# A2A Agent Card:      http://127.0.0.1:4310/.well-known/agent-card.json
# Health & stats:      http://127.0.0.1:4310/healthz
```

### 3. Connect Any `stdio` MCP Client

Point your client's MCP configuration at your installed `relayd` binary (all diagnostics go to `stderr`; `stdout` stays pure JSON-RPC):

```json
{
  "mcpServers": {
    "relaymesh": {
      "command": "/path/to/relayd",
      "args": ["mcp"]
    }
  }
}
```

### 4. Probe, Scaffold & Verify Adapters

```bash
./bin/relayd adapter probe
./bin/relayd adapter init my-agent --lang ts --out ./my-agent
./bin/relay-conformance --cmd node --args ./my-agent/adapter.mjs
./bin/relayd gate list --workspace default --status open
./bin/relayd gate resolve <gate_id> --decision approve --note "reviewed diff"
./bin/relayd status --workspace default
```

### 5. Self-Host `relay-cloud` & Enable Hybrid Sync

```bash
# Generate an Ed25519 device keypair on your workstation
./bin/relayd sync keygen

# Start PostgreSQL + relay-cloud with Docker Compose
# Persists PostgreSQL (pgdata) and SQLite auth/OAuth/mirror state (relaydata:/data)
RELAYCLOUD_PUBLIC_URL=https://hub.example.com \
RELAYCLOUD_SEED_DEMO=true \
RESEND_API_KEY=re_... \
RELAYCLOUD_EMAIL_FROM="RelayMesh <auth@example.com>" \
RELAYCLOUD_ADMIN_EMAIL=admin@example.com \
RELAYCLOUD_AUTH_SECRET="$(openssl rand -hex 32)" \
RELAYCLOUD_UI_PASSWORD="..." \
docker compose up -d --build

# Connect local relayd outbound (no port forwarding required)
# Register your device key under Agents & Connect or via --device-pubkeys
# Use --workspaces ws_a,ws_b to supervise and sync multiple workspaces simultaneously
./bin/relayd serve --supervise --repo . --workspaces <ws_id_1>,<ws_id_2> --cloud-url wss://hub.example.com/sync/ws
```

## Core MCP Tools (12)

| Tool | Purpose |
| :--- | :--- |
| `workspace_brief` | Compiles a bounded Scoped Brief (contract, pinned decisions, artifacts, unread delta, and required reporting instructions) |
| `task_create` | Creates a DAG task node with a structured Handoff Contract |
| `task_claim` | Atomically claims a task and returns a lease + fencing token |
| `task_complete` | Marks a task completed, runs verification hooks if configured, releases its lease, and unblocks DAG dependents |
| `task_fail` | Records a task failure (or requeues if `retryable=true`) and releases its lease |
| `artifact_read` | Reads a versioned Living Artifact (`@vN` or latest) |
| `artifact_patch` | Creates `v1` or patches `vN+1` with optimistic concurrency & SHA-256 hash |
| `lease_acquire` | Acquires a TTL advisory lease on a file/resource URI |
| `lease_release` | Releases an owned lease explicitly |
| `handoff_request` | Delegates work with automatic hop-limit, ping-pong & taint-boundary checks |
| `gate_escalate` | Pauses autonomy and opens a structured Human-on-the-Loop Gate |
| `thread_post` | Posts a concise coordination note or pinned decision |

## Repository Overview

```text
RelayMesh/
├── cmd/
│   ├── relayd/                    # Local static binary (MCP, supervisor, worktrees, WS sync, embedded UI)
│   ├── relay-cloud/               # Cloud Hub binary (Resend auth, persistent OAuth 2.1 MCP, A2A, sync, UI)
│   └── relay-conformance/         # Black-box conformance test runner for external stdio adapters
├── sdks/
│   ├── ts-adapter-sdk/            # Zero-dep TypeScript stdio JSON-RPC 2.0 SDK + echo example
│   └── py-adapter-sdk/            # Zero-dep Python stdio JSON-RPC 2.0 SDK + echo example
├── internal/
│   ├── core/                      # EventEnvelope, HLC, policy/taint engine, brief compiler, OAuth records
│   ├── store/                     # SQLite WAL blackboard/auth/OAuth store + PostgreSQL event relay
│   ├── adapter/ & adapters/       # AgentAdapter contract, RunMonitor, stdio JSON-RPC, built-in CLI drivers
│   ├── supervisor/                # Autonomous wake-up dispatcher, run monitor, timeout, lease reaper
│   ├── mcpserver/ & cloudmcp/     # 12-tool MCP server + persistent OAuth 2.1 + PKCE + refresh tokens
│   ├── mail/                      # Zero-dep Resend transactional email client (OTP, magic link, gate alerts)
│   ├── demo/                      # Idempotent sample workflow seeder for /demo
│   └── api/, sync/, a2a/, worktree/, verifier/, security/, notify/, scaffold/, conformance/, webui/
├── ui/                            # Vite + React 19 + Tailwind v4 + React Flow Mission Control UI
├── schemas/                       # Canonical JSON Schemas (EventEnvelope, Adapter RPC)
├── examples/recipes/              # End-to-end local, hybrid, and debate/replay recipes
├── packaging/                     # Homebrew, Scoop, and Winget release manifest templates
├── docs/                          # Architecture, security model, and adapter authoring guides
├── Dockerfile
└── docker-compose.yml
```

## Documentation & Recipes

- [Architecture Guide](./docs/ARCHITECTURE.md)
- [Security Model](./docs/SECURITY.md)
- [Writing an Adapter](./docs/WRITING_AN_ADAPTER.md)
- [Multi-Agent Recipes](./examples/recipes/README.md)
- [Packaging Templates](./packaging/README.md)
- [Contributing](./CONTRIBUTING.md)

## License

Licensed under the [Apache License 2.0](./LICENSE).
