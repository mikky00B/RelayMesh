import * as readline from "node:readline";
import type { AgentAdapter, WakePayload } from "./types.js";

interface RpcRequest {
  jsonrpc?: string;
  id?: string | number | null;
  method?: string;
  params?: Record<string, unknown>;
}

interface RpcResponse {
  jsonrpc: "2.0";
  id: string | number | null;
  result?: unknown;
  error?: { code: number; message: string };
}

function writeResponse(resp: RpcResponse): void {
  process.stdout.write(JSON.stringify(resp) + "\n");
}

/**
 * Serves a RelayMesh AgentAdapter over newline-delimited JSON-RPC 2.0 on stdin/stdout.
 *
 * IMPORTANT: Never write logs to stdout. Use console.error() / process.stderr for diagnostics.
 */
export function serveStdioAdapter(adapter: AgentAdapter): void {
  const rl = readline.createInterface({
    input: process.stdin,
    crlfDelay: Infinity,
  });

  rl.on("line", async (rawLine: string) => {
    const line = rawLine.trim();
    if (!line) return;

    let req: RpcRequest;
    try {
      req = JSON.parse(line) as RpcRequest;
    } catch (err) {
      writeResponse({
        jsonrpc: "2.0",
        id: null,
        error: { code: -32700, message: `Parse error: ${(err as Error).message}` },
      });
      return;
    }

    const id = req.id ?? null;
    if (req.jsonrpc !== "2.0" || typeof req.method !== "string") {
      writeResponse({
        jsonrpc: "2.0",
        id,
        error: { code: -32600, message: "Invalid JSON-RPC 2.0 request" },
      });
      return;
    }

    const params = (req.params ?? {}) as Record<string, unknown>;

    try {
      switch (req.method) {
        case "probe": {
          const result = await adapter.probe();
          writeResponse({ jsonrpc: "2.0", id, result });
          break;
        }
        case "register": {
          const result = await adapter.register(params);
          writeResponse({ jsonrpc: "2.0", id, result });
          break;
        }
        case "wake": {
          const result = await adapter.wake(params as unknown as WakePayload);
          writeResponse({ jsonrpc: "2.0", id, result });
          break;
        }
        case "cancel": {
          const runRef = typeof params.run_ref === "string" ? params.run_ref : "";
          await adapter.cancel(runRef);
          writeResponse({ jsonrpc: "2.0", id, result: { ok: true } });
          break;
        }
        case "teardown": {
          await adapter.teardown();
          writeResponse({ jsonrpc: "2.0", id, result: { ok: true } });
          rl.close();
          break;
        }
        default: {
          writeResponse({
            jsonrpc: "2.0",
            id,
            error: { code: -32601, message: `Method not found: ${req.method}` },
          });
        }
      }
    } catch (err) {
      writeResponse({
        jsonrpc: "2.0",
        id,
        error: { code: -32000, message: (err as Error)?.message ?? String(err) },
      });
    }
  });
}
