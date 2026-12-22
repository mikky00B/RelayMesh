# RelayMesh Architecture

RelayMesh is a hybrid (**local daemon + optional cloud hub**), mostly-autonomous multi-agent coordination platform designed to unite local CLI/IDE coding agents (Google Antigravity, Codex, ZCode, Muse Code) with pull-only web agents (ChatGPT Web, Muse AI Web) and community MCP/A2A agents.

## High-Level Topology

```text
  [Antigravity]  [Codex]  [ZCode]  [Muse Code]  [Community Stdio Plugins]
        \           |        |         /                  /
         +----------+--------+--------+------------------+
                             |
                   relayd (Local Daemon)
        - Event-sourced SQLite WAL (modernc.org/sqlite, zero CGO)
        - Wake-up Supervisor & TTL Lease Reaper
        - Git Worktree Sandboxes (.relaymesh/worktrees/)
        - Deterministic Verification Gate
        - Local MCP (stdio & Streamable HTTP /mcp)
        - A2A Gateway (/.well-known/agent-card.json, /a2a)
        - Embedded React Mission Control UI (//go:embed)
                             |
          Outbound Ed25519 WebSocket HLC Sync
          (+ optional AES-256-GCM E2E payloads)
                             |
                relay-cloud (Optional Hub)
        - PostgreSQL (pgx/v5) + Advisory-locked monotonic seq
        - OAuth 2.1 + PKCE Streamable HTTP MCP (RFC 9728/8414/8707)
        - Pull-only Ready Brief Queue & Escalation Notifier
        - Embedded React Mission Control UI
                             |
             [ChatGPT Web]  [Muse AI Web]  [Phone / Webhooks]
```

## Core Components

### 1. Event-Sourced Blackboard (`internal/core/`, `internal/store/`)
- **Append-only `events` table** storing canonical `EventEnvelope` records (`schemas/event-envelope.schema.json`).
- **UUIDv7 event IDs** and **Hybrid Logical Clocks (HLC)** for causal, lexicographically sortable ordering across devices.
- **Materialized views** (`tasks_view`, `artifacts_view`, `artifact_versions`, `leases_view`, `lease_fences`, `agent_cursors`, `gates_view`, `decisions_view`, `messages_view`, `taint_lineage`).
- **Idempotent writes** prevent duplicate state transitions on reconnect or retry.

### 2. Context Projection Compiler (`internal/core/brief.go`)
Instead of dumping sprawling chat histories into every agent prompt, `workspace_brief` compiles a bounded **Scoped Brief** containing:
- The active task Handoff Contract.
- Pinned workspace decisions.
- Referenced versioned Living Artifacts (`@vN` + SHA-256).
- Strictly the unread event delta since the agent's last cursor.
- Any active taint banner (`T0_UNTRUSTED` provenance).

### 3. Autonomous Supervisor & Git Worktrees (`internal/supervisor/`, `internal/worktree/`, `internal/verifier/`)
- Watches runnable DAG tasks (`depends_on` satisfied) and dispatches wake-ups via the `AgentAdapter` registry.
- Provisions isolated Git worktrees at `<repo>/.relaymesh/worktrees/<task_id>-<agent_id>` to eliminate concurrent edit collisions.
- Runs deterministic verification commands (`internal/verifier/`) and records `test_report` artifacts before transitioning `verifying → completed`.
- Reaps expired TTL leases and requeues stuck claims.

### 4. Polyglot Adapter Protocol (`internal/adapter/`, `sdks/`, `cmd/relay-conformance/`)
- Built-in Go drivers live in `internal/adapters/` (`antigravity`, `codex`, `zcode`, `muse`, `mcp-generic`).
- External plugins in any language (TypeScript, Python, Go, Rust) speak newline-delimited **stdio JSON-RPC 2.0** (`schemas/adapter-rpc.schema.json`) with 5 methods: `probe`, `register`, `wake`, `cancel`, and `teardown`.
- `relay-conformance` validates any external adapter as a black box across 7 checks.

### 5. Hybrid Sync & Remote Interoperability (`internal/sync/`, `internal/cloudmcp/`, `internal/a2a/`)
- Local `relayd` initiates **outbound** WebSocket connections to `relay-cloud` authenticated with **Ed25519 device keys** — no inbound port forwarding required.
- Optional **AES-256-GCM E2E payload encryption** (`--sync-e2e-key`) keeps artifact payloads opaque to the cloud hub.
- `relay-cloud` exposes **OAuth 2.1 + PKCE (S256)** Streamable HTTP MCP (`RFC 9728`, `RFC 8414`, `RFC 8707`).
- Both daemons expose a **Linux Foundation A2A Gateway** (`a2a-go/v2`) serving `/.well-known/agent-card.json` and `/a2a`.

### 6. Mission Control UI (`ui/`, `internal/webui/`)
- Built with Vite, React 19, Tailwind v4, and `@xyflow/react`.
- Compiled directly into both Go binaries via `//go:embed all:dist`.
- Provides the live Task DAG, Artifact Diff Viewer, Human Gate Inbox, Debate/Replay forks, and Time-Travel Event Scrubber.
