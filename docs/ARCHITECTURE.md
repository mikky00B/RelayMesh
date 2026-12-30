# RelayMesh Architecture

RelayMesh is a hybrid (**local daemon + optional cloud hub**), mostly-autonomous multi-agent coordination platform designed to unite local CLI/IDE coding agents (Google Antigravity, Codex, ZCode, Muse Code) with pull-only web agents (ChatGPT Web, Muse AI Web) and community MCP/A2A agents.

## High-Level Topology

```text
  [Antigravity]  [Codex]  [ZCode]  [Muse Code]  [Grok CLI]  [Community Stdio Plugins]
        \           |        |         /            /                 /
         +----------+--------+--------+------------+-----------------+
                                     |
                           relayd (Local Daemon)
        - Event-sourced SQLite WAL (modernc.org/sqlite, zero CGO)
        - Multi-Workspace Supervisor (--workspaces), Run Monitor (--run-timeout) & TTL Lease Reaper
        - Git Worktree Sandboxes (.relaymesh/worktrees/) + Auto-Pruning (--worktree-retention)
        - Deterministic Verification Gate
        - Local MCP (12 tools over stdio & Streamable HTTP /mcp)
        - A2A Gateway (/.well-known/agent-card.json, /a2a)
        - Embedded React Mission Control UI (//go:embed)
                                     |
              Bidirectional Ed25519 WebSocket HLC Sync
                  (+ optional AES-256-GCM E2E payloads)
                                     |
                       relay-cloud (Optional Hub)
        - PostgreSQL (pgx/v5) + Full Materialized Projections & Advisory-locked seq
        - Durable SQLite state (/data/relay-cloud.db via relaydata volume) + Startup Reconciliation:
          users, isolated workspaces, workspace_agents, user_devices,
          workspace_tokens, oauth_clients, oauth_tokens, UI/MCP mirror
        - Resend Passwordless Email OTP + Magic Link Auth & Gate Alerts
        - Interactive OAuth 2.1 + PKCE Consent + Workspace-Scoped MCP Tokens (RFC 9728/8414/8707)
        - Pull-only Ready Brief Queue & Escalation Notifier
        - Embedded React Mission Control UI (/, /demo, /app)
                                     |
                     [ChatGPT Web]  [Muse AI Web]  [Phone / Webhooks]
```

## Core Components

### 1. Event-Sourced Blackboard (`internal/core/`, `internal/store/`)
- **Append-only `events` table** storing canonical `EventEnvelope` records (`schemas/event-envelope.schema.json`).
- **UUIDv7 event IDs** and **Hybrid Logical Clocks (HLC)** for causal, lexicographically sortable ordering across devices.
- **Materialized views** (`tasks_view` with `wake_status`, `wake_run_ref`, `wake_duration_ms`, and `wake_summary`; `artifacts_view`; `artifact_versions`; `leases_view`; `lease_fences`; `agent_cursors`; `gates_view`; `decisions_view`; `messages_view`; `taint_lineage`).
- **Durable multi-user & OAuth tables** in SQLite (`users`, `user_workspaces`, `auth_challenges`, `workspace_agents`, `user_devices`, `workspace_tokens`, `oauth_clients`, `oauth_tokens`).
- **Idempotent migrations & writes:** `ensureTaskWakeColumns` upgrades existing `tasks_view` databases non-destructively on startup, and idempotency keys prevent duplicate state transitions on reconnect or retry.

### 2. Context Projection Compiler (`internal/core/brief.go`)
Instead of dumping sprawling chat histories into every agent prompt, `workspace_brief` compiles a bounded **Scoped Brief** containing:
- The active task Handoff Contract.
- Pinned workspace decisions.
- Referenced versioned Living Artifacts (`@vN` + SHA-256).
- Strictly the unread event delta since the agent's last cursor.
- Any active taint banner (`T0_UNTRUSTED` provenance).
- A reserved **`## Reporting Instructions (Required)`** footer (never dropped during truncation) instructing agents to post results via `thread_post`, publish deliverables via `artifact_patch`, and close tasks via `task_complete` or `task_fail`.

### 3. Autonomous Supervisor, Run Tracking & Git Worktrees (`internal/supervisor/`, `internal/worktree/`, `internal/verifier/`)
- Watches runnable DAG tasks (`depends_on` satisfied) across one (`--workspace`) or multiple (`--workspaces ws_a,ws_b`) workspaces simultaneously and dispatches wake-ups via the `AgentAdapter` registry.
- Provisions isolated Git worktrees at `<repo>/.relaymesh/worktrees/<task_id>-<agent_id>` to eliminate concurrent edit collisions, and automatically prunes inactive sandboxes older than `--worktree-retention` (default `1h`, `0` disables) while preserving in-flight and non-terminal task worktrees across all local workspaces.
- Tracks every accepted wake-up run as an `InFlightRun` and monitors completion via the optional `adapter.RunMonitor` interface (`WaitRun`):
  - `CLIDriver` captures bounded stdout/stderr (8 KiB ring buffer), process exit code, and duration.
  - `StdioPlugin` polls optional JSON-RPC `run_status` (falling back to blackboard polling if unsupported).
  - Enforces configurable `--run-timeout` (default `30m`), cancelling stalled runs and emitting `wakeup.failed` with `reason: "timeout"`.
- Emits additive terminal events (`wakeup.completed` or `wakeup.failed`), posts a fallback `thread_post` carrying the output summary if the agent exited with output but posted nothing, transitions task state, releases `task://` leases, and clears the in-flight map on every exit path.
- Runs deterministic verification commands (`internal/verifier/`) and records `test_report` artifacts before transitioning `verifying → completed`.
- Reaps expired TTL leases and requeues stuck claims.

### 4. Polyglot Adapter Protocol (`internal/adapter/`, `internal/adapters/`, `sdks/`, `cmd/relay-conformance/`)
- Built-in Go drivers live in `internal/adapters/`:
  - `antigravity` (`push_rpc`, defaults to `agy --dangerously-skip-permissions --print`)
  - `codex` (`push_cli`, `codex exec`)
  - `zcode` (`push_cli`)
  - `muse` (`push_cli`, `muse-code`)
  - `mcp-generic` (`pull_mcp_only`)
- External plugins in any language (TypeScript, Python, Go, Rust) speak newline-delimited **stdio JSON-RPC 2.0** (`schemas/adapter-rpc.schema.json`) with 5 required methods (`probe`, `register`, `wake`, `cancel`, `teardown`) plus optional `run_status` for terminal outcome reporting.
- `relay-conformance` validates any external adapter as a black box across 7 checks.

### 5. Hybrid Sync, Cloud Auth & Remote Interoperability (`internal/sync/`, `internal/cloudmcp/`, `internal/mail/`, `internal/a2a/`)
- Local `relayd` initiates **outbound** WebSocket connections to `relay-cloud` authenticated with **Ed25519 device keys** (configured via `--device-pubkeys` or self-service registration in `user_devices`).
- **Bidirectional mirroring & startup reconciliation:** `relay-cloud` maintains full materialized projections in PostgreSQL, runs bidirectional `reconcileStores` across PostgreSQL and its SQLite UI/MCP mirror on startup, and mirrors new UI/MCP/A2A writes synchronously to PostgreSQL with bounded retries (`mirrorEventWithRetry`) while writing inbound hub events via `AppendMirror` to prevent echo loops.
- Optional **AES-256-GCM E2E payload encryption** (`--sync-e2e-key`) keeps artifact payloads opaque to the cloud hub.
- `relay-cloud` exposes **OAuth 2.1 + PKCE (S256)** Streamable HTTP MCP (`RFC 9728`, `RFC 8414`, `RFC 8707`) with session-authenticated interactive consent (`/oauth/authorize` → `/app?next=...`), optional per-workspace token binding, SQLite-persisted clients, 24h access tokens, and 90-day rotated `refresh_token` grants — plus revocable scoped workspace MCP bearer tokens (`rmtk_...`) and per-tool `WorkspaceAuthorizer` enforcement in `internal/mcpserver`.
- Transactional emails (`internal/mail/resend.go`) deliver 6-digit OTP + 1-click Magic Link sign-in codes and non-blocking Human Gate alerts to workspace owners.
- Both daemons expose a **Linux Foundation A2A Gateway** (`a2a-go/v2`) serving `/.well-known/agent-card.json` and `/a2a`.

### 6. Mission Control UI (`ui/`, `internal/webui/`, `internal/demo/`)
- Built with Vite, React 19, Tailwind v4, and `@xyflow/react`, code-split via `React.lazy` + vendor `manualChunks`, and compiled directly into both Go binaries via `//go:embed all:dist`.
- Three routes: public **Landing Page** (`/`), read-only **Live Demo** (`/demo`, idempotently seeded by `internal/demo`), and authenticated **Mission Control** (`/app`, including post-login `?next=/oauth/authorize...` consent redirects).
- Five tabs: **Task DAG** (with per-card wake status, `run_ref`, duration, failure/fallback diagnostics, and docked Task Inspector featuring live task thread messages via `GET /api/v1/tasks/{id}/messages` plus one-click **Complete Task** and **Retry Task** actions), **Gate Inbox**, **Artifact Diffs** (side-by-side/unified LCS viewer), **Time-Travel Replay** (color-coded wakeup/task events), and **Agents & Connect** (agent presets, custom seats, device key registration, and MCP token generation).
