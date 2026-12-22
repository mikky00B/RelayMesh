import type { ArtifactVersion, OverviewResponse } from './types';

export async function fetchOverview(workspace: string): Promise<OverviewResponse> {
  const res = await fetch(`/api/v1/overview?workspace=${encodeURIComponent(workspace)}`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
}

export async function fetchArtifactVersions(workspace: string, artifactId: string): Promise<ArtifactVersion[]> {
  const res = await fetch(`/api/v1/artifacts/${encodeURIComponent(artifactId)}/versions?workspace=${encodeURIComponent(workspace)}`);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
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
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new Error(await res.text());
  return res.json();
}

export async function forkTask(
  taskId: string,
  payload: { workspace_id: string; mode: 'debate' | 'replay'; agents?: string[]; from_seq?: number }
): Promise<{ forked_task_ids: string[] }> {
  const res = await fetch(`/api/v1/tasks/${encodeURIComponent(taskId)}/fork`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new Error(await res.text());
  return res.json();
}

export async function resolveGate(
  gateId: string,
  payload: { workspace_id: string; decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort'; note?: string }
): Promise<void> {
  const res = await fetch(`/api/v1/gates/${encodeURIComponent(gateId)}/resolve`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) throw new Error(await res.text());
}
