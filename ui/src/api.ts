import type { ArtifactVersion, AuthStatus, OverviewResponse } from './types';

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

export async function loginOperator(password: string): Promise<{ ok: boolean; user: string }> {
  const res = await fetch('/api/v1/auth/login', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ password }),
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

export async function fetchWorkspaces(): Promise<string[]> {
  const res = await fetch('/api/v1/workspaces', { credentials: 'same-origin' });
  if (!res.ok) return ['default'];
  const data = (await res.json()) as { workspaces?: string[] };
  return data.workspaces && data.workspaces.length > 0 ? data.workspaces : ['default'];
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
