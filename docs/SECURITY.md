# RelayMesh Security Model

RelayMesh enforces safety, loop prevention, and provenance tracking **deterministically in Go code** (`internal/core/` and `internal/security/`), never by trusting LLM prompts alone.

## Trust Tiers & Taint Propagation

Every actor and artifact carries one of three monotonic trust tiers:

| Tier | Description | Examples |
| :--- | :--- | :--- |
| `T0_UNTRUSTED` | External web content, pull-only web sessions, external A2A submissions | `chatgpt-web`, `a2a:external`, scraped pages |
| `T1_SANDBOXED` | Local coding agents operating inside isolated Git worktrees | `antigravity`, `codex`, `zcode`, `muse` |
| `T2_PRIVILEGED` | Shell/deploy/destructive operations or human-approved promotions | Release scripts, merge/push, production actions |

- When a task consumes `T0_UNTRUSTED` lineage, taint propagates forward via `taint_lineage`.
- Crossing a `T0_UNTRUSTED → T2_PRIVILEGED` boundary automatically pauses autonomy and opens a **`taint_boundary` Human Gate** requiring explicit review (`approve`, `reject`, `edit_and_resume`, or `abort`).

## Deterministic Circuit Breakers

- **Max Hops / Max Turns:** `EvaluateHandoff` blocks unbounded delegation chains.
- **Ping-Pong Deadlock Detection:** detects repetitive back-and-forth handoffs between agents and escalates to a Human Gate.
- **Run Timeouts:** the wake-up supervisor cancels stalled runs exceeding `--run-timeout` (default `30m`), emits `wakeup.failed` (`reason: "timeout"`), and releases active task leases.
- **Spend Caps:** `RecordTaskSpend` tracks cumulative USD cost per task and trips a hard `budget_exceeded` gate when exceeded.

## Multi-User Authentication & Workspace Isolation (`internal/api/auth.go`, `internal/store/sqlite/auth.go`)

- **Passwordless Email OTP + Magic Link (Resend):** generates cryptographically random 6-digit OTPs and 32-byte magic tokens, storing **only SHA-256 hashes** in `auth_challenges`.
  - 10-minute expiry, max 5 OTP verification attempts per challenge, constant-time hash comparison (`subtle.ConstantTimeCompare`), single-use consumption invalidating both OTP and Magic Link together.
  - Per-IP and per-email sliding-window rate limits on code requests (`10` per IP / `5` per email per 10 minutes) and login failure throttling.
- **Session Cookies:** signed HMAC-SHA256 cookies (`relaymesh_session`) with 7-day TTL and `HttpOnly; SameSite=Lax; Secure` attributes (with `Secure` set automatically over HTTPS).
- **Per-User Workspace Isolation:**
  - Public sign-up accounts receive role `member` and an isolated personal workspace (`ws_*`).
  - `member` requests are strictly scoped to workspaces owned in `user_workspaces` (plus read-only `GET` access to `/demo`); reading or mutating `default`, `/demo` writes, or another user's workspace returns `403 Forbidden` across all REST endpoints (including task thread messages, manual task completion, and task retry) and all 12 MCP tools (`WorkspaceAuthorizer`).
  - Optional `RELAYCLOUD_ADMIN_EMAIL` and `RELAYCLOUD_UI_PASSWORD` provide operator/admin access.

## Scoped Per-Task Tokens (`internal/security/task_token.go`, `internal/security/tokens.go`)

- `relayd serve` generates an ephemeral 32-byte HMAC secret at startup. Every wake-up dispatched by the supervisor carries a short-lived HMAC-SHA256 task token (`rmtt_<payload>.<sig>`) bound to `(workspace_id, task_id, agent_id, exp)`. When presented as `Authorization: Bearer rmtt_...` on local `/mcp`, middleware verifies the signature and expiry using `hmac.Equal` and enforces the token's workspace scope across all 12 MCP tools.
- `TokenManager` (`internal/security/tokens.go`) also provides general HMAC-SHA256 tokens (`rmt_<payload>.<sig>`) bound to `sub`, `ws`, `tid`, `tier`, and `exp`.

## Prompt-Injection Schema Sanitizer (`internal/security/sanitizer.go`)

Before `T0_UNTRUSTED` JSON outputs cross into privileged steps, `SanitizeJSON`:
- Strips unknown keys not declared in the strict `FieldRule` schema.
- Enforces `type`, `required`, `max_len`, `pattern`, and `allowed_values`.
- Rejects known prompt-injection markers (e.g. `ignore previous instructions`, `<system>`, `system prompt:`, `\nassistant:`, `\nsystem:`).

## Hybrid Sync & Transport Security

- **Zero inbound ports** on developer laptops: `relayd` dials outbound to `relay-cloud`.
- **Ed25519 device signatures** authenticate WebSocket sync sessions. Self-service registered keys in `user_devices` reject hijacking of any `device_id` already owned by another account.
- **Optional AES-256-GCM E2E encryption** (`--sync-e2e-key`) encrypts event payloads end-to-end before leaving the local daemon.
- **Interactive OAuth 2.1 + PKCE (S256) Consent & Workspace Scoping** (`RFC 9728` / `RFC 8414` / `RFC 8707`):
  - Unauthenticated `/oauth/authorize` requests redirect to `/app?next=/oauth/authorize...` (validated strictly against same-origin `/oauth/authorize` prefix to prevent open redirects).
  - Authenticated users approve or deny access on a CSRF-protected (`X-Frame-Options: DENY`) consent screen and bind the grant either to one or more specific workspaces (checkbox selector) or to all workspaces they own.
  - Clients persist in `oauth_clients`; **SHA-256 hashes** of 24h access tokens (`rmat_...`) and 90-day rotating refresh tokens (`rmrt_...`) persist in `oauth_tokens` along with bound `user_id` and `workspace_id`, and reused rotated refresh tokens are rejected (`400`).
  - Active OAuth grants can be inspected (with expiry status) and revoked immediately from **Agents & Connect** (`GET/DELETE /api/v1/oauth/grants`), reading directly from the database so revocations take effect without waiting for cache expiration.
- **Public Health Probes (`/healthz`):** both `relay-cloud` and `relayd` expose liveness-only responses (`{"ok":true,"service":"..."}`) without leaking workspace event counts or internal diagnostics.
- **Scoped Workspace MCP Tokens (`rmtk_...`):** shown once at creation, stored as SHA-256 hashes in `workspace_tokens`, enforced on every MCP tool invocation so tokens cannot read or mutate other tenants' workspaces, and revocable per workspace from **Agents & Connect**.
- **Stdio cleanliness:** `relayd mcp` and external adapters log strictly to `stderr`; never emit diagnostics to `stdout`.

## Reporting Vulnerabilities

If you discover a security vulnerability, please open a private security advisory on GitHub instead of posting a public issue.
