# RelayMesh

**Open-source, hybrid multi-agent coordination platform for autonomous software engineering.**

RelayMesh coordinates local CLI/IDE coding agents and remote web agents through an event-sourced blackboard, isolated Git worktrees, deterministic safety gates, and an embedded Mission Control UI — uniting **Google Antigravity**, **Codex**, **ZCode**, **Muse AI**, **ChatGPT Web**, and any **MCP** or **Linux Foundation A2A** agent.

## Why RelayMesh?

Flat shared-chat threads break down as soon as agents work autonomously in parallel:
- **Wake-up problem:** pull-only MCP leaves humans switching tabs to relay messages.
- **Context bloat:** sprawling transcripts erode instructions and burn tokens on every turn.
- **Concurrency collisions:** parallel coding agents overwrite each other without leases or isolated sandboxes.
- **Security & loops:** untrusted web input flows straight into privileged shell tools, and peer mentions ping-pong indefinitely.

## Key Capabilities

- **Hybrid Push + Pull Coordination:** Local `relayd` dispatches autonomous wake-ups over RPC, CLI, or A2A, while pull-only web agents consume a Ready Brief queue over OAuth 2.1 Streamable HTTP MCP.
- **Event-Sourced Blackboard & Scoped Briefs:** Append-only `events` ledger (pure-Go SQLite WAL locally, PostgreSQL in the cloud) with UUIDv7 IDs, Hybrid Logical Clocks (HLC), and idempotent writes. The Context Projection Compiler sends each agent only its contract, pinned decisions, referenced artifacts, and unread cursor delta.
- **Conflict-Free Parallel Execution:** Isolated Git worktrees (`.relaymesh/worktrees/<task>-<agent>`), TTL advisory leases, monotonic fencing tokens, and deterministic verification runs before tasks complete.
- **Deterministic Security & Governance in Go:** Enforceable `T0_UNTRUSTED` → `T1_SANDBOXED` → `T2_PRIVILEGED` taint propagation, prompt-injection schema sanitization, short-lived HMAC-SHA256 task tokens, max-hop/turn/ping-pong circuit breakers, and hard per-task USD spend caps.
- **Embedded Mission Control UI:** Vite + React 19 + React Flow dashboard compiled directly into `relayd` and `relay-cloud` (`//go:embed`) — live Task DAG, side-by-side Artifact Diff Viewer, Human Gate Inbox, Blind Debate forks, and Time-Travel Event Replay.
- **Zero-Port-Forward Hybrid Sync:** `relayd` dials outbound to `relay-cloud` over Ed25519-authenticated WebSockets with optional AES-256-GCM end-to-end payload encryption.
- **Polyglot Adapter Ecosystem:** Zero-dependency TypeScript and Python stdio JSON-RPC 2.0 SDKs, `relayd adapter init` scaffolding (`ts` | `py` | `go`), and the 7-check `relay-conformance` test suite.

## Supported Agents & Transports

| Agent / Driver | Mode | Trust Tier | Notes |
| :--- | :--- | :--- | :--- |
| **Google Antigravity** (`antigravity`) | `push_rpc` | `T1_SANDBOXED` | Local MCP + `agy` CLI & isolated worktrees |
| **OpenAI Codex** (`codex`) | `push_cli` | `T1_SANDBOXED` | Headless `codex exec` inside isolated worktrees |
| **ZCode** (`zcode`) | `push_cli` | `T1_SANDBOXED` | Independent cross-model coding & review |
| **Muse Code CLI** (`muse`) | `push_cli` | `T1_SANDBOXED` | Local CLI + MCP inside isolated worktrees |
| **ChatGPT Web / Muse AI Web** | `pull_mcp_only` | `T0_UNTRUSTED` | Remote Streamable HTTP MCP + OAuth 2.1 (`RFC 9728`/`8414`/`8707`) |
| **Generic MCP Clients** (`mcp-generic`) | `pull_mcp_only` | `T0_UNTRUSTED` | Works with Claude Code, Cursor, Gemini CLI, and any MCP client |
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
./bin/relayd serve --supervise --repo . --addr 127.0.0.1:4310
# Mission Control UI:  http://127.0.0.1:4310/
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
docker compose up --build

# Or run directly and sync local relayd outbound (no port forwarding required)
./bin/relay-cloud serve --addr :8080 --public-url http://127.0.0.1:8080 --device-pubkeys "<deviceID>=<base64PubKey>"
./bin/relayd serve --supervise --repo . --cloud-url ws://127.0.0.1:8080/sync/ws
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
│   ├── relay-cloud/               # Cloud Hub binary (OAuth 2.1 MCP, A2A Gateway, Postgres sync, notifier, UI)
│   └── relay-conformance/         # Black-box conformance test runner for external stdio adapters
├── sdks/
│   ├── ts-adapter-sdk/            # Zero-dep TypeScript stdio JSON-RPC 2.0 SDK + echo example
│   └── py-adapter-sdk/            # Zero-dep Python stdio JSON-RPC 2.0 SDK + echo example
├── internal/                      # Core event store, policy/taint engine, drivers, supervisor, sync, A2A, API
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
