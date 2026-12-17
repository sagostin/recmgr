import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { type LayerInput, type TimelineLayer } from '../api'
import { Icon } from './ui'

// Tracks under the voice on the Timeline: a lane per track, and the panel
// with its volume, ducking and fade settings.

export type BlockStart = { id: string; ms: number }
export type LayerChange = (patch: LayerInput, label: string, undo: LayerInput) => void

const minLayerMs = 100
const secs = (ms: number) => `${(ms / 1000).toFixed(ms < 10000 ? 2 : 1)}s`

// Where a track starting at ms is pinned: to the block that starts at or
// before it, so it keeps its place when the script changes length.
export function anchorFor(ms: number, starts: BlockStart[]): { anchor_block_id: string; offset_ms: number } {
  let best: BlockStart | null = null
  for (const b of starts) if (b.ms <= ms + 1) best = b
  return best ? { anchor_block_id: best.id, offset_ms: Math.round(ms - best.ms) } : { anchor_block_id: '', offset_ms: Math.round(Math.max(0, ms)) }
}

const wherePinned = (l: TimelineLayer): LayerInput => ({ anchor_block_id: l.anchor_block_id ?? '', offset_ms: l.offset_ms })

type Drag = { kind: 'move' | 'start' | 'end'; x0: number; dx: number; moved: boolean }

export function LayerLane({ l, pps, selected, editable, starts, onSelect, onChange }: {
  l: TimelineLayer
  pps: number
  selected: boolean
  editable: boolean
  starts: BlockStart[]
  onSelect: () => void
  onChange: LayerChange
}) {
  const [drag, setDragState] = useState<Drag | null>(null)
  const dragRef = useRef<Drag | null>(null)
  const setDrag = (d: Drag | null) => { dragRef.current = d; setDragState(d) }
  const px = (ms: number) => (ms / 1000) * pps
  const ms = (x: number) => (x / pps) * 1000

  // A move snaps to block starts (and the very start) within 8px.
  const snap = (at: number) => {
    for (const t of [0, ...starts.map((b) => b.ms)]) if (Math.abs(px(at - t)) < 8) return t
    return at
  }
  const maxLen = l.loop ? 3600_000 : l.source_ms - l.play_trim_ms

  // What a drag would do, in ms: shift of the start, change of the length.
  const effect = (d: Drag | null) => {
    if (!d || !d.moved) return { shift: 0, trim: 0, len: l.duration_ms }
    const dm = ms(d.dx)
    if (d.kind === 'move') return { shift: snap(Math.max(0, l.start_ms + dm)) - l.start_ms, trim: 0, len: l.duration_ms }
    if (d.kind === 'start') {
      const t = Math.round(Math.min(Math.max(dm, -l.trim_start_ms, -l.start_ms), l.duration_ms - minLayerMs))
      return { shift: t, trim: t, len: l.duration_ms - t }
    }
    return { shift: 0, trim: 0, len: Math.round(Math.min(Math.max(minLayerMs, l.duration_ms + dm), maxLen)) }
  }

  const down = (e: PointerEvent<HTMLElement>, kind: Drag['kind']) => {
    if (e.button !== 0) return
    e.stopPropagation()
    if (!editable) { onSelect(); return }
    e.currentTarget.setPointerCapture(e.pointerId)
    setDrag({ kind, x0: e.clientX, dx: 0, moved: false })
  }
  const move = (e: PointerEvent<HTMLElement>) => {
    const d = dragRef.current
    if (!d) return
    const dx = e.clientX - d.x0
    setDrag({ ...d, dx, moved: d.moved || Math.abs(dx) > 3 })
  }
  const up = (e: PointerEvent<HTMLElement>) => {
    const d = dragRef.current
    if (!d) return
    e.stopPropagation()
    setDrag(null)
    if (!d.moved) { if (d.kind === 'move') onSelect(); return }
    const f = effect(d)
    if (d.kind === 'move' && f.shift !== 0) {
      onChange(anchorFor(l.start_ms + f.shift, starts), `Moved the ${l.name} track to ${secs(l.start_ms + f.shift)}`, wherePinned(l))
    } else if (d.kind === 'start' && f.trim !== 0) {
      onChange({ ...anchorFor(l.start_ms + f.shift, starts), trim_start_ms: l.trim_start_ms + f.trim, ...(l.length_ms > 0 ? { length_ms: f.len } : {}) },
        `Trimmed the start of ${l.name}`, { ...wherePinned(l), trim_start_ms: l.trim_start_ms, length_ms: l.length_ms })
    } else if (d.kind === 'end' && f.len !== l.duration_ms) {
      onChange({ length_ms: f.len }, `Set ${l.name} to play for ${secs(f.len)}`, { length_ms: l.length_ms })
    }
  }

  const f = effect(drag)
  const left = px(l.start_ms + f.shift)
  const width = Math.max(3, px(f.len))
  return (
    <div className="tl-lane tl-layer-lane">
      <div className={`tl-layer${selected ? ' is-selected' : ''}${l.muted ? ' is-muted' : ''}${editable ? ' is-editable' : ''}${drag?.moved ? ' is-dragged' : ''}`}
        style={{ left, width }} role="button" tabIndex={-1}
        title={`${l.name} · ${secs(l.start_ms)}–${secs(l.start_ms + l.duration_ms)}${l.loop ? ' · loops' : ''}${l.muted ? ' · muted' : ''}`}
        onPointerDown={(e) => down(e, 'move')} onPointerMove={move} onPointerUp={up} onClick={(e) => e.stopPropagation()}>
        <span className="tl-wave-box">
          <LayerWave peaks={l.peaks} gain={l.gain} shift={-px(f.trim)} width={px(l.duration_ms)} />
        </span>
        <span className="tl-layer-name">{l.loop && <Icon name="regen" size={11} />} {l.name}</span>
        {selected && editable && <>
          <span className="tl-handle tl-handle-start" onPointerDown={(e) => down(e, 'start')} title="Drag to trim the start" />
          <span className="tl-handle tl-handle-end" onPointerDown={(e) => down(e, 'end')} title={l.loop ? 'Drag to set where it stops' : 'Drag to cut the end'} />
        </>}
        {drag?.moved && (
          <span className="tl-trim-tip tl-trim-tip-start">
            {drag.kind === 'move' ? `starts at ${secs(l.start_ms + f.shift)}` : drag.kind === 'start' ? `skip ${secs(l.trim_start_ms + f.trim)} of the file` : `plays ${secs(f.len)}`}
          </span>
        )}
      </div>
    </div>
  )
}

// LayerWave draws the track at its volume: faint bars as it would be on its
// own, solid bars as it is after ducking and fades, and the gain as a line.
function LayerWave({ peaks, gain, shift, width }: { peaks: number[]; gain: number[]; shift: number; width: number }) {
  const n = Math.max(1, peaks.length)
  const { full, ducked, line } = useMemo(() => {
    // Bars are scaled to the track's own loudest point, so a quiet bed still
    // shows its shape; the line shows the level it plays at.
    const top = Math.max(1, ...peaks)
    const bar = (i: number, p: number) => {
      const h = Math.max(1, Math.min(80, (p / top) * 80))
      return `M${i} ${100 - h}h0.8v${h}h-0.8z`
    }
    return {
      full: peaks.map((p, i) => bar(i, p)).join(''),
      ducked: peaks.map((p, i) => bar(i, p * (gain[i] ?? 1))).join(''),
      line: gain.map((g, i) => `${i + 0.4},${(100 - g * 88 - 6).toFixed(1)}`).join(' '),
    }
  }, [peaks, gain])
  return (
    <svg className="tl-wave tl-layer-wave" viewBox={`0 0 ${n} 100`} preserveAspectRatio="none" style={{ left: shift, width }} aria-hidden="true">
      <path className="tl-layer-full" d={full} />
      <path className="tl-layer-ducked" d={ducked} />
      <polyline className="tl-layer-gain" points={line} vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

// ---- Settings ----------------------------------------------------------------------------

const presets: [string, number][] = [['Subtle', 6], ['Standard', 12], ['Strong', 20], ['Under voice only', 40]]

type Draft = Pick<TimelineLayer, 'volume_db' | 'duck' | 'duck_db' | 'attack_ms' | 'release_ms' | 'fade_in_ms' | 'fade_out_ms' | 'loop' | 'duck_under_tracks' | 'muted'>
const keys: (keyof Draft)[] = ['volume_db', 'duck', 'duck_db', 'attack_ms', 'release_ms', 'fade_in_ms', 'fade_out_ms', 'loop', 'duck_under_tracks', 'muted']
const pick = (l: Draft): Draft => Object.fromEntries(keys.map((k) => [k, l[k]])) as Draft

// LayerPanel edits one track. Sliders save a moment after they stop moving,
// as one undoable change.
export function LayerPanel({ l, tracks, canEdit, lead, tail, onChange, onMix, onTrack, onRemove, onClose }: {
  l: TimelineLayer
  tracks: number
  canEdit: boolean
  lead: number
  tail: number
  onChange: LayerChange
  onMix: (lead: number, tail: number) => void
  onTrack: (dir: -1 | 1) => void
  onRemove: () => void
  onClose: () => void
}) {
  const [d, setD] = useState<Draft>(pick(l))
  const [mix, setMix] = useState({ lead, tail })
  const base = useRef<Draft | null>(null) // values before the change being made
  const timer = useRef(0)
  const mixTimer = useRef(0)
  const latest = useRef(d)
  latest.current = d

  // Follow the server when nothing is waiting to be saved.
  useEffect(() => { if (!base.current) setD(pick(l)) }, [l])
  useEffect(() => setMix({ lead, tail }), [lead, tail])
  useEffect(() => () => { window.clearTimeout(timer.current); window.clearTimeout(mixTimer.current) }, [])

  const set = (patch: Partial<Draft>, now = false) => {
    if (!base.current) base.current = d
    setD({ ...d, ...patch })
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => {
      const from = base.current!
      base.current = null
      const to = latest.current
      const changed = keys.filter((k) => to[k] !== from[k])
      if (!changed.length) return
      const only = (x: Draft) => Object.fromEntries(changed.map((k) => [k, x[k]])) as LayerInput
      onChange(only(to), `Changed ${l.name}: ${changed.map((k) => label[k]).join(', ')}`, only(from))
    }, now ? 0 : 450)
  }

  const setMixValue = (next: { lead: number; tail: number }) => {
    setMix(next)
    window.clearTimeout(mixTimer.current)
    mixTimer.current = window.setTimeout(() => onMix(next.lead, next.tail), 450)
  }

  const intensity = d.duck ? d.duck_db : 0
  return (
    <article className="section-card tl-detail tl-layer-panel">
      <header className="section-head">
        <span className="clip-icon"><Icon name="wave" size={14} /></span>
        <h3>{l.name}</h3>
        <span className="muted">Track {l.track + 1} · {secs(l.start_ms)}–{secs(l.start_ms + l.duration_ms)}{l.loop ? ' · loops' : ''}</span>
        <div className="spacer" />
        <button className="btn-icon" onClick={onClose} aria-label="Close track settings"><Icon name="x" /></button>
      </header>
      <fieldset className="tl-sliders" disabled={!canEdit}>
        <Slider label="Volume" value={d.volume_db} min={-40} max={6} step={0.5} show={(v) => `${v > 0 ? '+' : ''}${v.toFixed(1)} dB`}
          onChange={(v) => set({ volume_db: v })} />

        <div className="tl-slider-group">
          <label className="check"><input type="checkbox" checked={d.duck} onChange={(e) => set({ duck: e.target.checked }, true)} /> Duck while the voice plays</label>
          <Slider label="Intensity" value={intensity} min={0} max={40} step={1} disabled={!d.duck}
            show={(v) => `${Math.round((v / 40) * 100)}% · −${v} dB`} onChange={(v) => set({ duck_db: v })} />
          <div className="tl-presets" role="group" aria-label="Ducking presets">
            {presets.map(([name, db]) => (
              <button key={name} className={d.duck && d.duck_db === db ? 'tag-chip is-on' : 'tag-chip'} disabled={!d.duck}
                onClick={() => set({ duck_db: db }, true)}>{name}</button>
            ))}
          </div>
          <Slider label="Dips in" hint="how quickly it drops before the voice" value={d.attack_ms} min={20} max={1000} step={10} disabled={!d.duck}
            show={(v) => `${v} ms`} onChange={(v) => set({ attack_ms: v })} />
          <Slider label="Comes back" hint="how quickly it rises after the voice" value={d.release_ms} min={50} max={3000} step={25} disabled={!d.duck}
            show={(v) => `${v} ms`} onChange={(v) => set({ release_ms: v })} />
          {tracks > 1 && (
            <label className="check"><input type="checkbox" checked={d.duck_under_tracks} disabled={!d.duck || l.track === 0}
              onChange={(e) => set({ duck_under_tracks: e.target.checked }, true)} /> Also duck under the tracks above</label>
          )}
        </div>

        <Slider label="Fade in" value={d.fade_in_ms} min={0} max={5000} step={50} show={(v) => secs(v)} onChange={(v) => set({ fade_in_ms: v })} />
        <Slider label="Fade out" value={d.fade_out_ms} min={0} max={8000} step={50} show={(v) => secs(v)} onChange={(v) => set({ fade_out_ms: v })} />

        <div className="tl-checks">
          <label className="check"><input type="checkbox" checked={d.loop} onChange={(e) => set({ loop: e.target.checked }, true)} /> Loop to fill</label>
          <label className="check"><input type="checkbox" checked={d.muted} onChange={(e) => set({ muted: e.target.checked }, true)} /> Mute</label>
        </div>

        <div className="tl-slider-group">
          <div className="tl-group-label">Whole greeting</div>
          <Slider label="Before the voice" hint="music alone before the first word" value={mix.lead} min={0} max={10000} step={100} show={(v) => secs(v)}
            onChange={(v) => setMixValue({ ...mix, lead: v })} />
          <Slider label="After the voice" hint="music alone after the last word" value={mix.tail} min={0} max={10000} step={100} show={(v) => secs(v)}
            onChange={(v) => setMixValue({ ...mix, tail: v })} />
        </div>
      </fieldset>
      {canEdit && (
        <div className="tl-actions">
          <button className="btn btn-sm btn-ghost" onClick={() => onTrack(-1)} disabled={l.track === 0}>↑ Track up</button>
          <button className="btn btn-sm btn-ghost" onClick={() => onTrack(1)} disabled={l.track >= tracks - 1}>↓ Track down</button>
          {l.length_ms > 0 && l.loop && (
            <button className="btn btn-sm" onClick={() => onChange({ length_ms: 0 }, `${l.name} plays to the end`, { length_ms: l.length_ms })}>
              Play to the end
            </button>
          )}
          <div className="spacer" />
          <button className="btn btn-sm btn-ghost danger" onClick={onRemove}><Icon name="trash" /> Remove track</button>
        </div>
      )}
      <p className="muted small tl-detail-hint">
        Drag the track to move it (it snaps to block starts and stays pinned to the block before it). Drag its edges to trim the start or {l.loop ? 'set where it stops' : 'cut the end'}.
        {' '}The line shows its level: it dips under the voice{d.duck_under_tracks ? ' and the tracks above' : ''}.
      </p>
    </article>
  )
}

const label: Record<keyof Draft, string> = {
  volume_db: 'volume', duck: 'ducking', duck_db: 'intensity', attack_ms: 'dip speed', release_ms: 'recovery',
  fade_in_ms: 'fade in', fade_out_ms: 'fade out', loop: 'loop', duck_under_tracks: 'ducking under tracks', muted: 'mute',
}

function Slider({ label, hint, value, min, max, step, show, disabled, onChange }: {
  label: string; hint?: string; value: number; min: number; max: number; step: number
  show: (v: number) => string; disabled?: boolean; onChange: (v: number) => void
}) {
  return (
    <label className={disabled ? 'tl-slider is-disabled' : 'tl-slider'} title={hint}>
      <span className="tl-slider-label">{label}{hint && <small>{hint}</small>}</span>
      <input type="range" min={min} max={max} step={step} value={value} disabled={disabled} onChange={(e) => onChange(parseFloat(e.target.value))} />
      <output>{show(value)}</output>
    </label>
  )
}

