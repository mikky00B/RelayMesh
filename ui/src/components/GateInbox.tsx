import { useState } from 'react';
import { CheckCircle2, PauseCircle, ShieldAlert, XCircle } from 'lucide-react';
import type { GateSummary } from '../types';

interface Props {
  openGates: GateSummary[];
  resolvedGates: GateSummary[];
  onResolve: (gateId: string, decision: 'approve' | 'reject' | 'edit_and_resume' | 'abort', note: string) => void;
}

export function GateInbox({ openGates, resolvedGates, onResolve }: Props) {
  const [notes, setNotes] = useState<Record<string, string>>({});

  return (
    <div className="space-y-6">
      <section aria-labelledby="open-gates-heading">
        <div className="flex items-center gap-2 mb-3">
          <ShieldAlert className="h-5 w-5 text-amber-400" />
          <h2 id="open-gates-heading" className="text-base font-semibold text-slate-100">
            Open Human Gates ({openGates.length})
          </h2>
        </div>

        {openGates.length === 0 ? (
          <div className="rounded-xl border border-slate-800 bg-slate-900/50 p-8 text-center text-sm text-slate-400">
            All clear — autonomous execution is not paused on any policy or taint gate.
          </div>
        ) : (
          <div className="grid gap-4">
            {openGates.map((g) => (
              <div key={g.gate_id} className="rounded-xl border border-amber-700/60 bg-slate-900 p-5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="rounded-full bg-amber-950 border border-amber-600 px-2.5 py-0.5 text-xs font-semibold text-amber-300 uppercase">
                      {g.reason}
                    </span>
                    <span className="text-xs font-mono text-slate-400">{g.gate_id}</span>
                    <span className="text-xs text-slate-400">task: <code className="text-cyan-300">{g.task_id}</code></span>
                  </div>
                  <span className="text-xs uppercase font-semibold text-amber-400">{g.severity}</span>
                </div>

                <p className="text-sm text-slate-200">{g.summary}</p>

                <div>
                  <label htmlFor={`note-${g.gate_id}`} className="sr-only">Override instructions or rationale</label>
                  <input
                    id={`note-${g.gate_id}`}
                    type="text"
                    value={notes[g.gate_id] ?? ''}
                    onChange={(e) => setNotes((prev) => ({ ...prev, [g.gate_id]: e.target.value }))}
                    placeholder="Optional override instructions or review note..."
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 placeholder:text-slate-500"
                  />
                </div>

                <div className="flex flex-wrap gap-2">
                  <button
                    type="button"
                    onClick={() => onResolve(g.gate_id, 'approve', notes[g.gate_id] ?? '')}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-600 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500 cursor-pointer"
                  >
                    <CheckCircle2 className="h-3.5 w-3.5" /> Approve
                  </button>
                  <button
                    type="button"
                    onClick={() => onResolve(g.gate_id, 'edit_and_resume', notes[g.gate_id] ?? '')}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-cyan-600 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-cyan-500 cursor-pointer"
                  >
                    <PauseCircle className="h-3.5 w-3.5" /> Edit & Resume
                  </button>
                  <button
                    type="button"
                    onClick={() => onResolve(g.gate_id, 'reject', notes[g.gate_id] ?? '')}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-rose-700 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-rose-600 cursor-pointer"
                  >
                    <XCircle className="h-3.5 w-3.5" /> Reject
                  </button>
                  <button
                    type="button"
                    onClick={() => onResolve(g.gate_id, 'abort', notes[g.gate_id] ?? '')}
                    className="rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-300 hover:bg-slate-700 cursor-pointer"
                  >
                    Abort
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {resolvedGates.length > 0 && (
        <section aria-labelledby="resolved-gates-heading">
          <h3 id="resolved-gates-heading" className="text-sm font-semibold text-slate-400 mb-2">
            Recently Resolved ({resolvedGates.length})
          </h3>
          <div className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900/40">
            {resolvedGates.map((g) => (
              <div key={g.gate_id} className="flex items-center justify-between gap-4 px-4 py-3 text-xs">
                <div>
                  <span className="font-mono text-slate-300">{g.gate_id}</span>
                  <span className="mx-2 text-slate-600">·</span>
                  <span className="text-slate-400">{g.reason}</span>
                  <p className="text-slate-500 mt-0.5">{g.summary}</p>
                </div>
                <span className="rounded-full bg-emerald-950 border border-emerald-700 px-2 py-0.5 text-emerald-300">
                  resolved
                </span>
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
