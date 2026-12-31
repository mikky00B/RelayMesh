import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Background,
  BackgroundVariant,
  Controls,
  Handle,
  Position,
  ReactFlow,
  type Edge,
  type Node,
  type NodeProps,
} from '@xyflow/react';
import {
  AlertTriangle,
  Ban,
  BellRing,
  CheckCircle2,
  GitFork,
  MessageSquare,
  Plus,
  RotateCcw,
  Send,
  ShieldAlert,
  UserCheck,
  X,
} from 'lucide-react';
import {
  cancelTask,
  completeTask,
  fetchTaskMessages,
  nudgeTask,
  postTaskMessage,
  reassignTask,
  retryTask,
} from '../api';
import type { EventEnvelope, GateSummary, TaskMessage, TaskSummary, WorkspaceAgent } from '../types';

interface Props {
  workspace: string;
  tasks: TaskSummary[];
  agents?: WorkspaceAgent[];
  events?: EventEnvelope[];
  openGates: GateSummary[];
  onForkDebate: (taskId: string) => Promise<void> | void;
  onNewTask: () => void;
  onOpenGates: () => void;
  onSeedDemo?: () => void;
  onRefresh?: () => Promise<void> | void;
  onNotify?: (msg: string) => void;
  readOnly?: boolean;
}

const STATE_META: Record<string, { dot: string; pill: string; label: string }> = {
  queued: {
    dot: 'bg-zinc-400',
    pill: 'bg-zinc-800/80 text-zinc-300 border-zinc-700',
    label: 'queued',
  },
  leased: {
    dot: 'bg-sky-400',
    pill: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
    label: 'leased',
  },
  running: {
    dot: 'bg-sky-400 rm-live-dot',
    pill: 'bg-sky-500/15 text-sky-300 border-sky-500/35',
    label: 'running',
  },
  verifying: {
    dot: 'bg-violet-400 rm-live-dot',
    pill: 'bg-violet-500/15 text-violet-300 border-violet-500/35',
    label: 'verifying',
  },
  input_required: {
    dot: 'bg-amber-400',
    pill: 'bg-amber-500/15 text-amber-300 border-amber-500/40',
    label: 'input required',
  },
  completed: {
    dot: 'bg-emerald-400',
    pill: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35',
    label: 'completed',
  },
  failed: {
    dot: 'bg-red-400',
    pill: 'bg-red-500/15 text-red-300 border-red-500/35',
    label: 'failed',
  },
  cancelled: {
    dot: 'bg-zinc-500',
    pill: 'bg-zinc-800 text-zinc-400 border-zinc-700',
    label: 'cancelled',
  },
};

const WAKE_META: Record<string, { label: string; cls: string }> = {
  dispatched: { label: 'dispatched', cls: 'text-zinc-300 bg-zinc-800/80 border-zinc-700' },
  acked: { label: 'acked', cls: 'text-sky-300 bg-sky-500/15 border-sky-500/35' },
  running: { label: 'running', cls: 'text-sky-300 bg-sky-500/15 border-sky-500/35' },
  completed: { label: 'completed', cls: 'text-emerald-300 bg-emerald-500/15 border-emerald-500/35' },
  failed: { label: 'failed', cls: 'text-red-300 bg-red-500/15 border-red-500/35' },
  timed_out: { label: 'timed out', cls: 'text-red-300 bg-red-500/15 border-red-500/40' },
  fallback: { label: 'fallback', cls: 'text-amber-300 bg-amber-500/15 border-amber-500/40' },
};

function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return '';
  if (ms < 1000) return `${ms}ms`;
  const s = ms / 1000;
  if (s < 60) return `${s.toFixed(1)}s`;
  const m = Math.floor(s / 60);
  const rem = Math.round(s % 60);
  return `${m}m ${rem}s`;
}

type TaskNodeData = {
  task: TaskSummary;
  selected: boolean;
  onSelect: (taskId: string) => void;
};

function TaskNode({ data }: NodeProps<Node<TaskNodeData>>) {
  const { task, selected, onSelect } = data;
  const meta = STATE_META[task.state] ?? STATE_META.queued;
  const wake = task.wake_status ? WAKE_META[task.wake_status] : undefined;
  const borderClass = selected
    ? 'border-zinc-400 shadow-[0_0_0_1px_rgba(250,250,250,0.18)]'
    : task.wake_status === 'failed' || task.wake_status === 'timed_out'
      ? 'border-red-500/55'
      : task.tainted || task.wake_status === 'fallback'
        ? 'border-amber-500/55'
        : 'border-zinc-800 hover:border-zinc-600';

  return (
    <div
      role="button"
      tabIndex={0}
      onClick={() => onSelect(task.task_id)}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onSelect(task.task_id);
        }
      }}
      className={`rm-btn w-[280px] rounded-xl border bg-[#111114] p-3.5 text-left cursor-pointer ${borderClass}`}
      style={{ boxShadow: '0 8px 24px rgba(0, 0, 0, 0.35)' }}
    >
      <Handle type="target" position={Position.Left} />
      <div className="space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[10px] font-medium ${meta.pill}`}
          >
            <span className={`h-1.5 w-1.5 rounded-full ${meta.dot}`} />
            {meta.label}
          </span>
          {task.contract?.lane && (
            <span className="inline-flex items-center rounded-full border border-sky-500/35 bg-sky-500/10 px-2 py-0.5 font-mono text-[10px] text-sky-300">
              lane: {task.contract.lane}
            </span>
          )}
          {task.tainted && (
            <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 text-[10px] font-semibold text-amber-300">
              <AlertTriangle className="h-2.5 w-2.5" />
              T0 TAINT
            </span>
          )}
        </div>

        <div className="space-y-1">
          <div className="text-[13px] font-semibold text-zinc-50 leading-snug line-clamp-2">
            {task.title}
          </div>
          <div className="text-[11px] text-zinc-400 leading-relaxed line-clamp-2">
            {task.contract?.goal}
          </div>
        </div>

        <div className="flex items-center justify-between gap-2 pt-2 border-t border-zinc-800/80 text-[11px] tabular-nums">
          <span className="font-medium text-zinc-200 truncate">
            {task.assigned_agent || task.contract?.preferred_agent || 'unassigned'}
          </span>
          <span className="text-zinc-500 whitespace-nowrap font-mono text-[10px]">
            h:{task.hop_count} · t:{task.turn_count} · ${task.cost_usd.toFixed(2)}
          </span>
        </div>

        {wake && (
          <div className="space-y-1 pt-1.5 border-t border-zinc-800/60 text-[10px] tabular-nums">
            <div className="flex items-center justify-between gap-2">
              <span className={`inline-flex items-center rounded-full border px-1.5 py-0.5 font-medium ${wake.cls}`}>
                wake: {wake.label}
              </span>
              <span className="font-mono text-zinc-500 truncate">
                {formatDuration(task.wake_duration_ms) || (task.wake_run_ref ? task.wake_run_ref.slice(0, 14) : '')}
              </span>
            </div>
            {(task.wake_status === 'failed' || task.wake_status === 'timed_out' || task.wake_status === 'fallback') && task.wake_summary && (
              <div
                className={`truncate font-mono text-[10px] ${
                  task.wake_status === 'fallback' ? 'text-amber-300/90' : 'text-red-300/90'
                }`}
              >
                {task.wake_summary}
              </div>
            )}
          </div>
        )}
      </div>
      <Handle type="source" position={Position.Right} />
    </div>
  );
}

const nodeTypes = { taskNode: TaskNode };

/**
 * Computes topological columns from depends_on so upstream tasks sit left
 * and dependent/forked siblings stack cleanly vertically.
 */
function layoutDAG(tasks: TaskSummary[]): Map<string, { x: number; y: number }> {
  const byId = new Map(tasks.map((t) => [t.task_id, t]));
  const depthCache = new Map<string, number>();
  const visiting = new Set<string>();

  const getDepth = (id: string): number => {
    if (depthCache.has(id)) return depthCache.get(id)!;
    if (visiting.has(id)) return 0; // cycle guard
    visiting.add(id);
    const t = byId.get(id);
    let maxParent = -1;
    if (t?.depends_on) {
      for (const dep of t.depends_on) {
        if (byId.has(dep)) {
          maxParent = Math.max(maxParent, getDepth(dep));
        }
      }
    }
    visiting.delete(id);
    const depth = maxParent + 1;
    depthCache.set(id, depth);
    return depth;
  };

  // Preserve chronological insertion order within each depth column
  const ordered = [...tasks].reverse();
  const columns = new Map<number, TaskSummary[]>();
  for (const t of ordered) {
    const d = getDepth(t.task_id);
    const arr = columns.get(d) ?? [];
    arr.push(t);
    columns.set(d, arr);
  }

  const maxRows = Math.max(1, ...Array.from(columns.values()).map((c) => c.length));
  const colGap = 350;
  const rowGap = 188;
  const positions = new Map<string, { x: number; y: number }>();

  for (const [col, items] of columns.entries()) {
    const colHeight = (items.length - 1) * rowGap;
    const totalHeight = (maxRows - 1) * rowGap;
    const yOffset = (totalHeight - colHeight) / 2;
    items.forEach((t, row) => {
      positions.set(t.task_id, {
        x: col * colGap + 40,
        y: row * rowGap + yOffset + 40,
      });
    });
  }
  return positions;
}

function formatHumanTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export function TaskDAG({
  workspace,
  tasks,
  agents = [],
  events = [],
  openGates,
  onForkDebate,
  onNewTask,
  onOpenGates,
  onSeedDemo,
  onRefresh,
  onNotify,
  readOnly,
}: Props) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [forkingId, setForkingId] = useState<string | null>(null);
  const [completingId, setCompletingId] = useState<string | null>(null);
  const [retryingId, setRetryingId] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState<string>('');
  const [reassignTarget, setReassignTarget] = useState<string>('');
  const [replyBody, setReplyBody] = useState<string>('');
  const [replyLane, setReplyLane] = useState<string>('');
  const [replyPin, setReplyPin] = useState<boolean>(false);
  const [sendingReply, setSendingReply] = useState<boolean>(false);
  const [actionError, setActionError] = useState<string>('');

  const [messages, setMessages] = useState<TaskMessage[]>([]);
  const [messagesLoading, setMessagesLoading] = useState<boolean>(false);
  const [messagesError, setMessagesError] = useState<string>('');

  const selectedTask = useMemo(
    () => tasks.find((t) => t.task_id === selectedId) ?? null,
    [tasks, selectedId]
  );

  const selectedTaskId = selectedTask?.task_id ?? '';
  const selectedTaskState = selectedTask?.state ?? '';
  const selectedTaskTurns = selectedTask?.turn_count ?? 0;
  const selectedTaskWake = selectedTask?.wake_status ?? '';

  const loadMessages = useCallback(async (ws: string, taskId: string, signal?: { cancelled: boolean }) => {
    if (!ws || !taskId) return;
    setMessagesLoading(true);
    setMessagesError('');
    try {
      const items = await fetchTaskMessages(ws, taskId);
      if (!signal?.cancelled) {
        setMessages(items);
      }
    } catch (err) {
      if (!signal?.cancelled) {
        setMessagesError(err instanceof Error ? err.message : 'Failed to load task thread');
      }
    } finally {
      if (!signal?.cancelled) {
        setMessagesLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    setActionError('');
    setReassignTarget(selectedTask?.assigned_agent || selectedTask?.contract?.preferred_agent || '');
    if (!selectedTaskId || !workspace) {
      setMessages([]);
      setMessagesError('');
      setMessagesLoading(false);
      return;
    }
    const signal = { cancelled: false };
    void loadMessages(workspace, selectedTaskId, signal);
    return () => {
      signal.cancelled = true;
    };
  }, [workspace, selectedTaskId, selectedTaskState, selectedTaskTurns, selectedTaskWake, loadMessages]);

  const taskGates = useMemo(
    () => (selectedTask ? openGates.filter((g) => g.task_id === selectedTask.task_id) : []),
    [openGates, selectedTask]
  );

  const taskTimeline = useMemo(() => {
    if (!selectedTaskId) return [];
    return events
      .filter((e) => e.task_id === selectedTaskId || (e.payload && e.payload.task_id === selectedTaskId))
      .slice(-12);
  }, [events, selectedTaskId]);

  const handleSendReply = async (e: React.FormEvent) => {
    e.preventDefault();
    if (readOnly || !workspace || !selectedTaskId || !replyBody.trim() || sendingReply) return;
    setSendingReply(true);
    setActionError('');
    try {
      await postTaskMessage(selectedTaskId, {
        workspace_id: workspace,
        body: replyBody.trim(),
        lane: replyLane.trim() || undefined,
        pin_decision: replyPin,
        decision_scope: 'task',
      });
      setReplyBody('');
      setReplyLane('');
      setReplyPin(false);
      onNotify?.(replyPin ? 'Posted reply and pinned decision' : 'Posted reply to task thread');
      await Promise.all([loadMessages(workspace, selectedTaskId), onRefresh?.()]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to post message');
    } finally {
      setSendingReply(false);
    }
  };

  const { nodes, edges } = useMemo(() => {
    const positions = layoutDAG(tasks);
    const taskIds = new Set(tasks.map((t) => t.task_id));

    const n: Node<TaskNodeData>[] = tasks.map((t) => ({
      id: t.task_id,
      type: 'taskNode',
      position: positions.get(t.task_id) ?? { x: 40, y: 40 },
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      data: {
        task: t,
        selected: t.task_id === selectedId,
        onSelect: (id) => setSelectedId((prev) => (prev === id ? null : id)),
      },
    }));

    const e: Edge[] = [];
    for (const t of tasks) {
      for (const dep of t.depends_on ?? []) {
        if (!taskIds.has(dep)) continue;
        const isHot = t.state === 'running' || t.state === 'verifying';
        const isPaused = t.state === 'input_required';
        e.push({
          id: `${dep}->${t.task_id}`,
          source: dep,
          target: t.task_id,
          type: 'smoothstep',
          animated: isHot,
          style: {
            stroke: isPaused ? '#f59e0b' : isHot ? '#38bdf8' : '#3f3f46',
            strokeWidth: isHot || isPaused ? 1.75 : 1.5,
          },
        });
      }
    }
    return { nodes: n, edges: e };
  }, [tasks, selectedId]);

  const handleFork = async (taskId: string) => {
    setActionError('');
    setForkingId(taskId);
    try {
      await onForkDebate(taskId);
    } finally {
      setForkingId(null);
    }
  };

  const handleComplete = async (taskId: string) => {
    if (readOnly || !workspace) return;
    setActionError('');
    setCompletingId(taskId);
    try {
      const res = await completeTask(taskId, {
        workspace_id: workspace,
        summary: 'Completed from Mission Control',
      });
      const unblockedCount = res.unblocked_task_ids?.length ?? 0;
      onNotify?.(
        unblockedCount > 0
          ? `Task completed (unblocked ${unblockedCount} dependent task${unblockedCount > 1 ? 's' : ''})`
          : 'Task marked completed'
      );
      await Promise.all([onRefresh?.(), loadMessages(workspace, taskId)]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to complete task');
    } finally {
      setCompletingId(null);
    }
  };

  const handleRetry = async (taskId: string) => {
    if (readOnly || !workspace) return;
    setActionError('');
    setRetryingId(taskId);
    try {
      await retryTask(taskId, {
        workspace_id: workspace,
        reason: 'Manual retry from Mission Control',
      });
      onNotify?.('Task requeued for execution');
      await Promise.all([onRefresh?.(), loadMessages(workspace, taskId)]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to retry task');
    } finally {
      setRetryingId(null);
    }
  };

  const handleReassign = async (taskId: string) => {
    if (readOnly || !workspace || !reassignTarget) return;
    setActionError('');
    setBusyAction('reassign');
    try {
      await reassignTask(taskId, {
        workspace_id: workspace,
        agent_id: reassignTarget,
        reason: `Reassigned to ${reassignTarget} from Mission Control`,
      });
      onNotify?.(`Reassigned task to ${reassignTarget}`);
      await Promise.all([onRefresh?.(), loadMessages(workspace, taskId)]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to reassign task');
    } finally {
      setBusyAction('');
    }
  };

  const handleNudge = async (taskId: string) => {
    if (readOnly || !workspace) return;
    setActionError('');
    setBusyAction('nudge');
    try {
      await nudgeTask(taskId, {
        workspace_id: workspace,
        reason: 'Manual nudge from Mission Control',
      });
      onNotify?.('Nudged seat and requeued task');
      await Promise.all([onRefresh?.(), loadMessages(workspace, taskId)]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to nudge task');
    } finally {
      setBusyAction('');
    }
  };

  const handleCancel = async (taskId: string) => {
    if (readOnly || !workspace) return;
    setActionError('');
    setBusyAction('cancel');
    try {
      await cancelTask(taskId, {
        workspace_id: workspace,
        reason: 'Cancelled from Mission Control',
      });
      onNotify?.('Task cancelled');
      await Promise.all([onRefresh?.(), loadMessages(workspace, taskId)]);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Failed to cancel task');
    } finally {
      setBusyAction('');
    }
  };

  if (tasks.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center h-[540px] rounded-xl border border-dashed border-zinc-800 bg-[#111114]/60 text-center p-8">
        <div className="h-10 w-10 rounded-lg border border-zinc-800 bg-[#18181b] flex items-center justify-center mb-3 text-zinc-400">
          <GitFork className="h-5 w-5" />
        </div>
        <p className="text-sm font-semibold text-zinc-100 mb-1">No tasks in this workspace yet</p>
        <p className="text-xs text-zinc-400 max-w-sm mb-5 leading-relaxed">
          Create a task here to seed the Blackboard DAG, or connect Antigravity, Codex, ZCode, or ChatGPT Web over MCP / A2A.
        </p>
        <div className="flex flex-wrap items-center justify-center gap-2.5">
          {!readOnly && (
            <button
              type="button"
              onClick={onNewTask}
              className="rm-btn inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" /> Create First Task
            </button>
          )}
          {onSeedDemo && !readOnly && (
            <button
              type="button"
              onClick={onSeedDemo}
              className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-[#222226] cursor-pointer"
            >
              Load Sample Workflow
            </button>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="relative h-[600px] rounded-xl overflow-hidden border border-zinc-800 bg-[#09090b] flex">
      <div className="flex-1 h-full min-w-0">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          fitView
          fitViewOptions={{ padding: 0.22 }}
          onPaneClick={() => setSelectedId(null)}
          colorMode="dark"
          proOptions={{ hideAttribution: true }}
        >
          <Background variant={BackgroundVariant.Dots} color="#27272a" gap={22} size={1.2} />
          <Controls showInteractive={false} />
        </ReactFlow>
      </div>

      {/* Docked Right-Side Task Inspector */}
      {selectedTask && (
        <aside
          aria-label="Task inspector"
          className="rm-panel-enter w-[340px] shrink-0 h-full border-l border-zinc-800 bg-[#111114] flex flex-col overflow-hidden"
        >
          <div className="px-4 py-3.5 border-b border-zinc-800 flex items-center justify-between gap-2">
            <div className="min-w-0">
              <div className="font-mono text-[11px] text-zinc-400 truncate">
                {selectedTask.task_id}
              </div>
              <div className="mt-1 flex items-center gap-1.5">
                <span
                  className={`inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                    (STATE_META[selectedTask.state] ?? STATE_META.queued).pill
                  }`}
                >
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${
                      (STATE_META[selectedTask.state] ?? STATE_META.queued).dot
                    }`}
                  />
                  {(STATE_META[selectedTask.state] ?? STATE_META.queued).label}
                </span>
                {selectedTask.branch && (
                  <span className="rounded border border-zinc-700 bg-zinc-800/70 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300 truncate">
                    {selectedTask.branch}
                  </span>
                )}
              </div>
            </div>
            <button
              type="button"
              onClick={() => setSelectedId(null)}
              aria-label="Close inspector"
              className="rm-btn rounded-md p-1.5 text-zinc-400 hover:bg-[#222226] hover:text-zinc-100 cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="flex-1 overflow-auto p-4 space-y-4 text-xs">
            <div>
              <h3 className="text-sm font-semibold text-zinc-50 leading-snug">
                {selectedTask.title}
              </h3>
              <p className="mt-1.5 text-zinc-400 leading-relaxed">
                {selectedTask.contract?.goal}
              </p>
            </div>

            {selectedTask.tainted && (
              <div className="rounded-lg border border-amber-500/35 bg-amber-500/10 p-3 flex items-start gap-2.5">
                <AlertTriangle className="h-4 w-4 text-amber-400 shrink-0 mt-0.5" />
                <div className="space-y-0.5">
                  <div className="font-semibold text-amber-200">T0_UNTRUSTED Lineage</div>
                  <p className="text-[11px] text-amber-200/80 leading-relaxed">
                    Derived from untrusted external input. Any transition to <code className="text-amber-100">T2_PRIVILEGED</code> pauses at a Human Gate.
                  </p>
                </div>
              </div>
            )}

            <dl className="grid grid-cols-2 gap-2.5 tabular-nums">
              <div className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2">
                <dt className="text-[10px] text-zinc-500">Assigned Agent</dt>
                <dd className="mt-0.5 font-medium text-zinc-100 truncate">
                  {selectedTask.assigned_agent || selectedTask.contract?.preferred_agent || 'unassigned'}
                </dd>
              </div>
              <div className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2">
                <dt className="text-[10px] text-zinc-500">Spend / Cap</dt>
                <dd className="mt-0.5 font-mono text-zinc-100">
                  ${selectedTask.cost_usd.toFixed(2)}
                  {selectedTask.contract?.budget?.max_cost_usd
                    ? ` / $${selectedTask.contract.budget.max_cost_usd.toFixed(2)}`
                    : ''}
                </dd>
              </div>
              <div className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2">
                <dt className="text-[10px] text-zinc-500">Hops</dt>
                <dd className="mt-0.5 font-mono text-zinc-100">
                  {selectedTask.hop_count} / {selectedTask.contract?.budget?.max_hops || 6}
                </dd>
              </div>
              <div className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2">
                <dt className="text-[10px] text-zinc-500">Turns</dt>
                <dd className="mt-0.5 font-mono text-zinc-100">
                  {selectedTask.turn_count} / {selectedTask.contract?.budget?.max_turns || 15}
                </dd>
              </div>
            </dl>

            {(selectedTask.depends_on?.length ?? 0) > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-zinc-400">Dependencies</div>
                <div className="flex flex-wrap gap-1.5">
                  {selectedTask.depends_on!.map((dep) => (
                    <button
                      key={dep}
                      type="button"
                      onClick={() => setSelectedId(dep)}
                      className="rm-btn rounded border border-zinc-700 bg-[#18181b] px-2 py-0.5 font-mono text-[10px] text-zinc-300 hover:border-zinc-500 cursor-pointer"
                    >
                      {dep}
                    </button>
                  ))}
                </div>
              </div>
            )}

            {selectedTask.wake_status && (
              <div className="rounded-lg border border-zinc-800 bg-[#09090b] p-3 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[10px] font-medium text-zinc-400">Wake Execution</span>
                  <span
                    className={`rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                      (WAKE_META[selectedTask.wake_status] ?? WAKE_META.dispatched).cls
                    }`}
                  >
                    {(WAKE_META[selectedTask.wake_status] ?? WAKE_META.dispatched).label}
                  </span>
                </div>
                {selectedTask.wake_run_ref && (
                  <div className="font-mono text-[10px] text-zinc-300 break-all">
                    run: {selectedTask.wake_run_ref}
                  </div>
                )}
                {formatDuration(selectedTask.wake_duration_ms) && (
                  <div className="font-mono text-[10px] text-zinc-400 tabular-nums">
                    duration: {formatDuration(selectedTask.wake_duration_ms)}
                  </div>
                )}
                {selectedTask.wake_summary && (
                  <p className="text-[11px] text-zinc-300 leading-relaxed whitespace-pre-wrap break-words max-h-36 overflow-auto border-t border-zinc-800/80 pt-2">
                    {selectedTask.wake_summary}
                  </p>
                )}
              </div>
            )}

            {/* Per-Task Lifecycle Timeline */}
            {taskTimeline.length > 0 && (
              <div className="space-y-2 pt-1 border-t border-zinc-800/80">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[11px] font-medium text-zinc-300">Task Timeline</span>
                  <span className="font-mono text-[10px] text-zinc-500">{taskTimeline.length} events</span>
                </div>
                <ol className="space-y-1.5 max-h-36 overflow-auto pr-0.5 border-l border-zinc-800 pl-3 ml-1">
                  {taskTimeline.map((ev) => (
                    <li key={ev.event_id} className="text-[10px] leading-snug">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono text-zinc-200 truncate">{ev.type}</span>
                        <span className="text-zinc-500 shrink-0 tabular-nums">{formatHumanTime(ev.ts) || `#${ev.seq}`}</span>
                      </div>
                      <div className="text-zinc-500 truncate">{ev.actor?.id}</div>
                    </li>
                  ))}
                </ol>
              </div>
            )}

            {/* Live Task Thread Viewer */}
            <div className="space-y-2 pt-1 border-t border-zinc-800/80">
              <div className="flex items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-zinc-300">
                  <MessageSquare className="h-3.5 w-3.5 text-zinc-400" aria-hidden="true" />
                  <span>Thread Messages</span>
                </span>
                <span className="rounded-full bg-zinc-800/80 px-1.5 py-0.5 font-mono text-[10px] text-zinc-400 tabular-nums">
                  {messages.length}
                </span>
              </div>

              {messagesError && (
                <div
                  role="alert"
                  className="rounded-lg border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-[11px] text-red-200"
                >
                  {messagesError}
                </div>
              )}

              {messagesLoading && messages.length === 0 ? (
                <div className="rounded-lg border border-zinc-800/80 bg-[#09090b]/70 px-3 py-2.5 text-[11px] text-zinc-500">
                  Loading thread…
                </div>
              ) : messages.length === 0 ? (
                <div className="rounded-lg border border-dashed border-zinc-800 bg-[#09090b]/50 px-3 py-2.5 text-[11px] text-zinc-500">
                  No thread messages posted for this task yet.
                </div>
              ) : (
                <div className="space-y-2 max-h-52 overflow-auto pr-0.5">
                  {messages.map((msg) => (
                    <div
                      key={msg.message_id}
                      className="rounded-lg border border-zinc-800 bg-[#09090b] p-2.5 space-y-1.5"
                    >
                      <div className="flex items-center justify-between gap-2 text-[10px]">
                        <span className="font-mono font-medium text-emerald-300 truncate">
                          {msg.author_id}
                        </span>
                        {msg.lane && (
                          <span className="rounded border border-sky-500/35 bg-sky-500/10 px-1 font-mono text-[9px] text-sky-300 shrink-0">
                            {msg.lane}
                          </span>
                        )}
                        <div className="flex items-center gap-1.5 shrink-0">
                          {msg.tainted && (
                            <span className="rounded border border-amber-500/40 bg-amber-500/15 px-1 py-0.2 font-semibold text-amber-300">
                              T0
                            </span>
                          )}
                          <span className="font-mono text-zinc-500 tabular-nums">
                            {formatHumanTime(msg.ts) ? `${formatHumanTime(msg.ts)} · #${msg.seq}` : `#${msg.seq}`}
                          </span>
                        </div>
                      </div>
                      <p className="text-[11px] text-zinc-200 leading-relaxed whitespace-pre-wrap break-words">
                        {msg.body}
                      </p>
                      {(msg.artifact_refs?.length ?? 0) > 0 && (
                        <div className="flex flex-wrap gap-1 pt-0.5">
                          {msg.artifact_refs!.map((ref) => (
                            <span
                              key={`${ref.artifact_id}-${ref.version ?? 0}`}
                              className="rounded border border-zinc-700 bg-[#18181b] px-1.5 py-0.5 font-mono text-[10px] text-zinc-300"
                            >
                              {ref.artifact_id}
                              {ref.version ? `@v${ref.version}` : ''}
                            </span>
                          ))}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {!readOnly && (
                <form onSubmit={(e) => void handleSendReply(e)} className="space-y-1.5 pt-1">
                  <textarea
                    rows={2}
                    value={replyBody}
                    onChange={(e) => setReplyBody(e.target.value)}
                    placeholder="Post a note, decision, or follow-up…"
                    className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-2.5 py-2 text-[11px] text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500 resize-none"
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <label className="inline-flex items-center gap-1.5 text-[10px] text-zinc-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={replyPin}
                          onChange={(e) => setReplyPin(e.target.checked)}
                          className="rounded border-zinc-600"
                        />
                        <span>Pin</span>
                      </label>
                      <input
                        value={replyLane}
                        onChange={(e) => setReplyLane(e.target.value)}
                        placeholder="lane (opt.)"
                        aria-label="Reply subagent lane"
                        className="w-24 rounded border border-zinc-800 bg-[#09090b] px-1.5 py-0.5 font-mono text-[10px] text-zinc-200 placeholder:text-zinc-600 focus:border-emerald-500"
                      />
                    </div>
                    <button
                      type="submit"
                      disabled={!replyBody.trim() || sendingReply}
                      className="rm-btn inline-flex items-center gap-1 rounded-md bg-emerald-500 px-2.5 py-1 text-[11px] font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
                    >
                      <Send className="h-3 w-3" aria-hidden="true" />
                      <span>{sendingReply ? 'Sending…' : 'Send'}</span>
                    </button>
                  </div>
                </form>
              )}
            </div>
          </div>

          <div className="p-4 border-t border-zinc-800 space-y-2 bg-[#09090b]/40">
            {actionError && (
              <div
                role="alert"
                className="rounded-lg border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-[11px] text-red-200"
              >
                {actionError}
              </div>
            )}
            {(taskGates.length > 0 || selectedTask.state === 'input_required') && (
              <button
                type="button"
                onClick={onOpenGates}
                className="rm-btn w-full inline-flex items-center justify-center gap-1.5 rounded-lg border border-amber-500/40 bg-amber-500/15 px-3 py-2 text-xs font-semibold text-amber-200 hover:bg-amber-500/25 cursor-pointer"
              >
                <ShieldAlert className="h-3.5 w-3.5" aria-hidden="true" />
                View Open Gate{taskGates.length > 1 ? `s (${taskGates.length})` : ''}
              </button>
            )}
            {!readOnly &&
              (selectedTask.state === 'failed' ||
                selectedTask.wake_status === 'failed' ||
                selectedTask.wake_status === 'timed_out') && (
                <button
                  type="button"
                  disabled={retryingId === selectedTask.task_id || completingId === selectedTask.task_id}
                  onClick={() => void handleRetry(selectedTask.task_id)}
                  className="rm-btn w-full inline-flex items-center justify-center gap-1.5 rounded-lg border border-sky-500/40 bg-sky-500/15 px-3 py-2 text-xs font-semibold text-sky-200 hover:bg-sky-500/25 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                >
                  <RotateCcw
                    className={`h-3.5 w-3.5 ${retryingId === selectedTask.task_id ? 'animate-spin' : ''}`}
                    aria-hidden="true"
                  />
                  {retryingId === selectedTask.task_id ? 'Retrying Task…' : 'Retry Task'}
                </button>
              )}
            {!readOnly && selectedTask.state !== 'completed' && selectedTask.state !== 'cancelled' && (
              <>
                {agents.length > 0 && (
                  <div className="flex items-center gap-1.5">
                    <select
                      aria-label="Reassign task seat"
                      value={reassignTarget}
                      onChange={(e) => setReassignTarget(e.target.value)}
                      className="flex-1 min-w-0 rounded-lg border border-zinc-700 bg-[#09090b] px-2.5 py-1.5 text-[11px] text-zinc-100 focus:border-emerald-500"
                    >
                      <option value="">Select seat…</option>
                      {agents.map((a) => (
                        <option key={a.agent_id} value={a.agent_id}>
                          {a.display_name} ({a.wake_mode === 'pull_mcp_only' ? 'pull' : 'push'})
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      disabled={!reassignTarget || busyAction !== ''}
                      onClick={() => void handleReassign(selectedTask.task_id)}
                      className="rm-btn inline-flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#18181b] px-2.5 py-1.5 text-[11px] font-medium text-zinc-100 hover:bg-[#222226] disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer shrink-0"
                    >
                      <UserCheck className="h-3 w-3 text-emerald-400" aria-hidden="true" />
                      {busyAction === 'reassign' ? 'Saving…' : 'Reassign'}
                    </button>
                  </div>
                )}
                <div className="grid grid-cols-2 gap-2">
                  <button
                    type="button"
                    disabled={busyAction !== ''}
                    onClick={() => void handleNudge(selectedTask.task_id)}
                    className="rm-btn inline-flex items-center justify-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-2.5 py-1.5 text-[11px] font-medium text-zinc-200 hover:bg-[#222226] disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                  >
                    <BellRing className="h-3 w-3 text-amber-300" aria-hidden="true" />
                    {busyAction === 'nudge' ? 'Nudging…' : 'Nudge Seat'}
                  </button>
                  <button
                    type="button"
                    disabled={busyAction !== ''}
                    onClick={() => void handleCancel(selectedTask.task_id)}
                    className="rm-btn inline-flex items-center justify-center gap-1.5 rounded-lg border border-red-500/35 bg-red-500/10 px-2.5 py-1.5 text-[11px] font-medium text-red-200 hover:bg-red-500/20 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                  >
                    <Ban className="h-3 w-3" aria-hidden="true" />
                    {busyAction === 'cancel' ? 'Cancelling…' : 'Cancel'}
                  </button>
                </div>
                <button
                  type="button"
                  disabled={completingId === selectedTask.task_id || retryingId === selectedTask.task_id || busyAction !== ''}
                  onClick={() => void handleComplete(selectedTask.task_id)}
                  className="rm-btn w-full inline-flex items-center justify-center gap-1.5 rounded-lg bg-emerald-500 px-3 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                >
                  <CheckCircle2 className="h-3.5 w-3.5" aria-hidden="true" />
                  {completingId === selectedTask.task_id ? 'Completing Task…' : 'Complete Task'}
                </button>
              </>
            )}
            <button
              type="button"
              disabled={readOnly || forkingId === selectedTask.task_id}
              title={readOnly ? 'Read-only demo — sign in to spawn debate branches' : undefined}
              onClick={() => void handleFork(selectedTask.task_id)}
              className="rm-btn w-full inline-flex items-center justify-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-3 py-2 text-xs font-medium text-zinc-100 hover:bg-[#222226] disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
            >
              <GitFork className="h-3.5 w-3.5 text-zinc-400" aria-hidden="true" />
              {readOnly
                ? 'Sign in to fork debate'
                : forkingId === selectedTask.task_id
                  ? 'Spawning Branches…'
                  : 'Blind Debate Fork'}
            </button>
          </div>
        </aside>
      )}
    </div>
  );
}
