#!/usr/bin/env python3
"""Self-contained RelayMesh echo adapter example (Python 3.10+, zero dependencies).

Verify with:
  relay-conformance --cmd python --args sdks/py-adapter-sdk/examples/echo_adapter.py
"""

from __future__ import annotations

import json
import sys

MANIFEST = {
    "id": "py-echo",
    "adapter_name": "@relaymesh/adapter-py-echo",
    "display_name": "Python Echo Example Adapter",
    "version": "0.1.0",
    "wake_mode": "push_rpc",
    "default_trust_tier": "T1_SANDBOXED",
    "capabilities": ["echo", "example"],
    "supports_worktrees": False,
    "supports_streaming": False,
}


def _send(msg: dict) -> None:
    sys.stdout.write(json.dumps(msg) + "\n")
    sys.stdout.flush()


def main() -> None:
    wake_runs: dict[str, str] = {}
    cancelled: set[str] = set()

    for raw_line in sys.stdin:
        line = raw_line.strip()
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
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"adapter_id": MANIFEST["id"], "available": True, "details": "py-echo ready"}})
        elif method == "register":
            _send({"jsonrpc": "2.0", "id": req_id, "result": MANIFEST})
        elif method == "wake":
            wakeup_id = str(params.get("wakeup_id", ""))
            if not wakeup_id:
                _send({"jsonrpc": "2.0", "id": req_id, "result": {"accepted": False, "fallback_reason": "missing wakeup_id"}})
                continue
            run_ref = wake_runs.get(wakeup_id)
            if not run_ref:
                run_ref = f"py-echo-{wakeup_id}"
                wake_runs[wakeup_id] = run_ref
                sys.stderr.write(f"[py-echo] woke task={params.get('task_id', '')} wakeup={wakeup_id}\n")
                sys.stderr.flush()
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"accepted": True, "run_ref": run_ref}})
        elif method == "cancel":
            run_ref = str(params.get("run_ref", ""))
            if run_ref:
                cancelled.add(run_ref)
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
        elif method == "teardown":
            wake_runs.clear()
            cancelled.clear()
            _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
            return
        else:
            _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32601, "message": f"Method not found: {method}"}})


if __name__ == "__main__":
    main()
