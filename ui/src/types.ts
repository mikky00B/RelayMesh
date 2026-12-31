export interface TaskSummary {
  task_id: string;
  title: string;
  state: string;
  assigned_agent: string;
  depends_on?: string[];
  hop_count: number;
  turn_count: number;
  cost_usd: number;
  tainted: boolean;
  branch?: string;
  wake_status?: string;
  wake_run_ref?: string;
  wake_duration_ms?: number;
  wake_summary?: string;
  contract: {
    goal: string;
    preferred_agent?: string;
    required_capabilities?: string[];
    lane?: string;
    budget?: {
      max_hops?: number;
      max_turns?: number;
      max_cost_usd?: number;
    };
  };
}

export interface TaskMessage {
  message_id: string;
  workspace_id: string;
  thread_id: string;
  task_id?: string;
  author_id: string;
  body: string;
  lane?: string;
  mentions?: string[];
  artifact_refs?: { artifact_id: string; version?: number }[];
  tainted: boolean;
  seq: number;
  ts?: string;
}

export interface ArtifactSummary {
  artifact_id: string;
  kind: string;
  title: string;
  latest_version: number;
  tainted: boolean;
}

export interface ArtifactVersion {
  artifact_id: string;
  kind: string;
  title: string;
  version: number;
  mime_type: string;
  patch_format: string;
  content: string;
  sha256: string;
  tainted: boolean;
  taint_sources?: string[];
}

export interface LeaseSummary {
  resource_uri: string;
  holder_id: string;
  task_id: string;
  fencing_token: number;
  expires_at: string;
}

export interface GateSummary {
  gate_id: string;
  task_id: string;
  reason: string;
  severity: string;
  status?: string;
  summary: string;
}

export interface AdapterManifest {
  id: string;
  adapter_name: string;
  display_name: string;
  version: string;
  wake_mode: string;
  default_trust_tier: string;
  capabilities?: string[];
}

export interface EventEnvelope {
  event_id: string;
  seq: number;
  workspace_id: string;
  task_id?: string;
  ts: string;
  hlc: string;
  actor: {
    kind: string;
    id: string;
    trust_tier: string;
  };
  taint: {
    tainted: boolean;
    sources: string[];
  };
  type: string;
  payload: Record<string, unknown>;
}

export interface WorkspaceAgent {
  workspace_id: string;
  agent_id: string;
  display_name: string;
  driver: string;
  wake_mode: string;
  trust_tier: string;
  role_prompt: string;
  capabilities: string[];
  command?: string;
  webhook_url?: string;
  is_manager?: boolean;
  created_at?: string;
}

export interface ProbeResult {
  adapter_id: string;
  available: boolean;
  details?: string;
}

export interface AgentsResponse {
  workspace_id: string;
  agents: WorkspaceAgent[];
  built_in_drivers: AdapterManifest[];
  probe_results?: ProbeResult[];
  public_url: string;
  mcp_url: string;
  sync_ws_url: string;
}

export interface UserDevice {
  device_id: string;
  owner_user_id: string;
  pubkey_b64: string;
  label: string;
  created_at: string;
  last_used_at?: string;
}

export interface OAuthGrant {
  client_id: string;
  client_name: string;
  workspace_id: string;
  scopes: string[];
  expires_at?: string;
  refresh_expires_at?: string;
  created_at: string;
  expired: boolean;
}

export interface WorkspaceToken {
  token_id: string;
  workspace_id: string;
  owner_user_id: string;
  name: string;
  token_prefix: string;
  created_at: string;
  last_used_at?: string;
}

export interface DaemonPresence {
  device_id: string;
  workspaces: string[];
  last_seen_at: string;
  online: boolean;
}

export interface DecisionSummary {
  decision_id: string;
  scope: string;
  statement: string;
  rationale?: string;
  supersedes_id?: string;
  seq: number;
  ts?: string;
}

export interface OverviewResponse {
  workspace_id: string;
  stats: {
    workspace_id: string;
    event_count: number;
    artifact_count: number;
    active_leases: number;
    open_gates: number;
    tasks_by_state: Record<string, number>;
  };
  tasks: TaskSummary[];
  artifacts: ArtifactSummary[];
  leases: LeaseSummary[];
  open_gates: GateSummary[];
  resolved_gates: GateSummary[];
  adapters: AdapterManifest[];
  workspace_agents?: WorkspaceAgent[];
  decisions?: DecisionSummary[];
  daemons?: DaemonPresence[];
  events: EventEnvelope[];
}

export interface WorkspaceItem {
  workspace_id: string;
  name: string;
  role?: string;
  readonly?: boolean;
  created_at?: string;
}

export interface WorkspaceDigest {
  workspace_id: string;
  generated_at: string;
  managers: string[];
  completed_count: number;
  failed_count: number;
  queued_count: number;
  running_count: number;
  open_gate_count: number;
  recent_completed: TaskSummary[];
  stuck_tasks: TaskSummary[];
  pinned_decisions: DecisionSummary[];
  markdown: string;
}

export interface WorkspaceMember {
  workspace_id: string;
  user_id: string;
  email: string;
  role: 'owner' | 'admin' | 'member' | 'viewer';
  invited_by?: string;
  created_at: string;
}

export interface WorkspaceInvite {
  invite_id: string;
  workspace_id: string;
  email: string;
  role: 'admin' | 'member' | 'viewer';
  invited_by: string;
  created_at: string;
  accepted_at?: string;
}

export interface AuditEntry {
  audit_id: string;
  workspace_id: string;
  actor_id: string;
  actor_email?: string;
  action: string;
  target?: string;
  detail?: string;
  created_at: string;
}

export interface AuthStatus {
  auth_enabled: boolean;
  email_auth_enabled?: boolean;
  password_auth_enabled?: boolean;
  authenticated: boolean;
  user: string;
  user_id?: string;
  email?: string;
  role?: 'admin' | 'member';
  default_workspace?: string;
  mode: 'local' | 'cloud';
  demo_workspace: string;
}
