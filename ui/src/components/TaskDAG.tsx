import { useMemo } from 'react';
import {
  ReactFlow,
  Background,
  Controls,
  type Node,
  type Edge,
  Position,
} from '@xyflow/react';
import { AlertTriangle, GitFork, Plus } from 'lucide-react';
import type { TaskSummary } from '../types';

interface Props {
  tasks: TaskSummary[];
  onForkDebate: (taskId: string) => void;
  onNewTask: () => void;
}

const STATE_STYLES: Record<string, string> = {
  queued: 'bg-slate-700/80 text-slate-200 border-slate-600',
  leased: 'bg-sky-900/60 text-sky-200 border-sky-700',
  running: 'bg-cyan-900/60 text-cyan-200 border-cyan-600',
  verifying: 'bg-indigo-900/60 text-indigo-200 border-indigo-600',
  input_required: 'bg-amber-900/70 text-amber-200 border-amber-500',
  completed: 'bg-emerald-900/60 text-emerald-200 border-emerald-600',
  failed: 'bg-rose-900/70 text-rose-200 border-rose-600',
  cancelled: 'bg-zinc-800 text-zinc-400 border-zinc-700',
};

export function TaskDAG({ tasks, onForkDebate, onNewTask }: Props) {
  const { nodes, edges } = useMemo(() => {
    const ordered = [...tasks].reverse();
    const n: Node[] = ordered.map((t, i) => {
      const col = i % 3;
      const row = Math.floor(i / 3);
      const badge = STATE_STYLES[t.state] ?? STATE_STYLES.queued;
      return {
        id: t.task_id,
        position: { x: col * 310 + 30, y: row * 190 + 30 },
        sourcePosition: Position.Right,
        targetPosition: Position.Left,
        style: {
          background: '#111827',
          color: '#e2e8f0',
          border: t.tainted ? '1px solid #f59e0b' : '1px solid #334155',
          borderRadius: 12,
          padding: 12,
          width: 270,
        },
        data: {
          label: (
            <div className="space-y-2 text-left text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide ${badge}`}>
                  {t.state}
                </span>
                {t.tainted && (
                  <span className="inline-flex items-center gap-1 rounded-full bg-amber-950/90 px-2 py-0.5 text-[10px] font-semibold text-amber-300 border border-amber-700">
                    <AlertTriangle className="h-3 w-3" /> T0 TAINT
                  </span>
                )}
              </div>
              <div className="font-semibold text-sm text-slate-100 leading-snug">{t.title}</div>
              <div className="text-[11px] text-slate-400 line-clamp-2">{t.contract?.goal}</div>
              <div className="flex items-center justify-between text-[11px] text-slate-400 tabular-nums pt-1 border-t border-slate-800">
                <span className="text-cyan-300 font-medium">{t.assigned_agent || t.contract?.preferred_agent || 'unassigned'}</span>
                <span>h:{t.hop_count} · t:{t.turn_count} · ${t.cost_usd.toFixed(2)}</span>
              </div>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  onForkDebate(t.task_id);
                }}
                className="w-full mt-1 inline-flex items-center justify-center gap-1.5 rounded-md border border-slate-700 bg-slate-800/80 px-2 py-1 text-[11px] font-medium text-slate-200 hover:bg-slate-700 cursor-pointer"
              >
                <GitFork className="h-3 w-3" /> Blind Debate Fork
              </button>
            </div>
          ),
        },
      };
    });

    const e: Edge[] = [];
    for (const t of tasks) {
      for (const dep of t.depends_on ?? []) {
        e.push({
          id: `${dep}->${t.task_id}`,
          source: dep,
          target: t.task_id,
          animated: t.state === 'running',
          style: { stroke: '#22d3ee', strokeWidth: 1.5 },
        });
      }
    }
    return { nodes: n, edges: e };
  }, [tasks, onForkDebate]);

  if (tasks.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center h-[520px] rounded-xl border border-dashed border-slate-700 bg-slate-900/40 text-center p-6">
        <p className="text-slate-300 font-medium mb-1">No tasks in this workspace yet</p>
        <p className="text-slate-400 text-sm mb-4">Create a task here or connect an agent via MCP / A2A.</p>
        <button
          type="button"
          onClick={onNewTask}
          className="inline-flex items-center gap-2 rounded-lg bg-cyan-500 px-4 py-2 text-sm font-semibold text-slate-950 hover:bg-cyan-400 cursor-pointer"
        >
          <Plus className="h-4 w-4" /> Create First Task
        </button>
      </div>
    );
  }

  return (
    <div className="h-[580px] rounded-xl overflow-hidden border border-slate-800 bg-slate-950">
      <ReactFlow nodes={nodes} edges={edges} fitView colorMode="dark">
        <Background color="#1e293b" gap={20} />
        <Controls />
      </ReactFlow>
    </div>
  );
}
