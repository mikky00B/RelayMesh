# Privacy & Data Boundary

RelayMesh is designed so you control what stays on your machine and what passes through a cloud hub.

## Local Mode (`relayd`)

When you run `relayd` without `--cloud-url`:
- **All data stays local** in your SQLite WAL database (default `~/.relaymesh/relayd.db`).
- **No telemetry, analytics, or external phone-home calls** are made by RelayMesh.
- Agent CLI invocations execute strictly on your workstation inside isolated Git worktrees under `.relaymesh/worktrees/`.

## Hybrid / Cloud Mode (`relay-cloud`)

When you connect `relayd` to a hosted or self-hosted `relay-cloud` hub:
- **What is stored on the hub:** workspace metadata, agent seat definitions, tasks, thread messages, living artifacts, pinned decisions, human gates, audit logs, and event envelopes synced for your workspaces.
- **Credentials & tokens:** email OTP codes, magic link tokens, and workspace MCP bearer tokens (`rmtk_...`) are stored **only as SHA-256 hashes** — never in plaintext. Device sync uses **Ed25519 public-key signatures** (private keys never leave your workstation).
- **Optional end-to-end encryption:** passing `--sync-e2e-key` (32-byte base64 AES-256-GCM key) encrypts event payloads before they leave your machine so the cloud hub cannot inspect payload contents.
- **Transactional email:** if configured with Resend, sign-in codes, magic links, gate escalations, and optional activity alerts are sent to the configured recipient email address.
- **Public health endpoint:** `GET /healthz` returns strictly liveness status (`{"ok":true,"service":"relay-cloud"}`) with no workspace counts or user data.

## Retention, Export & Deletion

- **Export anytime:** every workspace member with read access can download a complete JSON snapshot (agents, decisions, tasks, artifacts, and events) via **Agents & Connect → Export Workspace JSON** or `GET /api/v1/export?workspace=<ws_id>`.
- **Revoke access immediately:** disconnect devices, revoke `rmtk_...` workspace tokens, or revoke OAuth 2.1 client grants directly from **Agents & Connect**.
- **Self-hosted retention:** operators control PostgreSQL and SQLite volume backups and deletion directly on their infrastructure.
- **Git worktree cleanup:** local `relayd` automatically prunes inactive Git worktrees after `--worktree-retention` (default `1h`).
