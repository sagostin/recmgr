// Small line and word diff (LCS) for script history. Scripts are short, so the
// quadratic table is fine; the common head and tail are trimmed first anyway.

export type Seg = { type: 'eq' | 'add' | 'del'; text: string }

export type Line = {
  type: 'eq' | 'add' | 'del' | 'mod'
  a?: number // line number in the old text (1-based)
  b?: number // line number in the new text
  text: string // new text for eq/add/mod, old for del
  old?: string // mod: the old text
  segs?: Seg[] // mod: word-level changes
}

type Op = { type: 'eq' | 'add' | 'del'; ai: number; bi: number }

function lcsOps<T>(a: T[], b: T[]): Op[] {
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let ea = a.length, eb = b.length
  while (ea > start && eb > start && a[ea - 1] === b[eb - 1]) { ea--; eb-- }
  const ops: Op[] = []
  for (let i = 0; i < start; i++) ops.push({ type: 'eq', ai: i, bi: i })
  const n = ea - start, m = eb - start
  if (n * m > 4_000_000) {
    for (let i = 0; i < n; i++) ops.push({ type: 'del', ai: start + i, bi: -1 })
    for (let j = 0; j < m; j++) ops.push({ type: 'add', ai: -1, bi: start + j })
  } else if (n || m) {
    // t[i][j] = LCS length of a[start+i..ea) and b[start+j..eb)
    const t: Uint32Array[] = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1))
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) {
        t[i][j] = a[start + i] === b[start + j] ? t[i + 1][j + 1] + 1 : Math.max(t[i + 1][j], t[i][j + 1])
      }
    }
    let i = 0, j = 0
    while (i < n || j < m) {
      if (i < n && j < m && a[start + i] === b[start + j]) { ops.push({ type: 'eq', ai: start + i, bi: start + j }); i++; j++ }
      else if (j < m && (i >= n || t[i][j + 1] >= t[i + 1][j])) { ops.push({ type: 'add', ai: -1, bi: start + j }); j++ }
      else { ops.push({ type: 'del', ai: start + i, bi: -1 }); i++ }
    }
  }
  for (let k = 0; ea + k < a.length; k++) ops.push({ type: 'eq', ai: ea + k, bi: eb + k })
  return ops
}

const tokenRe = /\s+|\{\{[^}]*\}\}|\[[^\]]*\]|[\p{L}\p{N}'’_-]+|./gu

export function wordDiff(a: string, b: string): Seg[] {
  const at = a.match(tokenRe) ?? [], bt = b.match(tokenRe) ?? []
  const out: Seg[] = []
  for (const o of lcsOps(at, bt)) {
    const text = o.type === 'add' ? bt[o.bi] : at[o.ai]
    const last = out[out.length - 1]
    if (last && last.type === o.type) last.text += text
    else out.push({ type: o.type, text })
  }
  // A lone space between two changes reads better as part of them.
  for (let k = 1; k < out.length - 1; k++) {
    if (out[k].type === 'eq' && /^\s+$/.test(out[k].text) && out[k - 1].type !== 'eq' && out[k + 1].type !== 'eq') {
      out.splice(k, 1, { type: 'del', text: out[k].text }, { type: 'add', text: out[k].text })
    }
  }
  return out
}

const lines = (s: string) => (s === '' ? [] : s.replace(/\n$/, '').split('\n'))

// similar decides whether a removed and an added line are one edited line.
function similar(a: string, b: string): boolean {
  if (!a.trim() || !b.trim()) return false
  const segs = wordDiff(a, b)
  const same = segs.filter((s) => s.type === 'eq').reduce((n, s) => n + s.text.trim().length, 0)
  return same / Math.max(a.length, b.length) >= 0.4
}

export function lineDiff(a: string, b: string): Line[] {
  const al = lines(a), bl = lines(b)
  const ops = lcsOps(al, bl)
  const out: Line[] = []
  for (let k = 0; k < ops.length;) {
    if (ops[k].type === 'eq') {
      out.push({ type: 'eq', a: ops[k].ai + 1, b: ops[k].bi + 1, text: bl[ops[k].bi] })
      k++
      continue
    }
    // A run of changes: pair removed and added lines that look like edits.
    const dels: number[] = [], adds: number[] = []
    while (k < ops.length && ops[k].type !== 'eq') {
      if (ops[k].type === 'del') dels.push(ops[k].ai)
      else adds.push(ops[k].bi)
      k++
    }
    let d = 0, n = 0
    while (d < dels.length || n < adds.length) {
      if (d < dels.length && n < adds.length && similar(al[dels[d]], bl[adds[n]])) {
        out.push({ type: 'mod', a: dels[d] + 1, b: adds[n] + 1, text: bl[adds[n]], old: al[dels[d]], segs: wordDiff(al[dels[d]], bl[adds[n]]) })
        d++; n++
      } else if (d < dels.length && (n >= adds.length || dels.length - d >= adds.length - n)) {
        out.push({ type: 'del', a: dels[d] + 1, text: al[dels[d]] }); d++
      } else {
        out.push({ type: 'add', b: adds[n] + 1, text: bl[adds[n]] }); n++
      }
    }
  }
  return out
}

export function diffCounts(diff: Line[]): { added: number; removed: number; changed: number } {
  let added = 0, removed = 0, changed = 0
  for (const l of diff) {
    if (l.type === 'add') added++
    else if (l.type === 'del') removed++
    else if (l.type === 'mod') changed++
  }
  return { added, removed, changed }
}

export type Hunk = { kind: 'lines'; lines: Line[] } | { kind: 'gap'; lines: Line[] }

// hunks folds long unchanged stretches, keeping `context` lines around changes.
export function hunks(diff: Line[], context = 3): Hunk[] {
  const keep = diff.map(() => false)
  diff.forEach((l, i) => {
    if (l.type === 'eq') return
    for (let k = Math.max(0, i - context); k <= Math.min(diff.length - 1, i + context); k++) keep[k] = true
  })
  const out: Hunk[] = []
  diff.forEach((l, i) => {
    const kind = keep[i] ? 'lines' : 'gap'
    const last = out[out.length - 1]
    if (last && last.kind === kind) last.lines.push(l)
    else out.push({ kind, lines: [l] })
  })
  // Folding one or two lines saves nothing.
  return out.map((h) => (h.kind === 'gap' && h.lines.length <= 2 ? { kind: 'lines', lines: h.lines } : h))
}
