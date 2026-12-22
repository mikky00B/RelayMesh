"""Newline-delimited stdio JSON-RPC 2.0 server for RelayMesh Python adapters."""

from __future__ import annotations

import json
import sys
from abc import ABC, abstractmethod
from typing import Any

from .types import Manifest, ProbeResult, WakeAck, WakePayload


class AgentAdapter(ABC):
    """Base contract for external Python RelayMesh adapters."""

    @abstractmethod
    def probe(self) -> ProbeResult:
        """Report whether the target agent harness is usable on this host."""

    @abstractmethod
    def register(self, config: dict[str, Any]) -> Manifest:
        """Return the adapter's static Manifest after applying optional config."""

    @abstractmethod
    def wake(self, payload: WakePayload) -> WakeAck:
        """Start or idempotently acknowledge a task wake-up."""

    def cancel(self, run_ref: str) -> None:
        """Cancel an in-flight run. Must be safe for unknown run_ref values."""

    def teardown(self) -> None:
        """Release resources cleanly before exiting."""


def _send(obj: dict[str, Any]) -> None:
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()


def _serialize(value: Any) -> Any:
    if hasattr(value, "to_dict"):
        return value.to_dict()
    return value


def serve_stdio_adapter(adapter: AgentAdapter) -> None:
    """Run the JSON-RPC 2.0 event loop over stdin/stdout.

    IMPORTANT: Never print logs to stdout. Write diagnostics to sys.stderr.
    """
    for raw_line in sys.stdin:
        line = raw_line.strip()
        if not line:
            continue

        try:
            req = json.loads(line)
        except json.JSONDecodeError as exc:
            _send({"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": f"Parse error: {exc}"}})
            continue

        req_id = req.get("id")
        method = req.get("method")
        if req.get("jsonrpc") != "2.0" or not isinstance(method, str):
            _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32600, "message": "Invalid JSON-RPC 2.0 request"}})
            continue

        params = req.get("params") or {}
        if not isinstance(params, dict):
            _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32602, "message": "params must be an object"}})
            continue

        try:
            if method == "probe":
                _send({"jsonrpc": "2.0", "id": req_id, "result": _serialize(adapter.probe())})
            elif method == "register":
                _send({"jsonrpc": "2.0", "id": req_id, "result": _serialize(adapter.register(params))})
            elif method == "wake":
                payload = WakePayload.from_dict(params)
                _send({"jsonrpc": "2.0", "id": req_id, "result": _serialize(adapter.wake(payload))})
            elif method == "cancel":
                adapter.cancel(str(params.get("run_ref", "")))
                _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
            elif method == "teardown":
                adapter.teardown()
                _send({"jsonrpc": "2.0", "id": req_id, "result": {"ok": True}})
                return
            else:
                _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32601, "message": f"Method not found: {method}"}})
        except Exception as exc:  # noqa: BLE001
            _send({"jsonrpc": "2.0", "id": req_id, "error": {"code": -32000, "message": str(exc)}})
