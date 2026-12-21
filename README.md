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

## Architecture (Phase 0 Implemented)

```text
RelayMesh/
├── cmd/relayd/                  # Single static binary (stdio MCP, HTTP Streamable MCP, status)
├── internal/
│   ├── core/                    # EventEnvelope, HLC clock, Policy/Taint engine, Brief compiler
│   ├── store/sqlite/            # Pure-Go modernc.org/sqlite WAL store + projections
│   └── mcpserver/               # 10 core MCP tools via official modelcontextprotocol/go-sdk
├── schemas/
│   └── event-envelope.schema.json  # Canonical JSON Schema for polyglot TS/Python SDKs
└── .github/workflows/ci.yml
```

## Quick Start

### Build `relayd`

```bash
go build -o bin/relayd ./cmd/relayd
```

### Run Local MCP over `stdio` (Antigravity, Codex, ZCode, Cursor, Claude Code)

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

### Run Streamable HTTP MCP Server

```bash
./bin/relayd serve --addr 127.0.0.1:4310
# MCP endpoint:  http://127.0.0.1:4310/mcp
# Health/stats:  http://127.0.0.1:4310/healthz
```

### Inspect Workspace Status

```bash
./bin/relayd status --workspace default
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

## Roadmap

- **Phase 0 (Done):** Go core, pure-Go SQLite WAL Blackboard, policy/taint engine, 10 MCP tools, `relayd` CLI.
- **Phase 1 (Next):** Wake-up dispatcher, `git worktree` sandboxing, built-in push drivers (`antigravity`, `codex`, `zcode`, `muse-code`), deterministic test verifier.
- **Phase 2:** `relay-cloud` hub (OAuth 2.1 Streamable HTTP MCP, Postgres + `pgx`, outbound WebSocket HLC sync, ChatGPT Web & Muse Web, push/Slack/Telegram alerts).
- **Phase 3:** Embedded React + React Flow Mission Control UI (`go:embed`), time-travel replay, debate fork-merge, A2A gateway.
- **Phase 4:** Polyglot TypeScript/Python adapter SDKs, adapter conformance test suite, Docker Compose self-host launch.

## License

Licensed under the [Apache License 2.0](./LICENSE).
