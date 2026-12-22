/**
 * Canonical TypeScript types matching schemas/adapter-rpc.schema.json.
 */

export type WakeMode = "push_rpc" | "push_cli" | "push_a2a" | "pull_mcp_only";

export type TrustTier = "T0_UNTRUSTED" | "T1_SANDBOXED" | "T2_PRIVILEGED";

export interface Manifest {
  id: string;
  adapter_name: string;
  display_name: string;
  version: string;
  wake_mode: WakeMode;
  default_trust_tier: TrustTier;
  capabilities?: string[];
  supports_worktrees?: boolean;
  supports_streaming?: boolean;
  max_context_tokens?: number;
}

export interface ProbeResult {
  adapter_id?: string;
  available: boolean;
  details?: string;
}

export interface WakePayload {
  wakeup_id: string;
  workspace_id: string;
  task_id: string;
  brief_markdown: string;
  brief_artifact_ref?: string;
  worktree_path?: string;
  mcp_url?: string;
  scoped_token?: string;
  timeout_ms?: number;
}

export interface WakeAck {
  accepted: boolean;
  run_ref?: string;
  fallback_reason?: string;
}

export interface AgentAdapter {
  probe(): Promise<ProbeResult> | ProbeResult;
  register(config: Record<string, unknown>): Promise<Manifest> | Manifest;
  wake(payload: WakePayload): Promise<WakeAck> | WakeAck;
  cancel(runRef: string): Promise<void> | void;
  teardown(): Promise<void> | void;
}
