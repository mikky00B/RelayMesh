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
- **Spend Caps:** `RecordTaskSpend` tracks cumulative USD cost per task and trips a hard `budget_exceeded` gate when exceeded.

## Scoped Per-Task Tokens (`internal/security/tokens.go`)

`TokenManager` mints short-lived HMAC-SHA256 tokens (`rmt_<payload>.<sig>`) bound strictly to:
- `sub` (agent subject)
- `ws` (workspace ID)
- `tid` (task ID)
- `tier` (trust tier)
- `exp` (expiration timestamp, default 30m)

Verification rejects mismatched workspace/task scopes, expired tokens, and tampered signatures using constant-time `hmac.Equal`.

## Prompt-Injection Schema Sanitizer (`internal/security/sanitizer.go`)

Before `T0_UNTRUSTED` JSON outputs cross into privileged steps, `SanitizeJSON`:
- Strips unknown keys not declared in the strict `FieldRule` schema.
- Enforces `type`, `required`, `max_len`, `pattern`, and `allowed_values`.
- Rejects known prompt-injection markers (e.g. `ignore previous instructions`, `<system>`, `system prompt:`, `\nassistant:`, `\nsystem:`).

## Hybrid Sync & Transport Security

- **Zero inbound ports** on developer laptops: `relayd` dials outbound to `relay-cloud`.
- **Ed25519 device signatures** authenticate WebSocket sync sessions.
- **Optional AES-256-GCM E2E encryption** (`--sync-e2e-key`) encrypts event payloads end-to-end before leaving the local daemon.
- **OAuth 2.1 + PKCE (S256)** with `RFC 9728` / `RFC 8414` / `RFC 8707` protects remote Streamable HTTP MCP endpoints.
- **Stdio cleanliness:** `relayd mcp` and external adapters log strictly to `stderr`; never emit diagnostics to `stdout`.

## Reporting Vulnerabilities

If you discover a security vulnerability, please open a private security advisory on GitHub instead of posting a public issue.
