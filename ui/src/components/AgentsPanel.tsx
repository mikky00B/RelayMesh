import { useCallback, useEffect, useState } from 'react';
import {
  Bot,
  Check,
  Copy,
  Download,
  KeyRound,
  Laptop,
  Plus,
  Terminal,
  Trash2,
} from 'lucide-react';
import {
  createToken,
  deleteAgent,
  deleteDevice,
  deleteToken,
  fetchAgents,
  fetchAuditLog,
  fetchDevices,
  fetchMembers,
  fetchOAuthGrants,
  fetchTokens,
  inviteMember,
  registerDevice,
  removeMember,
  revokeOAuthGrant,
  saveAgent,
} from '../api';
import type {
  AgentsResponse,
  AuditEntry,
  DaemonPresence,
  OAuthGrant,
  UserDevice,
  WorkspaceAgent,
  WorkspaceInvite,
  WorkspaceMember,
  WorkspaceToken,
} from '../types';

interface Props {
  workspace: string;
  readOnly?: boolean;
  onlineDaemons?: DaemonPresence[];
  onChanged?: () => void;
  onNotify: (msg: string) => void;
  onError: (msg: string) => void;
}

const PRESETS: Omit<WorkspaceAgent, 'workspace_id' | 'created_at'>[] = [
  {
    agent_id: 'antigravity',
    display_name: 'Google Antigravity',
    driver: 'antigravity',
    wake_mode: 'push_rpc',
    trust_tier: 'T1_SANDBOXED',
    role_prompt: 'Lead architect & orchestrator. Break goals into DAG tasks, review diffs, and verify UI.',
    capabilities: ['architect', 'orchestrate', 'code_edit', 'ui_verify'],
  },
  {
    agent_id: 'codex',
    display_name: 'OpenAI Codex',
    driver: 'codex',
    wake_mode: 'push_cli',
    trust_tier: 'T1_SANDBOXED',
    role_prompt: 'Implement backend and frontend changes inside isolated Git worktrees and run tests.',
    capabilities: ['code_edit', 'run_tests', 'patch'],
  },
  {
    agent_id: 'zcode',
    display_name: 'ZCode (GLM-5.x)',
    driver: 'zcode',
    wake_mode: 'push_cli',
    trust_tier: 'T1_SANDBOXED',
    role_prompt: 'Independent cross-model code reviewer and parallel implementation branch.',
    capabilities: ['code_edit', 'code_review', 'glm'],
  },
  {
    agent_id: 'muse',
    display_name: 'Muse Code CLI (local)',
    driver: 'muse',
    wake_mode: 'push_cli',
    trust_tier: 'T1_SANDBOXED',
    role_prompt: 'Local CLI agent for product strategy, planning specs, and code edits.',
    capabilities: ['planning', 'reasoning', 'code_edit'],
  },
  {
    agent_id: 'web-manager',
    display_name: 'Web Manager (pull-only)',
    driver: 'mcp-generic',
    wake_mode: 'pull_mcp_only',
    trust_tier: 'T0_UNTRUSTED',
    role_prompt: 'Pull-only web planner or manager connected over remote MCP. Checks tasks when opened.',
    capabilities: ['mcp', 'planning', 'review'],
  },
  {
    agent_id: 'chatgpt-web',
    display_name: 'ChatGPT Web',
    driver: 'mcp-generic',
    wake_mode: 'pull_mcp_only',
    trust_tier: 'T0_UNTRUSTED',
    role_prompt: 'External research and spec drafting via remote MCP. Outputs carry T0 taint automatically.',
    capabilities: ['mcp', 'research'],
  },
];

function CopyButton({ value, label = 'Copy' }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard unavailable
    }
  };
  return (
    <button
      type="button"
      onClick={() => void copy()}
      className="rm-btn inline-flex items-center gap-1.5 rounded-md border border-zinc-800 bg-[#09090b] px-2.5 py-1 text-[11px] text-zinc-300 hover:border-zinc-600 hover:text-zinc-100 cursor-pointer shrink-0"
    >
      {copied ? (
        <>
          <Check className="h-3 w-3 text-emerald-400" />
          <span className="text-emerald-300">Copied</span>
        </>
      ) : (
        <>
          <Copy className="h-3 w-3" />
          <span>{label}</span>
        </>
      )}
    </button>
  );
}

export function AgentsPanel({ workspace, readOnly = false, onlineDaemons = [], onChanged, onNotify, onError }: Props) {
  const [meta, setMeta] = useState<AgentsResponse | null>(null);
  const [tokens, setTokens] = useState<WorkspaceToken[]>([]);
  const [devices, setDevices] = useState<UserDevice[]>([]);
  const [grants, setGrants] = useState<OAuthGrant[]>([]);
  const [members, setMembers] = useState<WorkspaceMember[]>([]);
  const [invites, setInvites] = useState<WorkspaceInvite[]>([]);
  const [auditEntries, setAuditEntries] = useState<AuditEntry[]>([]);
  const [inviteEmail, setInviteEmail] = useState('');
  const [inviteRole, setInviteRole] = useState<'admin' | 'member' | 'viewer'>('member');
  const [inviting, setInviting] = useState(false);
  const [loading, setLoading] = useState(true);

  const [agentId, setAgentId] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [driver, setDriver] = useState('codex');
  const [trustTier, setTrustTier] = useState('T1_SANDBOXED');
  const [rolePrompt, setRolePrompt] = useState('');
  const [capabilitiesRaw, setCapabilitiesRaw] = useState('');
  const [isManager, setIsManager] = useState(false);
  const [command, setCommand] = useState('');
  const [webhookUrl, setWebhookUrl] = useState('');
  const [savingAgent, setSavingAgent] = useState(false);

  const [deviceKey, setDeviceKey] = useState('');
  const [deviceLabel, setDeviceLabel] = useState('');
  const [savingDevice, setSavingDevice] = useState(false);

  const [tokenName, setTokenName] = useState('ChatGPT Web');
  const [creatingToken, setCreatingToken] = useState(false);
  const [revealedToken, setRevealedToken] = useState('');

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const agentsRes = await fetchAgents(workspace);
      setMeta(agentsRes);
      if (!readOnly) {
        const [toks, devs, oauthGrants, team, audit] = await Promise.all([
          fetchTokens(workspace).catch(() => []),
          fetchDevices().catch(() => []),
          fetchOAuthGrants().catch(() => []),
          fetchMembers(workspace).catch(() => ({ members: [], invites: [] })),
          fetchAuditLog(workspace).catch(() => []),
        ]);
        setTokens(toks);
        setDevices(devs);
        setGrants(oauthGrants);
        setMembers(team.members);
        setInvites(team.invites);
        setAuditEntries(audit);
      } else {
        setTokens([]);
        setDevices([]);
        setGrants([]);
        setMembers([]);
        setInvites([]);
        setAuditEntries([]);
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to load agents');
    } finally {
      setLoading(false);
    }
  }, [workspace, readOnly, onError]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const handleAddPreset = async (preset: (typeof PRESETS)[number]) => {
    if (readOnly) return;
    try {
      await saveAgent({ workspace_id: workspace, ...preset });
      onNotify(`Added ${preset.display_name} to workspace`);
      await loadAll();
      onChanged?.();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to add agent');
    }
  };

  const handleSaveCustom = async (e: React.FormEvent) => {
    e.preventDefault();
    if (readOnly || !agentId.trim() || savingAgent) return;
    setSavingAgent(true);
    try {
      const drv = meta?.built_in_drivers.find((d) => d.id === driver);
      const effectiveWake = webhookUrl.trim()
        ? 'push_webhook'
        : driver === 'custom-webhook'
          ? 'push_webhook'
          : driver === 'custom-cli'
            ? 'push_cli'
            : drv?.wake_mode || 'pull_mcp_only';
      const customCaps = capabilitiesRaw
        .split(',')
        .map((c) => c.trim())
        .filter(Boolean);
      await saveAgent({
        workspace_id: workspace,
        agent_id: agentId.trim().toLowerCase(),
        display_name: displayName.trim() || agentId.trim(),
        driver,
        wake_mode: effectiveWake,
        trust_tier: trustTier,
        role_prompt: rolePrompt.trim(),
        capabilities: customCaps.length > 0 ? customCaps : drv?.capabilities || [],
        command: command.trim() || undefined,
        webhook_url: webhookUrl.trim() || undefined,
        is_manager: isManager,
      });
      setAgentId('');
      setDisplayName('');
      setRolePrompt('');
      setCapabilitiesRaw('');
      setIsManager(false);
      setCommand('');
      setWebhookUrl('');
      onNotify('Saved agent seat');
      await loadAll();
      onChanged?.();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to save agent');
    } finally {
      setSavingAgent(false);
    }
  };

  const handleRemoveAgent = async (id: string) => {
    if (readOnly) return;
    try {
      await deleteAgent(workspace, id);
      onNotify(`Removed agent "${id}"`);
      await loadAll();
      onChanged?.();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to remove agent');
    }
  };

  const handleRegisterDevice = async (e: React.FormEvent) => {
    e.preventDefault();
    if (readOnly || !deviceKey.trim() || savingDevice) return;
    setSavingDevice(true);
    try {
      await registerDevice({ device_key: deviceKey.trim(), label: deviceLabel.trim() });
      setDeviceKey('');
      setDeviceLabel('');
      onNotify('Device public key registered for outbound sync');
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to register device');
    } finally {
      setSavingDevice(false);
    }
  };

  const handleRemoveDevice = async (id: string) => {
    if (readOnly) return;
    try {
      await deleteDevice(id);
      onNotify(`Removed device "${id}"`);
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to remove device');
    }
  };

  const handleCreateToken = async (e: React.FormEvent) => {
    e.preventDefault();
    if (readOnly || creatingToken) return;
    setCreatingToken(true);
    try {
      const res = await createToken(workspace, tokenName.trim() || 'MCP Client');
      setRevealedToken(res.token);
      setTokenName('');
      onNotify('Generated workspace MCP token');
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to create token');
    } finally {
      setCreatingToken(false);
    }
  };

  const handleRevokeToken = async (tokenId: string) => {
    if (readOnly) return;
    try {
      await deleteToken(workspace, tokenId);
      onNotify('Revoked MCP token');
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to revoke token');
    }
  };

  const handleRevokeGrant = async (clientId: string) => {
    if (readOnly) return;
    try {
      await revokeOAuthGrant(clientId);
      onNotify('Revoked OAuth client grant');
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to revoke OAuth grant');
    }
  };

  const handleInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    if (readOnly || !inviteEmail.trim() || inviting) return;
    setInviting(true);
    try {
      const res = await inviteMember({
        workspace_id: workspace,
        email: inviteEmail.trim(),
        role: inviteRole,
      });
      setInviteEmail('');
      onNotify(res.member ? `Added ${res.member.email} as ${res.member.role}` : `Invited ${res.invite.email} as ${res.invite.role}`);
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to invite member');
    } finally {
      setInviting(false);
    }
  };

  const handleRemoveMember = async (targetId: string) => {
    if (readOnly) return;
    try {
      await removeMember(workspace, targetId);
      onNotify('Updated team access');
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : 'Failed to remove member');
    }
  };

  const formatTimestamp = (iso?: string) => {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  };

  const configured = meta?.agents ?? [];
  const probeResults = meta?.probe_results ?? [];
  const syncWSURL = meta?.sync_ws_url || 'wss://relaymesh.example.com/sync/ws';
  const mcpURL = meta?.mcp_url || 'https://relaymesh.example.com/mcp';
  const keygenCmd = 'relayd sync keygen';
  const serveCmd = `relayd serve --supervise --repo . --workspaces auto --cloud-url ${syncWSURL}`;
  const serviceInstallCmd = `relayd service install --repo . --workspaces auto --cloud-url ${syncWSURL}`;
  const exportURL = `/api/v1/export?workspace=${encodeURIComponent(workspace)}`;
  const hasLocalProbeReady = probeResults.some((p) => p.available);
  const setupSteps = [
    { label: 'Workspace active', done: Boolean(workspace), detail: workspace || 'Select a workspace' },
    { label: 'Agent seat configured', done: configured.length > 0, detail: configured.length > 0 ? `${configured.length} seat${configured.length === 1 ? '' : 's'}` : 'Add a preset or custom seat' },
    {
      label: 'Credentials or device ready',
      done: devices.length > 0 || tokens.length > 0 || grants.length > 0 || hasLocalProbeReady,
      detail: hasLocalProbeReady ? 'Local adapter detected' : devices.length > 0 || tokens.length > 0 || grants.length > 0 ? 'Connected' : 'Pair daemon or generate token',
    },
    {
      label: 'Execution path ready',
      done: onlineDaemons.length > 0 || hasLocalProbeReady || (configured.length > 0 && configured.every((a) => a.wake_mode === 'pull_mcp_only')),
      detail: onlineDaemons.length > 0 ? `${onlineDaemons.length} daemon online` : hasLocalProbeReady ? 'Local CLI ready' : configured.length > 0 && configured.every((a) => a.wake_mode === 'pull_mcp_only') ? 'Pull-only MCP seats' : 'Start relayd service',
    },
  ];
  const displayTok = revealedToken || 'rmtk_YOUR_WORKSPACE_TOKEN';
  const mcpConfigJSON = JSON.stringify(
    {
      mcpServers: {
        relaymesh: {
          url: mcpURL,
          headers: {
            Authorization: `Bearer ${displayTok}`,
          },
        },
      },
    },
    null,
    2
  );

  if (loading && !meta) {
    return (
      <div className="rounded-xl border border-zinc-800 bg-[#111114] p-8 text-center text-xs text-zinc-400">
        Loading agents and connection settings…
      </div>
    );
  }

  return (
    <div className="space-y-5">
      {/* Guided Setup Checklist */}
      <section className="rounded-xl border border-zinc-800 bg-[#111114] px-5 py-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold text-zinc-50">Guided Setup Checklist</h2>
            <p className="text-xs text-zinc-400 mt-0.5">
              Verify each link in the loop for <code className="text-zinc-200">{workspace}</code> — works with any MCP client, A2A agent, or local CLI.
            </p>
          </div>
          <a
            href={exportURL}
            download={`relaymesh-${workspace}.json`}
            className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-1.5 text-xs font-medium text-zinc-200 hover:border-emerald-500/60 hover:text-zinc-50 shrink-0"
          >
            <Download className="h-3.5 w-3.5 text-emerald-400" />
            <span>Export Workspace JSON</span>
          </a>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
          {setupSteps.map((step, idx) => (
            <div
              key={step.label}
              className={`rounded-lg border px-3 py-2.5 flex items-start gap-2.5 ${
                step.done ? 'border-emerald-500/30 bg-emerald-500/5' : 'border-zinc-800 bg-[#09090b]/60'
              }`}
            >
              <span
                className={`mt-0.5 inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-[10px] font-mono ${
                  step.done ? 'bg-emerald-500/20 text-emerald-300' : 'bg-zinc-800 text-zinc-400'
                }`}
              >
                {step.done ? <Check className="h-2.5 w-2.5" /> : idx + 1}
              </span>
              <div className="min-w-0">
                <div className={`text-xs font-medium ${step.done ? 'text-zinc-100' : 'text-zinc-300'}`}>{step.label}</div>
                <div className="text-[11px] text-zinc-500 truncate">{step.detail}</div>
              </div>
            </div>
          ))}
        </div>
        {probeResults.length > 0 && (
          <div className="pt-2 border-t border-zinc-800/80 space-y-1.5">
            <div className="text-[11px] font-medium text-zinc-400">Local Adapter Probes</div>
            <div className="flex flex-wrap gap-2">
              {probeResults.map((p) => (
                <span
                  key={p.adapter_id}
                  title={p.details || (p.available ? 'Available' : 'Not detected on PATH')}
                  className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-mono text-[10px] ${
                    p.available
                      ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-300'
                      : 'border-zinc-800 bg-[#09090b] text-zinc-500'
                  }`}
                >
                  <span className={`h-1.5 w-1.5 rounded-full ${p.available ? 'bg-emerald-400' : 'bg-zinc-600'}`} />
                  <span>{p.adapter_id}</span>
                  <span>{p.available ? 'ready' : 'missing'}</span>
                </span>
              ))}
            </div>
          </div>
        )}
      </section>

      {/* Section 1: Workspace Agents */}
      <section className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden">
        <div className="px-5 py-4 border-b border-zinc-800 flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold text-zinc-50 flex items-center gap-2">
              <Bot className="h-4 w-4 text-emerald-400" />
              Workspace Agents
            </h2>
            <p className="text-xs text-zinc-400 mt-0.5">
              Define which AI agents collaborate in <code className="text-zinc-200">{workspace}</code> and their trust tiers.
            </p>
          </div>
          <span className="font-mono text-[11px] text-zinc-500">{configured.length} configured</span>
        </div>

        <div className="p-5 space-y-5">
          {!readOnly && (
            <div className="space-y-2">
              <div className="text-[11px] font-medium text-zinc-400">Quick-add presets</div>
              <div className="flex flex-wrap gap-2">
                {PRESETS.map((p) => {
                  const exists = configured.some((a) => a.agent_id === p.agent_id);
                  return (
                    <button
                      key={p.agent_id}
                      type="button"
                      disabled={exists}
                      onClick={() => void handleAddPreset(p)}
                      className={`rm-btn inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium cursor-pointer ${
                        exists
                          ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300 opacity-75 cursor-default'
                          : 'border-zinc-700 bg-[#09090b] text-zinc-200 hover:border-emerald-500/60 hover:text-zinc-50'
                      }`}
                    >
                      {exists ? <Check className="h-3 w-3" /> : <Plus className="h-3 w-3" />}
                      <span>{p.display_name}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {configured.length === 0 ? (
            <div className="rounded-lg border border-dashed border-zinc-800 bg-[#09090b]/50 p-6 text-center text-xs text-zinc-400">
              No agents added to this workspace yet. Click a preset above to seat your fleet in one click.
            </div>
          ) : (
            <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60">
              {configured.map((a) => (
                <div key={a.agent_id} className="px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-3">
                  <div className="space-y-1 min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs font-semibold text-zinc-100">{a.display_name}</span>
                      <code className="text-[11px] font-mono text-emerald-400">{a.agent_id}</code>
                      {a.is_manager && (
                        <span className="rounded-full border border-violet-500/35 bg-violet-500/10 px-2 py-0.5 text-[10px] font-medium text-violet-300">
                          manager
                        </span>
                      )}
                      <span
                        className={`rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                          a.wake_mode === 'pull_mcp_only'
                            ? 'border-amber-500/35 bg-amber-500/10 text-amber-300'
                            : 'border-emerald-500/35 bg-emerald-500/10 text-emerald-300'
                        }`}
                      >
                        {a.wake_mode === 'pull_mcp_only' ? 'pull-only — checks when opened' : `push — auto-wake (${a.wake_mode})`}
                      </span>
                      <span
                        className={`rounded-full border px-2 py-0.5 font-mono text-[10px] ${
                          a.trust_tier === 'T0_UNTRUSTED'
                            ? 'border-amber-500/35 bg-amber-500/10 text-amber-300'
                            : 'border-zinc-700 bg-zinc-800/70 text-zinc-300'
                        }`}
                      >
                        {a.trust_tier}
                      </span>
                    </div>
                    {a.role_prompt && <p className="text-xs text-zinc-400 leading-relaxed">{a.role_prompt}</p>}
                  </div>
                  {!readOnly && (
                    <button
                      type="button"
                      onClick={() => void handleRemoveAgent(a.agent_id)}
                      aria-label={`Remove ${a.agent_id}`}
                      className="rm-btn self-start sm:self-center rounded-md border border-zinc-800 p-1.5 text-zinc-500 hover:border-red-500/40 hover:text-red-300 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}

          {!readOnly && (
            <form onSubmit={(e) => void handleSaveCustom(e)} className="border-t border-zinc-800/80 pt-4 space-y-3">
              <div className="text-xs font-medium text-zinc-300">Add custom agent seat</div>
              <div className="grid grid-cols-1 sm:grid-cols-4 gap-3">
                <input
                  required
                  value={agentId}
                  onChange={(e) => setAgentId(e.target.value)}
                  placeholder="agent-id (e.g. qa-bot)"
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <input
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  placeholder="Display name"
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <select
                  value={driver}
                  onChange={(e) => setDriver(e.target.value)}
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 focus:border-emerald-500"
                >
                  <option value="antigravity">antigravity (push_rpc)</option>
                  <option value="codex">codex (push_cli)</option>
                  <option value="zcode">zcode (push_cli)</option>
                  <option value="muse">muse (push_cli)</option>
                  <option value="mcp-generic">mcp-generic (pull_mcp_only)</option>
                  <option value="custom-cli">custom-cli (push_cli)</option>
                  <option value="custom-webhook">custom-webhook (push_webhook)</option>
                </select>
                <select
                  value={trustTier}
                  onChange={(e) => setTrustTier(e.target.value)}
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 focus:border-emerald-500"
                >
                  <option value="T1_SANDBOXED">T1_SANDBOXED</option>
                  <option value="T0_UNTRUSTED">T0_UNTRUSTED</option>
                  <option value="T2_PRIVILEGED">T2_PRIVILEGED</option>
                </select>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <input
                  value={command}
                  onChange={(e) => setCommand(e.target.value)}
                  placeholder="Optional wake command (e.g. my-agent run)"
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-[11px] text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <input
                  type="url"
                  value={webhookUrl}
                  onChange={(e) => setWebhookUrl(e.target.value)}
                  placeholder="Optional wake webhook URL (https://...)"
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-[11px] text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 items-center">
                <input
                  value={capabilitiesRaw}
                  onChange={(e) => setCapabilitiesRaw(e.target.value)}
                  placeholder="Capabilities (e.g. code_edit, research)"
                  className="sm:col-span-2 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-[11px] text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <label className="inline-flex items-center gap-2 text-xs text-zinc-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={isManager}
                    onChange={(e) => setIsManager(e.target.checked)}
                    className="rounded border-zinc-600"
                  />
                  <span>Manager seat</span>
                </label>
              </div>
              <div className="flex flex-col sm:flex-row gap-3">
                <input
                  value={rolePrompt}
                  onChange={(e) => setRolePrompt(e.target.value)}
                  placeholder="Role instructions (e.g. Write integration tests and flag flaky cases)"
                  className="flex-1 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <button
                  type="submit"
                  disabled={savingAgent}
                  className="rm-btn rounded-lg bg-emerald-500 px-4 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer shrink-0"
                >
                  {savingAgent ? 'Saving…' : 'Add Agent'}
                </button>
              </div>
            </form>
          )}
        </div>
      </section>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        {/* Section 2: Local Daemon Sync */}
        <section className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden flex flex-col">
          <div className="px-5 py-4 border-b border-zinc-800">
            <h2 className="text-sm font-semibold text-zinc-50 flex items-center gap-2">
              <Laptop className="h-4 w-4 text-emerald-400" />
              Connect Local Daemon (<code>relayd</code>)
            </h2>
            <p className="text-xs text-zinc-400 mt-0.5">
              Connect local coding CLIs (Antigravity, Codex, ZCode, Muse Code) over outbound Ed25519 WebSocket sync — no port forwarding required.
            </p>
          </div>

          <div className="p-5 space-y-4 text-xs flex-1">
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-zinc-300 font-medium">
                <span>1. Generate your machine’s Ed25519 key</span>
                <CopyButton value={keygenCmd} />
              </div>
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 font-mono text-[11px] text-zinc-200 overflow-x-auto m-0">
                {keygenCmd}
              </pre>
            </div>

            {!readOnly && (
              <form onSubmit={(e) => void handleRegisterDevice(e)} className="space-y-2">
                <div className="text-zinc-300 font-medium">2. Paste the output (<code>DeviceID=Base64Key</code>)</div>
                <input
                  required
                  value={deviceKey}
                  onChange={(e) => setDeviceKey(e.target.value)}
                  placeholder="MyLaptop=AbCdEf..."
                  className="w-full rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 font-mono text-[11px] text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <div className="flex gap-2">
                  <input
                    value={deviceLabel}
                    onChange={(e) => setDeviceLabel(e.target.value)}
                    placeholder="Label (optional)"
                    className="flex-1 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                  />
                  <button
                    type="submit"
                    disabled={savingDevice}
                    className="rm-btn rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer shrink-0"
                  >
                    {savingDevice ? 'Registering…' : 'Register Device'}
                  </button>
                </div>
              </form>
            )}

            {devices.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-zinc-400">Registered devices</div>
                <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60">
                  {devices.map((d) => (
                    <div key={d.device_id} className="px-3 py-2 flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="font-mono text-[11px] text-zinc-100 truncate">{d.device_id}</div>
                        <div className="text-[10px] text-zinc-500 truncate">
                          {d.label}
                          {d.last_used_at ? ` · last seen ${formatTimestamp(d.last_used_at)}` : ' · never connected'}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void handleRemoveDevice(d.device_id)}
                        aria-label={`Remove ${d.device_id}`}
                        className="text-zinc-500 hover:text-red-300 cursor-pointer"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-zinc-300 font-medium">
                <span className="inline-flex items-center gap-1.5">
                  <Terminal className="h-3.5 w-3.5 text-emerald-400" />
                  3. Run daemon synced to this workspace
                </span>
                <CopyButton value={serveCmd} />
              </div>
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 font-mono text-[11px] text-zinc-200 overflow-x-auto whitespace-pre-wrap break-all m-0">
                {serveCmd}
              </pre>
            </div>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-zinc-300 font-medium">
                <span>Or install as a background OS service</span>
                <CopyButton value={serviceInstallCmd} />
              </div>
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 font-mono text-[11px] text-zinc-300 overflow-x-auto whitespace-pre-wrap break-all m-0">
                {serviceInstallCmd}
              </pre>
              <p className="text-[11px] text-zinc-500">
                Supports Linux (<code>systemd --user</code>), macOS (<code>launchd</code>), and Windows (Task Scheduler). Use <code>relayd service render</code> to preview first.
              </p>
            </div>
          </div>
        </section>

        {/* Section 3: Remote / Web MCP Clients */}
        <section className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden flex flex-col">
          <div className="px-5 py-4 border-b border-zinc-800">
            <h2 className="text-sm font-semibold text-zinc-50 flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-emerald-400" />
              Connect Remote / Web MCP Clients
            </h2>
            <p className="text-xs text-zinc-400 mt-0.5">
              Wire ChatGPT Web, Antigravity MCP, Cursor, or any Streamable HTTP MCP client using OAuth 2.1 or a scoped workspace token.
            </p>
          </div>

          <div className="p-5 space-y-4 text-xs flex-1">
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-zinc-300 font-medium">
                <span>Streamable HTTP MCP endpoint</span>
                <CopyButton value={mcpURL} />
              </div>
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 font-mono text-[11px] text-emerald-300 overflow-x-auto m-0">
                {mcpURL}
              </pre>
            </div>

            {!readOnly && (
              <form onSubmit={(e) => void handleCreateToken(e)} className="flex gap-2">
                <input
                  value={tokenName}
                  onChange={(e) => setTokenName(e.target.value)}
                  placeholder="Token label (e.g. ChatGPT Web)"
                  className="flex-1 rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <button
                  type="submit"
                  disabled={creatingToken}
                  className="rm-btn rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer shrink-0"
                >
                  {creatingToken ? 'Generating…' : 'Generate Token'}
                </button>
              </form>
            )}

            {revealedToken && (
              <div className="rounded-lg border border-emerald-500/40 bg-emerald-500/10 p-3 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[11px] font-semibold text-emerald-200">Copy now — shown only once</span>
                  <CopyButton value={revealedToken} label="Copy Token" />
                </div>
                <code className="block font-mono text-[11px] text-zinc-100 break-all">{revealedToken}</code>
              </div>
            )}

            {tokens.length > 0 && (
              <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60">
                {tokens.map((t) => (
                  <div key={t.token_id} className="px-3 py-2 flex items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="text-xs text-zinc-100 truncate">{t.name}</div>
                      <div className="font-mono text-[10px] text-zinc-500">
                        {t.token_prefix}
                        {t.last_used_at ? ` · used ${formatTimestamp(t.last_used_at)}` : ' · unused'}
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={() => void handleRevokeToken(t.token_id)}
                      aria-label={`Revoke ${t.name}`}
                      className="text-zinc-500 hover:text-red-300 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}

            {grants.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-zinc-400">Connected OAuth 2.1 clients</div>
                <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60">
                  {grants.map((g) => (
                    <div key={g.client_id} className="px-3 py-2 flex items-center justify-between gap-2">
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-xs text-zinc-100 truncate">{g.client_name}</span>
                          {g.expired && (
                            <span className="rounded border border-red-500/35 bg-red-500/10 px-1.5 py-0.2 text-[10px] text-red-300">
                              expired — reconnect
                            </span>
                          )}
                        </div>
                        <div className="font-mono text-[10px] text-zinc-500 truncate">
                          scope: {g.workspace_id || 'all workspaces'}
                          {g.expires_at ? ` · access exp ${formatTimestamp(g.expires_at)}` : ''}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => void handleRevokeGrant(g.client_id)}
                        aria-label={`Revoke OAuth grant for ${g.client_name}`}
                        className="text-zinc-500 hover:text-red-300 cursor-pointer shrink-0"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-zinc-300 font-medium">
                <span>MCP client JSON config</span>
                <CopyButton value={mcpConfigJSON} label="Copy JSON" />
              </div>
              <pre className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 font-mono text-[11px] text-zinc-200 overflow-x-auto m-0">
                {mcpConfigJSON}
              </pre>
            </div>
          </div>
        </section>
      </div>

      {/* Section 4: Team Access & Audit Log */}
      {!readOnly && (
        <section className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden">
          <div className="px-5 py-4 border-b border-zinc-800 flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 className="text-sm font-semibold text-zinc-50">Team Access &amp; Audit Log</h2>
              <p className="text-xs text-zinc-400 mt-0.5">
                Invite collaborators by email with <code>owner</code> / <code>admin</code> / <code>member</code> / <code>viewer</code> roles.
              </p>
            </div>
            <span className="font-mono text-[11px] text-zinc-500">{members.length} member{members.length === 1 ? '' : 's'}</span>
          </div>

          <div className="p-5 grid grid-cols-1 lg:grid-cols-2 gap-5 text-xs">
            <div className="space-y-3">
              <form onSubmit={(e) => void handleInvite(e)} className="flex flex-wrap gap-2">
                <input
                  type="email"
                  required
                  value={inviteEmail}
                  onChange={(e) => setInviteEmail(e.target.value)}
                  placeholder="teammate@company.com"
                  className="flex-1 min-w-[180px] rounded-lg border border-zinc-700 bg-[#09090b] px-3 py-2 text-xs text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500"
                />
                <select
                  aria-label="Member role"
                  value={inviteRole}
                  onChange={(e) => setInviteRole(e.target.value as 'admin' | 'member' | 'viewer')}
                  className="rounded-lg border border-zinc-700 bg-[#09090b] px-2.5 py-2 text-xs text-zinc-100 focus:border-emerald-500"
                >
                  <option value="member">member</option>
                  <option value="admin">admin</option>
                  <option value="viewer">viewer (read-only)</option>
                </select>
                <button
                  type="submit"
                  disabled={inviting}
                  className="rm-btn rounded-lg bg-emerald-500 px-3.5 py-2 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 cursor-pointer shrink-0"
                >
                  {inviting ? 'Inviting…' : 'Invite'}
                </button>
              </form>

              <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60">
                {members.map((m) => (
                  <div key={m.user_id} className="px-3 py-2 flex items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="text-zinc-100 truncate">{m.email || m.user_id}</div>
                    </div>
                    <div className="flex items-center gap-2 shrink-0">
                      <span className="rounded-full border border-zinc-700 bg-zinc-800/70 px-2 py-0.5 font-mono text-[10px] text-zinc-300">
                        {m.role}
                      </span>
                      {m.role !== 'owner' && (
                        <button
                          type="button"
                          onClick={() => void handleRemoveMember(m.user_id)}
                          aria-label={`Remove ${m.email || m.user_id}`}
                          className="text-zinc-500 hover:text-red-300 cursor-pointer"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                  </div>
                ))}
                {invites.map((inv) => (
                  <div key={inv.invite_id} className="px-3 py-2 flex items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="text-zinc-300 truncate">{inv.email}</div>
                      <div className="text-[10px] text-amber-300">pending invite</div>
                    </div>
                    <div className="flex items-center gap-2 shrink-0">
                      <span className="rounded-full border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 font-mono text-[10px] text-amber-300">
                        {inv.role}
                      </span>
                      <button
                        type="button"
                        onClick={() => void handleRemoveMember(inv.invite_id)}
                        aria-label={`Cancel invite for ${inv.email}`}
                        className="text-zinc-500 hover:text-red-300 cursor-pointer"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                ))}
                {members.length === 0 && invites.length === 0 && (
                  <div className="px-3 py-3 text-zinc-500">No collaborators invited yet.</div>
                )}
              </div>
            </div>

            <div className="space-y-2">
              <div className="text-[11px] font-medium text-zinc-400">Recent Audit Log</div>
              {auditEntries.length === 0 ? (
                <div className="rounded-lg border border-dashed border-zinc-800 bg-[#09090b]/50 px-3 py-3 text-zinc-500">
                  Team actions (invites, token revocations, gate approvals, reassignments) appear here.
                </div>
              ) : (
                <div className="divide-y divide-zinc-800/80 rounded-lg border border-zinc-800 bg-[#09090b]/60 max-h-56 overflow-auto">
                  {auditEntries.map((a) => (
                    <div key={a.audit_id} className="px-3 py-2 space-y-0.5">
                      <div className="flex items-center justify-between gap-2 text-[11px]">
                        <span className="font-mono text-emerald-300">{a.action}</span>
                        <span className="text-[10px] text-zinc-500">{formatTimestamp(a.created_at)}</span>
                      </div>
                      <div className="text-[10px] text-zinc-400 truncate">
                        {a.actor_email || a.actor_id}
                        {a.target ? ` → ${a.target}` : ''}
                        {a.detail ? ` (${a.detail})` : ''}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </section>
      )}
    </div>
  );
}
