import { Fragment, useMemo, useState } from 'react'
import type { Greeting, Provider, Revision, TimelineState } from '../api'
import { diffCounts, hunks, lineDiff, type Line, type Seg } from '../diff'
import { Icon } from './ui'

const kindIcon: Record<string, string> = {
  created: 'plus', edit: 'edit', timeline: 'tracks', generate: 'wave', restore: 'restore', baseline: 'flag',
}

export function revisionTitle(r: Revision): string {
  switch (r.kind) {
    case 'created': return r.note || 'Created'
    case 'generate': return `Generated ${r.takes} recording${r.takes === 1 ? '' : 's'}`
    case 'restore': return r.note || 'Restored'
    case 'timeline': return r.note || 'Edited the timeline'
    case 'baseline': return 'History starts'
    default: return 'Edited'
  }
}

const fmtTime = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
const fmtFull = (iso: string) => new Date(iso).toLocaleString([], { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })

function dayLabel(iso: string): string {
  const d = new Date(iso)
  const today = new Date()
  const yest = new Date(); yest.setDate(today.getDate() - 1)
  if (d.toDateString() === today.toDateString()) return 'Today'
  if (d.toDateString() === yest.toDateString()) return 'Yesterday'
  return d.toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long', year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric' })
}

type Filter = 'all' | 'named' | 'generate' | 'timeline'
type Compare = 'previous' | 'current'

export function HistoryView({ g, revisions, draft, providers, selected, compare, canEdit, onSelect, onCompare, onRestore, onRestoreTimeline, onLabel }: {
  g: Greeting
  revisions: Revision[] | null
  draft: string // the script in the editor right now
  providers: Provider[]
  selected: string | null
  compare: Compare
  canEdit: boolean
  onSelect: (id: string) => void
  onCompare: (c: Compare) => void
  onRestore: (r: Revision) => void
  onRestoreTimeline: (r: Revision) => void
  onLabel: (r: Revision, label: string) => void
}) {
  const [filter, setFilter] = useState<Filter>('all')
  if (!revisions) return <div className="history-empty muted">Loading history…</div>
  if (!revisions.length) return <div className="history-empty muted">No history yet.</div>

  const shown = revisions.filter((r) => filter === 'all' || (filter === 'named' ? r.label : r.kind === filter))
  const idx = Math.max(0, revisions.findIndex((r) => r.id === selected))
  const rev = revisions[idx]
  const prev = revisions[idx + 1] as Revision | undefined

  let lastDay = ''
  return (
    <div className="history">
      <aside className="history-list" aria-label="Versions">
        <div className="history-filter segmented" role="radiogroup" aria-label="Show">
          {([['all', 'All'], ['named', 'Named'], ['generate', 'Recordings'], ['timeline', 'Timeline']] as [Filter, string][]).map(([k, l]) => (
            <button key={k} role="radio" aria-checked={filter === k} className={filter === k ? 'is-on' : ''} onClick={() => setFilter(k)}>{l}</button>
          ))}
        </div>
        {!shown.length && <p className="muted small history-none">{filter === 'named' ? 'No named versions yet. Open a version and name it, e.g. "Sent to client".' : filter === 'timeline' ? 'No timeline edits yet. Cuts, moves, tracks and splits show up here.' : 'Nothing generated yet.'}</p>}
        <ol>
          {shown.map((r) => {
            const day = dayLabel(r.created_at)
            const head = day !== lastDay
            lastDay = day
            return (
              <Fragment key={r.id}>
                {head && <li className="history-day">{day}</li>}
                <li>
                  <button className={`history-item kind-${r.kind}${r.id === rev.id ? ' is-on' : ''}`} onClick={() => onSelect(r.id)} aria-current={r.id === rev.id}>
                    <span className="history-icon"><Icon name={kindIcon[r.kind] ?? 'edit'} size={14} /></span>
                    <span className="history-main">
                      <span className="history-title">
                        {revisionTitle(r)}
                        {r.id === revisions[0].id && <span className="chip chip-now">Latest</span>}
                      </span>
                      <span className="history-sub">
                        v{r.number} · {fmtTime(r.created_at)}{r.saves > 1 && `–${fmtTime(r.updated_at)}`}{r.created_by_name && ` · ${r.created_by_name}`}
                      </span>
                      {r.label && <span className="history-label"><Icon name="bookmark" size={12} /> {r.label}</span>}
                    </span>
                    {(r.added > 0 || r.removed > 0) && r.kind !== 'generate' && (
                      <span className="history-stat">
                        {r.added > 0 && <span className="plus">+{r.added}</span>}
                        {r.removed > 0 && <span className="minus">−{r.removed}</span>}
                      </span>
                    )}
                  </button>
                </li>
              </Fragment>
            )
          })}
        </ol>
      </aside>
      <RevisionDetail key={rev.id} g={g} rev={rev} prev={prev} latest={revisions[0]} draft={draft} providers={providers}
        compare={compare} canEdit={canEdit} onCompare={onCompare} onRestore={onRestore} onRestoreTimeline={onRestoreTimeline} onLabel={onLabel} />
    </div>
  )
}

function RevisionDetail({ g, rev, prev, latest, draft, providers, compare, canEdit, onCompare, onRestore, onRestoreTimeline, onLabel }: {
  g: Greeting
  rev: Revision
  prev?: Revision
  latest: Revision
  draft: string
  providers: Provider[]
  compare: Compare
  canEdit: boolean
  onCompare: (c: Compare) => void
  onRestore: (r: Revision) => void
  onRestoreTimeline: (r: Revision) => void
  onLabel: (r: Revision, label: string) => void
}) {
  const [copied, setCopied] = useState(false)
  const [showGen, setShowGen] = useState(false)
  // previous: what this version changed. current: how the editor differs from it now.
  const fromScript = compare === 'previous' ? prev?.script ?? '' : rev.script
  const toScript = compare === 'previous' ? rev.script : draft
  const diff = useMemo(() => lineDiff(fromScript, toScript), [fromScript, toScript])
  const counts = diffCounts(diff)
  const changes = compare === 'previous'
    ? (prev ? settingChanges(prev, rev, providers) : [])
    : settingChanges(rev, { ...latest, name: g.name, provider: g.provider, voice: g.voice, settings: g.settings, variables: g.variables, tags: g.tags }, providers)
  const isCurrent = rev.script === draft
  const noScriptChange = counts.added + counts.removed + counts.changed === 0

  return (
    <section className="history-detail" aria-label={`Version ${rev.number}`}>
      <header className="history-head">
        <div className="history-head-main">
          <h2>
            Version {rev.number}
            {rev.label && <span className="history-label big"><Icon name="bookmark" size={13} /> {rev.label}</span>}
          </h2>
          <p className="muted">
            {revisionTitle(rev)}{rev.created_by_name && ` by ${rev.created_by_name}`} · {fmtFull(rev.created_at)}
            {rev.saves > 1 && ` · ${rev.saves} saves until ${fmtTime(rev.updated_at)}`}
            {rev.kind === 'generate' && rev.note && ` · ${rev.note}`}
          </p>
        </div>
        <div className="history-actions">
          {canEdit && (
            <button className="btn btn-sm btn-ghost" onClick={() => {
              const label = window.prompt('Name this version (leave empty to clear)', rev.label || 'Sent to client')
              if (label !== null) onLabel(rev, label)
            }}><Icon name="bookmark" /> {rev.label ? 'Rename' : 'Name version'}</button>
          )}
          <button className="btn btn-sm btn-ghost" onClick={async () => {
            await navigator.clipboard.writeText(rev.script)
            setCopied(true); setTimeout(() => setCopied(false), 1500)
          }}><Icon name={copied ? 'check' : 'copy'} /> {copied ? 'Copied' : 'Copy script'}</button>
          {canEdit && (
            <button className={rev.timeline ? 'btn btn-sm' : 'btn btn-sm btn-primary'} disabled={isCurrent} title={isCurrent ? 'The editor already has this script' : undefined}
              onClick={() => onRestore(rev)}><Icon name="restore" /> Restore {rev.timeline ? 'script only' : 'this script'}</button>
          )}
          {canEdit && rev.timeline && (
            <button className="btn btn-sm btn-primary" disabled={rev.id === latest.id && isCurrent}
              title={rev.id === latest.id && isCurrent ? 'This is the timeline now' : 'The script with its recordings, cuts, tracks and splits'}
              onClick={() => onRestoreTimeline(rev)}><Icon name="restore" /> Restore timeline</button>
          )}
        </div>
      </header>

      <div className="history-compare">
        <div className="segmented" role="radiogroup" aria-label="Compare">
          <button role="radio" aria-checked={compare === 'previous'} className={compare === 'previous' ? 'is-on' : ''} onClick={() => onCompare('previous')}>
            Changes in this version
          </button>
          <button role="radio" aria-checked={compare === 'current'} className={compare === 'current' ? 'is-on' : ''} onClick={() => onCompare('current')}>
            Compare with now
          </button>
        </div>
        <span className="muted small">
          {compare === 'previous'
            ? prev ? `v${prev.number} → v${rev.number}` : 'First version'
            : `v${rev.number} → the editor now`}
          {!noScriptChange && <> · <span className="plus">+{counts.added + counts.changed}</span> <span className="minus">−{counts.removed + counts.changed}</span> lines</>}
        </span>
      </div>

      {rev.kind === 'generate' && compare === 'previous' && (
        <div className="history-gen">
          <Icon name="wave" />
          <div>
            Recorded {rev.takes} block{rev.takes === 1 ? '' : 's'}{rev.note && ` with ${rev.note}`}. The script below is what was sent.
            {rev.generated.length > 0 && <button className="link-btn" onClick={() => setShowGen(!showGen)}>{showGen ? 'Hide blocks' : 'Show blocks'}</button>}
            {showGen && <ul className="history-gen-list">{rev.generated.map((t) => <li key={t}>{t}</li>)}</ul>}
          </div>
        </div>
      )}

      {changes.length > 0 && (
        <ul className="history-changes">
          {changes.map((c) => (
            <li key={c.what}><span className="history-what">{c.what}</span> <del>{c.from || 'none'}</del> <span className="muted" aria-label="changed to">→</span> <ins>{c.to || 'none'}</ins></li>
          ))}
        </ul>
      )}

      {noScriptChange && rev.kind === 'generate' && compare === 'previous'
        ? <DiffView diff={diff} expanded />
        : noScriptChange
        ? <p className="muted history-same">{compare === 'current' ? 'The script in the editor matches this version.' : prev ? 'No script changes in this version.' : 'Empty script.'}</p>
        : <DiffView diff={diff} />}
    </section>
  )
}

type Change = { what: string; from: string; to: string }

function settingChanges(a: Revision, b: Pick<Revision, 'timeline' | 'name' | 'provider' | 'voice' | 'settings' | 'variables' | 'tags'>, providers: Provider[]): Change[] {
  const out: Change[] = []
  const add = (what: string, from: unknown, to: unknown) => {
    const f = String(from ?? ''), t = String(to ?? '')
    if (f !== t) out.push({ what, from: f, to: t })
  }
  const pl = (id: string) => providers.find((p) => p.id === id)?.label ?? id
  add('Name', a.name, b.name)
  add('Provider', pl(a.provider), pl(b.provider))
  add('Voice', a.voice || 'default', b.voice || 'default')
  const sa = a.settings ?? {}, sb = b.settings ?? {}
  add('Speed', sa.speed || 1, sb.speed || 1)
  add('Model', sa.model, sb.model)
  add('Delivery', sa.instructions, sb.instructions)
  add('Gap', `${sa.gap_ms ?? 0} ms`, `${sb.gap_ms ?? 0} ms`)
  add('Before the voice', `${sa.lead_in_ms ?? 0} ms`, `${sb.lead_in_ms ?? 0} ms`)
  add('After the voice', `${sa.tail_ms ?? 0} ms`, `${sb.tail_ms ?? 0} ms`)
  add('Trim silence', sa.trim_silence ? 'on' : 'off', sb.trim_silence ? 'on' : 'off')
  add('Normalise', sa.normalize ? 'on' : 'off', sb.normalize ? 'on' : 'off')
  const va = a.variables ?? {}, vb = b.variables ?? {}
  for (const k of Array.from(new Set([...Object.keys(va), ...Object.keys(vb)])).sort()) add(`{{${k}}}`, va[k], vb[k])
  add('Tags', (a.tags ?? []).join(', '), (b.tags ?? []).join(', '))
  if (a.timeline && b.timeline) {
    const ta = a.timeline, tb = b.timeline
    const cuts = (t: TimelineState) => { const n = t.blocks.filter((x) => x.trim_start_ms || x.trim_end_ms).length; return n ? `${n} block${n === 1 ? '' : 's'}` : '' }
    add('Cut', cuts(ta), cuts(tb))
    add('File splits', ta.splits.length || '', tb.splits.length || '')
    const tracks = (t: TimelineState) => new Map(t.layers.map((l) => [l.id, l]))
    const la = tracks(ta), lb = tracks(tb)
    for (const id of new Set([...la.keys(), ...lb.keys()])) {
      const x = la.get(id), y = lb.get(id)
      add(`Track ${(y ?? x)!.track + 1}`, x && trackSummary(x), y && trackSummary(y))
    }
  }
  return out
}

function trackSummary(l: TimelineState['layers'][number]): string {
  return [
    l.name, `${l.volume_db} dB`, l.duck ? `ducks ${l.duck_db} dB` : 'no ducking', `fades ${l.fade_in_ms}/${l.fade_out_ms} ms`,
    l.loop && 'loops', l.muted && 'muted',
  ].filter(Boolean).join(', ')
}

export function DiffView({ diff, expanded }: { diff: Line[]; expanded?: boolean }) {
  const [open, setOpen] = useState<Set<number>>(new Set())
  const parts = expanded ? [{ kind: 'lines' as const, lines: diff }] : hunks(diff)
  return (
    <div className="diff" role="table" aria-label="Script changes">
      {parts.map((h, i) => h.kind === 'gap' && !open.has(i)
        ? (
          <button key={i} className="diff-gap" onClick={() => setOpen(new Set(open).add(i))}>
            <Icon name="chevron" size={12} /> {h.lines.length} unchanged lines
          </button>
        )
        : h.lines.map((l, j) => <DiffLine key={`${i}-${j}`} l={l} />))}
    </div>
  )
}

function DiffLine({ l }: { l: Line }) {
  if (l.type === 'mod') {
    return (
      <>
        <div className="diff-line del" role="row"><span className="ln">{l.a}</span><span className="ln" /><span className="sign">−</span><code>{segs(l.segs!, 'del')}</code></div>
        <div className="diff-line add" role="row"><span className="ln" /><span className="ln">{l.b}</span><span className="sign">+</span><code>{segs(l.segs!, 'add')}</code></div>
      </>
    )
  }
  const sign = l.type === 'add' ? '+' : l.type === 'del' ? '−' : ''
  return (
    <div className={`diff-line ${l.type}`} role="row">
      <span className="ln">{l.a ?? ''}</span><span className="ln">{l.b ?? ''}</span><span className="sign">{sign}</span>
      <code>{l.text || ' '}</code>
    </div>
  )
}

// segs renders one side of a word diff: the old line hides additions, the new hides removals.
function segs(s: Seg[], side: 'add' | 'del') {
  return s.map((x, i) => x.type === 'eq' ? x.text : x.type === side ? <mark key={i}>{x.text}</mark> : null)
}

// InlineWordDiff shows how a block's text moved on from what was recorded.
export function InlineWordDiff({ from, to }: { from: string; to: string }) {
  const s = useMemo(() => lineDiff(from, to), [from, to])
  if (s.length === 1 && s[0].type === 'mod') {
    return <span className="word-diff">{s[0].segs!.map((x, i) => x.type === 'eq' ? x.text : x.type === 'add' ? <ins key={i}>{x.text}</ins> : <del key={i}>{x.text}</del>)}</span>
  }
  return <span className="word-diff"><del>{from}</del> <ins>{to}</ins></span>
}
