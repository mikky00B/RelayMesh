# Writing a RelayMesh Adapter

Any language that can read `stdin` and write `stdout` can implement a RelayMesh adapter using the newline-delimited **stdio JSON-RPC 2.0** protocol defined in [`schemas/adapter-rpc.schema.json`](../schemas/adapter-rpc.schema.json).

## 1. Scaffold a New Adapter

```bash
# TypeScript / Node.js (zero dependencies)
relayd adapter init my-agent --lang ts --out ./my-agent

# Python 3.10+ (zero dependencies)
relayd adapter init my-agent --lang py --out ./my-agent

# Go (stdlib only)
relayd adapter init my-agent --lang go --out ./my-agent
```

Or use the SDKs directly:
- TypeScript: [`sdks/ts-adapter-sdk`](../sdks/ts-adapter-sdk/README.md)
- Python: [`sdks/py-adapter-sdk`](../sdks/py-adapter-sdk/README.md)

## 2. The 5 Required JSON-RPC Methods

Every request is a single JSON line on `stdin`:

```json
{"jsonrpc":"2.0","id":1,"method":"probe","params":{}}
```

Every response is a single JSON line on `stdout`:

| Method | Purpose | Expected `result` |
| :--- | :--- | :--- |
| `probe` | Check if the agent harness is installed and reachable | `{"available": true, "details": "ready"}` |
| `register` | Return the adapter `Manifest` | `id`, `adapter_name`, `display_name`, `version`, `wake_mode`, `default_trust_tier` |
| `wake` | Start or idempotently acknowledge a task wake-up | `{"accepted": true, "run_ref": "..."}` or `{"accepted": false, "fallback_reason": "..."}` |
| `cancel` | Cancel an active `run_ref` (must succeed cleanly for unknown refs) | `{"ok": true}` |
| `teardown` | Release resources cleanly and exit | `{"ok": true}` |

## 3. Protocol Rules

1. **Keep `stdout` pure JSON-RPC.** Send all logs and debug messages to `stderr`.
2. **Always flush `stdout`.** Especially important in Python (`sys.stdout.flush()`).
3. **Make `wake` idempotent.** Re-sending the same `wakeup_id` must return the same `run_ref`.
4. **Return `fallback_reason` if declining a wake-up.** For `pull_mcp_only` agents, return `{"accepted": false, "fallback_reason": "pull_mcp_only"}`.
5. **Handle unknown `cancel` refs gracefully.** Never crash or return an error for an already-finished or nonexistent `run_ref`.

## 4. Verify with `relay-conformance`

```bash
# Built-in SDK examples
relay-conformance --cmd node --args sdks/ts-adapter-sdk/examples/echo-adapter.mjs
relay-conformance --cmd python --args sdks/py-adapter-sdk/examples/echo_adapter.py

# Machine-readable JSON output
relay-conformance --cmd node --args ./my-agent/adapter.mjs --json
```

All 7 checks must pass:
1. `manifest_valid`
2. `probe_responsive`
3. `register_roundtrip`
4. `wake_contract`
5. `wake_idempotency`
6. `cancel_safe`
7. `teardown_clean`

## 5. Add CI Verification

Copy [`.github/workflows/adapter-conformance-template.yml`](../.github/workflows/adapter-conformance-template.yml) into your adapter repository as `.github/workflows/conformance.yml` to verify every push and pull request automatically.
