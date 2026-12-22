# RelayMesh

Open-source, hybrid (**local daemon + cloud hub**), mostly-autonomous multi-agent coordination platform — built with a **Go core**, **pure-Go SQLite WAL event-sourced blackboard**, **polyglot adapter protocol**, and **MCP + A2A interoperability**.

Designed to unite **Google Antigravity**, **ChatGPT Web**, **Codex**, **Muse AI**, and **ZCode** — while letting the community plug in any MCP or A2A agent.

## Why RelayMesh?

Flat shared-chat threads break down under autonomous multi-agent work:
- **Wake-up problem:** pull-only MCP leaves humans switching tabs.
- **Context bloat:** sprawling chat logs cause summary erosion and high token burn.
- **Concurrency collisions:** parallel coding agents overwrite each other without leases/worktrees.
- **Security & loops:** untrusted web input flows straight to privileged shell tools, and peer mentions ping-pong endlessly.

RelayMesh solves this with:
- **Event-sourced Blackboard (`events` + materialized views)** with UUIDv7 IDs, Hybrid Logical Clocks (HLC), and idempotent writes.
- **Context Projection Compiler:** builds compact, bounded Scoped Briefs strictly from each agent's cursor delta.
- **Deterministic Policy & Taint Engine:** `T0_UNTRUSTED` → `T1_SANDBOXED` → `T2_PRIVILEGED` taint propagation, max-hop/turn circuit breakers, and ping-pong deadlock gates.
- **TTL Advisory Leases & Monotonic Fencing Tokens** to coordinate parallel work safely.

## Architecture

```text
RelayMesh/
├── cmd/
│   ├── relayd/                    # Local static binary (stdio/HTTP MCP, supervisor, worktrees, WS sync, embedded UI)
│   ├── relay-cloud/               # Cloud Hub binary (OAuth 2.1 MCP, A2A Gateway, Postgres sync, notifier, embedded UI)
│   └── relay-conformance/         # Black-box conformance test runner for external stdio adapters
├── sdks/
│   ├── ts-adapter-sdk/            # Zero-dep TypeScript stdio JSON-RPC 2.0 SDK + echo example
│   └── py-adapter-sdk/            # Zero-dep Python stdio JSON-RPC 2.0 SDK + echo example
├── examples/
│   └── recipes/                   # End-to-end local, hybrid, and debate/replay recipes
├── packaging/                     # Homebrew, Scoop, and Winget release manifest templates
├── internal/
│   ├── core/                      # EventEnvelope, HLC clock, Policy/Taint engine, Brief compiler
│   ├── store/
│   │   ├── sqlite/                # Pure-Go modernc.org/sqlite WAL store + projections
│   │   └── postgres/              # pgx/v5 cloud store + advisory-locked monotonic seq
│   ├── mcpserver/                 # 10 core MCP tools via modelcontextprotocol/go-sdk
│   ├── cloudmcp/                  # OAuth 2.1 + PKCE (S256) + RFC 9728/8414/8707 middleware
│   ├── a2a/                       # Linux Foundation A2A Gateway + outbound RemoteA2AAdapter (a2a-go/v2)
│   ├── adapter/                   # AgentAdapter interface, Registry & stdio JSON-RPC 2.0 plugin loader
│   ├── adapters/                  # Built-in drivers: antigravity, codex, zcode, muse, mcp-generic
│   ├── conformance/               # Reusable 7-check adapter conformance test suite
│   ├── scaffold/                  # `relayd adapter init` generator (ts|py|go)
│   ├── supervisor/                # Goroutine DAG wake-up dispatcher & TTL lease reaper
│   ├── worktree/                  # Isolated Git worktree sandbox manager & diff capture
│   ├── verifier/                  # Deterministic check runner & test_report artifacts
│   ├── security/                  # Scoped HMAC task tokens & prompt-injection schema sanitizer
│   ├── sync/                      # Outbound Ed25519 WS HLC sync + optional AES-256-GCM E2E encryption
│   ├── notify/                    # Pull-only Ready Brief queue + Slack/Discord/Telegram/Webhook alerts
│   ├── api/                       # Mission Control REST + SSE API (/api/v1/*)
│   └── webui/                     # //go:embed host for compiled React UI
├── ui/                            # Vite + React 19 + Tailwind v4 + React Flow Mission Control UI
├── schemas/                       # Canonical JSON Schemas (EventEnvelope, Adapter RPC)
├── Dockerfile
└── docker-compose.yml
```

## Quick Start

### 1. Build UI & Binaries

```bash
cd ui && npm ci && npm run build && cd ..
go build -o bin/relayd ./cmd/relayd
go build -o bin/relay-cloud ./cmd/relay-cloud
go build -o bin/relay-conformance ./cmd/relay-conformance
```

### 2. Run Local Daemon + Embedded Mission Control UI

```bash
./bin/relayd serve --supervise --repo . --addr 127.0.0.1:4310
# Mission Control UI:  http://127.0.0.1:4310/
# Local MCP endpoint:  http://127.0.0.1:4310/mcp
# A2A Agent Card:      http://127.0.0.1:4310/.well-known/agent-card.json
# Health/stats:        http://127.0.0.1:4310/healthz
```

### 3. Run Local MCP over `stdio` (Antigravity, Codex, ZCode, Cursor, Claude Code)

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

### 4. Inspect Adapters, Gates & Workspace Status

```bash
./bin/relayd adapter probe
./bin/relayd adapter init my-agent --lang ts --out ./my-agent
./bin/relay-conformance --cmd node --args ./my-agent/adapter.mjs
./bin/relayd gate list --workspace default --status open
./bin/relayd gate resolve <gate_id> --decision approve --note "reviewed diff"
./bin/relayd status --workspace default
```

### 5. Self-Host `relay-cloud` & Connect Hybrid Sync

```bash
# Generate an Ed25519 device keypair on your workstation
./bin/relayd sync keygen

# Start Postgres + relay-cloud via Docker Compose
docker compose up --build

# Or run directly and sync local relayd outbound (no port forwarding)
./bin/relay-cloud serve --addr :8080 --public-url http://127.0.0.1:8080 --device-pubkeys "<deviceID>=<base64PubKey>"
./bin/relayd serve --supervise --repo . --cloud-url ws://127.0.0.1:8080/sync/ws
```

## Core MCP Tools (10)

| Tool | Purpose |
| :--- | :--- |
| `workspace_brief` | Compiles a compact Scoped Brief (contract, pinned decisions, artifacts, unread delta) |
| `task_create` | Creates a DAG task node with a structured Handoff Contract |
| `task_claim` | Atomically claims a task and returns a lease + fencing token |
| `artifact_read` | Reads a versioned Living Artifact (`@vN` or latest) |
| `artifact_patch` | Creates `v1` or patches `vN+1` with optimistic concurrency & SHA-256 hash |
| `lease_acquire` | Acquires a TTL advisory lease on a file/resource URI |
| `lease_release` | Releases an owned lease explicitly |
| `handoff_request` | Delegates work with automatic hop-limit, ping-pong & taint-boundary checks |
| `gate_escalate` | Pauses autonomy and opens a structured Human-on-the-Loop Gate |
| `thread_post` | Posts a concise coordination note or pinned decision |

## Documentation

- [Architecture Guide](./docs/ARCHITECTURE.md)
- [Security Model](./docs/SECURITY.md)
- [Writing an Adapter](./docs/WRITING_AN_ADAPTER.md)
- [Multi-Agent Recipes](./examples/recipes/README.md)
- [Packaging Templates](./packaging/README.md)
- [Contributing](./CONTRIBUTING.md)

## Roadmap

- **Phase 0 (Done):** Go core, pure-Go SQLite WAL Blackboard, policy/taint engine, 10 MCP tools, `relayd` CLI.
- **Phase 1 (Done):** Adapter Contract + stdio JSON-RPC protocol, wake-up supervisor, `git worktree` sandboxing, built-in push drivers (`antigravity`, `codex`, `zcode`, `muse`, `mcp-generic`), deterministic test verifier, `relayd gate` CLI.
- **Phase 2 (Done):** `relay-cloud` hub, Postgres (`pgx/v5`), outbound Ed25519 WebSocket HLC sync (+ optional AES-256-GCM E2E), OAuth 2.1 Streamable HTTP MCP (`RFC 9728`/`8414`/`8707`), pull-only brief queue & Slack/Discord/Telegram/Webhook notifier, Docker Compose kit.
- **Phase 3 (Done):** Embedded React + React Flow Mission Control UI (`//go:embed`), blind Debate & Replay fork modes, scoped HMAC task tokens, deterministic schema sanitizer, spend-cap gates, and Linux Foundation A2A Gateway (`a2a-go/v2`).
- **Phase 4 (Done):** Polyglot TypeScript/Python adapter SDKs, `relayd adapter init` generator, 7-check `relay-conformance` suite, GoReleaser cross-platform config, adapter CI template, and launch docs.

## License

Licensed under the [Apache License 2.0](./LICENSE).
