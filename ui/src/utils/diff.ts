export type DiffKind = 'same' | 'add' | 'del';

export interface DiffLine {
  type: DiffKind;
  leftLine?: number;
  rightLine?: number;
  text: string;
}

export interface SideBySideRow {
  left?: { line: number; text: string; type: 'same' | 'del' };
  right?: { line: number; text: string; type: 'same' | 'add' };
}

export interface DiffResult {
  lines: DiffLine[];
  rows: SideBySideRow[];
  added: number;
  removed: number;
}

/**
 * Pure TypeScript LCS line-level diff for Living Artifact version comparison.
 */
export function computeLineDiff(beforeText: string, afterText: string): DiffResult {
  const a = beforeText === '' ? [] : beforeText.replace(/\r\n/g, '\n').split('\n');
  const b = afterText === '' ? [] : afterText.replace(/\r\n/g, '\n').split('\n');

  const n = a.length;
  const m = b.length;

  // Guard against extremely large artifacts by falling back to linear comparison
  if (n * m > 250_000) {
    const lines: DiffLine[] = [];
    let added = 0;
    let removed = 0;
    const max = Math.max(n, m);
    for (let i = 0; i < max; i++) {
      if (i < n && i < m && a[i] === b[i]) {
        lines.push({ type: 'same', leftLine: i + 1, rightLine: i + 1, text: a[i] });
      } else {
        if (i < n) {
          lines.push({ type: 'del', leftLine: i + 1, text: a[i] });
          removed++;
        }
        if (i < m) {
          lines.push({ type: 'add', rightLine: i + 1, text: b[i] });
          added++;
        }
      }
    }
    return { lines, rows: toSideBySide(lines), added, removed };
  }

  // Standard DP LCS table
  const dp: Uint32Array[] = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      if (a[i] === b[j]) {
        dp[i][j] = dp[i + 1][j + 1] + 1;
      } else {
        dp[i][j] = dp[i + 1][j] >= dp[i][j + 1] ? dp[i + 1][j] : dp[i][j + 1];
      }
    }
  }

  const lines: DiffLine[] = [];
  let i = 0;
  let j = 0;
  let added = 0;
  let removed = 0;

  while (i < n && j < m) {
    if (a[i] === b[j]) {
      lines.push({ type: 'same', leftLine: i + 1, rightLine: j + 1, text: a[i] });
      i++;
      j++;
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      lines.push({ type: 'del', leftLine: i + 1, text: a[i] });
      removed++;
      i++;
    } else {
      lines.push({ type: 'add', rightLine: j + 1, text: b[j] });
      added++;
      j++;
    }
  }
  while (i < n) {
    lines.push({ type: 'del', leftLine: i + 1, text: a[i] });
    removed++;
    i++;
  }
  while (j < m) {
    lines.push({ type: 'add', rightLine: j + 1, text: b[j] });
    added++;
    j++;
  }

  return { lines, rows: toSideBySide(lines), added, removed };
}

function toSideBySide(lines: DiffLine[]): SideBySideRow[] {
  const rows: SideBySideRow[] = [];
  let idx = 0;
  while (idx < lines.length) {
    const cur = lines[idx];
    if (cur.type === 'same') {
      rows.push({
        left: { line: cur.leftLine!, text: cur.text, type: 'same' },
        right: { line: cur.rightLine!, text: cur.text, type: 'same' },
      });
      idx++;
      continue;
    }

    // Collect consecutive del/add block so replacements align side-by-side
    const dels: DiffLine[] = [];
    const adds: DiffLine[] = [];
    while (idx < lines.length && lines[idx].type !== 'same') {
      if (lines[idx].type === 'del') dels.push(lines[idx]);
      else adds.push(lines[idx]);
      idx++;
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let k = 0; k < maxLen; k++) {
      rows.push({
        left: dels[k] ? { line: dels[k].leftLine!, text: dels[k].text, type: 'del' } : undefined,
        right: adds[k] ? { line: adds[k].rightLine!, text: adds[k].text, type: 'add' } : undefined,
      });
    }
  }
  return rows;
}
