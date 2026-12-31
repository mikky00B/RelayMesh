import { useState } from 'react';
import { CheckCircle2, PauseCircle, ShieldAlert, ShieldCheck, XCircle } from 'lucide-react';
import type { GateSummary, TaskSummary } from '../types';

interface Props {
  openGates: GateSummary[];
  resolvedGates: GateSummary[];
  tasks?: TaskSummary[];
  readOnly?: boolean;
  onResolve: (
    gateId: string,
    decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort',
    note: string
  ) => Promise<void> | void;
}

const REASON_LABELS: Record<string, string> = {
  taint_boundary: 'Taint Boundary',
  deadlock: 'Ping-Pong Deadlock',
  budget_exceeded: 'Budget Exceeded',
  hop_limit: 'Hop Limit',
  destructive_action: 'Destructive Action',
  agent_requested: 'Agent Escalation',
};

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;

export function GateInbox({ openGates, resolvedGates, tasks = [], readOnly, onResolve }: Props) {
  const [notes, setNotes] = useState<Record<string, string>>({});
  const [busyId, setBusyId] = useState<string | null>(null);

  const handleAction = async (
    gateId: string,
    decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort'
  ) => {
    setBusyId(gateId);
    try {
      await onResolve(gateId, decision, notes[gateId] ?? '');
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-6">
      <section aria-labelledby="open-gates-heading" className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <ShieldAlert className={`h-4 w-4 ${openGates.length > 0 ? 'text-amber-400' : 'text-zinc-500'}`} />
            <h2 id="open-gates-heading" className="text-sm font-semibold text-zinc-100">
              Open Human Gates
            </h2>
            <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] font-medium text-zinc-300 tabular-nums">
              {openGates.length}
            </span>
          </div>
          {openGates.length > 0 && (
            <span className="text-xs text-zinc-400">
              Autonomous execution paused pending review
            </span>
          )}
        </div>

        {openGates.length === 0 ? (
          <div className="rounded-xl border border-zinc-800 bg-[#111114] p-10 text-center flex flex-col items-center">
            <ShieldCheck className="h-6 w-6 text-emerald-500 mb-2" />
            <p className="text-sm font-medium text-zinc-200">All clear</p>
            <p className="text-xs text-zinc-400 mt-1">
              Autonomous execution is not paused on any policy, deadlock, or taint gate.
            </p>
          </div>
        ) : (
          <div className="grid gap-3.5">
            {openGates.map((g) => {
              const sourceIds = Array.from(new Set(g.summary.match(UUID_RE) ?? []));
              const linkedTask = tasks.find((t) => t.task_id === g.task_id);
              const isBusy = busyId === g.gate_id || Boolean(readOnly);
              const roTitle = readOnly ? 'Read-only demo — sign in to resolve gates' : undefined;
              return (
                <article
                  key={g.gate_id}
                  className="rounded-xl border border-amber-500/35 bg-[#111114] p-5 space-y-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-semibold text-amber-300">
                        {REASON_LABELS[g.reason] ?? g.reason}
                      </span>
                      <span className="rounded border border-zinc-800 bg-[#09090b] px-2 py-0.5 font-mono text-[11px] text-zinc-300">
                        {g.gate_id}
                      </span>
                      <span className="text-xs text-zinc-500">
                        task{' '}
                        <code className="rounded border border-zinc-800 bg-[#09090b] px-1.5 py-0.5 text-[11px] text-zinc-200">
                          {g.task_id}
                        </code>
                      </span>
                    </div>
                    <span className="rounded border border-zinc-700 bg-zinc-800/70 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-amber-300">
                      {g.severity}
                    </span>
                  </div>

                  <div className="space-y-2">
                    <p className="text-sm text-zinc-200 leading-relaxed max-w-[78ch]">
                      {g.summary}
                    </p>
                    {linkedTask && (
                      <div className="rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2.5 text-xs space-y-1">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="font-semibold text-zinc-100">{linkedTask.title}</span>
                          <span className="font-mono text-[10px] text-emerald-300">
                            seat: {linkedTask.assigned_agent || linkedTask.contract?.preferred_agent || 'unassigned'}
                          </span>
                        </div>
                        {linkedTask.contract?.goal && (
                          <p className="text-[11px] text-zinc-400 leading-relaxed">{linkedTask.contract.goal}</p>
                        )}
                        <p className="text-[10px] text-zinc-500 pt-0.5">
                          Approve resumes execution with your note. Reject pauses the action and keeps the task gated.
                        </p>
                      </div>
                    )}
                    {sourceIds.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5 pt-1">
                        <span className="text-[11px] text-zinc-500">Source events:</span>
                        {sourceIds.map((id) => (
                          <code
                            key={id}
                            className="rounded border border-amber-500/25 bg-amber-500/10 px-1.5 py-0.5 font-mono text-[10px] text-amber-200"
                          >
                            {id}
                          </code>
                        ))}
                      </div>
                    )}
                  </div>

                  <div>
                    <label htmlFor={`note-${g.gate_id}`} className="sr-only">
                      Review rationale or override instructions
                    </label>
                    <input
                      id={`note-${g.gate_id}`}
                      type="text"
                      disabled={Boolean(readOnly)}
                      value={notes[g.gate_id] ?? ''}
                      onChange={(e) => setNotes((prev) => ({ ...prev, [g.gate_id]: e.target.value }))}
                      placeholder={readOnly ? 'Read-only demo — sign in to add rationale and resolve' : 'Optional review rationale or override instructions…'}
                      className="w-full rounded-lg border border-zinc-800 bg-[#09090b] px-3 py-2 text-sm text-zinc-100 placeholder:text-zinc-600 focus:border-emerald-500 disabled:opacity-60"
                    />
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      disabled={isBusy}
                      title={roTitle}
                      onClick={() => void handleAction(g.gate_id, 'approve')}
                      className="rm-btn inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 px-3.5 py-1.5 text-xs font-semibold text-zinc-950 hover:bg-emerald-400 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                    >
                      <CheckCircle2 className="h-3.5 w-3.5" /> Approve
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      title={roTitle}
                      onClick={() => void handleAction(g.gate_id, 'edit_and_resume')}
                      className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-3.5 py-1.5 text-xs font-medium text-zinc-100 hover:bg-[#222226] disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                    >
                      <PauseCircle className="h-3.5 w-3.5 text-zinc-400" /> Edit & Resume
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      title={roTitle}
                      onClick={() => void handleAction(g.gate_id, 'reject')}
                      className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-1.5 text-xs font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                    >
                      <XCircle className="h-3.5 w-3.5" /> Reject
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      title={roTitle}
                      onClick={() => void handleAction(g.gate_id, 'abort')}
                      className="rm-btn rounded-lg px-3 py-1.5 text-xs font-medium text-zinc-400 hover:bg-[#18181b] hover:text-zinc-200 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                    >
                      Abort
                    </button>
                    {readOnly && (
                      <span className="ml-auto text-[11px] text-zinc-500">Sign in to resolve gates</span>
                    )}
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </section>

      {resolvedGates.length > 0 && (
        <section aria-labelledby="resolved-gates-heading" className="space-y-2.5">
          <div className="flex items-center gap-2">
            <h3 id="resolved-gates-heading" className="text-xs font-semibold text-zinc-400">
              Resolved Audit Ledger
            </h3>
            <span className="rounded-full bg-zinc-800/80 px-1.5 py-0.5 text-[10px] text-zinc-400 tabular-nums">
              {resolvedGates.length}
            </span>
          </div>
          <div className="overflow-hidden rounded-xl border border-zinc-800 bg-[#111114]">
            <table className="w-full text-left text-xs border-collapse">
              <thead>
                <tr className="border-b border-zinc-800 text-[11px] font-medium text-zinc-500">
                  <th className="px-4 py-2.5">Gate</th>
                  <th className="px-4 py-2.5">Reason</th>
                  <th className="px-4 py-2.5">Summary</th>
                  <th className="px-4 py-2.5 text-right">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-800/70">
                {resolvedGates.map((g) => (
                  <tr key={g.gate_id} className="hover:bg-[#18181b]/70">
                    <td className="px-4 py-3 font-mono text-[11px] text-zinc-300 whitespace-nowrap">
                      {g.gate_id}
                    </td>
                    <td className="px-4 py-3 text-zinc-300 whitespace-nowrap">
                      {REASON_LABELS[g.reason] ?? g.reason}
                    </td>
                    <td className="px-4 py-3 text-zinc-400 max-w-md truncate">{g.summary}</td>
                    <td className="px-4 py-3 text-right whitespace-nowrap">
                      <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2 py-0.5 text-[10px] font-medium text-emerald-300">
                        <CheckCircle2 className="h-2.5 w-2.5" />
                        resolved
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </div>
  );
}
