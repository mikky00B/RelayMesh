#!/usr/bin/env node
/**
 * Self-contained RelayMesh echo adapter example (Node.js ESM, zero dependencies).
 * Implements the full 5-method stdio JSON-RPC 2.0 protocol defined in
 * schemas/adapter-rpc.schema.json with idempotent wakeup handling.
 *
 * Verify with:
 *   relay-conformance --cmd node --args sdks/ts-adapter-sdk/examples/echo-adapter.mjs
 */
import readline from "node:readline";

const MANIFEST = {
  id: "ts-echo",
  adapter_name: "@relaymesh/adapter-ts-echo",
  display_name: "TypeScript Echo Example Adapter",
  version: "0.1.0",
  wake_mode: "push_rpc",
  default_trust_tier: "T1_SANDBOXED",
  capabilities: ["echo", "example"],
  supports_worktrees: false,
  supports_streaming: false,
};

const wakeRuns = new Map();
const cancelled = new Set();

function send(msg) {
  process.stdout.write(JSON.stringify(msg) + "\n");
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });

rl.on("line", (rawLine) => {
  const line = rawLine.trim();
  if (!line) return;

  let req;
  try {
    req = JSON.parse(line);
  } catch (err) {
    send({ jsonrpc: "2.0", id: null, error: { code: -32700, message: String(err) } });
    return;
  }

  const id = req.id ?? null;
  const params = req.params ?? {};

  switch (req.method) {
    case "probe":
      send({ jsonrpc: "2.0", id, result: { adapter_id: MANIFEST.id, available: true, details: "ts-echo ready" } });
      break;
    case "register":
      send({ jsonrpc: "2.0", id, result: MANIFEST });
      break;
    case "wake": {
      const wakeupId = params.wakeup_id || "";
      if (!wakeupId) {
        send({ jsonrpc: "2.0", id, result: { accepted: false, fallback_reason: "missing wakeup_id" } });
        break;
      }
      let runRef = wakeRuns.get(wakeupId);
      if (!runRef) {
        runRef = `ts-echo-${wakeupId}`;
        wakeRuns.set(wakeupId, runRef);
        process.stderr.write(`[ts-echo] woke task=${params.task_id ?? ""} wakeup=${wakeupId}\n`);
      }
      send({ jsonrpc: "2.0", id, result: { accepted: true, run_ref: runRef } });
      break;
    }
    case "cancel":
      if (params.run_ref) cancelled.add(params.run_ref);
      send({ jsonrpc: "2.0", id, result: { ok: true } });
      break;
    case "teardown":
      wakeRuns.clear();
      cancelled.clear();
      send({ jsonrpc: "2.0", id, result: { ok: true } });
      rl.close();
      break;
    default:
      send({ jsonrpc: "2.0", id, error: { code: -32601, message: `Method not found: ${req.method}` } });
  }
});
