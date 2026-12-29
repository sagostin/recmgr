import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type KeyboardEvent, type MouseEvent, type PointerEvent } from 'react'
import {
  api, fileUrl, fmtDuration, greetingAudioUrl, takeUrl,
  type Anchor, type Block, type Greeting, type KeptFile, type LayerInput, type Revision, type Timeline, type TimelineClip, type TimelineLayer, type TimelineSplit,
} from '../api'
import { useApp } from '../context'
import { Icon, PlayButton, Spinner } from './ui'
import { LibraryPicker } from '../pages/Library'
import { LayerLane, LayerPanel, type BlockStart, type LayerChange } from './TimelineLayers'
import { PartsLane, SplitMarker, SplitTool, TimelineHistory } from './TimelineSplits'

const stateLabel: Record<string, string> = {
  ready: 'Recorded', stale: 'Out of date', generating: 'Generating', failed: 'Failed', empty: 'Not recorded',
}

// Tick spacings to pick from, in seconds; the first that leaves room for a label wins.
const tickSteps = [0.25, 0.5, 1, 2, 5, 10, 15, 30, 60, 120]
const zoomSteps = [8, 12, 20, 32, 48, 72, 110, 160, 240, 360] // pixels per second
const minClipMs = 50 // the least a cut leaves, as on the server

const count = (n: number, what: string) => `${n} ${what}${n === 1 ? '' : 's'}`
const inUse = (f: KeptFile) => f.uses.clips + f.uses.layers > 0

// deleteKeptFile asks first, then deletes a kept file together with the clip
// blocks and tracks that play it. Resolves true once the file is gone.
export async function deleteKeptFile(
  f: KeptFile, greetingId: string,
  runEdit: (edit: () => Promise<Greeting>) => Promise<Greeting | null>,
  fail: (e: unknown) => void,
): Promise<boolean> {
  const { clips, layers } = f.uses
  const where = [clips > 0 && count(clips, 'clip block'), layers > 0 && count(layers, 'track')].filter(Boolean).join(' and ')
  if (!window.confirm(where
    ? `"${f.name}" is used by ${where} in this greeting. Remove ${clips + layers === 1 ? 'it' : 'them'} too and delete the file? This can't be undone.`
    : `Delete "${f.name}"? This can't be undone.`)) return false
  if (!where) {
    try { await api.deleteFile(f.id); return true } catch (e) { fail(e); return false }
  }
  const next = await runEdit(async () => {
    if (clips > 0) {
      const t = await api.timeline(greetingId)
      for (const c of t.clips) {
        if (c.kind === 'clip' && c.file_id === f.id && c.block_id) await api.editBlock(c.block_id, { delete: true })
      }
    }
    await api.deleteFile(f.id, true)
    return api.greeting(greetingId)
  })
  return next !== null
}
const keptFileType = 'application/x-kept-file'

function clock(ms: number) {
  const s = Math.max(0, ms) / 1000
  const m = Math.floor(s / 60)
  return `${m}:${(s - m * 60).toFixed(1).padStart(4, '0')}`
}

const secs = (ms: number) => `${(ms / 1000).toFixed(2)}s`

function short(text: string | undefined, n = 32) {
  const t = (text ?? '').trim()
  return t.length > n ? `${t.slice(0, n - 1)}…` : t
}

// A place a block can be dropped: before a block, or after the last block of a section.
type Slot = { ms: number; at: Anchor }

// What is being dragged on the track right now.
type Drag =
  | { kind: 'move'; id: string; x0: number; dx: number; moved: boolean; slot: Slot | null }
  | { kind: 'trim'; id: string; side: 'start' | 'end'; x0: number; ts0: number; te0: number; ts: number; te: number }

type Undo = { label: string; run: () => Promise<Greeting> }

// GreetingTimeline draws the greeting as it is rendered: every block where it
// lands in the full export, with trimming, gaps and pauses applied. Editors
// can drag blocks to move them, drop audio files in as clips, cut the ends of
// any recording, duplicate, split or remove blocks, split the whole greeting
// into files, and roll back to earlier versions.
export function GreetingTimeline({ g, canEdit, onOpenScript, runEdit, revisions, onOpenHistory }: {
  g: Greeting
  canEdit: boolean
  onOpenScript: () => void
  runEdit: (edit: () => Promise<Greeting>) => Promise<Greeting | null>
  revisions: Revision[] | null
  onOpenHistory: (r?: Revision) => void
}) {
  const { fail, toast, player, stop } = useApp()
  const [t, setT] = useState<Timeline | null>(null)
  const [selected, setSelectedBlock] = useState<string | null>(null) // block id
  const [selectedLayer, setSelectedLayerState] = useState<string | null>(null)
  const [selectedSplit, setSelectedSplitState] = useState<string | null>(null)
  // One thing at a time: picking a block, a track or a split lets go of the others.
  const setSelected = (id: string | null) => { setSelectedBlock(id); if (id) { setSelectedLayerState(null); setSelectedSplitState(null) } }
  const setSelectedLayer = (id: string | null) => { setSelectedLayerState(id); if (id) { setSelectedBlock(null); setSelectedSplitState(null) } }
  const setSelectedSplit = (id: string | null) => { setSelectedSplitState(id); if (id) { setSelectedBlock(null); setSelectedLayerState(null) } }
  const [splitting, setSplitting] = useState(false) // clicks split the greeting
  const [showHistory, setShowHistory] = useState(false)
  const [trackDrop, setTrackDrop] = useState(false) // something dragged over the add-track lane
  const [zoom, setZoom] = useState<number | null>(null) // px per second; null fits the width
  const [width, setWidth] = useState(0)
  const [pos, setPos] = useState(0) // playhead, ms
  const [playing, setPlaying] = useState(false)
  const [loading, setLoading] = useState(false)
  const [drag, setDragState] = useState<Drag | null>(null)
  // Pointer handlers read the ref: a quick press and release can both arrive
  // before React renders the state between them.
  const dragRef = useRef<Drag | null>(null)
  const setDrag = (d: Drag | null) => { dragRef.current = d; setDragState(d) }
  const [dropSlot, setDropSlot] = useState<Slot | null>(null) // files dragged over the track
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const [undos, setUndos] = useState<Undo[]>([])
  const [pendingDelete, setPendingDelete] = useState<{ id: string; label: string } | null>(null)
  const [files, setFiles] = useState<KeptFile[]>([])
  const [picking, setPicking] = useState(false) // the library picker is open
  const scroller = useRef<HTMLDivElement>(null)
  const track = useRef<HTMLDivElement>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const audio = useRef<HTMLAudioElement | null>(null)
  const raf = useRef(0)
  const deleteTimer = useRef(0)
  const justDragged = useRef(false)
  // Block ids as of the last greeting seen, to find the block an insert added.
  const known = useRef(new Set<string>())
  useEffect(() => { known.current = new Set(g.sections.flatMap((s) => s.blocks.map((b) => b.id))) }, [g])

  // Re-read whenever the greeting's audio could have changed.
  const stamp = `${g.updated_at}:${g.version}:${g.summary.ready}:${g.summary.stale}:${g.summary.generating}:${g.summary.duration_ms}`
  useEffect(() => { api.timeline(g.id).then(setT).catch(fail) }, [g.id, stamp, fail])
  useEffect(() => { if (canEdit) api.files(g.id).then(setFiles).catch(() => setFiles([])) }, [g.id, stamp, canEdit])

  useLayoutEffect(() => {
    const el = scroller.current
    if (!el) return
    const ro = new ResizeObserver(() => setWidth(el.clientWidth))
    ro.observe(el)
    setWidth(el.clientWidth)
    return () => ro.disconnect()
  }, [t === null, (t?.clips.length ?? 0) > 0])

  const total = Math.max(t?.duration_ms ?? 0, 1000)
  const fit = width > 0 ? Math.max(4, (width - 2) / (total / 1000)) : 40
  const pps = zoom ?? fit
  const px = (ms: number) => (ms / 1000) * pps
  const trackWidth = Math.ceil(px(total))
  const msAt = (clientX: number) => {
    const r = track.current?.getBoundingClientRect()
    return r ? ((clientX - r.left) / pps) * 1000 : 0
  }

  const blocks = useMemo(() => new Map<string, Block>(g.sections.flatMap((s) => s.blocks).map((b) => [b.id, b])), [g.sections])
  const real = useMemo(() => t?.clips.filter((c) => c.block_id) ?? [], [t])

  // ---- Playback -------------------------------------------------------------------
  // One audio element for the rendered greeting, separate from the app player
  // so the playhead can follow it; starting one stops the other.
  const pause = useCallback(() => {
    audio.current?.pause()
    cancelAnimationFrame(raf.current)
    setPlaying(false)
    setLoading(false)
  }, [])
  useEffect(() => { if (player.key) pause() }, [player.key, pause])
  useEffect(() => () => { pause(); audio.current = null }, [g.id, pause])
  useEffect(() => { pause(); audio.current = null }, [stamp, pause]) // a new render invalidates the loaded audio

  const tick = useCallback(() => {
    const a = audio.current
    if (!a) return
    setPos(a.currentTime * 1000)
    raf.current = requestAnimationFrame(tick)
  }, [])

  const playFrom = useCallback((ms: number) => {
    if (!t?.complete) return
    stop()
    let a = audio.current
    if (!a) {
      a = new Audio(greetingAudioUrl(g.id, { v: `${g.updated_at}-${g.version}` }))
      a.preload = 'auto'
      a.addEventListener('ended', () => { cancelAnimationFrame(raf.current); setPlaying(false); setPos(0) })
      a.addEventListener('playing', () => setLoading(false))
      a.addEventListener('error', () => { pause(); fail(new Error('Could not play the greeting')) })
      audio.current = a
    }
    a.currentTime = ms / 1000
    setPos(ms)
    setLoading(a.readyState < 3)
    setPlaying(true)
    a.play().catch(() => {})
    cancelAnimationFrame(raf.current)
    raf.current = requestAnimationFrame(tick)
  }, [t?.complete, g.id, g.updated_at, g.version, stop, pause, fail, tick])

  const toggle = () => (playing ? pause() : playFrom(pos >= total - 50 ? 0 : pos))

  const seekAt = (e: MouseEvent<HTMLDivElement>) => {
    if (justDragged.current) return
    const ms = Math.min(total, Math.max(0, msAt(e.clientX)))
    setPos(ms)
    setSelected(null)
    setSelectedLayer(null)
    setSelectedSplit(null)
    if (playing) playFrom(ms)
    else if (audio.current) audio.current.currentTime = ms / 1000
  }

  // Keep the playhead in view while playing when zoomed in.
  useEffect(() => {
    const el = scroller.current
    if (!el || !playing) return
    const x = px(pos)
    if (x < el.scrollLeft || x > el.scrollLeft + el.clientWidth - 40) el.scrollLeft = Math.max(0, x - 40)
  })

  // ---- Edits ----------------------------------------------------------------------

  // Commit a delete that is still waiting out its undo window.
  const commitDelete = useCallback(async () => {
    window.clearTimeout(deleteTimer.current)
    const p = pendingDelete
    if (!p) return
    setPendingDelete(null)
    await runEdit(() => api.editBlock(p.id, { delete: true }))
  }, [pendingDelete, runEdit])
  // Leaving the tab or the greeting commits it.
  const commitRef = useRef(commitDelete)
  commitRef.current = commitDelete
  useEffect(() => () => { commitRef.current() }, [])

  // act runs an edit, remembers how to undo it, and says what happened.
  const act = async (label: string, edit: () => Promise<Greeting>, undo?: (next: Greeting) => (() => Promise<Greeting>) | null) => {
    if (busy) return null
    await commitDelete()
    setBusy(true)
    const next = await runEdit(edit)
    setBusy(false)
    if (!next) return null
    const run = undo?.(next)
    known.current = new Set(next.sections.flatMap((s) => s.blocks.map((b) => b.id)))
    if (run) setUndos((u) => [...u.slice(-29), { label, run }])
    setNotice(label)
    return next
  }

  const undo = async () => {
    if (pendingDelete) {
      window.clearTimeout(deleteTimer.current)
      setNotice(`Kept ${pendingDelete.label}`)
      setPendingDelete(null)
      return
    }
    const last = undos[undos.length - 1]
    if (!last || busy) return
    setUndos((u) => u.slice(0, -1))
    setBusy(true)
    const next = await runEdit(last.run)
    setBusy(false)
    if (next) setNotice(`Undid: ${last.label.charAt(0).toLowerCase()}${last.label.slice(1)}`)
  }

  const label = (b: Block | undefined) =>
    !b ? 'block' : b.kind === 'clip' ? `"${short(b.text, 24)}"` : b.kind === 'pause' ? `the ${fmtDuration(b.pause_ms)} pause` : `"${short(b.text)}"`

  // Where a block sits now, as an anchor that puts it back.
  const anchorOf = (id: string): Anchor | null => {
    for (const s of g.sections) {
      const i = s.blocks.findIndex((b) => b.id === id)
      if (i < 0) continue
      if (i + 1 < s.blocks.length) return { block_id: s.blocks[i + 1].id }
      if (i > 0) return { block_id: s.blocks[i - 1].id, after: true }
      return { section: s.index }
    }
    return null
  }
  // The block that follows id in the updated greeting: where copies and splits land.
  const nextOf = (next: Greeting, id: string) => {
    const all = next.sections.flatMap((s) => s.blocks)
    return all[all.findIndex((b) => b.id === id) + 1]
  }
  const newBlock = (next: Greeting, before: Set<string>) => next.sections.flatMap((s) => s.blocks).find((b) => !before.has(b.id))

  const move = (id: string, at: Anchor) => {
    const back = anchorOf(id)
    return act(`Moved ${label(blocks.get(id))}`, () => api.editBlock(id, { move: at }),
      () => back ? () => api.editBlock(id, { move: back }) : null)
  }

  const duplicate = async (id: string) => {
    const next = await act(`Duplicated ${label(blocks.get(id))}`, () => api.editBlock(id, { duplicate: true }), (n) => {
      const copy = nextOf(n, id)
      return copy ? () => api.editBlock(copy.id, { delete: true }) : null
    })
    const copy = next && nextOf(next, id)
    if (copy) setSelected(copy.id)
  }

  const split = (c: TimelineClip, atMs: number) => {
    const id = c.block_id!
    const { trim_start_ms: ts, trim_end_ms: te } = c
    return act(`Split ${label(blocks.get(id))} at ${secs(atMs)}`, () => api.editBlock(id, { split_at_ms: Math.round(atMs) }), (n) => {
      const second = nextOf(n, id)
      return second ? async () => {
        await api.editBlock(second.id, { delete: true })
        return api.editBlock(id, { trim_start_ms: ts, trim_end_ms: te })
      } : null
    })
  }

  const trim = (id: string, from: { ts: number; te: number }, to: { ts: number; te: number }) =>
    act(to.ts + to.te === 0 ? `Restored the full length of ${label(blocks.get(id))}` : `Cut ${label(blocks.get(id))}`,
      () => api.editBlock(id, { trim_start_ms: Math.round(to.ts), trim_end_ms: Math.round(to.te) }),
      () => () => api.editBlock(id, { trim_start_ms: from.ts, trim_end_ms: from.te }))

  // Deleting waits a few seconds before it happens, so it can be taken back
  // with the recording intact.
  const remove = async (id: string) => {
    await commitDelete()
    const l = label(blocks.get(id))
    setPendingDelete({ id, label: l })
    setNotice(null)
    setSelected(null)
    window.clearTimeout(deleteTimer.current)
    deleteTimer.current = window.setTimeout(() => commitRef.current(), 6000)
  }

  const insertFile = async (fileId: string, at: Anchor, name?: string) => {
    name ??= files.find((x) => x.id === fileId)?.name
    const before = known.current
    const next = await act(`Added ${name ? `"${short(name, 24)}"` : 'a clip'}`, () => api.insertClip(g.id, fileId, at), (n) => {
      const added = newBlock(n, before)
      return added ? () => api.editBlock(added.id, { delete: true }) : null
    })
    const added = next && newBlock(next, before)
    if (added) setSelected(added.id)
    return added ?? null
  }

  // ---- The clip bin ---------------------------------------------------------------------

  const discardFile = async (f: KeptFile) => {
    if (busy) return
    await commitDelete()
    setBusy(true)
    const gone = await deleteKeptFile(f, g.id, runEdit, fail)
    setBusy(false)
    if (!gone) return
    setFiles((fs) => fs.filter((x) => x.id !== f.id))
    if (inUse(f)) { setSelected(null); setSelectedLayer(null) }
    setNotice(`Deleted ${short(f.name, 32)}${inUse(f) ? ' and removed it from the greeting' : ''}`)
  }

  const saveToLibrary = async (f: KeptFile) => {
    try {
      const a = await api.saveFileToLibrary(f.id)
      setFiles((fs) => fs.map((x) => (x.id === f.id ? { ...x, asset_id: a.id } : x)))
      toast(`Saved "${a.name}" to the library for every customer. Add its licence there.`)
    } catch (e) { fail(e) }
  }

  const clearUnused = async () => {
    const unused = files.filter((f) => !inUse(f))
    if (busy || !unused.length) return
    const names = unused.slice(0, 5).map((f) => `"${f.name}"`).join(', ') + (unused.length > 5 ? ` and ${unused.length - 5} more` : '')
    if (!window.confirm(`Delete ${count(unused.length, 'unused clip')} (${names})? Nothing in this greeting plays ${unused.length === 1 ? 'it' : 'them'}. This can't be undone.`)) return
    setBusy(true)
    const gone = new Set<string>()
    for (const f of unused) {
      try { await api.deleteFile(f.id); gone.add(f.id) } catch (e) { fail(e) }
    }
    setBusy(false)
    setFiles((fs) => fs.filter((f) => !gone.has(f.id)))
    setNotice(`Deleted ${count(gone.size, 'unused clip')}`)
  }

  // Upload audio files and place them, in order, at the anchor.
  const uploadAndPlace = async (list: File[], at: Anchor | null) => {
    let anchor = at
    for (const file of list) {
      if (!file.type.startsWith('audio/') && !/\.(mp3|wav|m4a|aac|ogg|oga|flac|aif|aiff|webm)$/i.test(file.name)) {
        toast(`${file.name} isn't an audio file`, 'error')
        continue
      }
      let kept: KeptFile
      try {
        setBusy(true)
        kept = await api.uploadFile(g.id, file)
        setFiles((fs) => [...fs, kept])
      } catch (e) {
        fail(e)
        continue
      } finally {
        setBusy(false)
      }
      if (!anchor) continue
      const added = await insertFile(kept.id, anchor, kept.name)
      if (added) anchor = { block_id: added.id, after: true }
    }
  }

  // ---- Tracks under the voice ------------------------------------------------------------

  const layers = t?.layers ?? []
  const starts = useMemo<BlockStart[]>(() => real.map((c) => ({ id: c.block_id!, ms: c.start_ms })), [real])
  const changeLayer = (l: TimelineLayer): LayerChange => (patch, what, back) =>
    act(what, () => api.updateLayer(l.id, patch), () => () => api.updateLayer(l.id, back))

  // Everything needed to put a removed track back.
  const layerInput = (l: TimelineLayer): LayerInput & { file_id: string } => ({
    file_id: l.file_id, track: l.track, anchor_block_id: l.anchor_block_id ?? '', offset_ms: l.offset_ms, trim_start_ms: l.trim_start_ms,
    length_ms: l.length_ms, loop: l.loop, volume_db: l.volume_db, fade_in_ms: l.fade_in_ms, fade_out_ms: l.fade_out_ms, duck: l.duck,
    duck_db: l.duck_db, attack_ms: l.attack_ms, release_ms: l.release_ms, duck_under_tracks: l.duck_under_tracks, muted: l.muted,
  })
  // The id of a track added since ids were noted, read back from the server.
  const addedLayer = async (before: Set<string>) => (await api.timeline(g.id)).layers.find((x) => !before.has(x.id))

  const addTrack = async (fileId: string, name?: string) => {
    const before = new Set(layers.map((x) => x.id))
    const next = await act(`Added ${name ? `"${short(name, 24)}"` : 'a track'} under the voice`, () => api.addLayer(g.id, { file_id: fileId }), () => async () => {
      const added = await addedLayer(before)
      return added ? api.deleteLayer(added.id) : api.greeting(g.id)
    })
    if (next) {
      const added = await addedLayer(before)
      if (added) setSelectedLayer(added.id)
    }
  }

  const removeTrack = (l: TimelineLayer) => {
    setSelectedLayer(null)
    const back = layerInput(l)
    return act(`Removed the ${l.name} track`, () => api.deleteLayer(l.id), () => () => api.addLayer(g.id, back))
  }

  const moveTrack = (l: TimelineLayer, dir: -1 | 1) => {
    const other = layers.find((x) => x.track === l.track + dir)
    const swap = async (a: number, b: number) => {
      if (other) await api.updateLayer(other.id, { track: a })
      return api.updateLayer(l.id, { track: b })
    }
    return act(`Moved ${l.name} ${dir < 0 ? 'up' : 'down'} a track`, () => swap(l.track, l.track + dir), () => () => swap(l.track + dir, l.track))
  }

  // ---- Splitting into files ---------------------------------------------------------------

  const splits = t?.splits ?? []
  // Where the pointer would split: on a block's edge when it is within 8px of one.
  const splitMs = (clientX: number) => {
    const ms = Math.min(total, Math.max(0, msAt(clientX)))
    let best = ms, off = 8
    for (const c of real) {
      for (const edge of [c.start_ms, c.start_ms + c.duration_ms]) {
        const d = Math.abs(px(edge - ms))
        if (d < off) { best = edge; off = d }
      }
    }
    return Math.round(best)
  }
  // Undo looks a split up by where it is: one put back after a removal has a new id.
  const splitAt = async (ms: number) => (await api.timeline(g.id)).splits.find((s) => Math.abs(s.at_ms - ms) <= 1)
  const dropSplitAt = async (ms: number) => {
    const s = await splitAt(ms)
    return s ? api.deleteSplit(s.id) : api.greeting(g.id)
  }
  const addSplit = (ms: number) => act(`Split into files at ${clock(ms)}`, () => api.addSplit(g.id, Math.round(ms)), () => () => dropSplitAt(Math.round(ms)))
  const moveSplit = (s: TimelineSplit, ms: number) => act(`Moved a file split to ${clock(ms)}`, () => api.moveSplit(s.id, ms), () => async () => {
    const now = await splitAt(ms)
    return now ? api.moveSplit(now.id, s.at_ms) : api.greeting(g.id)
  })
  const removeSplit = (s: TimelineSplit) => {
    setSelectedSplit(null)
    return act(`Removed the file split at ${clock(s.at_ms)}`, () => api.deleteSplit(s.id), () => () => api.addSplit(g.id, s.at_ms))
  }

  // ---- Rolling back -------------------------------------------------------------------------

  const rollBack = async (r: Revision) => {
    let from: Revision | undefined // the version being left, to undo to
    const next = await act(`Rolled back to version ${r.number}`, async () => {
      from = (await api.revisions(g.id))[0]
      return api.restoreTimeline(g.id, r.id)
    }, () => from ? () => api.restoreTimeline(g.id, from!.id) : null)
    if (next) { setSelected(null); setSelectedLayer(null); setSelectedSplit(null) }
  }

  const setMix = (lead: number, tail: number) => {
    const before = g.settings
    return act(`Set ${secs(lead)} before and ${secs(tail)} after the voice`,
      () => api.updateGreeting(g.id, { settings: { ...before, lead_in_ms: lead, tail_ms: tail } }),
      () => () => api.updateGreeting(g.id, { settings: before }))
  }

  const dropOnTrackLane = async (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault()
    e.stopPropagation()
    setTrackDrop(false)
    const kept = e.dataTransfer.getData(keptFileType)
    if (kept) return addTrack(kept, files.find((f) => f.id === kept)?.name)
    for (const file of Array.from(e.dataTransfer.files)) {
      try {
        setBusy(true)
        const k = await api.uploadFile(g.id, file)
        setFiles((fs) => [...fs, k])
        setBusy(false)
        await addTrack(k.id, k.name)
      } catch (err) {
        setBusy(false)
        fail(err)
      }
    }
  }

  // ---- Drop targets -----------------------------------------------------------------

  const slots = useMemo<Slot[]>(() => {
    const out: Slot[] = []
    real.forEach((c, i) => {
      out.push({ ms: c.start_ms, at: { block_id: c.block_id } })
      const next = real[i + 1]
      if (!next || next.section_index !== c.section_index) {
        out.push({ ms: c.start_ms + c.duration_ms, at: { block_id: c.block_id, after: true } })
      }
    })
    return out
  }, [real])

  // The slot nearest to ms; when moving a block, places that leave it where it is don't count.
  const nearest = (ms: number, moving?: string): Slot | null => {
    let skip = new Set<string>()
    if (moving) {
      const i = real.findIndex((c) => c.block_id === moving)
      const after = real[i + 1]
      skip = new Set([`${moving}:0`, `${moving}:1`])
      if (after && after.section_index === real[i].section_index) skip.add(`${after.block_id}:0`)
    }
    let best: Slot | null = null
    for (const s of slots) {
      if (skip.has(`${s.at.block_id}:${s.at.after ? 1 : 0}`)) continue
      if (!best || Math.abs(s.ms - ms) < Math.abs(best.ms - ms)) best = s
    }
    return best
  }

  const accepts = (e: DragEvent) => canEdit && (e.dataTransfer.types.includes(keptFileType) || e.dataTransfer.types.includes('Files'))
  const onDragOver = (e: DragEvent<HTMLDivElement>) => {
    if (!accepts(e)) return
    e.preventDefault()
    e.dataTransfer.dropEffect = 'copy'
    setDropSlot(nearest(msAt(e.clientX)) ?? { ms: 0, at: {} })
  }
  const onDragLeave = (e: DragEvent<HTMLDivElement>) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropSlot(null)
  }
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    if (!accepts(e)) return
    e.preventDefault()
    const at = (nearest(msAt(e.clientX)) ?? { ms: 0, at: {} }).at
    setDropSlot(null)
    const kept = e.dataTransfer.getData(keptFileType)
    if (kept) insertFile(kept, at)
    else uploadAndPlace(Array.from(e.dataTransfer.files), at)
  }

  // ---- Dragging blocks and their edges ----------------------------------------------------

  const startMove = (e: PointerEvent<HTMLElement>, c: TimelineClip) => {
    if (!canEdit || e.button !== 0 || busy) return
    e.currentTarget.setPointerCapture(e.pointerId)
    setDrag({ kind: 'move', id: c.block_id!, x0: e.clientX, dx: 0, moved: false, slot: null })
  }

  const startTrim = (e: PointerEvent<HTMLElement>, c: TimelineClip, side: 'start' | 'end') => {
    if (e.button !== 0 || busy) return
    e.stopPropagation()
    e.currentTarget.setPointerCapture(e.pointerId)
    setDrag({ kind: 'trim', id: c.block_id!, side, x0: e.clientX, ts0: c.trim_start_ms, te0: c.trim_end_ms, ts: c.trim_start_ms, te: c.trim_end_ms })
  }

  const onPointerMove = (e: PointerEvent<HTMLElement>) => {
    const drag = dragRef.current
    if (!drag) return
    const dx = e.clientX - drag.x0
    if (drag.kind === 'move') {
      const moved = drag.moved || Math.abs(dx) > 4
      setDrag({ ...drag, dx, moved, slot: moved ? nearest(msAt(e.clientX), drag.id) : null })
      return
    }
    const c = real.find((x) => x.block_id === drag.id)
    if (!c) return
    const d = (dx / pps) * 1000
    if (drag.side === 'start') {
      setDrag({ ...drag, ts: Math.round(Math.min(Math.max(0, drag.ts0 + d), c.source_ms - drag.te0 - minClipMs)) })
    } else {
      setDrag({ ...drag, te: Math.round(Math.min(Math.max(0, drag.te0 - d), c.source_ms - drag.ts0 - minClipMs)) })
    }
  }

  const onPointerUp = (e: PointerEvent<HTMLElement>, c?: TimelineClip) => {
    const drag = dragRef.current
    if (!drag) return
    e.stopPropagation()
    setDrag(null)
    if (drag.kind === 'trim') {
      justDragged.current = true
      window.setTimeout(() => { justDragged.current = false }, 0)
      if (Math.abs(drag.ts - drag.ts0) >= 5 || Math.abs(drag.te - drag.te0) >= 5) {
        trim(drag.id, { ts: drag.ts0, te: drag.te0 }, { ts: drag.ts, te: drag.te })
      }
      return
    }
    if (!drag.moved) {
      if (c) setSelected(c.block_id === selected ? null : c.block_id!)
      return
    }
    justDragged.current = true
    window.setTimeout(() => { justDragged.current = false }, 0)
    if (drag.slot) move(drag.id, drag.slot.at)
  }

  // ---- Keyboard -------------------------------------------------------------------------

  const sel = real.find((c) => c.block_id === selected) ?? null
  const selBlock = sel?.block_id ? blocks.get(sel.block_id) : undefined
  const canSplitAt = sel && sel.kind === 'clip' && !sel.estimated && pos > sel.start_ms + minClipMs && pos < sel.start_ms + sel.duration_ms - minClipMs
    ? pos - sel.start_ms : null

  // Neighbouring places for "move earlier / later": across a section edge, a
  // block lands at the end of the previous section or the start of the next.
  const stepAnchor = (dir: -1 | 1): Anchor | null => {
    if (!sel) return null
    const i = real.findIndex((c) => c.block_id === sel.block_id)
    const other = real[i + dir]
    if (!other) return null
    const same = other.section_index === sel.section_index
    if (dir < 0) return same ? { block_id: other.block_id } : { block_id: other.block_id, after: true }
    return same ? { block_id: other.block_id, after: true } : { block_id: other.block_id }
  }

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const mod = e.metaKey || e.ctrlKey
    if (e.key === ' ' && e.target === e.currentTarget) { e.preventDefault(); toggle(); return }
    if (mod && e.key.toLowerCase() === 'z' && canEdit) { e.preventDefault(); undo(); return }
    if (e.key === 'Escape') { setSplitting(false); setSelected(null); setSelectedLayer(null); setSelectedSplit(null); return }
    const cut = splits.find((x) => x.id === selectedSplit)
    if (cut && canEdit && (e.key === 'Delete' || e.key === 'Backspace')) { e.preventDefault(); removeSplit(cut); return }
    // S cuts the selected clip when the playhead is in it, and otherwise the whole greeting.
    if (e.key.toLowerCase() === 's' && !mod && canEdit && canSplitAt === null && pos > 0) { e.preventDefault(); addSplit(pos); return }
    const lay = layers.find((x) => x.id === selectedLayer)
    if (lay && canEdit && (e.key === 'Delete' || e.key === 'Backspace')) { e.preventDefault(); removeTrack(lay); return }
    if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !e.altKey) {
      e.preventDefault()
      const i = real.findIndex((c) => c.block_id === selected)
      const c = real[i < 0 ? (e.key === 'ArrowLeft' ? real.length - 1 : 0) : i + (e.key === 'ArrowLeft' ? -1 : 1)]
      if (c) setSelected(c.block_id!)
      return
    }
    if (!sel || !canEdit) return
    if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); remove(sel.block_id!) }
    else if (mod && e.key.toLowerCase() === 'd') { e.preventDefault(); duplicate(sel.block_id!) }
    else if (e.key.toLowerCase() === 's' && !mod && canSplitAt !== null) { e.preventDefault(); split(sel, canSplitAt) }
    else if (e.altKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
      e.preventDefault()
      const at = stepAnchor(e.key === 'ArrowLeft' ? -1 : 1)
      if (at) move(sel.block_id!, at)
    }
  }

  // ---- Drawing ---------------------------------------------------------------------------

  const step = tickSteps.find((s) => s * pps >= 64) ?? 300
  const ticks = useMemo(() => {
    const out: number[] = []
    for (let s = 0; s * 1000 <= total; s += step) out.push(s)
    return out
  }, [total, step])

  if (!t) return <div className="page-loading"><Spinner /></div>

  const bin = canEdit && (
    <ClipBin files={files} busy={busy} onUpload={() => fileInput.current?.click()}
      onAdd={(f) => insertFile(f.id, sel ? { block_id: sel.block_id, after: true } : { block_id: real[real.length - 1]?.block_id, after: true })}
      onDelete={discardFile} onClearUnused={clearUnused} onLibrary={() => setPicking(true)} onSave={saveToLibrary} />
  )
  const picker = picking && (
    <LibraryPicker greetingId={g.id} customerId={g.customer_id} files={files} onClose={() => setPicking(false)}
      onAdded={(f) => setFiles((fs) => (fs.some((x) => x.id === f.id) ? fs : [...fs, f]))}
      onTrack={(f) => addTrack(f.id, f.name)} />
  )
  const input = (
    <input ref={fileInput} type="file" accept="audio/*" multiple hidden onChange={(e) => {
      const list = Array.from(e.target.files ?? [])
      e.target.value = ''
      uploadAndPlace(list, null)
    }} />
  )

  if (!t.clips.length) {
    return (
      <div className="timeline-page">
        {bin}{input}{picker}
        <div className={dropSlot ? 'empty empty-inline tl-dropzone is-over' : 'empty empty-inline tl-dropzone'}
          onDragOver={(e) => { if (accepts(e)) { e.preventDefault(); setDropSlot({ ms: 0, at: {} }) } }}
          onDragLeave={onDragLeave} onDrop={onDrop}>
          <h3>Nothing to lay out yet</h3>
          <p>Write the script first{canEdit ? ', or drop audio files here' : ''}. Each block appears here where it falls in the rendered greeting.</p>
        </div>
      </div>
    )
  }

  const estimated = t.clips.filter((c) => c.estimated).length
  const speech = t.clips.filter((c) => c.kind === 'speech')
  const clipCount = t.clips.filter((c) => c.kind === 'clip').length
  const pauses = t.clips.filter((c) => c.kind === 'pause').reduce((n, c) => n + c.duration_ms, 0)
  const gaps = t.clips.filter((c) => c.kind === 'gap').reduce((n, c) => n + c.duration_ms, 0)
  const zi = zoomSteps.findIndex((z) => z >= pps - 0.5)
  const marker = drag?.kind === 'move' ? drag.slot : dropSlot
  const selLayer = layers.find((x) => x.id === selectedLayer) ?? null
  const selSplit = splits.find((x) => x.id === selectedSplit) ?? null
  const inFiles = t.parts.length > 1
  const topUndo = pendingDelete ? `Removed ${pendingDelete.label}` : notice
  const canUndo = !!pendingDelete || undos.length > 0

  return (
    <div className="timeline-page">
      <div className="timeline-bar">
        <button className={playing ? 'btn btn-primary' : 'btn'} onClick={toggle} disabled={!t.complete}
          title={t.complete ? undefined : 'Every block needs audio to play the full greeting'}>
          {loading ? <Spinner small /> : <Icon name={playing ? 'stop' : 'play'} />} {playing ? 'Stop' : 'Play'}
        </button>
        <span className="timeline-clock"><strong>{clock(pos)}</strong> <span className="muted">/ {clock(t.duration_ms)}</span></span>
        <span className="muted small">
          {speech.length} block{speech.length === 1 ? '' : 's'}{clipCount > 0 && ` · ${clipCount} clip${clipCount === 1 ? '' : 's'}`} · pauses {fmtDuration(pauses)} · gaps {fmtDuration(gaps)}
          {t.settings.trim_silence ? ' · silence trimmed' : ''}
        </span>
        <div className="spacer" />
        {canEdit && (
          <button className={splitting ? 'btn btn-sm btn-primary' : 'btn btn-sm'} aria-pressed={splitting} onClick={() => setSplitting(!splitting)} disabled={busy && !splitting}
            title="Cut the greeting into separate files, across every track. S splits at the playhead.">
            <Icon name="scissors" /> {splitting ? 'Done splitting' : 'Split into files'}
          </button>
        )}
        <button className="btn btn-sm btn-ghost" aria-pressed={showHistory} onClick={() => setShowHistory(!showHistory)}><Icon name="history" /> History</button>
        {canEdit && (
          <button className="btn btn-sm btn-ghost" onClick={undo} disabled={!canUndo || busy} title="Undo (⌘Z)">
            <Icon name="restore" /> Undo
          </button>
        )}
        <div className="segmented" role="group" aria-label="Zoom">
          <button aria-label="Zoom out" disabled={zi <= 0 && zoom !== null} onClick={() => setZoom(zoomSteps[Math.max(0, (zi < 0 ? zoomSteps.length : zi) - 1)])}>−</button>
          <button className={zoom === null ? 'is-on' : ''} onClick={() => setZoom(null)}>Fit</button>
          <button aria-label="Zoom in" disabled={zi === zoomSteps.length - 1} onClick={() => setZoom(zoomSteps[zi < 0 ? zoomSteps.length - 1 : Math.min(zoomSteps.length - 1, zi + 1)])}>+</button>
        </div>
      </div>

      {bin}{input}{picker}

      {showHistory && (
        <TimelineHistory revisions={revisions} canEdit={canEdit} busy={busy} onRestore={rollBack} onOpen={onOpenHistory} onClose={() => setShowHistory(false)} />
      )}

      {!t.complete && (
        <div className="since-bar">
          <Icon name="wave" size={14} />
          <span>{estimated
            ? `${estimated} block${estimated === 1 ? ' has' : 's have'} no audio yet, so ${estimated === 1 ? 'its length is' : 'their lengths are'} estimated. The total will change once they're recorded.`
            : 'Some blocks have no audio yet.'}</span>
        </div>
      )}

      <div className="timeline" tabIndex={0} onKeyDown={onKey}
        aria-label={`Rendered greeting timeline. Space plays or stops; arrow keys pick a block${canEdit ? '; Delete removes it, ⌘D duplicates, Alt+arrows move it, S splits into files at the playhead, ⌘Z undoes' : ''}.`}>
        <div className="timeline-labels" aria-hidden="true">
          <span className="tl-label tl-label-ruler" />
          {inFiles && <span className="tl-label">Files</span>}
          <span className="tl-label">Sections</span>
          <span className="tl-label tl-label-voice">Voice</span>
          {layers.map((l) => (
            <span key={l.id} className={`tl-label tl-label-layer${l.id === selectedLayer ? ' is-on' : ''}${l.muted ? ' is-muted' : ''}`} title={l.name}>
              Track {l.track + 1}
            </span>
          ))}
          {canEdit && <span className="tl-label tl-label-add">Tracks</span>}
        </div>
        <div className="timeline-scroll" ref={scroller}>
          <div className={`timeline-track${drag?.kind === 'move' && drag.moved ? ' is-moving' : ''}${dropSlot ? ' is-dropping' : ''}`} ref={track}
            style={{ width: trackWidth }} onClick={seekAt}
            onDragOver={onDragOver} onDragLeave={onDragLeave} onDrop={onDrop}>
            <div className="tl-ruler">
              {ticks.map((s) => (
                <span key={s} className="tl-tick" style={{ left: px(s * 1000) }}>{step < 1 ? `${s.toFixed(2).replace(/0$/, '')}s` : clock(s * 1000).replace(/\.0$/, '')}</span>
              ))}
            </div>
            {inFiles && <PartsLane parts={t.parts} pps={pps} />}
            <div className="tl-lane tl-sections">
              {t.sections.map((s) => (
                <div key={s.index} className="tl-section" style={{ left: px(s.start_ms), width: Math.max(2, px(s.duration_ms)) }}
                  title={`${s.title || 'Untitled section'} · ${clock(s.start_ms)}–${clock(s.start_ms + s.duration_ms)}`}>
                  <span>{s.title || 'Untitled section'}</span>
                </div>
              ))}
            </div>
            <div className="tl-lane tl-voice">
              {t.clips.map((c, i) => {
                const id = c.block_id
                const d = drag && drag.id === id ? drag : null
                // While an edge is dragged, show the block as it will be cut.
                let left = px(c.start_ms), w = px(c.duration_ms), waveShift = 0, waveW = w
                if (d?.kind === 'trim') {
                  const ds = d.ts - d.ts0, de = d.te - d.te0
                  waveShift = -px(ds)
                  left += px(ds)
                  w = Math.max(2, px(c.duration_ms - ds - de))
                }
                return (
                  <Clip key={id ?? `gap-${i}`} c={c} left={left} width={w} waveShift={waveShift} waveWidth={waveW} peakMs={t.peak_ms}
                    selected={!!id && id === selected} editable={canEdit && !!id}
                    deleting={!!id && id === pendingDelete?.id}
                    moving={d?.kind === 'move' && d.moved ? d.dx : null}
                    trimming={d?.kind === 'trim' ? d : null}
                    onPointerDown={(e) => startMove(e, c)} onPointerMove={onPointerMove} onPointerUp={(e) => onPointerUp(e, c)}
                    onTrimStart={(e, side) => startTrim(e, c, side)}
                    onSelect={() => setSelected(id === selected ? null : id!)} />
                )
              })}
              {marker && <div className="tl-drop" style={{ left: px(marker.ms) }} />}
            </div>
            {layers.map((l) => (
              <LayerLane key={l.id} l={l} pps={pps} starts={starts} editable={canEdit && !busy}
                selected={l.id === selectedLayer} onSelect={() => setSelectedLayer(l.id === selectedLayer ? null : l.id)}
                onChange={changeLayer(l)} />
            ))}
            {canEdit && (
              <div className={trackDrop ? 'tl-lane tl-add-lane is-over' : 'tl-lane tl-add-lane'}
                onDragOver={(e) => { if (accepts(e)) { e.preventDefault(); e.stopPropagation(); e.dataTransfer.dropEffect = 'copy'; setTrackDrop(true); setDropSlot(null) } }}
                onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setTrackDrop(false) }}
                onDrop={dropOnTrackLane} onClick={(e) => e.stopPropagation()}>
                <span className="tl-add-hint" style={{ left: (scroller.current?.scrollLeft ?? 0) + 10 }}>
                  <Icon name="plus" size={12} /> Drop a clip here to play it on a track under the voice, with ducking
                </span>
              </div>
            )}
            {splits.map((s) => (
              <SplitMarker key={s.id} s={s} pps={pps} at={splitMs} editable={canEdit && !busy} selected={s.id === selectedSplit}
                onSelect={() => setSelectedSplit(s.id === selectedSplit ? null : s.id)} onMove={(ms) => moveSplit(s, ms)} />
            ))}
            {splitting && <SplitTool pps={pps} width={trackWidth} at={splitMs} onSplit={addSplit} />}
            {(playing || pos > 0) && <div className="tl-playhead" style={{ left: px(pos) }} />}
          </div>
        </div>
      </div>

      {canEdit && topUndo && (
        <div className="tl-notice" role="status">
          <span>{topUndo}</span>
          {canUndo && <button className="link-btn" onClick={undo} disabled={busy}>Undo</button>}
          {pendingDelete && <button className="link-btn" onClick={commitDelete}>Remove now</button>}
          {busy && <Spinner small />}
        </div>
      )}

      {selLayer ? (
        <LayerPanel key={selLayer.id} l={selLayer} tracks={layers.length} canEdit={canEdit && !busy}
          lead={t.lead_in_ms} tail={t.tail_ms}
          onChange={changeLayer(selLayer)} onMix={setMix} onTrack={(dir) => moveTrack(selLayer, dir)}
          onRemove={() => removeTrack(selLayer)} onClose={() => setSelectedLayer(null)} />
      ) : selSplit ? (
        <article className="section-card tl-detail">
          <header className="section-head">
            <span className="clip-icon"><Icon name="scissors" size={14} /></span>
            <h3>File split at {clock(selSplit.at_ms)}</h3>
            <span className="muted">{selSplit.cuts ? `${t.parts.find((p) => p.start_ms === selSplit.at_ms)?.name ?? 'A new file'} starts here` : 'Nothing to cut here: move or remove it'}</span>
            <div className="spacer" />
            <button className="btn btn-sm" disabled={!t.complete} onClick={() => playFrom(selSplit.at_ms)}><Icon name="play" /> Play from here</button>
            {canEdit && <button className="btn btn-sm btn-ghost danger" onClick={() => removeSplit(selSplit)} disabled={busy} title="Delete"><Icon name="trash" /> Remove split</button>}
          </header>
          <p className="muted small tl-detail-hint">
            Every track is cut here. Each one fades out before the split and back in after it, using its own fades, and ducks only under the voice in the same file. Export with "At splits" to download the files.
          </p>
        </article>
      ) : sel ? (
        <article className="section-card tl-detail">
          <header className="section-head">
            <span className={sel.kind === 'clip' ? 'clip-icon' : `dot dot-${sel.state}`}>{sel.kind === 'clip' && <Icon name="wave" size={14} />}</span>
            <h3>{clock(sel.start_ms)} – {clock(sel.start_ms + sel.duration_ms)}</h3>
            <span className="muted">
              {sel.estimated ? `about ${fmtDuration(sel.duration_ms)} (estimated)` : fmtDuration(sel.duration_ms)}
              {' · '}{sel.kind === 'clip' ? (sel.error ? 'File missing' : 'Audio clip') : sel.kind === 'pause' ? 'Pause' : stateLabel[sel.state ?? ''] ?? sel.state}
              {' · '}{t.sections.find((s) => s.index === sel.section_index)?.title || 'Untitled section'}
              {sel.trim_start_ms + sel.trim_end_ms > 0 && ` · cut ${secs(sel.trim_start_ms + sel.trim_end_ms)}`}
            </span>
            <div className="spacer" />
            {sel.kind === 'speech' && selBlock?.current_take_id && <PlayButton playKey={`t:${selBlock.current_take_id}`} url={takeUrl(selBlock.current_take_id)} label="Play this block (uncut)" />}
            {sel.kind === 'clip' && sel.file_id && <PlayButton playKey={`f:${sel.file_id}`} url={fileUrl(sel.file_id)} label="Play the file (uncut)" />}
            <button className="btn btn-sm" disabled={!t.complete} onClick={() => playFrom(sel.start_ms)}><Icon name="play" /> Play from here</button>
          </header>
          {sel.kind !== 'pause' && <p className={sel.kind === 'clip' ? 'tl-detail-text clip-name' : 'tl-detail-text'}>{sel.text}{sel.error && <span className="error-text"> · {sel.error}</span>}</p>}
          {canEdit && (
            <div className="tl-actions">
              <button className="btn btn-sm" onClick={() => duplicate(sel.block_id!)} disabled={busy} title="⌘D"><Icon name="copy" /> Duplicate</button>
              {sel.kind === 'clip' && (
                <button className="btn btn-sm" onClick={() => canSplitAt !== null && split(sel, canSplitAt)} disabled={busy || canSplitAt === null}
                  title={canSplitAt === null ? 'Put the playhead inside this clip to split it there' : 'S'}>
                  <Icon name="regen" /> Split at playhead
                </button>
              )}
              {sel.trim_start_ms + sel.trim_end_ms > 0 && (
                <button className="btn btn-sm" disabled={busy}
                  onClick={() => trim(sel.block_id!, { ts: sel.trim_start_ms, te: sel.trim_end_ms }, { ts: 0, te: 0 })}>
                  <Icon name="restore" /> Undo cuts
                </button>
              )}
              <button className="btn btn-sm btn-ghost" onClick={() => { const at = stepAnchor(-1); if (at) move(sel.block_id!, at) }} disabled={busy || !stepAnchor(-1)} title="Alt+←">← Earlier</button>
              <button className="btn btn-sm btn-ghost" onClick={() => { const at = stepAnchor(1); if (at) move(sel.block_id!, at) }} disabled={busy || !stepAnchor(1)} title="Alt+→">Later →</button>
              <div className="spacer" />
              {sel.kind === 'speech' && <button className="btn btn-sm btn-ghost" onClick={onOpenScript}><Icon name="edit" /> Edit text</button>}
              <button className="btn btn-sm btn-ghost danger" onClick={() => remove(sel.block_id!)} disabled={busy} title="Delete"><Icon name="trash" /> Remove</button>
            </div>
          )}
          {canEdit && sel.kind !== 'pause' && !sel.estimated && (
            <p className="muted small tl-detail-hint">Drag the block's edges to cut its start or end. Drag the block itself to move it.</p>
          )}
        </article>
      ) : (
        <p className="muted small tl-hint">
          {splitting
            ? 'Click the timeline to split it there. It snaps to the edges of blocks. Drag a split by its scissors to move it. Esc stops splitting.'
            : canEdit
            ? 'Click a block to edit it, or drag it to move it. Drop audio files (or kept clips) onto the track to add them. Click the track to move the playhead.'
            : 'Click a block to see its text and timing. Click the ruler or anywhere on the track to move the playhead.'}
        </p>
      )}
    </div>
  )
}

// ClipBin lists the greeting's kept audio, ready to drag onto the track.
function ClipBin({ files, busy, onUpload, onAdd, onDelete, onClearUnused, onLibrary, onSave }: {
  files: KeptFile[]; busy: boolean; onUpload: () => void; onAdd: (f: KeptFile) => void
  onDelete: (f: KeptFile) => void; onClearUnused: () => void; onLibrary: () => void; onSave: (f: KeptFile) => void
}) {
  const unused = files.filter((f) => !inUse(f)).length
  return (
    <div className="tl-bin">
      <span className="tl-bin-label">Audio clips</span>
      {files.map((f) => {
        const used = [f.uses.clips > 0 && count(f.uses.clips, 'clip block'), f.uses.layers > 0 && count(f.uses.layers, 'track')].filter(Boolean).join(', ')
        return (
          <span key={f.id} className={`tl-bin-chip${used ? '' : ' is-unused'}`} draggable
            title={`${f.name} · ${fmtDuration(f.duration_ms)} · ${used ? `used by ${used}` : 'not used yet'}. Drag onto the track, or click + to add it after the selected block.`}
            onDragStart={(e) => { e.dataTransfer.setData(keptFileType, f.id); e.dataTransfer.effectAllowed = 'copy' }}>
            <span title={f.asset_id ? 'From the library' : undefined} className="tl-bin-icon"><Icon name={f.asset_id ? 'music' : 'wave'} size={12} /></span>
            <span className="tl-bin-name">{f.name}</span>
            <span className="muted">{fmtDuration(f.duration_ms)}</span>
            <button className="btn-icon btn-xs" onClick={() => onAdd(f)} disabled={busy} aria-label={`Add ${f.name} to the greeting`}><Icon name="plus" size={12} /></button>
            {!f.asset_id && <button className="btn-icon btn-xs tl-bin-save" onClick={() => onSave(f)} disabled={busy}
              title="Save to the library, to use in other greetings" aria-label={`Save ${f.name} to the library`}><Icon name="bookmark" size={12} /></button>}
            <button className="btn-icon btn-xs tl-bin-delete" onClick={() => onDelete(f)} disabled={busy}
              title={used ? `Delete, and remove its ${used}` : 'Delete'} aria-label={`Delete ${f.name}`}><Icon name="x" size={12} /></button>
          </span>
        )
      })}
      <button className="btn btn-sm btn-ghost" onClick={onUpload} disabled={busy}><Icon name="upload" /> Upload audio…</button>
      <button className="btn btn-sm btn-ghost" onClick={onLibrary} disabled={busy}><Icon name="music" /> From library…</button>
      {unused > 0 && files.length > 1 && (
        <button className="btn btn-sm btn-ghost" onClick={onClearUnused} disabled={busy}>
          <Icon name="trash" /> Clear unused ({unused})
        </button>
      )}
      {!files.length && <span className="muted small">or drop audio files straight onto the track</span>}
    </div>
  )
}

function Clip({ c, left, width, waveShift, waveWidth, peakMs, selected, editable, deleting, moving, trimming, onPointerDown, onPointerMove, onPointerUp, onTrimStart, onSelect }: {
  c: TimelineClip; left: number; width: number; waveShift: number; waveWidth: number; peakMs: number
  selected: boolean; editable: boolean; deleting: boolean; moving: number | null
  trimming: { ts: number; te: number; ts0: number; te0: number; side: 'start' | 'end' } | null
  onPointerDown: (e: PointerEvent<HTMLElement>) => void
  onPointerMove: (e: PointerEvent<HTMLElement>) => void
  onPointerUp: (e: PointerEvent<HTMLElement>) => void
  onTrimStart: (e: PointerEvent<HTMLElement>, side: 'start' | 'end') => void
  onSelect: () => void
}) {
  const style = { left, width: Math.max(c.kind === 'gap' ? 1 : 2, width), transform: moving !== null ? `translateX(${moving}px)` : undefined }
  const range = `${clock(c.start_ms)}–${clock(c.start_ms + c.duration_ms)}`
  if (c.kind === 'gap') return <div className="tl-clip tl-gap" style={style} title={`Gap between blocks · ${fmtDuration(c.duration_ms)}`} />
  const cls = [
    'tl-clip',
    c.kind === 'pause' ? 'tl-pause' : 'tl-speech',
    c.kind === 'clip' ? (c.error ? 'tl-failed tl-kind-clip' : 'tl-kind-clip') : c.kind === 'speech' ? `tl-${c.estimated ? 'estimated' : c.state}` : '',
    selected && 'is-selected', editable && 'is-editable', deleting && 'is-deleting', moving !== null && 'is-dragged',
  ].filter(Boolean).join(' ')
  const what = c.kind === 'pause' ? `Pause · ${fmtDuration(c.duration_ms)}` : c.kind === 'clip' ? `Audio clip: ${c.text}` : c.text
  const cut = c.trim_start_ms + c.trim_end_ms > 0
  const trimmable = editable && selected && c.kind !== 'pause' && !c.estimated && !deleting
  return (
    <button type="button" className={cls} style={style}
      title={`${what}\n${range}${c.kind === 'speech' ? ` · ${c.estimated ? 'estimated, not recorded' : stateLabel[c.state ?? ''] ?? c.state}` : ''}${cut ? ' · cut' : ''}`}
      onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp}
      onClick={(e) => { e.stopPropagation(); if (e.detail === 0) onSelect() /* keyboard */ }}>
      {c.kind === 'pause'
        ? width > 34 && <span className="tl-pause-label">{fmtDuration(c.duration_ms)}</span>
        : <>
          {c.peaks && c.peaks.length > 0 && <Waveform peaks={c.peaks} durationMs={c.duration_ms} peakMs={peakMs} shift={waveShift} width={waveWidth} />}
          {width > 44 && <span className="tl-clip-text">{c.kind === 'clip' && '♪ '}{c.text}</span>}
          {cut && <span className="tl-cut-mark" aria-hidden="true" />}
        </>}
      {trimmable && <>
        {/* Pointer moves and the release bubble up to the block's own handlers. */}
        <span className="tl-handle tl-handle-start" onPointerDown={(e) => onTrimStart(e, 'start')} title="Drag to cut the start" />
        <span className="tl-handle tl-handle-end" onPointerDown={(e) => onTrimStart(e, 'end')} title="Drag to cut the end" />
      </>}
      {trimming && (
        <span className={`tl-trim-tip tl-trim-tip-${trimming.side}`}>
          {trimming.side === 'start' ? `cut ${secs(trimming.ts)} from the start` : `cut ${secs(trimming.te)} from the end`}
        </span>
      )}
    </button>
  )
}

// Waveform draws one bar per peak bucket, mirrored around the middle. shift
// and width place it when the block's edges are being dragged, so the cut
// looks like cropping rather than squashing.
function Waveform({ peaks, durationMs, peakMs, shift, width }: { peaks: number[]; durationMs: number; peakMs: number; shift: number; width: number }) {
  const w = Math.max(1, durationMs / peakMs)
  const d = useMemo(() => peaks.map((p, i) => {
    const h = Math.max(1.5, p * 0.9)
    return `M${i} ${50 - h / 2}h0.75v${h}h-0.75z`
  }).join(''), [peaks])
  return (
    <span className="tl-wave-box" aria-hidden="true">
      <svg className="tl-wave" viewBox={`0 0 ${w} 100`} preserveAspectRatio="none" style={{ left: shift, width }}>
        <path d={d} />
      </svg>
    </span>
  )
}
