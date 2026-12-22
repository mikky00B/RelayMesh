import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  FileDiff,
  GitBranch,
  History,
  Plus,
  RefreshCw,
  ShieldAlert,
} from 'lucide-react';
import { createTask, fetchOverview, forkTask, resolveGate } from './api';
import { ArtifactDiff } from './components/ArtifactDiff';
import { EventTimeline } from './components/EventTimeline';
import { GateInbox } from './components/GateInbox';
import { TaskDAG } from './components/TaskDAG';
import type { OverviewResponse } from './types';

type TabKey = 'dag' | 'gates' | 'artifacts' | 'timeline';

export default function App() {
  const [workspace] = useState('default');
  const [tab, setTab] = useState<TabKey>('dag');
  const [data, setData] = useState<OverviewResponse | null>(null);
  const [error, setError] = useState<string>('');
  const [toast, setToast] = useState<string>('');
  const [showNewTask, setShowNewTask] = useState(false);
  const [title, setTitle] = useState('');
  const [goal, setGoal] = useState('');
  const [preferredAgent, setPreferredAgent] = useState('codex');

  const notify = (msg: string) => {
    setToast(msg);
    setTimeout(() => setToast(''), 3500);
  };

  const load = useCallback(async () => {
    try {
      const ov = await fetchOverview(workspace);
      setData(ov);
      setError('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load workspace');
    }
  }, [workspace]);

  useEffect(() => {
    void load();
    const es = new EventSource(`/api/v1/stream?workspace=${encodeURIComponent(workspace)}`);
    es.addEventListener('relaymesh', () => {
      void load();
    });
    return () => es.close();
  }, [workspace, load]);

  const handleCreateTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() || !goal.trim()) return;
    await createTask({ workspace_id: workspace, title, goal, preferred_agent: preferredAgent });
    setTitle('');
    setGoal('');
    setShowNewTask(false);
    notify('Task created on Blackboard');
    await load();
  };

  const handleForkDebate = async (taskId: string) => {
    const res = await forkTask(taskId, {
      workspace_id: workspace,
      mode: 'debate',
      agents: ['codex', 'zcode', 'muse'],
    });
    notify(`Spawned ${res.forked_task_ids.length} blind debate branches`);
    await load();
  };

  const handleReplay = async (taskId: string, fromSeq: number) => {
    await forkTask(taskId, { workspace_id: workspace, mode: 'replay', from_seq: fromSeq });
    notify(`Forked replay branch from seq #${fromSeq}`);
    setTab('dag');
    await load();
  };

  const handleResolveGate = async (
    gateId: string,
    decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort',
    note: string
  ) => {
    await resolveGate(gateId, { workspace_id: workspace, decision, note });
    notify(`Gate ${gateId} resolved (${decision})`);
    await load();
  };

  const tabs: { key: TabKey; label: string; icon: React.ReactNode; badge?: number }[] = [
    { key: 'dag', label: 'Task DAG', icon: <GitBranch className="h-4 w-4" />, badge: data?.tasks.length },
    { key: 'gates', label: 'Gate Inbox', icon: <ShieldAlert className="h-4 w-4" />, badge: data?.open_gates.length },
    { key: 'artifacts', label: 'Artifact Diffs', icon: <FileDiff className="h-4 w-4" />, badge: data?.artifacts.length },
    { key: 'timeline', label: 'Time-Travel Replay', icon: <History className="h-4 w-4" />, badge: data?.events.length },
  ];

  return (
    <div className="min-h-screen bg-[#0b1120] text-slate-100">
      <header className="border-b border-slate-800 bg-slate-950/80 backdrop-blur sticky top-0 z-20">
        <div className="max-w-7xl mx-auto px-4 sm:px-6 h-16 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <div className="h-8 w-8 rounded-lg bg-cyan-500/20 border border-cyan-500/50 flex items-center justify-center">
              <Activity className="h-4 w-4 text-cyan-400" />
            </div>
            <div>
              <h1 className="text-sm font-bold tracking-tight">RelayMesh Mission Control</h1>
              <p className="text-[11px] text-slate-400">
                Workspace: <code className="text-cyan-300">{workspace}</code> · Live SSE
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setShowNewTask((v) => !v)}
              className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-500 px-3 py-1.5 text-xs font-semibold text-slate-950 hover:bg-cyan-400 cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" /> New Task
            </button>
            <button
              type="button"
              onClick={() => void load()}
              aria-label="Refresh workspace"
              className="rounded-lg border border-slate-700 bg-slate-900 p-2 text-slate-300 hover:bg-slate-800 cursor-pointer"
            >
              <RefreshCw className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </header>

      <main className="max-w-7xl mx-auto px-4 sm:px-6 py-6 space-y-6">
        {error && (
          <div role="alert" className="rounded-lg border border-rose-700 bg-rose-950/60 px-4 py-2 text-sm text-rose-200">
            {error}
          </div>
        )}
        {toast && (
          <div role="status" className="rounded-lg border border-emerald-700 bg-emerald-950/70 px-4 py-2 text-sm text-emerald-200">
            {toast}
          </div>
        )}

        {showNewTask && (
          <form onSubmit={handleCreateTask} className="rounded-xl border border-slate-700 bg-slate-900 p-4 grid grid-cols-1 md:grid-cols-4 gap-3">
            <input
              required
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="Task title"
              className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm"
            />
            <input
              required
              value={goal}
              onChange={(e) => setGoal(e.target.value)}
              placeholder="Goal / acceptance criteria"
              className="md:col-span-2 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm"
            />
            <div className="flex gap-2">
              <select
                value={preferredAgent}
                onChange={(e) => setPreferredAgent(e.target.value)}
                className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-2 py-2 text-sm"
              >
                <option value="codex">codex</option>
                <option value="zcode">zcode</option>
                <option value="antigravity">antigravity</option>
                <option value="muse">muse</option>
                <option value="mcp-generic">mcp-generic</option>
              </select>
              <button
                type="submit"
                className="rounded-lg bg-cyan-500 px-3 py-2 text-xs font-semibold text-slate-950 hover:bg-cyan-400 cursor-pointer"
              >
                Add
              </button>
            </div>
          </form>
        )}

        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 tabular-nums">
          {[
            { label: 'Events Logged', value: data?.stats.event_count ?? 0, tone: 'text-cyan-300' },
            { label: 'Active Leases', value: data?.stats.active_leases ?? 0, tone: 'text-emerald-300' },
            { label: 'Open Human Gates', value: data?.stats.open_gates ?? 0, tone: (data?.stats.open_gates ?? 0) > 0 ? 'text-amber-300' : 'text-slate-300' },
            { label: 'Living Artifacts', value: data?.stats.artifact_count ?? 0, tone: 'text-indigo-300' },
          ].map((k) => (
            <div key={k.label} className="rounded-xl border border-slate-800 bg-slate-900/70 px-4 py-3">
              <div className="text-[11px] uppercase tracking-wide text-slate-400">{k.label}</div>
              <div className={`text-2xl font-bold mt-1 ${k.tone}`}>{k.value}</div>
            </div>
          ))}
        </div>

        <nav role="tablist" aria-label="Mission Control views" className="flex overflow-x-auto gap-1 border-b border-slate-800">
          {tabs.map((t) => {
            const active = tab === t.key;
            return (
              <button
                key={t.key}
                role="tab"
                type="button"
                aria-selected={active}
                onClick={() => setTab(t.key)}
                className={`inline-flex shrink-0 items-center gap-2 px-4 py-2.5 text-sm font-medium border-b-2 transition-colors cursor-pointer ${
                  active
                    ? 'border-cyan-400 text-cyan-300'
                    : 'border-transparent text-slate-400 hover:text-slate-200'
                }`}
              >
                {t.icon}
                <span>{t.label}</span>
                {typeof t.badge === 'number' && (
                  <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] tabular-nums text-slate-300">
                    {t.badge}
                  </span>
                )}
              </button>
            );
          })}
        </nav>

        <section role="tabpanel">
          {tab === 'dag' && (
            <TaskDAG
              tasks={data?.tasks ?? []}
              onForkDebate={handleForkDebate}
              onNewTask={() => setShowNewTask(true)}
            />
          )}
          {tab === 'gates' && (
            <GateInbox
              openGates={data?.open_gates ?? []}
              resolvedGates={data?.resolved_gates ?? []}
              onResolve={handleResolveGate}
            />
          )}
          {tab === 'artifacts' && (
            <ArtifactDiff workspace={workspace} artifacts={data?.artifacts ?? []} />
          )}
          {tab === 'timeline' && (
            <EventTimeline events={data?.events ?? []} onReplay={handleReplay} />
          )}
        </section>
      </main>
    </div>
  );
}
