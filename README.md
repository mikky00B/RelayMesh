# RelayMesh

[![CI](https://github.com/mikky00B/RelayMesh/actions/workflows/ci.yml/badge.svg)](https://github.com/mikky00B/RelayMesh/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](./LICENSE)

**Open-source, agent-agnostic coordination platform for autonomous multi-agent workflows.**

RelayMesh coordinates local CLI/IDE agents and remote web agents through an event-sourced blackboard, isolated Git worktrees, deterministic safety gates, and an embedded Mission Control UI — connecting any **MCP** client, **Linux Foundation A2A** agent, custom webhook/CLI runner, or built-in driver.

## Why RelayMesh?

Flat shared-chat threads break down as soon as agents work autonomously in parallel:
- **Wake-up problem:** pull-only MCP leaves humans switching tabs to relay messages.
- **Context bloat:** sprawling transcripts erode instructions and burn tokens on every turn.
- **Concurrency collisions:** parallel coding agents overwrite each other without leases or isolated sandboxes.
- **Silent run loss:** woken agents exit without reporting back, leaving tasks stuck in `queued` with no outcome.
- **Security & loops:** untrusted web input flows straight into privileged shell tools, and peer mentions ping-pong indefinitely.

## Core Concepts (Plain Language)

| Concept | What it means |
| :--- | :--- |
| **Blackboard** | An append-only ledger of tasks, messages, artifacts, and decisions shared by every agent in a workspace. |
| **Seat** | A named agent slot in a workspace (e.g. a coding worker, a research agent, or a manager). Seats declare capabilities and whether they are `push` (auto-woken) or `pull-only` (check when opened). |
| **Scoped Brief** | A compact, bounded task packet compiled right before an agent runs — goal, pinned decisions, artifact refs, unread updates, and required reporting instructions. |
| **Lane** | An optional sub-track tag (e.g. `research`, `review`, `accuracy`) for attributing subagent work inside a single seat. |
| **Trust Tier & Taint** | Labels tracking data origin (`T0` external/web → `T1` sandboxed local → `T2` privileged). When `T0` data reaches a `T2` step, RelayMesh pauses for human approval. |
| **Human Gate** | A pause point where a human approves, rejects, edits, or aborts a sensitive action with full context. |
| **Living Artifact** | A versioned document or deliverable (`v1`, `v2`, …) with SHA-256 hashes, side-by-side diffs, download, and one-click promotion to a pinned decision. |

## How RelayMesh Compares

| Capability | Shared Chat / Ad-Hoc | Single-Vendor Subagents | RelayMesh |
| :--- | :--- | :--- | :--- |
| Mix local CLIs + web agents + A2A | Manual copy-paste | Single harness only | Native hybrid (`relayd` + `relay-cloud`) |
| Isolated Git worktrees & leases | No | Usually single repo | Per-task worktrees + monotonic fencing tokens |
| Cross-vendor taint & human gates | Prompt-only | Harness-specific | Deterministic Go policy engine |
| Persistent OAuth 2.1 + RBAC teams | No | Single user | DB-backed OAuth, `owner`/`admin`/`member`/`viewer`, audit log |
| Self-hosted / air-gapped local | Varies | Often cloud-locked | Single zero-CGO binary + optional E2E encryption |

## Key Capabilities

- **Full Autonomous Wake-Up Lifecycle:** Local `relayd` dispatches wake-ups over RPC, CLI, custom webhook, or A2A, tracks every accepted `run_ref` to completion (`wakeup.dispatched` → `wakeup.acked` → `wakeup.completed` / `wakeup.failed`), captures bounded output summaries, enforces configurable `--run-timeout` (default `30m`), posts fallback thread replies if an agent exits without replying, releases leases, and unblocks DAG dependents automatically.
- **Capability-Based Routing & Fail-Loud Assignment:** Tasks route by explicit seat override or `required_capabilities` (preferring `push` seats over `pull-only`). Unsatisfiable assignments fail loudly instead of silently queueing forever.
- **Manager Mode, Pinned Decisions & Subagent Lanes:** Designate manager seats, pin/unpin workspace decisions directly in Mission Control, tag tasks and replies with `lane` metadata, and generate a one-click **Standup Digest** from board activity.
- **Conflict-Free Parallel Execution:** Isolated Git worktrees (`.relaymesh/worktrees/<task>-<agent>`) with automatic retention-based pruning (`--worktree-retention`, default `1h`), TTL advisory leases, monotonic fencing tokens, and deterministic verification hooks.
- **Deterministic Security & Governance in Go:** Enforceable `T0_UNTRUSTED` → `T1_SANDBOXED` → `T2_PRIVILEGED` taint propagation, short-lived HMAC-SHA256 supervisor task tokens (`rmtt_...`), liveness-only public `/healthz`, max-hop/turn/ping-pong circuit breakers, and hard per-task USD spend caps.
- **Multi-User Cloud Hub, RBAC & Audit Log:** `relay-cloud` includes passwordless Email OTP + Magic Link auth, workspace roles (`owner` / `admin` / `member` / `viewer`) with auto-accepted email invites, persistent OAuth 2.1 + PKCE (`RFC 9728`/`8414`/`8707`), multi-workspace consent selection, revocable workspace tokens (`rmtk_...`) with `last_used_at`, activity alerts via Resend, and a full audit log.
- **Guided Onboarding, OS Service & Data Portability:** Embedded code-split React 19 Mission Control UI includes a **Guided Setup Checklist**, live local adapter probes, daemon presence indicators & missing-daemon warnings, one-click **Export Workspace JSON** (`/api/v1/export`), and `relayd service render|install` for Linux (`systemd --user`), macOS (`launchd`), and Windows (Task Scheduler).
- **Zero-Port-Forward Hybrid Sync:** `relayd` dials outbound to `relay-cloud` over Ed25519-authenticated WebSockets (`--workspaces auto` discovers all workspaces paired to the device) with optional AES-256-GCM end-to-end payload encryption.
- **Polyglot Adapter Ecosystem:** Zero-dependency TypeScript and Python stdio JSON-RPC 2.0 SDKs, `relayd adapter init` scaffolding (`ts` | `py` | `go`), and the 7-check `relay-conformance` test suite.

## Supported Transports & Drivers

| Transport / Preset | Wake Mode | Trust Tier | Notes |
| :--- | :--- | :--- | :--- |
| **Built-in CLI/RPC Presets** (`codex`, `zcode`, `muse`, `antigravity`) | `push_cli` / `push_rpc` | `T1_SANDBOXED` | Local execution inside isolated Git worktrees |
| **Custom CLI Runner** (`custom-cli`) | `push_cli` | Configurable | Bring any local CLI command |
| **Custom Webhook Runner** (`custom-webhook`) | `push_webhook` | Configurable | Trigger any external HTTP endpoint on wake |
| **Generic MCP Clients** (`mcp-generic`) | `pull_mcp_only` | `T0_UNTRUSTED` | Works with any remote or local MCP client (e.g. web assistants, IDEs) |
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
# Liveness probe:      http://127.0.0.1:4310/healthz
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

### 4. Probe, Scaffold, Inspect & Manage

```bash
./bin/relayd adapter probe
./bin/relayd adapter init my-agent --lang ts --out ./my-agent
./bin/relay-conformance --cmd node --args ./my-agent/adapter.mjs
./bin/relayd gate list --workspace default --status open
./bin/relayd gate resolve <gate_id> --decision approve --note "reviewed diff"
./bin/relayd status --workspace default
```

### 5. Self-Host `relay-cloud`, Connect `relayd` & Install as an OS Service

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

# Connect local relayd outbound (auto-discovers all workspaces paired to this device)
./bin/relayd serve --supervise --repo . --workspaces auto --cloud-url wss://hub.example.com/sync/ws

# Or preview / install relayd as a background service (systemd, launchd, or Windows Task Scheduler)
./bin/relayd service render --repo . --workspaces auto --cloud-url wss://hub.example.com/sync/ws
./bin/relayd service install --repo . --workspaces auto --cloud-url wss://hub.example.com/sync/ws
```

### 6. Export Workspace Data

Download a full JSON snapshot (agents, pinned decisions, tasks, artifacts, and up to 5,000 events) from **Agents & Connect → Export Workspace JSON** or via:

```bash
curl -fsSL "https://hub.example.com/api/v1/export?workspace=<ws_id>" -o relaymesh-backup.json
```

## Core MCP Tools (12)

| Tool | Purpose |
| :--- | :--- |
| `workspace_brief` | Compiles a bounded Scoped Brief (contract, pinned decisions, artifacts, unread delta, and required reporting instructions) |
| `task_create` | Creates a DAG task node with a structured Handoff Contract (`preferred_agent`, `required_capabilities`, `lane`) |
| `task_claim` | Atomically claims a task and returns a lease + fencing token |
| `task_complete` | Marks a task completed, runs verification hooks if configured, releases its lease, and unblocks DAG dependents |
| `task_fail` | Records a task failure (or requeues if `retryable=true`) and releases its lease |
| `artifact_read` | Reads a versioned Living Artifact (`@vN` or latest) |
| `artifact_patch` | Creates `v1` or patches `vN+1` with optimistic concurrency & SHA-256 hash |
| `lease_acquire` | Acquires a TTL advisory lease on a file/resource URI |
| `lease_release` | Releases an owned lease explicitly |
| `handoff_request` | Delegates work with automatic hop-limit, ping-pong & taint-boundary checks |
| `gate_escalate` | Pauses autonomy and opens a structured Human-on-the-Loop Gate |
| `thread_post` | Posts a concise coordination note, optional `lane` tag, or pinned decision |

## Repository Overview

```text
RelayMesh/
├── cmd/
│   ├── relayd/                    # Local static binary (MCP, supervisor, worktrees, service, sync, UI)
│   ├── relay-cloud/               # Cloud Hub binary (auth, RBAC, persistent OAuth 2.1 MCP, A2A, sync, UI)
│   └── relay-conformance/         # Black-box conformance test runner for external stdio adapters
├── sdks/
│   ├── ts-adapter-sdk/            # Zero-dep TypeScript stdio JSON-RPC 2.0 SDK + echo example
│   └── py-adapter-sdk/            # Zero-dep Python stdio JSON-RPC 2.0 SDK + echo example
├── internal/
│   ├── core/                      # EventEnvelope, HLC, policy/taint engine, brief compiler, digest
│   ├── store/                     # SQLite WAL blackboard/auth/OAuth/RBAC/audit + PostgreSQL relay
│   ├── adapter/ & adapters/       # AgentAdapter contract, RunMonitor, stdio JSON-RPC, custom & CLI drivers
│   ├── supervisor/                # Capability routing, wake-up dispatcher, run monitor, timeout, reaper
│   ├── service/                   # OS background service generator/installer (systemd, launchd, schtasks)
│   ├── mcpserver/ & cloudmcp/     # 12-tool MCP server + persistent OAuth 2.1 + PKCE + refresh tokens
│   ├── mail/                      # Zero-dep Resend email client (OTP, magic link, gate & activity alerts)
│   ├── demo/                      # Idempotent sample workflow seeder for /demo
│   └── api/, sync/, a2a/, worktree/, verifier/, security/, notify/, scaffold/, conformance/, webui/
├── ui/                            # Vite + React 19 + Tailwind v4 + React Flow Mission Control UI
├── schemas/                       # Canonical JSON Schemas (EventEnvelope, Adapter RPC)
├── examples/recipes/              # End-to-end local, hybrid, and debate/replay recipes
├── packaging/                     # Homebrew, Scoop, and Winget release manifest templates
├── docs/                          # Architecture, security model, and adapter authoring guides
├── CHANGELOG.md
├── PRIVACY.md
├── CONTRIBUTING.md
├── Dockerfile
└── docker-compose.yml
```

## Documentation & Trust

- [Architecture Guide](./docs/ARCHITECTURE.md)
- [Security Model](./docs/SECURITY.md)
- [Privacy & Data Boundary](./PRIVACY.md)
- [Writing an Adapter](./docs/WRITING_AN_ADAPTER.md)
- [Multi-Agent Recipes](./examples/recipes/README.md)
- [Changelog](./CHANGELOG.md)
- [Contributing](./CONTRIBUTING.md)

## License

Licensed under the [Apache License 2.0](./LICENSE).
