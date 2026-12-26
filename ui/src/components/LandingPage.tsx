import { useState } from 'react';
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle2,
  Copy,
  FileDiff,
  GitBranch,
  Lock,
  ShieldAlert,
  Terminal,
} from 'lucide-react';
import type { AuthStatus } from '../types';

interface Props {
  onNavigate: (path: string) => void;
  authStatus: AuthStatus | null;
}

function BrandMark({ size = 20 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 20 20" fill="none" aria-hidden="true" className="shrink-0">
      <path d="M4 10L10 4L16 10L10 16L4 10Z" stroke="#52525b" strokeWidth="1.5" strokeLinejoin="round" />
      <path d="M10 4V16M4 10H16" stroke="#3f3f46" strokeWidth="1.25" />
      <circle cx="10" cy="4" r="2" fill="#fafafa" />
      <circle cx="16" cy="10" r="2" fill="#10b981" />
      <circle cx="10" cy="16" r="2" fill="#a1a1aa" />
      <circle cx="4" cy="10" r="2" fill="#a1a1aa" />
    </svg>
  );
}

function CopySnippet({ label, code }: { label: string; code: string }) {
  const [copied, setCopied] = useState(false);

  const onCopy = async () => {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard unavailable
    }
  };

  return (
    <div className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden">
      <div className="px-4 py-2.5 border-b border-zinc-800/80 flex items-center justify-between gap-3">
        <span className="text-xs font-medium text-zinc-400">{label}</span>
        <button
          type="button"
          onClick={() => void onCopy()}
          className="rm-btn inline-flex items-center gap-1.5 rounded-md border border-zinc-800 bg-[#09090b] px-2 py-1 text-[11px] text-zinc-400 hover:border-zinc-600 hover:text-zinc-200 cursor-pointer"
        >
          {copied ? (
            <>
              <Check className="h-3 w-3 text-emerald-400" />
              <span className="text-emerald-300">Copied</span>
            </>
          ) : (
            <>
              <Copy className="h-3 w-3" />
              <span>Copy</span>
            </>
          )}
        </button>
      </div>
      <pre className="p-4 text-[12px] font-mono text-zinc-200 overflow-x-auto leading-relaxed m-0">
        {code}
      </pre>
    </div>
  );
}

const MCP_TOOLS = [
  ['workspace_brief', 'Bounded Scoped Brief from each agent cursor delta'],
  ['task_create', 'DAG task node with Handoff Contract & depends_on'],
  ['task_claim', 'Atomic claim returning lease + monotonic fence'],
  ['task_complete', 'Close task, run verification hooks & unblock DAG'],
  ['task_fail', 'Record failure or requeue task & release lease'],
  ['artifact_read', 'Read versioned Living Artifact (@vN or latest)'],
  ['artifact_patch', 'Optimistic vN+1 patch with SHA-256 & sticky taint'],
  ['lease_acquire', 'TTL advisory lock on a file or resource URI'],
  ['lease_release', 'Explicit release of an owned advisory lease'],
  ['handoff_request', 'Policy-checked delegation (hops, deadlock, taint)'],
  ['gate_escalate', 'Pause autonomy and open a structured Human Gate'],
  ['thread_post', 'Lightweight coordination note or pinned decision'],
];

const DRIVERS = [
  ['Google Antigravity', 'antigravity', 'push_rpc', 'T1_SANDBOXED', 'Local MCP + agy CLI & isolated worktrees'],
  ['OpenAI Codex', 'codex', 'push_cli', 'T1_SANDBOXED', 'Headless codex exec inside Git worktrees'],
  ['ZCode', 'zcode', 'push_cli', 'T1_SANDBOXED', 'Independent cross-model coding & review'],
  ['Muse Code CLI', 'muse', 'push_cli', 'T1_SANDBOXED', 'Local CLI runner + MCP inside worktrees'],
  ['ChatGPT Web / Muse Web', 'mcp-generic', 'pull_mcp_only', 'T0_UNTRUSTED', 'OAuth 2.1 Streamable HTTP MCP + Ready Briefs'],
  ['Remote A2A Agents', 'a2a', 'push_a2a', 'T0_UNTRUSTED', 'Linux Foundation A2A Gateway (v1.0)'],
  ['Custom Polyglot Plugins', 'stdio RPC', 'push_rpc', 'Configurable', 'Zero-dep TS, Python, Go SDKs + relay-conformance'],
];

type StageTab = 'gate' | 'dag' | 'diff';

export function LandingPage({ onNavigate, authStatus }: Props) {
  const [stageTab, setStageTab] = useState<StageTab>('gate');
  const [approved, setApproved] = useState(false);
  const [heroCopied, setHeroCopied] = useState(false);

  const heroCmd = 'relayd serve --supervise --repo .';

  const copyHeroCmd = async () => {
    try {
      await navigator.clipboard.writeText(heroCmd);
      setHeroCopied(true);
      window.setTimeout(() => setHeroCopied(false), 1800);
    } catch {
      // Clipboard unavailable
    }
  };

  return (
    <div className="min-h-screen bg-[#09090b] text-zinc-100">
      {/* Top Nav */}
      <header className="sticky top-0 z-30 h-14 border-b border-zinc-800/80 bg-[#09090b]/90 backdrop-blur-sm">
        <div className="max-w-6xl mx-auto px-4 sm:px-6 h-full flex items-center justify-between gap-4">
          <a
            href="/"
            onClick={(e) => {
              e.preventDefault();
              onNavigate('/');
            }}
            className="inline-flex items-center gap-2.5 text-sm font-semibold tracking-tight text-zinc-50 whitespace-nowrap"
          >
            <BrandMark size={20} />
            <span>RelayMesh</span>
          </a>

          <nav aria-label="Primary navigation" className="hidden md:flex items-center gap-6 text-xs font-medium text-zinc-400">
            <a href="#architecture" className="hover:text-zinc-100 transition-colors">Architecture</a>
            <a href="#security" className="hover:text-zinc-100 transition-colors">Security</a>
            <a href="#agents" className="hover:text-zinc-100 transition-colors">Agents</a>
            <a href="#quickstart" className="hover:text-zinc-100 transition-colors">Quick Start</a>
            <a
              href="https://github.com/mikky00B/RelayMesh"
              target="_blank"
              rel="noreferrer"
              className="hover:text-zinc-100 transition-colors"
            >
              GitHub
            </a>
          </nav>

          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={() => onNavigate('/demo')}
              className="rm-btn rounded-lg border border-zinc-700 bg-[#111114] px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-[#18181b] cursor-pointer"
            >
              Live Demo
            </button>
            <button
              type="button"
              onClick={() => onNavigate('/app')}
              className="rm-btn rounded-lg bg-emerald-500 px-3 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
            >
              {authStatus?.authenticated ? 'Mission Control' : 'Sign In'}
            </button>
          </div>
        </div>
      </header>

      <main className="max-w-6xl mx-auto px-4 sm:px-6">
        {/* Hero */}
        <section className="pt-14 pb-16 sm:pt-20 sm:pb-20 space-y-10">
          <div className="max-w-3xl space-y-5">
            <h1 className="text-4xl sm:text-5xl lg:text-[56px] font-semibold tracking-[-0.035em] leading-[1.06] text-zinc-50 text-balance">
              Coordinate every AI agent on one deterministic blackboard.
            </h1>
            <p className="text-base sm:text-lg text-zinc-400 leading-relaxed max-w-[64ch]">
              RelayMesh unites local coding agents and web-only models — Google Antigravity, Codex, ZCode, Muse AI, ChatGPT Web, and any MCP or A2A agent — with isolated Git worktrees, cursor-delta briefs, and code-enforced safety gates in a single static Go binary.
            </p>
            <div className="flex flex-wrap items-center gap-3 pt-1">
              <button
                type="button"
                onClick={() => onNavigate('/demo')}
                className="rm-btn inline-flex items-center gap-2 rounded-lg bg-emerald-500 px-4 py-2.5 text-sm font-semibold text-zinc-950 hover:bg-emerald-400 cursor-pointer"
              >
                Explore Live Demo
                <ArrowRight className="h-4 w-4" />
              </button>
              <button
                type="button"
                onClick={() => onNavigate('/app')}
                className="rm-btn inline-flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#111114] px-4 py-2.5 text-sm font-medium text-zinc-100 hover:bg-[#18181b] cursor-pointer"
              >
                <Lock className="h-3.5 w-3.5 text-zinc-400" />
                {authStatus?.email_auth_enabled && !authStatus?.authenticated
                  ? 'Create Free Workspace'
                  : 'Open Mission Control'}
              </button>
              <button
                type="button"
                onClick={() => void copyHeroCmd()}
                title="Copy local daemon command"
                className="rm-btn inline-flex items-center gap-2 rounded-lg border border-zinc-800 bg-[#111114] px-3 py-2.5 font-mono text-xs text-zinc-300 hover:border-zinc-600 cursor-pointer"
              >
                <Terminal className="h-3.5 w-3.5 text-emerald-400" />
                <span>{heroCmd}</span>
                {heroCopied ? (
                  <Check className="h-3.5 w-3.5 text-emerald-400" />
                ) : (
                  <Copy className="h-3.5 w-3.5 text-zinc-500" />
                )}
              </button>
            </div>
          </div>

          {/* Interactive Product Stage */}
          <div className="rounded-2xl border border-zinc-800 bg-[#111114] overflow-hidden shadow-[0_24px_80px_rgba(0,0,0,0.65)]">
            <div className="h-12 px-4 border-b border-zinc-800 bg-[#0d0d10] flex items-center justify-between gap-4 overflow-x-auto">
              <div className="flex items-center gap-2.5 shrink-0">
                <BrandMark size={16} />
                <span className="text-xs font-semibold text-zinc-200">RelayMesh</span>
                <span className="text-zinc-700">/</span>
                <span className="font-mono text-[11px] text-zinc-400">demo</span>
              </div>

              <div className="inline-flex items-center gap-1 rounded-lg border border-zinc-800 bg-[#09090b] p-0.5 shrink-0">
                {[
                  { key: 'gate' as StageTab, label: 'Taint Gate', icon: <ShieldAlert className="h-3 w-3" /> },
                  { key: 'dag' as StageTab, label: 'Task DAG', icon: <GitBranch className="h-3 w-3" /> },
                  { key: 'diff' as StageTab, label: 'Worktree Diff', icon: <FileDiff className="h-3 w-3" /> },
                ].map((t) => (
                  <button
                    key={t.key}
                    type="button"
                    onClick={() => setStageTab(t.key)}
                    className={`rm-btn inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-[11px] font-medium cursor-pointer ${
                      stageTab === t.key ? 'bg-[#222226] text-zinc-50' : 'text-zinc-400 hover:text-zinc-200'
                    }`}
                  >
                    <span className={stageTab === t.key ? 'text-emerald-400' : 'text-zinc-500'}>{t.icon}</span>
                    {t.label}
                  </button>
                ))}
              </div>

              <button
                type="button"
                onClick={() => onNavigate('/demo')}
                className="hidden sm:inline-flex items-center gap-1 text-[11px] font-medium text-emerald-400 hover:text-emerald-300 shrink-0 cursor-pointer"
              >
                Open full workspace <ArrowRight className="h-3 w-3" />
              </button>
            </div>

            <div className="p-5 sm:p-6 bg-[#09090b] min-h-[290px] flex flex-col justify-center">
              {stageTab === 'gate' && (
                <div className="grid grid-cols-1 lg:grid-cols-[1fr_1.1fr] gap-5 items-center">
                  <div className="space-y-3">
                    <div className="flex items-center gap-2 text-xs text-zinc-400">
                      <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />
                      <span>codex completed <code className="text-zinc-200">patch-ratelimit@v2</code></span>
                    </div>
                    <div className="flex items-center gap-2 text-xs text-zinc-400">
                      <span className="h-1.5 w-1.5 rounded-full bg-emerald-400" />
                      <span>zcode completed <code className="text-zinc-200">review-ratelimit@v1</code></span>
                    </div>
                    <div
                      className={`rounded-xl border p-4 space-y-1.5 transition-colors ${
                        approved
                          ? 'border-emerald-500/40 bg-emerald-500/10'
                          : 'border-amber-500/40 bg-amber-500/10'
                      }`}
                    >
                      <div className="flex items-center justify-between text-xs">
                        <span className="font-semibold text-zinc-50">Merge patch &amp; tag release</span>
                        <span
                          className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${
                            approved ? 'bg-emerald-500/20 text-emerald-300' : 'bg-amber-500/20 text-amber-300'
                          }`}
                        >
                          {approved ? 'completed' : 'input required'}
                        </span>
                      </div>
                      <p className="text-xs text-zinc-300">
                        {approved
                          ? 'Human approval recorded as gate.resolved. Merge unlocked safely.'
                          : 'Handoff to T2_PRIVILEGED paused deterministically in Go policy engine.'}
                      </p>
                    </div>
                  </div>

                  <div
                    className={`rounded-xl border p-5 space-y-4 bg-[#111114] transition-colors ${
                      approved ? 'border-emerald-500/50' : 'border-amber-500/50'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span
                          className={`rounded-full border px-2.5 py-0.5 text-[11px] font-semibold ${
                            approved
                              ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300'
                              : 'border-amber-500/40 bg-amber-500/15 text-amber-300'
                          }`}
                        >
                          {approved ? 'Resolved' : 'Taint Boundary'}
                        </span>
                        <span className="font-mono text-[11px] text-zinc-500">interactive preview</span>
                      </div>
                      {approved && (
                        <button
                          type="button"
                          onClick={() => setApproved(false)}
                          className="text-[11px] text-zinc-400 hover:text-zinc-200 cursor-pointer"
                        >
                          Reset
                        </button>
                      )}
                    </div>
                    <p className="text-sm text-zinc-200 leading-relaxed">
                      Handoff from <code className="text-zinc-50">zcode → antigravity (T2_PRIVILEGED)</code> consumes tainted context derived from <code className="text-amber-300">agent:chatgpt-web</code>.
                    </p>
                    <div className="flex flex-wrap items-center gap-2">
                      <button
                        type="button"
                        onClick={() => setApproved(true)}
                        disabled={approved}
                        className={`rm-btn inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold cursor-pointer ${
                          approved
                            ? 'bg-emerald-600 text-zinc-50'
                            : 'bg-emerald-500 text-zinc-950 hover:bg-emerald-400'
                        }`}
                      >
                        <CheckCircle2 className="h-3.5 w-3.5" />
                        {approved ? 'Approved' : 'Approve Promotion'}
                      </button>
                      <button
                        type="button"
                        onClick={() => onNavigate('/demo')}
                        className="rm-btn rounded-lg border border-zinc-700 bg-[#18181b] px-3.5 py-2 text-xs font-medium text-zinc-200 hover:bg-[#222226] cursor-pointer"
                      >
                        Inspect Real Demo
                      </button>
                    </div>
                  </div>
                </div>
              )}

              {stageTab === 'dag' && (
                <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                  {[
                    { state: 'input required', taint: true, title: 'Implement token-bucket rate limiter', agent: 'codex', meta: 'h:1 · t:1 · $0.29', border: 'border-amber-500/50' },
                    { state: 'queued', taint: false, title: 'Cross-model security review (+3 debate forks)', agent: 'zcode / muse', meta: 'h:0 · t:0 · $0.07', border: 'border-zinc-800' },
                    { state: 'queued', taint: false, title: 'Merge patch & tag release (T2_PRIVILEGED)', agent: 'antigravity', meta: 'depends on review', border: 'border-zinc-800' },
                  ].map((node) => (
                    <div key={node.title} className={`rounded-xl border ${node.border} bg-[#111114] p-4 space-y-3`}>
                      <div className="flex items-center justify-between gap-2">
                        <span className="rounded-full border border-zinc-700 bg-zinc-800/80 px-2 py-0.5 text-[10px] font-medium text-zinc-300">
                          {node.state}
                        </span>
                        {node.taint && (
                          <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 text-[10px] font-semibold text-amber-300">
                            <AlertTriangle className="h-2.5 w-2.5" /> T0 TAINT
                          </span>
                        )}
                      </div>
                      <div className="text-sm font-semibold text-zinc-100 leading-snug">{node.title}</div>
                      <div className="flex items-center justify-between pt-2 border-t border-zinc-800/80 text-[11px] tabular-nums">
                        <span className="text-zinc-200 font-medium">{node.agent}</span>
                        <span className="font-mono text-zinc-500 text-[10px]">{node.meta}</span>
                      </div>
                    </div>
                  ))}
                </div>
              )}

              {stageTab === 'diff' && (
                <div className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden font-mono text-xs leading-6">
                  <div className="px-4 py-2 border-b border-zinc-800 flex items-center justify-between text-[11px]">
                    <span className="text-zinc-200">middleware/ratelimit.go · v1 → v2</span>
                    <span className="tabular-nums">
                      <span className="text-emerald-400 mr-2">+25</span>
                      <span className="text-red-400">-8</span>
                    </span>
                  </div>
                  <div className="divide-y divide-zinc-900/60">
                    <div className="px-4 bg-red-500/12 text-red-200">- type Bucket struct {'{'} tokens int; last time.Time {'}'}</div>
                    <div className="px-4 bg-emerald-500/12 text-emerald-200">+ type Bucket struct {'{'} tokens float64; last time.Time {'}'}</div>
                    <div className="px-4 bg-emerald-500/12 text-emerald-200">+ mu sync.Mutex</div>
                    <div className="px-4 bg-emerald-500/12 text-emerald-200">+ refillRate float64 // tokens/sec (100 req/min = 1.667/s)</div>
                    <div className="px-4 bg-emerald-500/12 text-emerald-200">+ w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))</div>
                  </div>
                </div>
              )}
            </div>
          </div>
        </section>

        {/* Architecture Split */}
        <section id="architecture" className="py-16 border-t border-zinc-800/80 grid grid-cols-1 lg:grid-cols-[1fr_1.1fr] gap-12 items-start">
          <div className="space-y-6">
            <h2 className="text-2xl sm:text-3xl font-semibold tracking-tight text-zinc-50">
              Built for real autonomous work, not flat chat threads.
            </h2>
            <p className="text-sm sm:text-base text-zinc-400 leading-relaxed">
              Every action is recorded in an append-only event ledger backed by pure-Go SQLite WAL locally and PostgreSQL in the cloud. When an agent wakes up, RelayMesh compiles only the unread delta since its last cursor.
            </p>
            <dl className="space-y-4 pt-2">
              <div className="border-t border-zinc-800/80 pt-4">
                <dt className="text-sm font-semibold text-zinc-100">Scoped Context Projection</dt>
                <dd className="text-xs sm:text-sm text-zinc-400 mt-1 leading-relaxed">
                  Deliver the task contract, pinned decisions, versioned artifacts, and unread event delta — eliminating sprawling transcripts and summary erosion.
                </dd>
              </div>
              <div className="border-t border-zinc-800/80 pt-4">
                <dt className="text-sm font-semibold text-zinc-100">Isolated Git Worktrees &amp; Fencing Leases</dt>
                <dd className="text-xs sm:text-sm text-zinc-400 mt-1 leading-relaxed">
                  Parallel coding agents edit separate checkouts under <code className="text-zinc-200">.relaymesh/worktrees/</code> with TTL advisory locks and monotonic fencing tokens.
                </dd>
              </div>
              <div className="border-t border-zinc-800/80 pt-4">
                <dt className="text-sm font-semibold text-zinc-100">Outbound Encrypted Hybrid Sync</dt>
                <dd className="text-xs sm:text-sm text-zinc-400 mt-1 leading-relaxed">
                  Local <code className="text-zinc-200">relayd</code> dials outbound to <code className="text-zinc-200">relay-cloud</code> using Ed25519 device signatures and optional AES-256-GCM E2E payloads — zero inbound port forwarding.
                </dd>
              </div>
            </dl>
          </div>

          <div className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden">
            <div className="px-4 py-3 border-b border-zinc-800 flex items-center justify-between text-xs">
              <span className="font-semibold text-zinc-200">Compact MCP Surface</span>
              <span className="font-mono text-zinc-500">12 core tools</span>
            </div>
            <div className="divide-y divide-zinc-800/70">
              {MCP_TOOLS.map(([name, desc]) => (
                <div key={name} className="px-4 py-2.5 flex flex-col sm:flex-row sm:items-center justify-between gap-1 text-xs">
                  <code className="font-mono text-emerald-400 shrink-0">{name}</code>
                  <span className="text-zinc-400 sm:text-right">{desc}</span>
                </div>
              ))}
            </div>
          </div>
        </section>

        {/* Security Section */}
        <section id="security" className="py-16 border-t border-zinc-800/80 space-y-8">
          <div className="max-w-2xl space-y-3">
            <h2 className="text-2xl sm:text-3xl font-semibold tracking-tight text-zinc-50">
              Guardrails enforced in Go, never left to prompts.
            </h2>
            <p className="text-sm sm:text-base text-zinc-400 leading-relaxed">
              Even if an agent is prompt-injected by external web content, RelayMesh deterministically enforces trust boundaries, cycle detectors, and budget ceilings before privileged actions execute.
            </p>
          </div>

          <div className="rounded-xl border border-zinc-800 bg-[#111114] p-5 sm:p-6 grid grid-cols-1 md:grid-cols-3 gap-6">
            <div className="space-y-2">
              <span className="inline-flex rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-amber-300">
                T0_UNTRUSTED
              </span>
              <p className="text-xs text-zinc-400 leading-relaxed">
                Web chats, scraped research, and remote A2A tasks. Outputs carry sticky <code className="text-zinc-200">taint_lineage</code> forward automatically.
              </p>
            </div>
            <div className="space-y-2">
              <span className="inline-flex rounded-full border border-zinc-700 bg-zinc-800/80 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-zinc-200">
                T1_SANDBOXED
              </span>
              <p className="text-xs text-zinc-400 leading-relaxed">
                Local coding agents operating inside isolated Git worktrees with scoped HMAC-SHA256 task tokens and strict JSON schema sanitization.
              </p>
            </div>
            <div className="space-y-2">
              <span className="inline-flex rounded-full border border-emerald-500/40 bg-emerald-500/15 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-emerald-300">
                T2_PRIVILEGED
              </span>
              <p className="text-xs text-zinc-400 leading-relaxed">
                Merges, deploys, and external publishing. Any tainted input crossing this boundary pauses automatically at a Human Gate.
              </p>
            </div>
          </div>

          <div className="grid grid-cols-2 lg:grid-cols-4 gap-4 text-xs border-t border-zinc-800/80 pt-6">
            <div>
              <div className="font-semibold text-zinc-100">Hop &amp; Turn Caps</div>
              <p className="text-zinc-400 mt-1">Stops runaway delegation chains deterministically.</p>
            </div>
            <div>
              <div className="font-semibold text-zinc-100">Ping-Pong Deadlock</div>
              <p className="text-zinc-400 mt-1">Pauses repeating A ↔ B handoff loops automatically.</p>
            </div>
            <div>
              <div className="font-semibold text-zinc-100">Per-Task Spend Caps</div>
              <p className="text-zinc-400 mt-1">Hard USD budget ceilings trip <code className="text-zinc-200">budget_exceeded</code> gates.</p>
            </div>
            <div>
              <div className="font-semibold text-zinc-100">OAuth 2.1 + PKCE</div>
              <p className="text-zinc-400 mt-1">RFC 9728 / 8414 / 8707 protection for remote MCP.</p>
            </div>
          </div>
        </section>

        {/* Supported Agents Table */}
        <section id="agents" className="py-16 border-t border-zinc-800/80 space-y-6">
          <div className="max-w-2xl space-y-2">
            <h2 className="text-2xl sm:text-3xl font-semibold tracking-tight text-zinc-50">
              Works across vendors, runtimes, and languages.
            </h2>
            <p className="text-sm text-zinc-400">
              Scaffold a custom adapter in TypeScript, Python, or Go with <code className="text-zinc-200">relayd adapter init</code> and verify all 7 protocol checks with <code className="text-zinc-200">relay-conformance</code>.
            </p>
          </div>

          <div className="overflow-x-auto rounded-xl border border-zinc-800 bg-[#111114]">
            <table className="w-full text-left text-xs border-collapse">
              <thead>
                <tr className="border-b border-zinc-800 text-[11px] font-medium text-zinc-500">
                  <th className="px-4 py-3">Agent / Driver</th>
                  <th className="px-4 py-3">ID</th>
                  <th className="px-4 py-3">Wake Mode</th>
                  <th className="px-4 py-3">Default Trust</th>
                  <th className="px-4 py-3">Integration</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800/70">
                {DRIVERS.map(([name, id, mode, tier, note]) => (
                  <tr key={name} className="hover:bg-[#18181b]/70">
                    <td className="px-4 py-3 font-medium text-zinc-100 whitespace-nowrap">{name}</td>
                    <td className="px-4 py-3 font-mono text-zinc-300 whitespace-nowrap">{id}</td>
                    <td className="px-4 py-3 font-mono text-zinc-400 whitespace-nowrap">{mode}</td>
                    <td className="px-4 py-3 whitespace-nowrap">
                      <span
                        className={`rounded-full border px-2 py-0.5 font-mono text-[10px] ${
                          tier === 'T0_UNTRUSTED'
                            ? 'border-amber-500/35 bg-amber-500/10 text-amber-300'
                            : 'border-zinc-700 bg-zinc-800/70 text-zinc-300'
                        }`}
                      >
                        {tier}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-zinc-400">{note}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>

        {/* Quick Start */}
        <section id="quickstart" className="py-16 border-t border-zinc-800/80 space-y-6">
          <div className="space-y-2">
            <h2 className="text-2xl sm:text-3xl font-semibold tracking-tight text-zinc-50">
              Start locally or self-host in minutes.
            </h2>
            <p className="text-sm text-zinc-400">
              Zero CGO dependencies. Single static binaries for Linux, macOS, and Windows.
            </p>
          </div>
          <div className="grid grid-cols-1 lg:grid-cols-3 gap-4">
            <CopySnippet
              label="1. Run Local Daemon + Demo"
              code={`./bin/relayd serve \\
  --supervise \\
  --seed-demo \\
  --repo .`}
            />
            <CopySnippet
              label="2. Wire stdio MCP Client"
              code={`{
  "mcpServers": {
    "relaymesh": {
      "command": "/path/to/relayd",
      "args": ["mcp"]
    }
  }
}`}
            />
            <CopySnippet
              label="3. Self-Host Cloud Hub"
              code={`RELAYCLOUD_UI_PASSWORD=... \\
RELAYCLOUD_SEED_DEMO=true \\
docker compose up -d --build`}
            />
          </div>
        </section>
      </main>

      <footer className="border-t border-zinc-800/80 py-8 mt-8">
        <div className="max-w-6xl mx-auto px-4 sm:px-6 flex flex-wrap items-center justify-between gap-4 text-xs text-zinc-500">
          <div className="inline-flex items-center gap-2">
            <BrandMark size={16} />
            <span className="text-zinc-300 font-medium">RelayMesh</span>
            <span>· Apache License 2.0</span>
          </div>
          <div className="flex items-center gap-5">
            <button type="button" onClick={() => onNavigate('/demo')} className="hover:text-zinc-200 cursor-pointer">
              Live Demo
            </button>
            <button type="button" onClick={() => onNavigate('/app')} className="hover:text-zinc-200 cursor-pointer">
              Mission Control
            </button>
            <a
              href="https://github.com/mikky00B/RelayMesh"
              target="_blank"
              rel="noreferrer"
              className="hover:text-zinc-200"
            >
              GitHub
            </a>
          </div>
        </div>
      </footer>
    </div>
  );
}
