import { useEffect, useState } from 'react';
import { AlertTriangle, FileDiff } from 'lucide-react';
import { fetchArtifactVersions } from '../api';
import type { ArtifactSummary, ArtifactVersion } from '../types';

interface Props {
  workspace: string;
  artifacts: ArtifactSummary[];
}

export function ArtifactDiff({ workspace, artifacts }: Props) {
  const [selectedId, setSelectedId] = useState<string>(artifacts[0]?.artifact_id ?? '');
  const [versions, setVersions] = useState<ArtifactVersion[]>([]);
  const [leftVer, setLeftVer] = useState<number>(1);
  const [rightVer, setRightVer] = useState<number>(1);

  useEffect(() => {
    if (!selectedId && artifacts.length > 0) {
      setSelectedId(artifacts[0].artifact_id);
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

  if (artifacts.length === 0) {
    return (
      <div className="rounded-xl border border-slate-800 bg-slate-900/50 p-8 text-center text-sm text-slate-400">
        No living artifacts yet. Agents write specs, patches, and test reports via <code className="text-cyan-300">artifact_patch</code>.
      </div>
    );
  }

  const left = versions.find((v) => v.version === leftVer);
  const right = versions.find((v) => v.version === rightVer);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4">
        <FileDiff className="h-4 w-4 text-cyan-400" />
        <label htmlFor="art-select" className="text-xs font-semibold text-slate-400 uppercase">Artifact</label>
        <select
          id="art-select"
          value={selectedId}
          onChange={(e) => setSelectedId(e.target.value)}
          className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100"
        >
          {artifacts.map((a) => (
            <option key={a.artifact_id} value={a.artifact_id}>
              {a.artifact_id} (v{a.latest_version}) — {a.title}
            </option>
          ))}
        </select>

        {versions.length > 0 && (
          <>
            <select
              aria-label="Left version"
              value={leftVer}
              onChange={(e) => setLeftVer(Number(e.target.value))}
              className="rounded-lg border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-200"
            >
              {versions.map((v) => (
                <option key={v.version} value={v.version}>v{v.version} ({v.patch_format})</option>
              ))}
            </select>
            <span className="text-slate-500 text-xs">vs</span>
            <select
              aria-label="Right version"
              value={rightVer}
              onChange={(e) => setRightVer(Number(e.target.value))}
              className="rounded-lg border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-200"
            >
              {versions.map((v) => (
                <option key={v.version} value={v.version}>v{v.version} ({v.patch_format})</option>
              ))}
            </select>
          </>
        )}
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {[
          { label: `v${left?.version ?? '-'}`, data: left },
          { label: `v${right?.version ?? '-'}`, data: right },
        ].map((pane, idx) => (
          <div key={idx} className="rounded-xl border border-slate-800 bg-slate-950 overflow-hidden">
            <div className="flex items-center justify-between px-4 py-2 border-b border-slate-800 bg-slate-900 text-xs">
              <div className="flex items-center gap-2">
                <span className="font-mono font-semibold text-cyan-300">{pane.label}</span>
                {pane.data?.tainted && (
                  <span className="inline-flex items-center gap-1 rounded bg-amber-950 border border-amber-700 px-1.5 py-0.5 text-[10px] text-amber-300">
                    <AlertTriangle className="h-3 w-3" /> TAINTED
                  </span>
                )}
              </div>
              <span className="font-mono text-slate-500">{pane.data?.sha256.slice(0, 12)}</span>
            </div>
            <pre className="p-4 text-xs font-mono text-slate-200 overflow-auto max-h-[460px] whitespace-pre-wrap">
              {pane.data?.content ?? 'No version loaded.'}
            </pre>
          </div>
        ))}
      </div>
    </div>
  );
}
