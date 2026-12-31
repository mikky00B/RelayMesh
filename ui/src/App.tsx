import { Suspense, lazy, useCallback, useEffect, useRef, useState } from 'react';
import {
  Bot,
  CheckCircle2,
  Eye,
  FileDiff,
  FolderPlus,
  GitBranch,
  History,
  LogOut,
  Plus,
  RefreshCw,
  ShieldAlert,
  X,
} from 'lucide-react';
import {
  ApiError,
  createTask,
  createWorkspace,
  fetchAuthStatus,
  fetchDigest,
  fetchOverview,
  fetchWorkspaces,
  forkTask,
  logoutOperator,
  pinDecision,
  resolveGate,
  seedDemoWorkspace,
  unpinDecision,
} from './api';
import { LoginView } from './components/LoginView';
import type { AuthStatus, OverviewResponse, WorkspaceItem } from './types';

const AgentsPanel = lazy(() => import('./components/AgentsPanel').then((m) => ({ default: m.AgentsPanel })));
const ArtifactDiff = lazy(() => import('./components/ArtifactDiff').then((m) => ({ default: m.ArtifactDiff })));
const EventTimeline = lazy(() => import('./components/EventTimeline').then((m) => ({ default: m.EventTimeline })));
const GateInbox = lazy(() => import('./components/GateInbox').then((m) => ({ default: m.GateInbox })));
const LandingPage = lazy(() => import('./components/LandingPage').then((m) => ({ default: m.LandingPage })));
const TaskDAG = lazy(() => import('./components/TaskDAG').then((m) => ({ default: m.TaskDAG })));

type TabKey = 'dag' | 'gates' | 'artifacts' | 'timeline' | 'agents';

const TAB_ORDER: TabKey[] = ['dag', 'gates', 'artifacts', 'timeline', 'agents'];

function normalizeRoute(pathname: string): '/' | '/demo' | '/app' {
  if (pathname.startsWith('/demo')) return '/demo';
  if (pathname.startsWith('/app')) return '/app';
  return '/';
}

function readWorkspaceParam(): string {
  try {
    return new URLSearchParams(window.location.search).get('workspace') || '';
  } catch {
    return '';
  }
}

function readTabParam(): TabKey | null {
  try {
    const t = new URLSearchParams(window.location.search).get('tab') || '';
    return TAB_ORDER.includes(t as TabKey) ? (t as TabKey) : null;
  } catch {
    return null;
  }
}

function readMagicParam(): string {
  try {
    return new URLSearchParams(window.location.search).get('magic') || '';
  } catch {
    return '';
  }
}

function isSafeOAuthNext(next: string | null | undefined): next is string {
  return Boolean(next && next.startsWith('/oauth/authorize') && !next.startsWith('//'));
}

function readOAuthNextParam(): string {
  try {
    const next = new URLSearchParams(window.location.search).get('next') || '';
    return isSafeOAuthNext(next) ? next : '';
  } catch {
    return '';
  }
}

function PanelFallback() {
  return (
    <div className="flex items-center justify-center h-[420px] rounded-xl border border-zinc-800 bg-[#111114]/70 text-xs text-zinc-400">
      Loading view…
    </div>
  );
}

function RelayMeshMark() {
  return (
    <svg width="20" height="20" viewBox="0 0 20 20" fill="none" aria-hidden="true" className="shrink-0">
      <path d="M4 10L10 4L16 10L10 16L4 10Z" stroke="#52525b" strokeWidth="1.5" strokeLinejoin="round" />
      <path d="M10 4V16M4 10H16" stroke="#3f3f46" strokeWidth="1.25" />
      <circle cx="10" cy="4" r="2" fill="#fafafa" />
      <circle cx="16" cy="10" r="2" fill="#10b981" />
      <circle cx="10" cy="16" r="2" fill="#a1a1aa" />
      <circle cx="4" cy="10" r="2" fill="#a1a1aa" />
    </svg>
  );
}

export default function App() {
  const [route, setRoute] = useState<'/' | '/demo' | '/app'>(() => normalizeRoute(window.location.pathname));
  const [initialMagicToken, setInitialMagicToken] = useState<string>(() => readMagicParam());
  const [oauthNext, setOauthNext] = useState<string>(() => readOAuthNextParam());
  const [authStatus, setAuthStatus] = useState<AuthStatus | null>(null);
  const [authLoaded, setAuthLoaded] = useState(false);

  const [workspaceItems, setWorkspaceItems] = useState<WorkspaceItem[]>([]);
  const [workspace, setWorkspace] = useState<string>(() =>
    normalizeRoute(window.location.pathname) === '/demo' ? 'demo' : readWorkspaceParam()
  );
  const [tab, setTab] = useState<TabKey>(() => readTabParam() ?? 'dag');
  const [pinStatement, setPinStatement] = useState('');
  const [pinScope, setPinScope] = useState('workspace');
  const [pinRationale, setPinRationale] = useState('');
  const [pinOpen, setPinOpen] = useState(false);
  const [pinning, setPinning] = useState(false);
  const [data, setData] = useState<OverviewResponse | null>(null);
  const [sseConnected, setSseConnected] = useState(false);
  const [error, setError] = useState('');
  const [toast, setToast] = useState('');
  const [refreshing, setRefreshing] = useState(false);

  const [title, setTitle] = useState('');
  const [goal, setGoal] = useState('');
  const [preferredAgent, setPreferredAgent] = useState('');
  const [requiredCaps, setRequiredCaps] = useState('');
  const [taskLane, setTaskLane] = useState('');
  const [maxCost, setMaxCost] = useState('2.50');
  const [submitting, setSubmitting] = useState(false);

  const [digestMarkdown, setDigestMarkdown] = useState('');
  const [digestOpen, setDigestOpen] = useState(false);
  const [digestLoading, setDigestLoading] = useState(false);

  const [newWsName, setNewWsName] = useState('');
  const [creatingWs, setCreatingWs] = useState(false);

  const dialogRef = useRef<HTMLDialogElement>(null);
  const wsDialogRef = useRef<HTMLDialogElement>(null);
  const toastTimer = useRef<number | null>(null);

  const navigate = useCallback((to: string) => {
    const next = normalizeRoute(to);
    if (window.location.pathname !== next) {
      window.history.pushState({}, '', next);
    }
    setOauthNext('');
    setRoute(next);
    setError('');
    if (next === '/demo') {
      setWorkspace('demo');
      setTab('dag');
    } else if (next === '/app') {
      setWorkspace((prev) => {
        if (prev && prev !== 'demo') return prev;
        return authStatus?.default_workspace || (authStatus?.role === 'member' ? '' : 'default');
      });
    }
    window.scrollTo({ top: 0 });
  }, [authStatus?.default_workspace, authStatus?.role]);

  useEffect(() => {
    const onPop = () => {
      const next = normalizeRoute(window.location.pathname);
      setRoute(next);
      if (next === '/demo') {
        setWorkspace('demo');
      } else if (next === '/app') {
        const ws = readWorkspaceParam();
        if (ws) setWorkspace(ws);
        const t = readTabParam();
        if (t) setTab(t);
      }
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);

  const refreshAuth = useCallback(async (preferredWS?: string) => {
    try {
      const st = await fetchAuthStatus();
      setAuthStatus(st);
      if (!st.auth_enabled || st.authenticated) {
        const wsRes = await fetchWorkspaces();
        setWorkspaceItems(wsRes.workspace_items);
        if (normalizeRoute(window.location.pathname) === '/app') {
          const urlWS = readWorkspaceParam();
          setWorkspace((prev) => {
            if (preferredWS) return preferredWS;
            if (urlWS && wsRes.workspaces.includes(urlWS)) return urlWS;
            if (prev && prev !== 'demo' && wsRes.workspaces.includes(prev)) return prev;
            if (st.default_workspace) return st.default_workspace;
            if (wsRes.workspaces.length > 0) return wsRes.workspaces[0];
            return st.role === 'member' ? '' : 'default';
          });
        }
      } else {
        setWorkspaceItems([]);
      }
    } catch {
      setAuthStatus({
        auth_enabled: false,
        authenticated: true,
        user: 'local',
        role: 'admin',
        default_workspace: 'default',
        mode: 'local',
        demo_workspace: 'demo',
      });
      setWorkspace((prev) => prev || 'default');
    } finally {
      setAuthLoaded(true);
    }
  }, []);

  useEffect(() => {
    void refreshAuth();
  }, [refreshAuth]);

  const demoWorkspace = authStatus?.demo_workspace || 'demo';
  const isUnauthLocked = Boolean(authStatus?.auth_enabled && !authStatus.authenticated);

  useEffect(() => {
    if (authLoaded && !isUnauthLocked && route === '/app' && isSafeOAuthNext(oauthNext)) {
      const target = oauthNext;
      setOauthNext('');
      window.location.assign(target);
    }
  }, [authLoaded, isUnauthLocked, route, oauthNext]);
  const isMember = Boolean(authStatus?.auth_enabled && authStatus.authenticated && authStatus.role === 'member');
  const activeWsItem = workspaceItems.find((w) => w.workspace_id === (workspace || authStatus?.default_workspace || ''));
  const isViewer = route === '/app' && activeWsItem?.role === 'viewer';
  const isReadOnlyDemo = (route === '/demo' && (isUnauthLocked || isMember)) || isViewer;
  const fallbackWS = isMember ? authStatus?.default_workspace || workspaceItems[0]?.workspace_id || '' : 'default';
  const activeWorkspace = route === '/demo' ? demoWorkspace : workspace || fallbackWS;

  // Keep /app URL deep-link synced with the active workspace (and avoid overwriting OAuth ?next=).
  useEffect(() => {
    if (route !== '/app' || !activeWorkspace || oauthNext) return;
    try {
      const params = new URLSearchParams(window.location.search);
      if (params.get('magic') || params.get('next')) return;
      if (params.get('workspace') !== activeWorkspace) {
        params.set('workspace', activeWorkspace);
        window.history.replaceState({}, '', `/app?${params.toString()}`);
      }
    } catch {
      // Ignore URL sync errors
    }
  }, [route, activeWorkspace, oauthNext]);

  const onlineDaemons = data?.daemons ?? [];
  const pushSeats = (data?.workspace_agents ?? []).filter((a) => a.wake_mode !== 'pull_mcp_only');
  const showMissingDaemonWarning =
    authStatus?.mode === 'cloud' && pushSeats.length > 0 && onlineDaemons.length === 0 && !isReadOnlyDemo;
  const decisions = data?.decisions ?? [];

  const handlePinDecision = async (e: React.FormEvent) => {
    e.preventDefault();
    if (isReadOnlyDemo || !activeWorkspace || !pinStatement.trim() || pinning) return;
    setPinning(true);
    try {
      await pinDecision({
        workspace_id: activeWorkspace,
        scope: pinScope,
        statement: pinStatement.trim(),
        rationale: pinRationale.trim() || undefined,
      });
      setPinStatement('');
      setPinRationale('');
      setPinOpen(false);
      notify('Pinned decision');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to pin decision');
    } finally {
      setPinning(false);
    }
  };

  const handleUnpinDecision = async (decisionId: string) => {
    if (isReadOnlyDemo || !activeWorkspace) return;
    try {
      await unpinDecision(activeWorkspace, decisionId);
      notify('Unpinned decision');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to unpin decision');
    }
  };
  const needsLogin = route === '/app' && isUnauthLocked;
  const shouldLoadDashboard =
    authLoaded &&
    Boolean(activeWorkspace) &&
    (route === '/demo' || (route === '/app' && !needsLogin));

  const notify = useCallback((msg: string) => {
    setToast(msg);
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(''), 3400);
  }, []);

  const load = useCallback(
    async (showSpinner = false) => {
      if (!shouldLoadDashboard || !activeWorkspace) return;
      if (showSpinner) setRefreshing(true);
      try {
        const ov = await fetchOverview(activeWorkspace);
        setData(ov);
        setError('');
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          void refreshAuth();
          return;
        }
        setError(e instanceof Error ? e.message : 'Failed to load workspace overview');
      } finally {
        if (showSpinner) setRefreshing(false);
      }
    },
    [activeWorkspace, shouldLoadDashboard, refreshAuth]
  );

  useEffect(() => {
    if (!shouldLoadDashboard || !activeWorkspace) return;
    void load();
    const es = new EventSource(`/api/v1/stream?workspace=${encodeURIComponent(activeWorkspace)}`);
    es.onopen = () => setSseConnected(true);
    es.onerror = () => setSseConnected(false);
    es.addEventListener('relaymesh', () => {
      void load();
    });
    return () => {
      es.close();
      setSseConnected(false);
      if (toastTimer.current) window.clearTimeout(toastTimer.current);
    };
  }, [activeWorkspace, shouldLoadDashboard, load]);

  // Keyboard shortcuts 1–4 for view switching
  useEffect(() => {
    if (!shouldLoadDashboard) return;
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
  }, [shouldLoadDashboard]);

  const openNewTaskModal = () => {
    if (isReadOnlyDemo) return;
    dialogRef.current?.showModal();
  };

  const closeNewTaskModal = () => {
    dialogRef.current?.close();
  };

  const handleDialogBackdropClick = (e: React.MouseEvent<HTMLDialogElement>) => {
    if (e.target === dialogRef.current) closeNewTaskModal();
  };

  const handleWsDialogBackdropClick = (e: React.MouseEvent<HTMLDialogElement>) => {
    if (e.target === wsDialogRef.current) wsDialogRef.current?.close();
  };

  const handleCreateTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() || !goal.trim() || submitting || !activeWorkspace) return;
    setSubmitting(true);
    try {
      const parsedCost = Number(maxCost);
      const capsList = requiredCaps
        .split(',')
        .map((c) => c.trim())
        .filter(Boolean);
      await createTask({
        workspace_id: activeWorkspace,
        title: title.trim(),
        goal: goal.trim(),
        preferred_agent: preferredAgent || undefined,
        required_capabilities: capsList.length > 0 ? capsList : undefined,
        lane: taskLane.trim() || undefined,
        max_cost_usd: Number.isFinite(parsedCost) && parsedCost > 0 ? parsedCost : undefined,
      });
      setTitle('');
      setGoal('');
      setRequiredCaps('');
      setTaskLane('');
      closeNewTaskModal();
      notify('Task created on Blackboard');
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create task');
    } finally {
      setSubmitting(false);
    }
  };

  const handleCreateWorkspace = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleaned = newWsName.trim();
    if (!cleaned || creatingWs) return;
    setCreatingWs(true);
    try {
      const created = await createWorkspace(cleaned);
      setNewWsName('');
      wsDialogRef.current?.close();
      const wsRes = await fetchWorkspaces();
      setWorkspaceItems(wsRes.workspace_items);
      setWorkspace(created.workspace_id);
      if (route !== '/app') {
        window.history.pushState({}, '', '/app');
        setRoute('/app');
      }
      notify(`Created workspace "${created.name}"`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create workspace');
    } finally {
      setCreatingWs(false);
    }
  };

  const handleSeedDemo = useCallback(async () => {
    if (!activeWorkspace) return;
    try {
      const res = await seedDemoWorkspace(activeWorkspace);
      notify(
        res.already_seeded
          ? `Workspace "${activeWorkspace}" already has ${res.event_count} events`
          : `Seeded sample workflow (${res.event_count} events)`
      );
      await load();
      const wsRes = await fetchWorkspaces();
      setWorkspaceItems(wsRes.workspace_items);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to seed sample workflow');
    }
  }, [activeWorkspace, notify, load]);

  const handleForkDebate = useCallback(
    async (taskId: string) => {
      if (isReadOnlyDemo || !activeWorkspace) return;
      try {
        const res = await forkTask(taskId, {
          workspace_id: activeWorkspace,
          mode: 'debate',
          agents: ['codex', 'zcode', 'muse'],
        });
        notify(`Spawned ${res.forked_task_ids.length} blind debate branches`);
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to fork debate');
      }
    },
    [activeWorkspace, isReadOnlyDemo, notify, load]
  );

  const handleReplay = useCallback(
    async (taskId: string, fromSeq: number) => {
      if (isReadOnlyDemo || !activeWorkspace) return;
      try {
        await forkTask(taskId, { workspace_id: activeWorkspace, mode: 'replay', from_seq: fromSeq });
        notify(`Forked replay branch from seq #${fromSeq}`);
        setTab('dag');
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to fork replay');
      }
    },
    [activeWorkspace, isReadOnlyDemo, notify, load]
  );

  const handleResolveGate = useCallback(
    async (
      gateId: string,
      decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort',
      note: string
    ) => {
      if (isReadOnlyDemo || !activeWorkspace) return;
      try {
        await resolveGate(gateId, { workspace_id: activeWorkspace, decision, note });
        notify(`Gate ${gateId} resolved (${decision})`);
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to resolve gate');
      }
    },
    [activeWorkspace, isReadOnlyDemo, notify, load]
  );

  const handleLogout = async () => {
    try {
      await logoutOperator();
      setWorkspace('');
      await refreshAuth();
      navigate('/');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to sign out');
    }
  };

  if (route === '/') {
    return (
      <Suspense
        fallback={
          <div className="min-h-screen bg-[#09090b] text-zinc-400 flex items-center justify-center text-xs">
            Loading RelayMesh…
          </div>
        }
      >
        <LandingPage onNavigate={navigate} authStatus={authStatus} />
      </Suspense>
    );
  }

  if (!authLoaded) {
    return (
      <div className="min-h-screen bg-[#09090b] text-zinc-400 flex items-center justify-center text-xs">
        Loading RelayMesh…
      </div>
    );
  }

  if (needsLogin) {
    return (
      <LoginView
        authStatus={authStatus}
        initialMagicToken={initialMagicToken}
        onNavigate={navigate}
        onSuccess={(defaultWS) => {
          setInitialMagicToken('');
          const nextTarget = readOAuthNextParam() || oauthNext;
          if (isSafeOAuthNext(nextTarget)) {
            setOauthNext('');
            window.location.assign(nextTarget);
            return;
          }
          void refreshAuth(defaultWS);
          if (defaultWS) setWorkspace(defaultWS);
        }}
      />
    );
  }

  const openGateCount = data?.open_gates.length ?? 0;

  const tabs: { key: TabKey; label: string; icon: React.ReactNode; badge?: number; alert?: boolean }[] = [
    { key: 'dag', label: 'Task DAG', icon: <GitBranch className="h-3.5 w-3.5" />, badge: data?.tasks.length },
    {
      key: 'gates',
      label: 'Gate Inbox',
      icon: <ShieldAlert className="h-3.5 w-3.5" />,
      badge: openGateCount,
      alert: openGateCount > 0,
    },
    { key: 'artifacts', label: 'Artifact Diffs', icon: <FileDiff className="h-3.5 w-3.5" />, badge: data?.artifacts.length },
    { key: 'timeline', label: 'Time-Travel Replay', icon: <History className="h-3.5 w-3.5" />, badge: data?.events.length },
    { key: 'agents', label: 'Agents & Connect', icon: <Bot className="h-3.5 w-3.5" />, badge: data?.workspace_agents?.length },
  ];

  const metrics = [
    { label: 'Tasks', value: String(data?.tasks.length ?? 0) },
    { label: 'Events Logged', value: String(data?.stats.event_count ?? 0) },
    { label: 'Active Leases', value: String(data?.stats.active_leases ?? 0) },
    { label: 'Open Gates', value: String(openGateCount), warn: openGateCount > 0 },
    { label: 'Living Artifacts', value: String(data?.stats.artifact_count ?? 0) },
  ];

  const selectorItems: WorkspaceItem[] =
    workspaceItems.some((item) => item.workspace_id === activeWorkspace) || !activeWorkspace
      ? workspaceItems
      : [{ workspace_id: activeWorkspace, name: activeWorkspace }, ...workspaceItems];

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100">
      {/* Top Bar (56px) */}
      <header className="sticky top-0 z-20 h-14 border-b border-zinc-800/90 bg-[#09090b]/95 backdrop-blur-sm">
        <div className="max-w-[1440px] mx-auto px-4 sm:px-6 h-full flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 min-w-0">
            <a
              href="/"
              onClick={(e) => {
                e.preventDefault();
                navigate('/');
              }}
              className="inline-flex items-center gap-2.5 text-sm font-semibold tracking-tight text-zinc-50 whitespace-nowrap"
            >
              <RelayMeshMark />
              <span>RelayMesh</span>
            </a>
            <span className="hidden sm:inline text-zinc-700" aria-hidden="true">/</span>

            {!isReadOnlyDemo && selectorItems.length > 0 ? (
              <div className="hidden sm:inline-flex items-center gap-1.5">
                <div className="inline-flex items-center gap-2 rounded-md border border-zinc-800 bg-[#111114] px-2 py-0.5 text-xs text-zinc-300">
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${
                      sseConnected ? 'bg-emerald-500 rm-live-dot' : 'bg-zinc-500'
                    }`}
                  />
                  <label htmlFor="ws-select" className="sr-only">Workspace</label>
                  <select
                    id="ws-select"
                    value={activeWorkspace}
                    onChange={(e) => setWorkspace(e.target.value)}
                    className="bg-transparent font-mono text-[11px] text-zinc-200 focus:outline-none cursor-pointer max-w-[190px]"
                  >
                    {selectorItems.map((item) => (
                      <option key={item.workspace_id} value={item.workspace_id} className="bg-[#111114] text-zinc-100">
                        {item.name === item.workspace_id
                          ? item.workspace_id
                          : `${item.name} (${item.workspace_id.slice(0, 7)})`}
                      </option>
                    ))}
                  </select>
                  <span className="text-zinc-500 text-[11px]">{sseConnected ? 'live' : 'syncing'}</span>
                </div>
                {authStatus?.auth_enabled && authStatus.authenticated && (
                  <button
                    type="button"
                    onClick={() => wsDialogRef.current?.showModal()}
                    title="Create new workspace"
                    aria-label="New workspace"
                    className="rm-btn inline-flex items-center gap-1 rounded-md border border-zinc-800 bg-[#111114] px-2 py-1 text-[11px] font-medium text-zinc-300 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
                  >
                    <FolderPlus className="h-3.5 w-3.5 text-emerald-400" />
                    <span className="hidden md:inline">Workspace</span>
                  </button>
                )}
              </div>
            ) : (
              <span className="hidden sm:inline-flex items-center gap-2 rounded-md border border-zinc-800 bg-[#111114] px-2 py-0.5 text-xs text-zinc-300">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    sseConnected ? 'bg-emerald-500 rm-live-dot' : 'bg-zinc-500'
                  }`}
                />
                <span className="font-mono text-[11px]">{activeWorkspace}</span>
                <span className="text-zinc-500 text-[11px]">demo</span>
              </span>
            )}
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
            {shouldLoadDashboard && (
              <button
                type="button"
                disabled={digestLoading}
                onClick={async () => {
                  if (!activeWorkspace) return;
                  setDigestLoading(true);
                  try {
                    const d = await fetchDigest(activeWorkspace);
                    setDigestMarkdown(d.markdown);
                    setDigestOpen(true);
                  } catch (err) {
                    setError(err instanceof Error ? err.message : 'Failed to generate digest');
                  } finally {
                    setDigestLoading(false);
                  }
                }}
                className="rm-btn hidden sm:inline-flex items-center gap-1.5 rounded-lg border border-zinc-800 bg-[#111114] px-2.5 py-1.5 text-xs font-medium text-zinc-200 hover:bg-[#18181b] cursor-pointer"
              >
                {digestLoading ? 'Digest…' : 'Digest'}
              </button>
            )}
            {isReadOnlyDemo ? (
              <button
                type="button"
                onClick={() => navigate('/app')}
                className="rm-btn inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
              >
                <span>{authStatus?.authenticated ? 'Open My Workspace' : 'Sign In'}</span>
              </button>
            ) : (
              <button
                type="button"
                onClick={openNewTaskModal}
                className="rm-btn inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5 stroke-[2.25]" />
                <span>New Task</span>
              </button>
            )}
            <button
              type="button"
              onClick={() => void load(true)}
              aria-label="Refresh workspace"
              title="Refresh workspace"
              className="rm-btn rounded-lg border border-zinc-800 bg-[#111114] p-2 text-zinc-400 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} />
            </button>
            {authStatus?.auth_enabled && authStatus.authenticated && (
              <>
                {authStatus.email && (
                  <span
                    title={authStatus.email}
                    className="hidden md:inline-flex items-center rounded-lg border border-zinc-800 bg-[#111114] px-2.5 py-1.5 font-mono text-[11px] text-zinc-300 max-w-[180px] truncate"
                  >
                    {authStatus.email}
                  </span>
                )}
                <button
                  type="button"
                  onClick={() => void handleLogout()}
                  aria-label="Sign out"
                  title="Sign out"
                  className="rm-btn rounded-lg border border-zinc-800 bg-[#111114] p-2 text-zinc-400 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
                >
                  <LogOut className="h-3.5 w-3.5" />
                </button>
              </>
            )}
          </div>
        </div>
      </header>

      {isReadOnlyDemo && (
        <div className="border-b border-zinc-800 bg-[#111114]">
          <div className="max-w-[1440px] mx-auto px-4 sm:px-6 py-2 flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="inline-flex items-center gap-2 text-zinc-300">
              <Eye className="h-3.5 w-3.5 text-emerald-400 shrink-0" />
              <span>
                <strong className="text-zinc-100">Read-Only Live Demo</strong> — real event-sourced workspace served by RelayMesh.{' '}
                {authStatus?.authenticated
                  ? 'Switch to your personal workspace to create tasks or resolve gates.'
                  : 'Sign in with email to create your own isolated workspace.'}
              </span>
            </div>
            <button
              type="button"
              onClick={() => navigate('/app')}
              className="font-medium text-emerald-400 hover:text-emerald-300 cursor-pointer"
            >
              {authStatus?.authenticated ? 'Open My Workspace →' : 'Sign In / Create Workspace →'}
            </button>
          </div>
        </div>
      )}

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
          className="rounded-xl border border-zinc-800 bg-[#111114] grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 divide-y sm:divide-y-0 sm:divide-x divide-zinc-800/90 tabular-nums overflow-hidden"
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

        {/* Daemon Presence & Missing-Daemon Warning */}
        {shouldLoadDashboard && (onlineDaemons.length > 0 || showMissingDaemonWarning) && (
          <div className="flex flex-wrap items-center gap-2.5">
            {onlineDaemons.length > 0 ? (
              <div className="inline-flex items-center gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-1.5 text-[11px] text-emerald-200">
                <span className="h-1.5 w-1.5 rounded-full bg-emerald-400 rm-live-dot" aria-hidden="true" />
                <span>
                  Daemon online ·{' '}
                  <strong className="font-mono text-emerald-100">
                    {onlineDaemons.map((d) => d.device_id).join(', ')}
                  </strong>
                </span>
              </div>
            ) : (
              <div
                role="status"
                className="flex flex-wrap items-center justify-between gap-2 w-full rounded-lg border border-amber-500/35 bg-amber-500/10 px-3.5 py-2 text-xs text-amber-200"
              >
                <span>
                  No local daemon is currently serving this workspace — push seats (
                  <code className="font-mono text-amber-100">
                    {pushSeats.map((s) => s.agent_id).join(', ')}
                  </code>
                  ) will not wake automatically until a daemon connects.
                </span>
                <button
                  type="button"
                  onClick={() => setTab('agents')}
                  className="rm-btn rounded-md border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] font-semibold text-amber-100 hover:bg-amber-500/25 cursor-pointer shrink-0"
                >
                  Open Agents &amp; Connect
                </button>
              </div>
            )}
          </div>
        )}

        {/* Pinned Decisions Bar */}
        {shouldLoadDashboard && (decisions.length > 0 || !isReadOnlyDemo) && (
          <section className="rounded-xl border border-zinc-800/90 bg-[#111114]/80 px-4 py-3 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-xs font-medium text-zinc-200">
                <span>Pinned Decisions</span>
                <span className="rounded-full bg-zinc-800 px-2 py-0.5 font-mono text-[10px] text-zinc-400 tabular-nums">
                  {decisions.length}
                </span>
              </div>
              {!isReadOnlyDemo && (
                <button
                  type="button"
                  onClick={() => setPinOpen((v) => !v)}
                  className="rm-btn inline-flex items-center gap-1 rounded-md border border-zinc-700 bg-[#18181b] px-2.5 py-1 text-[11px] font-medium text-zinc-200 hover:bg-[#222226] cursor-pointer"
                >
                  <Plus className="h-3 w-3 text-emerald-400" aria-hidden="true" />
                  <span>{pinOpen ? 'Close' : 'Pin Decision'}</span>
                </button>
              )}
            </div>

            {pinOpen && !isReadOnlyDemo && (
              <form onSubmit={(e) => void handlePinDecision(e)} className="grid grid-cols-1 md:grid-cols-12 gap-2 pt-1">
                <select
                  aria-label="Decision scope"
                  value={pinScope}
                  onChange={(e) => setPinScope(e.target.value)}
                  className="md:col-span-2 rounded-lg border border-zinc-700 bg-[#09090b] px-2.5 py-1.5 text-xs text-zinc-100 focus:border-emerald-500"
                >
                  <option value="workspace">workspace</option>
                  <option value="architecture">architecture</option>
                  <option value="process">process</option>
                </select>
                <input
                  required
                  value={pinStatement}
                  onChange={(e) => setPinStatement(e.target.value)}
                  placeholder="Decision statement (e.g. Ship API v2 behind feature flag)"
                  className="md:col-span-5 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-1.5 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <input
                  value={pinRationale}
                  onChange={(e) => setPinRationale(e.target.value)}
                  placeholder="Optional rationale"
                  className="md:col-span-3 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-1.5 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <button
                  type="submit"
                  disabled={pinning || !pinStatement.trim()}
                  className="md:col-span-2 rm-btn rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
                >
                  {pinning ? 'Pinning…' : 'Save Pin'}
                </button>
              </form>
            )}

            {decisions.length > 0 && (
              <div className="flex flex-wrap gap-2">
                {decisions.map((d) => (
                  <div
                    key={d.decision_id}
                    className="inline-flex items-start gap-2 rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-1.5 text-[11px] max-w-full"
                  >
                    <span className="rounded border border-emerald-500/30 bg-emerald-500/10 px-1.5 py-0.5 font-mono text-[10px] text-emerald-300 shrink-0">
                      {d.scope}
                    </span>
                    <div className="min-w-0">
                      <div className="text-zinc-100 font-medium break-words">{d.statement}</div>
                      {d.rationale && <div className="text-[10px] text-zinc-500 break-words">{d.rationale}</div>}
                    </div>
                    {!isReadOnlyDemo && (
                      <button
                        type="button"
                        onClick={() => void handleUnpinDecision(d.decision_id)}
                        aria-label={`Unpin decision ${d.statement}`}
                        className="text-zinc-500 hover:text-red-300 cursor-pointer shrink-0 ml-1"
                      >
                        <X className="h-3 w-3" aria-hidden="true" />
                      </button>
                    )}
                  </div>
                ))}
              </div>
            )}
          </section>
        )}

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
              1–5
            </kbd>
            to switch views
          </p>
        </div>

        {/* Active View Panel */}
        <section role="tabpanel">
          <Suspense fallback={<PanelFallback />}>
            {tab === 'dag' && (
              <TaskDAG
                workspace={activeWorkspace}
                tasks={data?.tasks ?? []}
                agents={data?.workspace_agents ?? []}
                events={data?.events ?? []}
                openGates={data?.open_gates ?? []}
                onForkDebate={handleForkDebate}
                onNewTask={openNewTaskModal}
                onOpenGates={() => setTab('gates')}
                onSeedDemo={isReadOnlyDemo ? undefined : () => void handleSeedDemo()}
                onRefresh={() => load()}
                onNotify={notify}
                readOnly={isReadOnlyDemo}
              />
            )}
            {tab === 'gates' && (
              <GateInbox
                openGates={data?.open_gates ?? []}
                resolvedGates={data?.resolved_gates ?? []}
                tasks={data?.tasks ?? []}
                onResolve={handleResolveGate}
                readOnly={isReadOnlyDemo}
              />
            )}
            {tab === 'artifacts' && (
              <ArtifactDiff
                workspace={activeWorkspace}
                artifacts={data?.artifacts ?? []}
                readOnly={isReadOnlyDemo}
                onPromoteDecision={async (art) => {
                  await pinDecision({
                    workspace_id: activeWorkspace,
                    scope: 'artifact',
                    statement: `Adopted ${art.title} (${art.artifact_id}@v${art.version})`,
                    rationale: `SHA-256 ${art.sha256.slice(0, 12)}`,
                  });
                  notify(`Promoted ${art.artifact_id}@v${art.version} to pinned decision`);
                  await load();
                }}
              />
            )}
            {tab === 'timeline' && (
              <EventTimeline events={data?.events ?? []} onReplay={handleReplay} readOnly={isReadOnlyDemo} />
            )}
            {tab === 'agents' && (
              <AgentsPanel
                workspace={activeWorkspace}
                readOnly={isReadOnlyDemo}
                onlineDaemons={onlineDaemons}
                onChanged={() => void load()}
                onNotify={notify}
                onError={setError}
              />
            )}
          </Suspense>
        </section>
      </main>

      {/* Native <dialog> for New Task */}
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
                Dispatches a queued DAG node into workspace <code className="text-zinc-200">{activeWorkspace}</code>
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
                  Assigned seat
                </label>
                <select
                  id="nt-agent"
                  value={preferredAgent}
                  onChange={(e) => setPreferredAgent(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 focus:border-emerald-500"
                >
                  <option value="">Unassigned (auto-route)</option>
                  {(data?.workspace_agents ?? []).map((a) => (
                    <option key={a.agent_id} value={a.agent_id}>
                      {a.display_name} ({a.wake_mode === 'pull_mcp_only' ? 'pull-only' : 'push'})
                    </option>
                  ))}
                </select>
                {(data?.workspace_agents?.length ?? 0) === 0 && (
                  <p className="text-[11px] text-zinc-500">
                    No seats configured yet —{' '}
                    <button
                      type="button"
                      onClick={() => {
                        closeNewTaskModal();
                        setTab('agents');
                      }}
                      className="text-emerald-400 hover:underline cursor-pointer"
                    >
                      add one in Agents &amp; Connect
                    </button>
                    .
                  </p>
                )}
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

            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <label htmlFor="nt-caps" className="block text-xs font-medium text-zinc-300">
                  Required capabilities (optional)
                </label>
                <input
                  id="nt-caps"
                  value={requiredCaps}
                  onChange={(e) => setRequiredCaps(e.target.value)}
                  placeholder="code_edit, run_tests"
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
              </div>
              <div className="space-y-1.5">
                <label htmlFor="nt-lane" className="block text-xs font-medium text-zinc-300">
                  Subagent lane (optional)
                </label>
                <input
                  id="nt-lane"
                  value={taskLane}
                  onChange={(e) => setTaskLane(e.target.value)}
                  placeholder="e.g. research, review"
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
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

      {/* Manager Digest Modal */}
      {digestOpen && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Manager Standup Digest"
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDigestOpen(false);
          }}
        >
          <div className="w-full max-w-xl rounded-2xl border border-zinc-800 bg-[#111114] shadow-2xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-3.5 border-b border-zinc-800">
              <h2 className="text-sm font-semibold text-zinc-50">Manager Standup Digest</h2>
              <button
                type="button"
                aria-label="Close digest"
                onClick={() => setDigestOpen(false)}
                className="rounded-md p-1 text-zinc-400 hover:bg-[#222226] hover:text-zinc-100 cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="p-5 space-y-3">
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] p-3.5 font-mono text-[11px] text-zinc-200 whitespace-pre-wrap max-h-96 overflow-auto m-0">
                {digestMarkdown}
              </pre>
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={() => {
                    void navigator.clipboard.writeText(digestMarkdown);
                    notify('Copied standup digest');
                  }}
                  className="rm-btn rounded-lg border border-zinc-700 bg-[#18181b] px-3.5 py-1.5 text-xs font-medium text-zinc-200 hover:bg-[#222226] cursor-pointer"
                >
                  Copy Markdown
                </button>
                <button
                  type="button"
                  onClick={() => setDigestOpen(false)}
                  className="rm-btn rounded-lg bg-emerald-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
                >
                  Done
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Native <dialog> for New Workspace */}
      <dialog
        ref={wsDialogRef}
        onClick={handleWsDialogBackdropClick}
        aria-labelledby="new-ws-dialog-title"
        className="rm-dialog"
      >
        <form onSubmit={(e) => void handleCreateWorkspace(e)} className="flex flex-col">
          <div className="flex items-center justify-between px-5 py-4 border-b border-zinc-800">
            <div>
              <h2 id="new-ws-dialog-title" className="text-sm font-semibold text-zinc-50">
                Create Isolated Workspace
              </h2>
              <p className="text-xs text-zinc-400 mt-0.5">
                Gets its own event ledger, tasks, artifacts, leases, and Human Gates.
              </p>
            </div>
            <button
              type="button"
              onClick={() => wsDialogRef.current?.close()}
              aria-label="Close dialog"
              className="rm-btn rounded-md p-1.5 text-zinc-400 hover:bg-[#222226] hover:text-zinc-100 cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
          <div className="px-5 py-4 space-y-1.5">
            <label htmlFor="nw-name" className="block text-xs font-medium text-zinc-300">
              Workspace name
            </label>
            <input
              id="nw-name"
              required
              maxLength={48}
              value={newWsName}
              onChange={(e) => setNewWsName(e.target.value)}
              placeholder="e.g. Launch Campaign"
              className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
            />
          </div>
          <div className="flex items-center justify-end gap-2 px-5 py-3.5 border-t border-zinc-800 bg-[#09090b]/40 rounded-b-[14px]">
            <button
              type="button"
              onClick={() => wsDialogRef.current?.close()}
              className="rm-btn rounded-lg border border-zinc-700 bg-transparent px-3.5 py-1.5 text-xs font-medium text-zinc-300 hover:bg-[#18181b] hover:text-zinc-100 cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={creatingWs}
              className="rm-btn rounded-lg bg-emerald-500 px-4 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer"
            >
              {creatingWs ? 'Creating…' : 'Create Workspace'}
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
