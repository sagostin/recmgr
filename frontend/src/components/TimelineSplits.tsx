import { useRef, useState, type MouseEvent, type PointerEvent } from 'react'
import { fmtAgo, fmtDuration, type Revision, type TimelinePart, type TimelineSplit } from '../api'
import { revisionTitle } from './History'
import { Icon } from './ui'

// Splits on the Timeline: the click-to-split layer, a marker per split, the
// lane of files they make, and the timeline's own history.

const clock = (ms: number) => {
  const s = Math.max(0, ms) / 1000
  const m = Math.floor(s / 60)
  return `${m}:${(s - m * 60).toFixed(1).padStart(4, '0')}`
}

// SplitTool covers the track while splitting: a line follows the pointer and
// a click splits there.
export function SplitTool({ pps, width, at, onSplit }: { pps: number; width: number; at: (clientX: number) => number; onSplit: (ms: number) => void }) {
  const [ms, setMs] = useState<number | null>(null)
  const x = ((ms ?? 0) / 1000) * pps
  return (
    <div className="tl-split-tool" onPointerMove={(e) => setMs(at(e.clientX))} onPointerLeave={() => setMs(null)}
      onClick={(e: MouseEvent) => { e.stopPropagation(); setMs(null); onSplit(at(e.clientX)) }}>
      {ms !== null && (
        <div className="tl-split-guide" style={{ left: x }}>
          <span className={x > width - 110 ? 'tl-split-tip is-left' : 'tl-split-tip'}>Split at {clock(ms)}</span>
        </div>
      )}
    </div>
  )
}

// SplitMarker is a line across every track, with a handle to drag or select it.
export function SplitMarker({ s, pps, at, selected, editable, onSelect, onMove }: {
  s: TimelineSplit; pps: number; at: (clientX: number) => number; selected: boolean; editable: boolean
  onSelect: () => void; onMove: (ms: number) => void
}) {
  // Pointer handlers read the ref: a quick press and release can both arrive before a render.
  const drag = useRef<{ x0: number; ms: number | null } | null>(null)
  const [moved, setMoved] = useState<number | null>(null)
  const down = (e: PointerEvent<HTMLElement>) => {
    if (e.button !== 0 || !editable) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { x0: e.clientX, ms: null }
  }
  const move = (e: PointerEvent<HTMLElement>) => {
    const d = drag.current
    if (!d || (d.ms === null && Math.abs(e.clientX - d.x0) < 4)) return
    d.ms = at(e.clientX)
    setMoved(d.ms)
  }
  const up = () => {
    const to = drag.current?.ms ?? null
    drag.current = null
    setMoved(null)
    if (to === null) onSelect()
    else if (to !== s.at_ms) onMove(to)
  }
  const ms = moved ?? s.at_ms
  return (
    <div className={`tl-split${selected ? ' is-selected' : ''}${s.cuts ? '' : ' is-idle'}`} style={{ left: (ms / 1000) * pps }}>
      <button type="button" className={editable ? 'tl-split-handle is-editable' : 'tl-split-handle'} aria-pressed={selected}
        aria-label={`File split at ${clock(s.at_ms)}`}
        title={s.cuts ? `A new file starts here · ${clock(s.at_ms)}${editable ? '. Drag to move it.' : ''}` : 'This split has nothing to cut here. Move or remove it.'}
        onPointerDown={down} onPointerMove={move} onPointerUp={editable ? up : undefined}
        onPointerCancel={() => { drag.current = null; setMoved(null) }}
        onClick={(e) => { e.stopPropagation(); if (e.detail === 0 || !editable) onSelect() /* keyboard */ }}>
        <Icon name="scissors" size={11} />
      </button>
      {moved !== null && <span className="tl-split-tip">{clock(moved)}</span>}
    </div>
  )
}

// PartsLane shows the files the greeting exports to.
export function PartsLane({ parts, pps }: { parts: TimelinePart[]; pps: number }) {
  return (
    <div className="tl-lane tl-parts">
      {parts.map((p) => (
        <div key={p.start_ms} className="tl-part" style={{ left: (p.start_ms / 1000) * pps, width: Math.max(2, (p.duration_ms / 1000) * pps) }}
          title={`${p.name} · ${fmtDuration(p.duration_ms)} · ${clock(p.start_ms)}–${clock(p.start_ms + p.duration_ms)}`}>
          <span>{p.name} <span className="tl-part-time">{fmtDuration(p.duration_ms)}</span></span>
        </div>
      ))}
    </div>
  )
}

const shownVersions = 8

// TimelineHistory lists the latest versions of the timeline, each a step that
// can be rolled back to.
export function TimelineHistory({ revisions, canEdit, busy, onRestore, onOpen, onClose }: {
  revisions: Revision[] | null; canEdit: boolean; busy: boolean
  onRestore: (r: Revision) => void; onOpen: (r?: Revision) => void; onClose: () => void
}) {
  const kept = (revisions ?? []).filter((r) => r.timeline)
  return (
    <article className="section-card tl-history" aria-label="Timeline history">
      <header className="section-head">
        <span className="clip-icon"><Icon name="history" size={14} /></span>
        <h3>Timeline history</h3>
        <span className="muted">Rolling back returns blocks, recordings, cuts, tracks and splits</span>
        <div className="spacer" />
        <button className="btn-icon" onClick={onClose} aria-label="Close timeline history"><Icon name="x" /></button>
      </header>
      <ol>
        {kept.slice(0, shownVersions).map((r, i) => (
          <li key={r.id}>
            <button className="link-btn" onClick={() => onOpen(r)} title="Open this version in the history">v{r.number}</button>
            <span className="tl-history-what">{revisionTitle(r)}{r.label && <span className="history-label"><Icon name="bookmark" size={12} /> {r.label}</span>}</span>
            <span className="muted small">{fmtAgo(r.updated_at)}{r.created_by_name && ` · ${r.created_by_name}`}</span>
            {i === 0
              ? <span className="chip chip-now">Now</span>
              : canEdit && <button className="btn btn-sm" disabled={busy} onClick={() => onRestore(r)}><Icon name="restore" /> Roll back</button>}
          </li>
        ))}
      </ol>
      {kept.length > shownVersions && <p className="tl-detail-hint"><button className="link-btn" onClick={() => onOpen()}>All versions</button></p>}
    </article>
  )
}
