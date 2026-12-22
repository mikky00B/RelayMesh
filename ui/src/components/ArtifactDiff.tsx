import { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, Check, Columns2, Copy, FileCode2, Rows3 } from 'lucide-react';
import { fetchArtifactVersions } from '../api';
import type { ArtifactSummary, ArtifactVersion } from '../types';
import { computeLineDiff } from '../utils/diff';

interface Props {
  workspace: string;
  artifacts: ArtifactSummary[];
}

type DiffViewMode = 'split' | 'unified';

export function ArtifactDiff({ workspace, artifacts }: Props) {
  const [selectedId, setSelectedId] = useState<string>('');
  const [versions, setVersions] = useState<ArtifactVersion[]>([]);
  const [leftVer, setLeftVer] = useState<number>(1);
  const [rightVer, setRightVer] = useState<number>(1);
  const [viewMode, setViewMode] = useState<DiffViewMode>('split');
  const [copiedHash, setCopiedHash] = useState(false);

  // Default to the first multi-version patch artifact for immediate diff value
  useEffect(() => {
    if (!selectedId && artifacts.length > 0) {
      const preferred =
        artifacts.find((a) => a.latest_version >= 2) ?? artifacts[0];
      setSelectedId(preferred.artifact_id);
    }
  }, [artifacts, selectedId]);

  useEffect(() => {
    if (!selectedId) return;
    fetchArtifactVersions(workspace, selectedId)
      .then((vs) => {
        setVersions(vs);
        if (vs.length >= 2) {
          setLeftVer(vs[vs.length - 2].version);
          setRightVer(vs[vs.length - 1].version);
        } else if (vs.length === 1) {
          setLeftVer(vs[0].version);
          setRightVer(vs[0].version);
        }
      })
      .catch(() => setVersions([]));
  }, [workspace, selectedId]);

  const left = versions.find((v) => v.version === leftVer);
  const right = versions.find((v) => v.version === rightVer);
  const isSingleVersion = leftVer === rightVer;

  const diff = useMemo(() => {
    const before = isSingleVersion ? '' : (left?.content ?? '');
    const after = right?.content ?? '';
    return computeLineDiff(before, after);
  }, [left?.content, right?.content, isSingleVersion]);

  const copyHash = async () => {
    if (!right?.sha256) return;
    try {
      await navigator.clipboard.writeText(right.sha256);
      setCopiedHash(true);
      window.setTimeout(() => setCopiedHash(false), 1800);
    } catch {
      // Clipboard API unavailable
    }
  };

  if (artifacts.length === 0) {
    return (
      <div className="rounded-xl border border-zinc-800 bg-[#111114] p-10 text-center flex flex-col items-center">
        <FileCode2 className="h-6 w-6 text-zinc-500 mb-2" />
        <p className="text-sm font-medium text-zinc-200">No living artifacts yet</p>
        <p className="text-xs text-zinc-400 mt-1">
          Agents write versioned specs, patches, and reviews via <code className="text-zinc-200">artifact_patch</code>.
        </p>
      </div>
    );
  }

  return (
    <div className="grid grid-cols-1 lg:grid-cols-[270px_1fr] gap-4 min-h-[560px]">
      {/* Master List Sidebar */}
      <aside
        aria-label="Living artifacts"
        className="rounded-xl border border-zinc-800 bg-[#111114] overflow-hidden flex flex-col"
      >
        <div className="px-3.5 py-3 border-b border-zinc-800 flex items-center justify-between text-xs">
          <span className="font-semibold text-zinc-200">Living Artifacts</span>
          <span className="text-zinc-500 tabular-nums">{artifacts.length}</span>
        </div>
        <div className="p-2 space-y-1 overflow-auto flex-1">
          {artifacts.map((a) => {
            const active = a.artifact_id === selectedId;
            return (
              <button
                key={a.artifact_id}
                type="button"
                onClick={() => setSelectedId(a.artifact_id)}
                className={`rm-btn w-full rounded-lg px-3 py-2.5 text-left space-y-1 cursor-pointer border ${
                  active
                    ? 'bg-[#222226] border-zinc-700 text-zinc-50'
                    : 'border-transparent hover:bg-[#18181b] text-zinc-300'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-[11px] font-medium truncate">
                    {a.artifact_id}
                  </span>
                  <span className="rounded bg-zinc-800 px-1.5 py-0.5 font-mono text-[10px] text-zinc-300 tabular-nums shrink-0">
                    v{a.latest_version}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 text-[11px] text-zinc-400">
                  <span className="truncate">{a.title}</span>
                  <div className="flex items-center gap-1 shrink-0">
                    <span className="rounded border border-zinc-800 bg-[#09090b] px-1.5 py-0.5 text-[10px] text-zinc-400">
                      {a.kind}
                    </span>
                    {a.tainted && (
                      <span
                        title="T0_UNTRUSTED lineage"
                        className="inline-flex items-center rounded border border-amber-500/40 bg-amber-500/15 p-0.5 text-amber-300"
                      >
                        <AlertTriangle className="h-2.5 w-2.5" />
                      </span>
                    )}
                  </div>
                </div>
              </button>
            );
          })}
        </div>
      </aside>

      {/* Detail Diff Panel */}
      <div className="rounded-xl border border-zinc-800 bg-[#09090b] overflow-hidden flex flex-col min-w-0">
        {/* Toolbar */}
        <div className="px-4 py-3 border-b border-zinc-800 bg-[#111114] flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2.5 min-w-0">
            <span className="font-mono text-xs font-semibold text-zinc-100 truncate">
              {right?.title || selectedId}
            </span>
            {right?.tainted && (
              <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 text-[10px] font-semibold text-amber-300">
                <AlertTriangle className="h-2.5 w-2.5" /> TAINTED
              </span>
            )}
            {!isSingleVersion && (
              <span className="inline-flex items-center gap-1.5 font-mono text-[11px] tabular-nums">
                <span className="text-emerald-400">+{diff.added}</span>
                <span className="text-red-400">-{diff.removed}</span>
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {versions.length > 1 && (
              <div className="inline-flex items-center gap-1.5 text-xs">
                <select
                  aria-label="Base version"
                  value={leftVer}
                  onChange={(e) => setLeftVer(Number(e.target.value))}
                  className="rounded-md border border-zinc-700 bg-[#09090b] px-2 py-1 font-mono text-[11px] text-zinc-200"
                >
                  {versions.map((v) => (
                    <option key={v.version} value={v.version}>
                      v{v.version}
                    </option>
                  ))}
                </select>
                <span className="text-zinc-500">→</span>
                <select
                  aria-label="Target version"
                  value={rightVer}
                  onChange={(e) => setRightVer(Number(e.target.value))}
                  className="rounded-md border border-zinc-700 bg-[#09090b] px-2 py-1 font-mono text-[11px] text-zinc-200"
                >
                  {versions.map((v) => (
                    <option key={v.version} value={v.version}>
                      v{v.version}
                    </option>
                  ))}
                </select>
              </div>
            )}

            <div className="inline-flex rounded-md border border-zinc-800 bg-[#09090b] p-0.5">
              <button
                type="button"
                onClick={() => setViewMode('split')}
                className={`rm-btn inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] font-medium cursor-pointer ${
                  viewMode === 'split' ? 'bg-[#222226] text-zinc-100' : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                <Columns2 className="h-3 w-3" /> Split
              </button>
              <button
                type="button"
                onClick={() => setViewMode('unified')}
                className={`rm-btn inline-flex items-center gap-1 rounded px-2 py-1 text-[11px] font-medium cursor-pointer ${
                  viewMode === 'unified' ? 'bg-[#222226] text-zinc-100' : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                <Rows3 className="h-3 w-3" /> Unified
              </button>
            </div>

            {right?.sha256 && (
              <button
                type="button"
                onClick={() => void copyHash()}
                title="Copy full SHA-256 digest"
                className="rm-btn inline-flex items-center gap-1.5 rounded-md border border-zinc-800 bg-[#09090b] px-2 py-1 font-mono text-[11px] text-zinc-400 hover:border-zinc-600 hover:text-zinc-200 cursor-pointer"
              >
                {copiedHash ? (
                  <>
                    <Check className="h-3 w-3 text-emerald-400" />
                    <span className="text-emerald-300">Copied</span>
                  </>
                ) : (
                  <>
                    <Copy className="h-3 w-3" />
                    <span>{right.sha256.slice(0, 10)}</span>
                  </>
                )}
              </button>
            )}
          </div>
        </div>

        {/* Diff Body */}
        <div className="flex-1 overflow-auto font-mono text-[12px] leading-5">
          {isSingleVersion ? (
            <div className="divide-y divide-zinc-900/60">
              {(right?.content ?? '').replace(/\r\n/g, '\n').split('\n').map((line, i) => (
                <div key={i} className="grid grid-cols-[44px_1fr] hover:bg-[#111114]">
                  <span className="select-none px-2.5 py-0.5 text-right text-[11px] text-zinc-600 tabular-nums border-r border-zinc-900">
                    {i + 1}
                  </span>
                  <pre className="px-3 py-0.5 text-zinc-200 whitespace-pre overflow-x-auto m-0">
                    {line || ' '}
                  </pre>
                </div>
              ))}
            </div>
          ) : viewMode === 'split' ? (
            <div className="min-w-[680px]">
              <div className="grid grid-cols-2 border-b border-zinc-800/80 bg-[#111114]/60 text-[11px] text-zinc-400 font-sans">
                <div className="px-3 py-1.5 border-r border-zinc-800">
                  Version <code className="text-zinc-200">v{left?.version}</code>
                </div>
                <div className="px-3 py-1.5">
                  Version <code className="text-zinc-200">v{right?.version}</code>
                </div>
              </div>
              {diff.rows.map((row, idx) => (
                <div key={idx} className="grid grid-cols-2">
                  <div
                    className={`grid grid-cols-[40px_1fr] border-r border-zinc-800/80 ${
                      row.left?.type === 'del'
                        ? 'bg-red-500/12 text-red-200'
                        : !row.left
                          ? 'bg-[#0e0e11]'
                          : 'text-zinc-300'
                    }`}
                  >
                    <span className="select-none px-2 py-0.5 text-right text-[11px] text-zinc-600 tabular-nums">
                      {row.left?.line ?? ''}
                    </span>
                    <pre className="px-2.5 py-0.5 whitespace-pre overflow-hidden text-ellipsis m-0">
                      {row.left ? (row.left.type === 'del' ? `- ${row.left.text}` : `  ${row.left.text}`) : ' '}
                    </pre>
                  </div>
                  <div
                    className={`grid grid-cols-[40px_1fr] ${
                      row.right?.type === 'add'
                        ? 'bg-emerald-500/12 text-emerald-200'
                        : !row.right
                          ? 'bg-[#0e0e11]'
                          : 'text-zinc-300'
                    }`}
                  >
                    <span className="select-none px-2 py-0.5 text-right text-[11px] text-zinc-600 tabular-nums">
                      {row.right?.line ?? ''}
                    </span>
                    <pre className="px-2.5 py-0.5 whitespace-pre overflow-hidden text-ellipsis m-0">
                      {row.right ? (row.right.type === 'add' ? `+ ${row.right.text}` : `  ${row.right.text}`) : ' '}
                    </pre>
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div>
              {diff.lines.map((line, idx) => (
                <div
                  key={idx}
                  className={`grid grid-cols-[40px_40px_20px_1fr] ${
                    line.type === 'add'
                      ? 'bg-emerald-500/12 text-emerald-200'
                      : line.type === 'del'
                        ? 'bg-red-500/12 text-red-200'
                        : 'text-zinc-300'
                  }`}
                >
                  <span className="select-none px-2 py-0.5 text-right text-[11px] text-zinc-600 tabular-nums">
                    {line.leftLine ?? ''}
                  </span>
                  <span className="select-none px-2 py-0.5 text-right text-[11px] text-zinc-600 tabular-nums border-r border-zinc-800/70">
                    {line.rightLine ?? ''}
                  </span>
                  <span className="select-none text-center py-0.5 text-[11px] opacity-70">
                    {line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' '}
                  </span>
                  <pre className="px-2 py-0.5 whitespace-pre overflow-x-auto m-0">
                    {line.text || ' '}
                  </pre>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
