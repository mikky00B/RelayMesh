import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  FileDiff,
  GitBranch,
  History,
  Plus,
  RefreshCw,
  ShieldAlert,
  X,
} from 'lucide-react';
import { createTask, fetchOverview, forkTask, resolveGate } from './api';
import { ArtifactDiff } from './components/ArtifactDiff';
import { EventTimeline } from './components/EventTimeline';
import { GateInbox } from './components/GateInbox';
import { TaskDAG } from './components/TaskDAG';
import type { OverviewResponse } from './types';

type TabKey = 'dag' | 'gates' | 'artifacts' | 'timeline';

const TAB_ORDER: TabKey[] = ['dag', 'gates', 'artifacts', 'timeline'];

function RelayMeshMark() {
  return (
    <svg
      width="20"
      height="20"
      viewBox="0 0 20 20"
      fill="none"
      aria-hidden="true"
      className="shrink-0"
    >
      <path
        d="M4 10L10 4L16 10L10 16L4 10Z"
        stroke="#52525b"
        strokeWidth="1.5"
        strokeLinejoin="round"
      />
      <path
        d="M10 4V16M4 10H16"
        stroke="#3f3f46"
        strokeWidth="1.25"
      />
      <circle cx="10" cy="4" r="2" fill="#fafafa" />
      <circle cx="16" cy="10" r="2" fill="#10b981" />
      <circle cx="10" cy="16" r="2" fill="#a1a1aa" />
      <circle cx="4" cy="10" r="2" fill="#a1a1aa" />
    </svg>
  );
}

export default function App() {
  const [workspace] = useState('default');
  const [tab, setTab] = useState<TabKey>('dag');
  const [data, setData] = useState<OverviewResponse | null>(null);
  const [sseConnected, setSseConnected] = useState(false);
  const [error, setError] = useState('');
  const [toast, setToast] = useState('');
  const [refreshing, setRefreshing] = useState(false);

  const [title, setTitle] = useState('');
  const [goal, setGoal] = useState('');
  const [preferredAgent, setPreferredAgent] = useState('codex');
  const [maxCost, setMaxCost] = useState('2.50');
  const [submitting, setSubmitting] = useState(false);

  const dialogRef = useRef<HTMLDialogElement>(null);
  const toastTimer = useRef<number | null>(null);

  const notify = useCallback((msg: string) => {
    setToast(msg);
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(''), 3400);
  }, []);

  const load = useCallback(async (showSpinner = false) => {
    if (showSpinner) setRefreshing(true);
    try {
      const ov = await fetchOverview(workspace);
      setData(ov);
      setError('');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load workspace overview');
    } finally {
      if (showSpinner) setRefreshing(false);
    }
  }, [workspace]);

  useEffect(() => {
    void load();
    const es = new EventSource(`/api/v1/stream?workspace=${encodeURIComponent(workspace)}`);
    es.onopen = () => setSseConnected(true);
    es.onerror = () => setSseConnected(false);
    es.addEventListener('relaymesh', () => {
      void load();
    });
    return () => {
      es.close();
      if (toastTimer.current) window.clearTimeout(toastTimer.current);
    };
  }, [workspace, load]);

  // Keyboard shortcuts 1–4 for view switching
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        el &&
        (el.tagName === 'INPUT' ||
          el.tagName === 'TEXTAREA' ||
          el.tagName === 'SELECT' ||
          el.isContentEditable)
      ) {
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const idx = Number(e.key) - 1;
      if (idx >= 0 && idx < TAB_ORDER.length) {
        setTab(TAB_ORDER[idx]);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  const openNewTaskModal = () => {
    dialogRef.current?.showModal();
  };

  const closeNewTaskModal = () => {
    dialogRef.current?.close();
  };

  const handleDialogBackdropClick = (e: React.MouseEvent<HTMLDialogElement>) => {
    if (e.target === dialogRef.current) {
      closeNewTaskModal();
    }
  };

  const handleCreateTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() || !goal.trim() || submitting) return;
    setSubmitting(true);
    try {
      const parsedCost = Number(maxCost);
      await createTask({
        workspace_id: workspace,
        title: title.trim(),
        goal: goal.trim(),
        preferred_agent: preferredAgent,
        max_cost_usd: Number.isFinite(parsedCost) && parsedCost > 0 ? parsedCost : undefined,
      });
      setTitle('');
      setGoal('');
      closeNewTaskModal();
      notify('Task created on Blackboard');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create task');
    } finally {
      setSubmitting(false);
    }
  };

  const handleForkDebate = useCallback(
    async (taskId: string) => {
      try {
        const res = await forkTask(taskId, {
          workspace_id: workspace,
          mode: 'debate',
          agents: ['codex', 'zcode', 'muse'],
        });
        notify(`Spawned ${res.forked_task_ids.length} blind debate branches`);
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to fork debate');
      }
    },
    [workspace, notify, load]
  );

  const handleReplay = useCallback(
    async (taskId: string, fromSeq: number) => {
      try {
        await forkTask(taskId, { workspace_id: workspace, mode: 'replay', from_seq: fromSeq });
        notify(`Forked replay branch from seq #${fromSeq}`);
        setTab('dag');
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to fork replay');
      }
    },
    [workspace, notify, load]
  );

  const handleResolveGate = useCallback(
    async (
      gateId: string,
      decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort',
      note: string
    ) => {
      try {
        await resolveGate(gateId, { workspace_id: workspace, decision, note });
        notify(`Gate ${gateId} resolved (${decision})`);
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to resolve gate');
      }
    },
    [workspace, notify, load]
  );

  const totalSpend = useMemo(
    () => (data?.tasks ?? []).reduce((sum, t) => sum + (t.cost_usd || 0), 0),
    [data?.tasks]
  );

  const openGateCount = data?.open_gates.length ?? 0;

  const tabs: { key: TabKey; label: string; shortcut: string; icon: React.ReactNode; badge?: number; alert?: boolean }[] = [
    { key: 'dag', label: 'Task DAG', shortcut: '1', icon: <GitBranch className="h-3.5 w-3.5" />, badge: data?.tasks.length },
    {
      key: 'gates',
      label: 'Gate Inbox',
      shortcut: '2',
      icon: <ShieldAlert className="h-3.5 w-3.5" />,
      badge: openGateCount,
      alert: openGateCount > 0,
    },
    { key: 'artifacts', label: 'Artifact Diffs', shortcut: '3', icon: <FileDiff className="h-3.5 w-3.5" />, badge: data?.artifacts.length },
    { key: 'timeline', label: 'Time-Travel Replay', shortcut: '4', icon: <History className="h-3.5 w-3.5" />, badge: data?.events.length },
  ];

  const metrics = [
    { label: 'Tasks', value: String(data?.tasks.length ?? 0) },
    { label: 'Events Logged', value: String(data?.stats.event_count ?? 0) },
    { label: 'Active Leases', value: String(data?.stats.active_leases ?? 0) },
    { label: 'Open Gates', value: String(openGateCount), warn: openGateCount > 0 },
    { label: 'Living Artifacts', value: String(data?.stats.artifact_count ?? 0) },
    { label: 'Total Spend', value: `$${totalSpend.toFixed(2)}` },
  ];

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100">
      {/* Top Bar (56px) */}
      <header className="sticky top-0 z-20 h-14 border-b border-zinc-800/90 bg-[#09090b]/95 backdrop-blur-sm">
        <div className="max-w-[1440px] mx-auto px-4 sm:px-6 h-full flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 min-w-0">
            <RelayMeshMark />
            <span className="text-sm font-semibold tracking-tight text-zinc-50 whitespace-nowrap">
              RelayMesh
            </span>
            <span className="hidden sm:inline text-zinc-700" aria-hidden="true">/</span>
            <span className="hidden sm:inline-flex items-center gap-2 rounded-md border border-zinc-800 bg-[#111114] px-2 py-0.5 text-xs text-zinc-300">
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  sseConnected ? 'bg-emerald-500 rm-live-dot' : 'bg-zinc-500'
                }`}
              />
              <span className="font-mono text-[11px]">{workspace}</span>
              <span className="text-zinc-500 text-[11px]">{sseConnected ? 'live' : 'syncing'}</span>
            </span>
          </div>

          {/* Agent Fleet strip */}
          {(data?.adapters?.length ?? 0) > 0 && (
            <div
              className="hidden xl:flex items-center gap-1.5 rounded-lg border border-zinc-800/80 bg-[#111114] px-2 py-1"
              aria-label="Registered agent adapters"
            >
              {data!.adapters.map((a) => (
                <span
                  key={a.id}
                  title={`${a.display_name} (${a.wake_mode}, ${a.default_trust_tier})`}
                  className="inline-flex items-center gap-1.5 rounded px-2 py-0.5 text-[11px] font-medium text-zinc-400"
                >
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${
                      a.wake_mode === 'pull_mcp_only' ? 'bg-amber-500/80' : 'bg-emerald-500/90'
                    }`}
                  />
                  {a.id}
                </span>
              ))}
            </div>
          )}

          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={openNewTaskModal}
              className="rm-btn inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5 stroke-[2.25]" />
              <span>New Task</span>
            </button>
            <button
              type="button"
              onClick={() => void load(true)}
              aria-label="Refresh workspace"
              title="Refresh workspace"
              className="rm-btn rounded-lg border border-zinc-800 bg-[#111114] p-2 text-zinc-400 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>
      </header>

      <main className="max-w-[1440px] mx-auto px-4 sm:px-6 py-5 space-y-5">
        {error && (
          <div
            role="alert"
            className="flex items-center justify-between gap-3 rounded-lg border border-red-500/30 bg-red-950/30 px-4 py-2.5 text-sm text-red-200"
          >
            <span>{error}</span>
            <button
              type="button"
              onClick={() => setError('')}
              aria-label="Dismiss error"
              className="rm-btn text-red-300 hover:text-red-100 cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        )}

        {/* Hairline-divided Telemetry Strip */}
        <section
          aria-label="Workspace telemetry"
          className="rounded-xl border border-zinc-800 bg-[#111114] grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 divide-y sm:divide-y-0 sm:divide-x divide-zinc-800/90 tabular-nums overflow-hidden"
        >
          {metrics.map((m) => (
            <div key={m.label} className="px-4 py-3 flex flex-col justify-between gap-1">
              <span className="text-xs font-medium text-zinc-400">{m.label}</span>
              <span
                className={`text-xl font-semibold tracking-tight leading-none ${
                  m.warn ? 'text-amber-400' : 'text-zinc-50'
                }`}
              >
                {m.value}
              </span>
            </div>
          ))}
        </section>

        {/* Segmented View Tabs */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800/90 pb-3">
          <nav
            role="tablist"
            aria-label="Mission Control views"
            className="inline-flex flex-wrap items-center gap-1 rounded-lg border border-zinc-800 bg-[#111114] p-1"
          >
            {tabs.map((t) => {
              const active = tab === t.key;
              return (
                <button
                  key={t.key}
                  role="tab"
                  type="button"
                  aria-selected={active}
                  onClick={() => setTab(t.key)}
                  className={`rm-btn inline-flex items-center gap-2 rounded-md px-3 py-1.5 text-xs font-medium cursor-pointer ${
                    active
                      ? 'bg-[#222226] text-zinc-50 shadow-sm'
                      : 'text-zinc-400 hover:text-zinc-200 hover:bg-[#18181b]'
                  }`}
                >
                  <span className={active ? 'text-emerald-400' : 'text-zinc-500'}>{t.icon}</span>
                  <span>{t.label}</span>
                  {typeof t.badge === 'number' && (
                    <span
                      className={`rounded-full px-1.5 py-0.5 text-[10px] font-semibold leading-none tabular-nums ${
                        t.alert
                          ? 'bg-amber-500/20 text-amber-300 border border-amber-500/40'
                          : active
                            ? 'bg-zinc-700/70 text-zinc-200'
                            : 'bg-zinc-800/80 text-zinc-400'
                      }`}
                    >
                      {t.badge}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>

          <p className="hidden md:flex items-center gap-1.5 text-[11px] text-zinc-500">
            Press
            <kbd className="rounded border border-zinc-800 bg-[#111114] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
              1–4
            </kbd>
            to switch views
          </p>
        </div>

        {/* Active View Panel */}
        <section role="tabpanel">
          {tab === 'dag' && (
            <TaskDAG
              tasks={data?.tasks ?? []}
              openGates={data?.open_gates ?? []}
              onForkDebate={handleForkDebate}
              onNewTask={openNewTaskModal}
              onOpenGates={() => setTab('gates')}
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

      {/* Native <dialog> for New Task (no layout shift, Escape + backdrop light-dismiss) */}
      <dialog
        ref={dialogRef}
        onClick={handleDialogBackdropClick}
        aria-labelledby="new-task-dialog-title"
        className="rm-dialog"
      >
        <form onSubmit={handleCreateTask} className="flex flex-col">
          <div className="flex items-center justify-between px-5 py-4 border-b border-zinc-800">
            <div>
              <h2 id="new-task-dialog-title" className="text-sm font-semibold text-zinc-50">
                Create Task on Blackboard
              </h2>
              <p className="text-xs text-zinc-400 mt-0.5">
                Dispatches a queued DAG node into workspace <code className="text-zinc-200">{workspace}</code>
              </p>
            </div>
            <button
              type="button"
              onClick={closeNewTaskModal}
              aria-label="Close dialog"
              className="rm-btn rounded-md p-1.5 text-zinc-400 hover:bg-[#222226] hover:text-zinc-100 cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="px-5 py-4 space-y-4">
            <div className="space-y-1.5">
              <label htmlFor="nt-title" className="block text-xs font-medium text-zinc-300">
                Task title
              </label>
              <input
                id="nt-title"
                required
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="e.g. Add webhook HMAC signature verification"
                className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
              />
            </div>

            <div className="space-y-1.5">
              <label htmlFor="nt-goal" className="block text-xs font-medium text-zinc-300">
                Goal & acceptance criteria
              </label>
              <textarea
                id="nt-goal"
                required
                rows={3}
                value={goal}
                onChange={(e) => setGoal(e.target.value)}
                placeholder="Verify X-RelayMesh-Signature using constant-time hmac.Equal and add unit tests."
                className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500 resize-none"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <label htmlFor="nt-agent" className="block text-xs font-medium text-zinc-300">
                  Preferred agent
                </label>
                <select
                  id="nt-agent"
                  value={preferredAgent}
                  onChange={(e) => setPreferredAgent(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 focus:border-emerald-500"
                >
                  <option value="codex">codex (push_cli)</option>
                  <option value="zcode">zcode (push_cli)</option>
                  <option value="antigravity">antigravity (push_rpc)</option>
                  <option value="muse">muse (push_cli)</option>
                  <option value="mcp-generic">mcp-generic (pull)</option>
                </select>
              </div>
              <div className="space-y-1.5">
                <label htmlFor="nt-budget" className="block text-xs font-medium text-zinc-300">
                  Spend cap (USD)
                </label>
                <input
                  id="nt-budget"
                  type="number"
                  min="0.1"
                  step="0.1"
                  value={maxCost}
                  onChange={(e) => setMaxCost(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 tabular-nums focus:border-emerald-500"
                />
              </div>
            </div>
          </div>

          <div className="flex items-center justify-end gap-2 px-5 py-3.5 border-t border-zinc-800 bg-[#09090b]/40 rounded-b-[14px]">
            <button
              type="button"
              onClick={closeNewTaskModal}
              className="rm-btn rounded-lg border border-zinc-700 bg-transparent px-3.5 py-1.5 text-xs font-medium text-zinc-300 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="rm-btn rounded-lg bg-emerald-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
            >
              {submitting ? 'Creating…' : 'Create Task'}
            </button>
          </div>
        </form>
      </dialog>

      {/* Non-layout-shifting Toast */}
      {toast && (
        <div
          role="status"
          className="rm-toast fixed bottom-5 right-5 z-50 inline-flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#18181b] px-3.5 py-2.5 text-xs font-medium text-zinc-100 shadow-2xl"
        >
          <CheckCircle2 className="h-3.5 w-3.5 text-emerald-400 shrink-0" />
          <span>{toast}</span>
        </div>
      )}
    </div>
  );
}
