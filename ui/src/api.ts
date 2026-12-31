import type {
  AgentsResponse,
  ArtifactVersion,
  AuditEntry,
  AuthStatus,
  DecisionSummary,
  OAuthGrant,
  OverviewResponse,
  TaskMessage,
  UserDevice,
  WorkspaceAgent,
  WorkspaceDigest,
  WorkspaceInvite,
  WorkspaceItem,
  WorkspaceMember,
  WorkspaceToken,
} from './types';

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

async function readErrorMessage(res: Response): Promise<string> {
  const text = await res.text();
  try {
    const parsed = JSON.parse(text) as { error?: string };
    if (parsed.error) return parsed.error;
  } catch {
    // Plain text fallback
  }
  return text || `HTTP ${res.status}`;
}

export async function fetchAuthStatus(): Promise<AuthStatus> {
  const res = await fetch('/api/v1/auth/status', { credentials: 'same-origin' });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function loginOperator(password: string): Promise<{ ok: boolean; user: string; role?: string; default_workspace?: string }> {
  const res = await fetch('/api/v1/auth/login', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ password }),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function requestAuthCode(email: string): Promise<{ ok: boolean; email: string; expires_in_seconds: number }> {
  const res = await fetch('/api/v1/auth/request-code', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email }),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function verifyAuthCode(payload: {
  email?: string;
  code?: string;
  magic_token?: string;
}): Promise<{ ok: boolean; user: string; user_id: string; email: string; role: 'admin' | 'member'; default_workspace: string }> {
  const res = await fetch('/api/v1/auth/verify-code', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function logoutOperator(): Promise<void> {
  const res = await fetch('/api/v1/auth/logout', {
    method: 'POST',
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchWorkspaces(): Promise<{ workspaces: string[]; workspace_items: WorkspaceItem[] }> {
  const res = await fetch('/api/v1/workspaces', { credentials: 'same-origin' });
  if (!res.ok) return { workspaces: ['default'], workspace_items: [{ workspace_id: 'default', name: 'default' }] };
  const data = (await res.json()) as { workspaces?: string[]; workspace_items?: WorkspaceItem[] };
  const workspaces = data.workspaces ?? [];
  const workspace_items =
    data.workspace_items && data.workspace_items.length > 0
      ? data.workspace_items
      : workspaces.map((id) => ({ workspace_id: id, name: id }));
  return { workspaces, workspace_items };
}

export async function createWorkspace(name: string): Promise<WorkspaceItem> {
  const res = await fetch('/api/v1/workspaces', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name }),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function seedDemoWorkspace(workspaceId = 'demo'): Promise<{ workspace_id: string; already_seeded: boolean; event_count: number }> {
  const res = await fetch('/api/v1/demo/seed', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace_id: workspaceId }),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function fetchOverview(workspace: string): Promise<OverviewResponse> {
  const res = await fetch(`/api/v1/overview?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function fetchArtifactVersions(workspace: string, artifactId: string): Promise<ArtifactVersion[]> {
  const res = await fetch(
    `/api/v1/artifacts/${encodeURIComponent(artifactId)}/versions?workspace=${encodeURIComponent(workspace)}`,
    { credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function createTask(payload: {
  workspace_id: string;
  title: string;
  goal: string;
  preferred_agent?: string;
  required_capabilities?: string[];
  lane?: string;
  max_cost_usd?: number;
}): Promise<{ task_id: string }> {
  const res = await fetch('/api/v1/tasks', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function forkTask(
  taskId: string,
  payload: { workspace_id: string; mode: 'debate' | 'replay'; agents?: string[]; from_seq?: number }
): Promise<{ forked_task_ids: string[] }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/fork`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function fetchTaskMessages(workspace: string, taskId: string): Promise<TaskMessage[]> {
  const res = await fetch(
    `/api/v1/tasks/${encodeURIComponent(taskId)}/messages?workspace=${encodeURIComponent(workspace)}`,
    { credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as TaskMessage[] | { messages?: TaskMessage[] };
  if (Array.isArray(data)) return data;
  return data.messages ?? [];
}

export async function postTaskMessage(
  taskId: string,
  payload: {
    workspace_id: string;
    body: string;
    lane?: string;
    author_id?: string;
    pin_decision?: boolean;
    decision_scope?: string;
    rationale?: string;
  }
): Promise<{ ok: boolean; message_id: string }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/messages`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function pinDecision(payload: {
  workspace_id: string;
  scope: string;
  statement: string;
  rationale?: string;
  supersedes_id?: string;
}): Promise<DecisionSummary> {
  const res = await fetch('/api/v1/decisions', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function unpinDecision(workspace: string, decisionId: string): Promise<void> {
  const res = await fetch(
    `/api/v1/decisions/${encodeURIComponent(decisionId)}?workspace=${encodeURIComponent(workspace)}`,
    { method: 'DELETE', credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function completeTask(
  taskId: string,
  payload: { workspace_id: string; summary?: string; actor_id?: string }
): Promise<{ ok: boolean; event_id: string; seq: number; unblocked_task_ids: string[] }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/complete`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function retryTask(
  taskId: string,
  payload: { workspace_id: string; reason?: string; actor_id?: string }
): Promise<{ ok: boolean; event_id: string; seq: number }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/retry`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function reassignTask(
  taskId: string,
  payload: { workspace_id: string; agent_id: string; reason?: string; actor_id?: string }
): Promise<{ ok: boolean; event_id: string; seq: number; agent_id: string }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/reassign`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function cancelTask(
  taskId: string,
  payload: { workspace_id: string; reason?: string; actor_id?: string }
): Promise<{ ok: boolean; event_id: string; seq: number }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/cancel`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function nudgeTask(
  taskId: string,
  payload: { workspace_id: string; reason?: string; actor_id?: string }
): Promise<{ ok: boolean; event_id: string; seq: number }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/nudge`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function resolveGate(
  gateId: string,
  payload: { workspace_id: string; decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort'; note?: string }
): Promise<void> {
  const res = await fetch(`/api/v1/gates/${encodeURIComponent(gateId)}/resolve`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchAgents(workspace: string): Promise<AgentsResponse> {
  const res = await fetch(`/api/v1/agents?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function saveAgent(payload: {
  workspace_id: string;
  agent_id: string;
  display_name: string;
  driver: string;
  wake_mode?: string;
  trust_tier?: string;
  role_prompt?: string;
  capabilities?: string[];
  command?: string;
  webhook_url?: string;
  is_manager?: boolean;
}): Promise<WorkspaceAgent> {
  const res = await fetch('/api/v1/agents', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function deleteAgent(workspace: string, agentId: string): Promise<void> {
  const res = await fetch(
    `/api/v1/agents/${encodeURIComponent(agentId)}?workspace=${encodeURIComponent(workspace)}`,
    { method: 'DELETE', credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchTokens(workspace: string): Promise<WorkspaceToken[]> {
  const res = await fetch(`/api/v1/tokens?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as { tokens?: WorkspaceToken[] };
  return data.tokens ?? [];
}

export async function createToken(workspaceId: string, name: string): Promise<{ token: string; record: WorkspaceToken }> {
  const res = await fetch('/api/v1/tokens', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace_id: workspaceId, name }),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function deleteToken(workspace: string, tokenId: string): Promise<void> {
  const res = await fetch(
    `/api/v1/tokens/${encodeURIComponent(tokenId)}?workspace=${encodeURIComponent(workspace)}`,
    { method: 'DELETE', credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchDevices(): Promise<UserDevice[]> {
  const res = await fetch('/api/v1/devices', { credentials: 'same-origin' });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as { devices?: UserDevice[] };
  return data.devices ?? [];
}

export async function registerDevice(payload: { device_key: string; label?: string }): Promise<UserDevice> {
  const res = await fetch('/api/v1/devices', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function deleteDevice(deviceId: string): Promise<void> {
  const res = await fetch(`/api/v1/devices/${encodeURIComponent(deviceId)}`, {
    method: 'DELETE',
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchOAuthGrants(): Promise<OAuthGrant[]> {
  const res = await fetch('/api/v1/oauth/grants', { credentials: 'same-origin' });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as { grants?: OAuthGrant[] };
  return data.grants ?? [];
}

export async function revokeOAuthGrant(clientId: string): Promise<void> {
  const res = await fetch(`/api/v1/oauth/grants/${encodeURIComponent(clientId)}`, {
    method: 'DELETE',
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchDigest(workspace: string): Promise<WorkspaceDigest> {
  const res = await fetch(`/api/v1/digest?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function fetchMembers(workspace: string): Promise<{ members: WorkspaceMember[]; invites: WorkspaceInvite[] }> {
  const res = await fetch(`/api/v1/members?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as { members?: WorkspaceMember[]; invites?: WorkspaceInvite[] };
  return { members: data.members ?? [], invites: data.invites ?? [] };
}

export async function inviteMember(payload: {
  workspace_id: string;
  email: string;
  role: 'admin' | 'member' | 'viewer';
}): Promise<{ ok: boolean; invite: WorkspaceInvite; member?: WorkspaceMember }> {
  const res = await fetch('/api/v1/members/invite', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  return res.json();
}

export async function removeMember(workspace: string, targetId: string): Promise<void> {
  const res = await fetch(
    `/api/v1/members/${encodeURIComponent(targetId)}?workspace=${encodeURIComponent(workspace)}`,
    { method: 'DELETE', credentials: 'same-origin' }
  );
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
}

export async function fetchAuditLog(workspace: string): Promise<AuditEntry[]> {
  const res = await fetch(`/api/v1/audit?workspace=${encodeURIComponent(workspace)}`, {
    credentials: 'same-origin',
  });
  if (!res.ok) throw new ApiError(res.status, await readErrorMessage(res));
  const data = (await res.json()) as { entries?: AuditEntry[] };
  return data.entries ?? [];
}
