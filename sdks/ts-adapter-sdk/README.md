# `@relaymesh/adapter-sdk`

Zero-dependency TypeScript SDK for building external RelayMesh agent adapters over newline-delimited **stdio JSON-RPC 2.0** (`schemas/adapter-rpc.schema.json`).

## Quick Start

```ts
import { serveStdioAdapter, type Manifest } from "@relaymesh/adapter-sdk";

const manifest: Manifest = {
  id: "my-agent",
  adapter_name: "@community/adapter-my-agent",
  display_name: "My Agent",
  version: "0.1.0",
  wake_mode: "push_rpc",
  default_trust_tier: "T1_SANDBOXED",
  capabilities: ["code_edit"],
};

const runs = new Map<string, string>();

serveStdioAdapter({
  probe: () => ({ available: true, details: "ready" }),
  register: () => manifest,
  wake: (payload) => {
    const existing = runs.get(payload.wakeup_id);
    if (existing) return { accepted: true, run_ref: existing };
    const runRef = `run-${payload.wakeup_id}`;
    runs.set(payload.wakeup_id, runRef);
    return { accepted: true, run_ref: runRef };
  },
  cancel: (runRef) => {
    console.error(`cancel requested for ${runRef}`);
  },
  teardown: () => {
    runs.clear();
  },
});
```

## Rules

1. **Never write logs to `stdout`.** `stdout` carries strictly one JSON-RPC 2.0 message per line. Send diagnostics to `stderr`.
2. **Idempotent `wake`.** Re-sending the same `wakeup_id` must return the same `run_ref` without spawning duplicate runs.
3. **Safe `cancel` & `teardown`.** Unknown `run_ref` values must succeed cleanly; `teardown` releases resources and lets the process exit.

## Conformance Test

```bash
relay-conformance --cmd node --args sdks/ts-adapter-sdk/examples/echo-adapter.mjs
```
