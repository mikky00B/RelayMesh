package scaffold

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// GenerateAdapter scaffolds a ready-to-run RelayMesh stdio JSON-RPC 2.0 adapter
// in outDir for the requested language ("ts", "py", or "go") and returns the
// absolute paths of the created files.
func GenerateAdapter(outDir, name, lang string) ([]string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !validNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid adapter name %q: use lowercase letters, digits, '-' or '_'", name)
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	if outDir == "" {
		outDir = name
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}

	var files map[string]string
	switch lang {
	case "ts", "typescript", "js", "node":
		files = tsFiles(name)
	case "py", "python":
		files = pyFiles(name)
	case "go", "golang":
		files = goFiles(name)
	default:
		return nil, fmt.Errorf("unsupported language %q: expected ts, py, or go", lang)
	}

	created := make([]string, 0, len(files))
	for rel, content := range files {
		full := filepath.Join(outDir, rel)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", full, err)
		}
		abs, _ := filepath.Abs(full)
		if abs != "" {
			created = append(created, abs)
		} else {
			created = append(created, full)
		}
	}
	return created, nil
}

func tsFiles(name string) map[string]string {
	pkg := fmt.Sprintf(`{
  "name": "@community/relaymesh-adapter-%s",
  "version": "0.1.0",
  "type": "module",
  "license": "Apache-2.0",
  "bin": {
    "relaymesh-adapter-%s": "./adapter.mjs"
  },
  "scripts": {
    "start": "node ./adapter.mjs"
  },
  "engines": {
    "node": ">=20.0.0"
  }
}
`, name, name)

	adapter := fmt.Sprintf(`#!/usr/bin/env node
import readline from "node:readline";

const MANIFEST = {
  id: %q,
  adapter_name: "@community/relaymesh-adapter-%s",
  display_name: %q,
  version: "0.1.0",
  wake_mode: "push_rpc",
  default_trust_tier: "T1_SANDBOXED",
  capabilities: ["custom"],
  supports_worktrees: false,
  supports_streaming: false,
};

const wakeRuns = new Map();

function send(msg) {
  process.stdout.write(JSON.stringify(msg) + "\n");
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (raw) => {
  const line = raw.trim();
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
      send({ jsonrpc: "2.0", id, result: { adapter_id: MANIFEST.id, available: true, details: "ready" } });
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
        runRef = %q + "-" + wakeupId;
        wakeRuns.set(wakeupId, runRef);
        // TODO: launch your agent run here. Log strictly to stderr.
        process.stderr.write("[%s] wake task=" + (params.task_id ?? "") + " run=" + runRef + "\n");
      }
      send({ jsonrpc: "2.0", id, result: { accepted: true, run_ref: runRef } });
      break;
    }
    case "cancel":
      // TODO: cancel active run if present; unknown run_ref must succeed cleanly.
      send({ jsonrpc: "2.0", id, result: { ok: true } });
      break;
    case "teardown":
      wakeRuns.clear();
      send({ jsonrpc: "2.0", id, result: { ok: true } });
      rl.close();
      break;
    default:
      send({ jsonrpc: "2.0", id, error: { code: -32601, message: "Method not found: " + req.method } });
  }
});
`, name, name, name, name, name)

	readme := fmt.Sprintf(`# RelayMesh Adapter: %s (TypeScript / Node.js)

Implements the RelayMesh stdio JSON-RPC 2.0 adapter protocol.

## Verify

`+"```bash"+`
relay-conformance --cmd node --args adapter.mjs
`+"```"+`

> Keep diagnostics on `+"`stderr`"+`; `+"`stdout`"+` must carry only newline-delimited JSON-RPC 2.0 frames.
`, name)

	return map[string]string{
		"package.json": pkg,
		"adapter.mjs":  adapter,
		"README.md":    readme,
	}
}

func pyFiles(name string) map[string]string {
	pyName := strings.ReplaceAll(name, "-", "_")
	pyproject := fmt.Sprintf(`[project]
name = "relaymesh-adapter-%s"
version = "0.1.0"
description = "RelayMesh stdio JSON-RPC 2.0 adapter for %s"
requires-python = ">=3.10"
dependencies = []
`, name, name)

	adapter := fmt.Sprintf(`#!/usr/bin/env python3
from __future__ import annotations

import json
import sys

MANIFEST = {
    "id": %q,
    "adapter_name": "@community/relaymesh-adapter-%s",
    "display_name": %q,
    "version": "0.1.0",
    "wake_mode": "push_rpc",
    "default_trust_tier": "T1_SANDBOXED",
    "capabilities": ["custom"],
    "supports_worktrees": False,
    "supports_streaming": False,
}


def _send(msg: dict) -> None:
    sys.stdout.write(json.dumps(msg) + "\n")
    sys.stdout.flush()


def main() -> None:
    wake_runs: dict[str, str] = {}
    for raw in sys.stdin:
        line = raw.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except json.JSONDecodeError as exc:
            _send({"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": str(exc)}})
            continue

        req_id = req.get("id")
        method = req.get("method")
        params = req.get("params") or {}

        if method == "probe":
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"adapter_id": MANIFEST["id"], "available": True, "details": "ready"}})
        elif method == "register":
            _send({"jsonrpc": "2.0", "id": req_id, "result": MANIFEST})
        elif method == "wake":
            wakeup_id = str(params.get("wakeup_id", ""))
            if not wakeup_id:
                _send({"jsonrpc": "2.0", "id": req_id, "result": {"accepted": False, "fallback_reason": "missing wakeup_id"}})
                continue
            run_ref = wake_runs.get(wakeup_id)
            if not run_ref:
                run_ref = f"%s-{wakeup_id}"
                wake_runs[wakeup_id] = run_ref
                # TODO: launch your agent run here. Log strictly to stderr.
                sys.stderr.write(f"[%s] wake task={params.get('task_id', '')} run={run_ref}\n")
                sys.stderr.flush()
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"accepted": True, "run_ref": run_ref}})
        elif method == "cancel":
            # TODO: cancel active run if present; unknown run_ref must succeed cleanly.
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
        elif method == "teardown":
            wake_runs.clear()
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
            return
        else:
            _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32601, "message": f"Method not found: {method}"}})


if __name__ == "__main__":
    main()
`, name, name, name, pyName, name)

	readme := fmt.Sprintf(`# RelayMesh Adapter: %s (Python)

Implements the RelayMesh stdio JSON-RPC 2.0 adapter protocol.

## Verify

`+"```bash"+`
relay-conformance --cmd python --args adapter.py
`+"```"+`

> Keep diagnostics on `+"`sys.stderr`"+` and always flush `+"`sys.stdout`"+`.
`, name)

	return map[string]string{
		"pyproject.toml": pyproject,
		"adapter.py":     adapter,
		"README.md":      readme,
	}
}

func goFiles(name string) map[string]string {
	gomod := fmt.Sprintf(`module relaymesh-adapter-%s

go 1.24
`, name)

	mainGo := fmt.Sprintf(`package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

type rpcRequest struct {
	JSONRPC string          `+"`json:\"jsonrpc\"`"+`
	ID      any             `+"`json:\"id\"`"+`
	Method  string          `+"`json:\"method\"`"+`
	Params  json.RawMessage `+"`json:\"params,omitempty\"`"+`
}

type rpcResponse struct {
	JSONRPC string `+"`json:\"jsonrpc\"`"+`
	ID      any    `+"`json:\"id\"`"+`
	Result  any    `+"`json:\"result,omitempty\"`"+`
	Error   *struct {
		Code    int    `+"`json:\"code\"`"+`
		Message string `+"`json:\"message\"`"+`
	} `+"`json:\"error,omitempty\"`"+`
}

var manifest = map[string]any{
	"id":                 %q,
	"adapter_name":       "@community/relaymesh-adapter-%s",
	"display_name":       %q,
	"version":            "0.1.0",
	"wake_mode":          "push_rpc",
	"default_trust_tier": "T1_SANDBOXED",
	"capabilities":       []string{"custom"},
	"supports_worktrees": false,
	"supports_streaming": false,
}

func send(resp rpcResponse) {
	b, _ := json.Marshal(resp)
	fmt.Fprintf(os.Stdout, "%%s\n", b)
}

func main() {
	wakeRuns := make(map[string]string)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			send(rpcResponse{JSONRPC: "2.0", ID: nil, Error: &struct {
				Code    int    `+"`json:\"code\"`"+`
				Message string `+"`json:\"message\"`"+`
			}{Code: -32700, Message: err.Error()}})
			continue
		}

		switch req.Method {
		case "probe":
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
				"adapter_id": manifest["id"],
				"available":  true,
				"details":    "ready",
			}})
		case "register":
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: manifest})
		case "wake":
			var p struct {
				WakeupID string `+"`json:\"wakeup_id\"`"+`
				TaskID   string `+"`json:\"task_id\"`"+`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.WakeupID == "" {
				send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
					"accepted":        false,
					"fallback_reason": "missing wakeup_id",
				}})
				continue
			}
			runRef, ok := wakeRuns[p.WakeupID]
			if !ok {
				runRef = %q + "-" + p.WakeupID
				wakeRuns[p.WakeupID] = runRef
				// TODO: launch your agent run here. Log strictly to stderr.
				fmt.Fprintf(os.Stderr, "[%s] wake task=%%s run=%%s\n", p.TaskID, runRef)
			}
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
				"accepted": true,
				"run_ref":  runRef,
			}})
		case "cancel":
			// TODO: cancel active run if present; unknown run_ref must succeed cleanly.
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"ok": true}})
		case "teardown":
			clear(wakeRuns)
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"ok": true}})
			return
		default:
			send(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &struct {
				Code    int    `+"`json:\"code\"`"+`
				Message string `+"`json:\"message\"`"+`
			}{Code: -32601, Message: "Method not found: " + req.Method}})
		}
	}
}
`, name, name, name, name, name)

	readme := fmt.Sprintf(`# RelayMesh Adapter: %s (Go)

Implements the RelayMesh stdio JSON-RPC 2.0 adapter protocol using only the Go standard library.

## Build & Verify

`+"```bash"+`
go build -o relaymesh-adapter-%s .
relay-conformance --cmd ./relaymesh-adapter-%s
`+"```"+`
`, name, name, name)

	return map[string]string{
		"go.mod":    gomod,
		"main.go":   mainGo,
		"README.md": readme,
	}
}
