import { useEffect, useState } from 'react';
import { History, RotateCcw } from 'lucide-react';
import type { EventEnvelope } from '../types';

interface Props {
  events: EventEnvelope[];
  onReplay: (taskId: string, fromSeq: number) => void;
}

export function EventTimeline({ events, onReplay }: Props) {
  const [cursorIdx, setCursorIdx] = useState<number>(Math.max(0, events.length - 1));

  useEffect(() => {
    setCursorIdx(Math.max(0, events.length - 1));
  }, [events.length]);

  if (events.length === 0) {
    return (
      <div className="rounded-xl border border-slate-800 bg-slate-900/50 p-8 text-center text-sm text-slate-400">
        No events recorded yet.
      </div>
    );
  }

  const active = events[Math.min(cursorIdx, events.length - 1)];

  return (
    <div className="space-y-4">
      <div className="rounded-xl border border-slate-800 bg-slate-900 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <History className="h-4 w-4 text-cyan-400" />
            <span className="text-sm font-semibold text-slate-100">Time-Travel Event Scrubber</span>
            <span className="font-mono text-xs text-cyan-300 tabular-nums">
              seq #{active.seq} / {events[events.length - 1].seq}
            </span>
          </div>
          {active.task_id && (
            <button
              type="button"
              onClick={() => onReplay(active.task_id!, active.seq)}
              className="inline-flex items-center gap-1.5 rounded-lg border border-cyan-600 bg-cyan-950/60 px-3 py-1 text-xs font-medium text-cyan-200 hover:bg-cyan-900 cursor-pointer"
            >
              <RotateCcw className="h-3.5 w-3.5" /> Fork & Replay From #{active.seq}
            </button>
          )}
        </div>
        <input
          type="range"
          aria-label="Event sequence scrubber"
          min={0}
          max={Math.max(0, events.length - 1)}
          value={Math.min(cursorIdx, events.length - 1)}
          onChange={(e) => setCursorIdx(Number(e.target.value))}
          className="w-full"
        />
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-4">
        <div className="lg:col-span-1 rounded-xl border border-slate-800 bg-slate-900/50 divide-y divide-slate-800 max-h-[460px] overflow-auto">
          {events.map((ev, idx) => (
            <button
              key={ev.event_id}
              type="button"
              onClick={() => setCursorIdx(idx)}
              className={`w-full text-left px-3 py-2.5 text-xs transition-colors cursor-pointer ${
                idx === cursorIdx ? 'bg-cyan-950/70 border-l-2 border-cyan-400' : 'hover:bg-slate-800/50'
              }`}
            >
              <div className="flex items-center justify-between gap-2 tabular-nums">
                <span className="font-mono text-cyan-300">#{ev.seq}</span>
                <span className="text-[10px] text-slate-500">{ev.actor.trust_tier}</span>
              </div>
              <div className="font-medium text-slate-200 truncate">{ev.type}</div>
              <div className="text-[11px] text-slate-400 truncate">{ev.actor.id}</div>
            </button>
          ))}
        </div>

        <div className="lg:col-span-2 rounded-xl border border-slate-800 bg-slate-950 overflow-hidden">
          <div className="px-4 py-2 border-b border-slate-800 bg-slate-900 flex items-center justify-between text-xs">
            <span className="font-semibold text-slate-200">{active.type}</span>
            <span className="font-mono text-slate-500">{active.hlc}</span>
          </div>
          <pre className="p-4 text-xs font-mono text-slate-200 overflow-auto max-h-[420px]">
            {JSON.stringify(active, null, 2)}
          </pre>
        </div>
      </div>
    </div>
  );
}
