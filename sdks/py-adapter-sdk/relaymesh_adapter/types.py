"""Canonical dataclasses matching schemas/adapter-rpc.schema.json."""

from __future__ import annotations

from dataclasses import asdict, dataclass, field
from typing import Any, Literal

WakeMode = Literal["push_rpc", "push_cli", "push_a2a", "pull_mcp_only"]
TrustTier = Literal["T0_UNTRUSTED", "T1_SANDBOXED", "T2_PRIVILEGED"]


@dataclass
class Manifest:
    id: str
    adapter_name: str
    display_name: str
    version: str
    wake_mode: WakeMode
    default_trust_tier: TrustTier
    capabilities: list[str] = field(default_factory=list)
    supports_worktrees: bool = False
    supports_streaming: bool = False
    max_context_tokens: int = 0

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class ProbeResult:
    available: bool
    adapter_id: str = ""
    details: str = ""

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class WakePayload:
    wakeup_id: str
    workspace_id: str
    task_id: str
    brief_markdown: str
    brief_artifact_ref: str = ""
    worktree_path: str = ""
    mcp_url: str = ""
    scoped_token: str = ""
    timeout_ms: int = 0

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> "WakePayload":
        return cls(
            wakeup_id=str(data.get("wakeup_id", "")),
            workspace_id=str(data.get("workspace_id", "")),
            task_id=str(data.get("task_id", "")),
            brief_markdown=str(data.get("brief_markdown", "")),
            brief_artifact_ref=str(data.get("brief_artifact_ref", "")),
            worktree_path=str(data.get("worktree_path", "")),
            mcp_url=str(data.get("mcp_url", "")),
            scoped_token=str(data.get("scoped_token", "")),
            timeout_ms=int(data.get("timeout_ms", 0) or 0),
        )

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass
class WakeAck:
    accepted: bool
    run_ref: str = ""
    fallback_reason: str = ""

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)
