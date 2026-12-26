import { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Copy,
  History,
  Pause,
  Play,
  RotateCcw,
} from 'lucide-react';
import type { EventEnvelope } from '../types';

interface Props {
  events: EventEnvelope[];
  readOnly?: boolean;
  onReplay: (taskId: string, fromSeq: number) => void;
}

type FamilyFilter = 'all' | 'task' | 'artifact' | 'lease' | 'gate';

const FILTERS: { key: FamilyFilter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'task', label: 'Tasks' },
  { key: 'artifact', label: 'Artifacts' },
  { key: 'lease', label: 'Leases' },
  { key: 'gate', label: 'Gates' },
];

export function EventTimeline({ events, readOnly, onReplay }: Props) {
  const [filter, setFilter] = useState<FamilyFilter>('all');
  const [cursorIdx, setCursorIdx] = useState<number>(Math.max(0, events.length - 1));
  const [playing, setPlaying] = useState(false);
  const [copied, setCopied] = useState(false);

  const filtered = useMemo(() => {
    if (filter === 'all') return events;
    return events.filter((ev) => ev.type.startsWith(`${filter}.`));
  }, [events, filter]);

  useEffect(() => {
    setCursorIdx(Math.max(0, filtered.length - 1));
    setPlaying(false);
  }, [filter, filtered.length]);

  useEffect(() => {
    if (!playing || filtered.length === 0) return;
    const id = window.setInterval(() => {
      setCursorIdx((prev) => {
        if (prev >= filtered.length - 1) {
          setPlaying(false);
          return prev;
        }
        return prev + 1;
      });
    }, 650);
    return () => window.clearInterval(id);
  }, [playing, filtered.length]);

  const togglePlay = () => {
    if (playing) {
      setPlaying(false);
      return;
    }
    if (cursorIdx >= filtered.length - 1) {
      setCursorIdx(0);
    }
    setPlaying(true);
  };

  if (events.length === 0) {
    return (
      <div className="rounded-xl border border-zinc-800 bg-[#111114] p-10 text-center flex flex-col items-center">
        <History className="h-6 w-6 text-zinc-500 mb-2" />
        <p className="text-sm font-medium text-zinc-200">No events recorded yet</p>
        <p className="text-xs text-zinc-400 mt-1">
          Every task, artifact patch, lease, handoff, and gate is logged immutably here.
        </p>
      </div>
    );
  }

  const safeIdx = Math.min(cursorIdx, Math.max(0, filtered.length - 1));
  const active = filtered[safeIdx];
  const latestSeq = events[events.length - 1].seq;

  const copyPayload = async () => {
    if (!active) return;
    try {
      await navigator.clipboard.writeText(JSON.stringify(active, null, 2));
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard API unavailable
    }
  };

  return (
    <div className="space-y-4">
      {/* Scrubber & Filters */}
      <div className="rounded-xl border border-zinc-800 bg-[#111114] p-4 space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <button
              type="button"
              onClick={togglePlay}
              disabled={filtered.length <= 1}
              className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-2.5 py-1.5 text-xs font-medium text-zinc-100 hover:bg-[#222226] disabled:opacity-40 cursor-pointer"
            >
              {playing ? (
                <>
                  <Pause className="h-3 w-3 text-emerald-400" /> Pause
                </>
              ) : (
                <>
                  <Play className="h-3 w-3 text-emerald-400" /> Play
                </>
              )}
            </button>
            <span className="font-mono text-xs text-zinc-300 tabular-nums">
              seq <span className="text-zinc-50">#{active?.seq ?? 0}</span>{' '}
              <span className="text-zinc-500">/ {latestSeq}</span>
            </span>
            <div className="inline-flex items-center gap-1 rounded-lg border border-zinc-800 bg-[#09090b] p-0.5">
              {FILTERS.map((f) => (
                <button
                  key={f.key}
                  type="button"
                  onClick={() => setFilter(f.key)}
                  className={`rm-btn rounded-md px-2 py-1 text-[11px] font-medium cursor-pointer ${
                    filter === f.key
                      ? 'bg-[#222226] text-zinc-50'
                      : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  {f.label}
                </button>
              ))}
            </div>
          </div>

          {active?.task_id && (
            <button
              type="button"
              disabled={Boolean(readOnly)}
              title={readOnly ? 'Read-only demo — sign in to fork replay branches' : undefined}
              onClick={() => onReplay(active.task_id!, active.seq)}
              className="rm-btn inline-flex items-center gap-1.5 rounded-lg border border-zinc-700 bg-[#18181b] px-3 py-1.5 text-xs font-medium text-zinc-100 hover:bg-[#222226] disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
            >
              <RotateCcw className="h-3.5 w-3.5 text-zinc-400" /> Fork & Replay From #{active.seq}
            </button>
          )}
        </div>

        <input
          type="range"
          aria-label="Event sequence scrubber"
          min={0}
          max={Math.max(0, filtered.length - 1)}
          value={safeIdx}
          onChange={(e) => {
            setPlaying(false);
            setCursorIdx(Number(e.target.value));
          }}
          className="w-full rm-range"
        />
      </div>

      {/* Master-Detail Event Stream & Inspector */}
      <div className="grid grid-cols-1 lg:grid-cols-[330px_1fr] gap-4">
        <div className="rounded-xl border border-zinc-800 bg-[#111114] p-2 space-y-1 max-h-[480px] overflow-auto">
          {filtered.length === 0 ? (
            <p className="p-4 text-center text-xs text-zinc-500">No events match this filter.</p>
          ) : (
            filtered.map((ev, idx) => {
              const selected = idx === safeIdx;
              return (
                <button
                  key={ev.event_id}
                  type="button"
                  onClick={() => {
                    setPlaying(false);
                    setCursorIdx(idx);
                  }}
                  className={`rm-btn w-full rounded-lg border px-3 py-2 text-left text-xs cursor-pointer ${
                    selected
                      ? 'bg-[#222226] border-zinc-700'
                      : 'border-transparent hover:bg-[#18181b]'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2 tabular-nums">
                    <span className={`font-mono text-[11px] font-medium ${selected ? 'text-emerald-400' : 'text-zinc-400'}`}>
                      #{ev.seq}
                    </span>
                    <div className="flex items-center gap-1.5">
                      {ev.taint?.tainted && (
                        <AlertTriangle className="h-3 w-3 text-amber-400" aria-label="Tainted" />
                      )}
                      <span className="font-mono text-[10px] text-zinc-500">
                        {ev.actor.trust_tier}
                      </span>
                    </div>
                  </div>
                  <div
                    className={`mt-0.5 font-medium truncate ${
                      ev.type === 'wakeup.completed' || ev.type === 'task.completed'
                        ? 'text-emerald-300'
                        : ev.type === 'wakeup.failed' || ev.type === 'task.failed'
                          ? 'text-red-300'
                          : ev.type === 'wakeup.fallback_to_human'
                            ? 'text-amber-300'
                            : 'text-zinc-100'
                    }`}
                  >
                    {ev.type}
                  </div>
                  <div className="text-[11px] text-zinc-400 truncate">{ev.actor.id}</div>
                </button>
              );
            })
          )}
        </div>

        {active && (
          <div className="rounded-xl border border-zinc-800 bg-[#09090b] overflow-hidden flex flex-col">
            <div className="px-4 py-3 border-b border-zinc-800 bg-[#111114] flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs font-semibold text-zinc-100">{active.type}</span>
                <span className="rounded border border-zinc-800 bg-[#09090b] px-1.5 py-0.5 font-mono text-[10px] text-zinc-400">
                  {active.actor.trust_tier}
                </span>
                {active.taint?.tainted && (
                  <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 text-[10px] font-semibold text-amber-300">
                    <AlertTriangle className="h-2.5 w-2.5" /> TAINTED
                  </span>
                )}
              </div>
              <div className="flex items-center gap-2">
                <span className="hidden sm:inline font-mono text-[10px] text-zinc-500">
                  {active.hlc}
                </span>
                <button
                  type="button"
                  onClick={() => void copyPayload()}
                  className="rm-btn inline-flex items-center gap-1.5 rounded-md border border-zinc-800 bg-[#09090b] px-2 py-1 text-[11px] text-zinc-400 hover:border-zinc-600 hover:text-zinc-200 cursor-pointer"
                >
                  {copied ? (
                    <>
                      <Check className="h-3 w-3 text-emerald-400" />
                      <span className="text-emerald-300">Copied</span>
                    </>
                  ) : (
                    <>
                      <Copy className="h-3 w-3" /> Copy JSON
                    </>
                  )}
                </button>
              </div>
            </div>
            <pre className="p-4 text-[12px] font-mono text-zinc-200 overflow-auto max-h-[430px] leading-relaxed m-0">
              {JSON.stringify(active, null, 2)}
            </pre>
          </div>
        )}
      </div>
    </div>
  );
}
