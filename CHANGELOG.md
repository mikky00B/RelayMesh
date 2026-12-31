# Changelog

All notable changes to RelayMesh are documented in this file.
This project follows [Semantic Versioning](https://semver.org/).

## [v0.1.0] - 2026-12-31

First public release of **RelayMesh** — an open-source, hybrid, agent-agnostic multi-agent coordination platform.

### Highlights

- **Event-Sourced Blackboard & Scoped Briefs:** Append-only `events` ledger (pure-Go SQLite WAL locally, PostgreSQL for cloud relay) with UUIDv7 IDs, Hybrid Logical Clocks (HLC), and mandatory reporting instructions in every compiled brief.
- **Full Autonomous Wake-Up Lifecycle:** Dispatch, ack, `run_ref` monitoring, bounded output summaries, configurable `--run-timeout` (default `30m`), fallback thread replies, automatic lease release, and DAG unblocking.
- **Capability Routing & Custom Adapters:** Explicit seat validation (fails loudly instead of silently misrouting), capability-based seat matching (prefers `push` over `pull-only`), `custom-cli` and `custom-webhook` runners, plus zero-dependency TypeScript/Python stdio JSON-RPC 2.0 SDKs and the 7-check `relay-conformance` runner.
- **Multi-Workspace Auto-Discovery & Presence:** `relayd serve --workspaces auto` discovers and syncs all workspaces paired to the device, emits live heartbeats, and surfaces missing-daemon warnings in Mission Control.
- **Manager Mode, Pinned Decisions, Lanes & Digest:** First-class `is_manager` seat flag, UI decision pinning/unpinning, task & reply `lane` attribution, inline task message composer, reassign/cancel/nudge/retry controls, and one-click **Standup Digest** generation.
- **Multi-User RBAC, Persistent OAuth 2.1 & Audit Log:** Passwordless Email OTP + Magic Link auth (Resend), `owner` / `admin` / `member` / `viewer` workspace roles with auto-accepted invites, DB-backed OAuth 2.1 + PKCE (`RFC 9728`/`8414`/`8707`) with multi-workspace consent, revocable workspace tokens (`rmtk_...`) and device keys with `last_used_at`, and full workspace audit logs.
- **Security Hardening:** Verbatim Apache-2.0 `LICENSE`, liveness-only public `/healthz`, deterministic `T0` → `T1` → `T2` taint boundaries, short-lived HMAC-SHA256 supervisor task tokens (`rmtt_...`), 16 MiB WebSocket sync frame limit, and startup dual-store reconciliation.
- **Guided Onboarding, OS Service & Export:** `relayd service render|install` for Linux (`systemd --user`), macOS (`launchd`), and Windows (Task Scheduler); live local adapter probes in `GET /api/v1/agents`; Guided Setup Checklist in Mission Control; and downloadable `GET /api/v1/export` workspace JSON snapshots.
- **Code-Split Embedded Mission Control UI:** Vite + React 19 + Tailwind v4 + React Flow dashboard compiled directly into `relayd` and `relay-cloud` with artifact diff search, download, and "Promote to Decision".
