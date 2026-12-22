# `relaymesh-adapter-sdk`

Zero-dependency Python (`>=3.10`) SDK for building external RelayMesh agent adapters over newline-delimited **stdio JSON-RPC 2.0** (`schemas/adapter-rpc.schema.json`).

## Install (editable)

```bash
pip install -e sdks/py-adapter-sdk
```

## Quick Start

```python
from relaymesh_adapter import (
    AgentAdapter,
    Manifest,
    ProbeResult,
    WakeAck,
    WakePayload,
    serve_stdio_adapter,
)


class MyAdapter(AgentAdapter):
    def __init__(self) -> None:
        self._runs: dict[str, str] = {}
        self._manifest = Manifest(
            id="my-py-agent",
            adapter_name="@community/adapter-my-py-agent",
            display_name="My Python Agent",
            version="0.1.0",
            wake_mode="push_rpc",
            default_trust_tier="T1_SANDBOXED",
            capabilities=["code_edit"],
        )

    def probe(self) -> ProbeResult:
        return ProbeResult(available=True, adapter_id=self._manifest.id, details="ready")

    def register(self, config: dict) -> Manifest:
        return self._manifest

    def wake(self, payload: WakePayload) -> WakeAck:
        if payload.wakeup_id in self._runs:
            return WakeAck(accepted=True, run_ref=self._runs[payload.wakeup_id])
        run_ref = f"run-{payload.wakeup_id}"
        self._runs[payload.wakeup_id] = run_ref
        return WakeAck(accepted=True, run_ref=run_ref)


if __name__ == "__main__":
    serve_stdio_adapter(MyAdapter())
```

## Rules

1. **Always flush `stdout` and never log to `stdout`.** The SDK flushes every JSON-RPC response line; write diagnostics to `sys.stderr`.
2. **Idempotent `wake`.** Re-sending the same `wakeup_id` must return the same `run_ref`.
3. **Safe `cancel` & `teardown`.** Handle unknown `run_ref` values cleanly and release resources on `teardown`.

## Conformance Test

```bash
relay-conformance --cmd python --args sdks/py-adapter-sdk/examples/echo_adapter.py
```
