import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  ApiError, api, blockAudioUrl, fileUrl, fmtAgo, fmtDuration, formatShort, greetingAudioUrl, takeUrl, type KeptFile,
  type ExportSplit,
  type Block, type BlockEdit, type Greeting, type GreetingListItem, type Provider, type Revision, type Section, type Settings,
} from '../api'
import { diffCounts, lineDiff } from '../diff'
import { HistoryView, InlineWordDiff } from '../components/History'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { TagInput, TagList } from '../components/Tags'
import { NewGreetingModal } from './Lists'
import { MarkupHelp, ScriptEditor } from '../components/ScriptEditor'
import { ProviderSelect, VoicePicker } from '../components/VoicePicker'
import { Icon, Menu, Modal, PlayButton, Spinner, confirmDelete } from '../components/ui'
import { DraftWithAI } from './DraftWithAI'
import { CopyModal } from '../components/Organize'
import { ShareModal } from '../components/Sharing'
import { deleteKeptFile, GreetingTimeline } from '../components/Timeline'
import { PronunciationsButton } from '../components/Pronunciations'

// Offline voices that ship with the portal; fine for drafts, not for customers.
const builtin = (p: Provider) => p.type === 'espeak' || p.type === 'tone'

const stateLabel: Record<string, string> = {
  ready: 'Recorded', stale: 'Out of date', generating: 'Generating', failed: 'Failed', empty: 'Not recorded',
}

export function GreetingEditor() {
  const { id = '' } = useParams()
  const nav = useNavigate()
  const { fail, toast, meta, stop } = useApp()
  const { canEdit, isAdmin } = useAuth()
  const [g, setG] = useState<Greeting | null>(null)
  // The script version the editor text is based on; sent with saves so a
  // teammate's newer save is never silently overwritten.
  const base = useRef(0)
  const [conflict, setConflict] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [split, setSplit] = useState<ExportSplit | null>(null) // null: at the timeline's splits if it has any
  const [providers, setProviders] = useState<Provider[]>([])
  const [draft, setDraft] = useState('')
  const [saving, setSaving] = useState<'idle' | 'pending' | 'saving'>('idle')
  const [modal, setModal] = useState<'settings' | 'variables' | 'help' | 'ai' | 'copy' | 'move' | 'share' | null>(null)
  const [openRequests, setOpenRequests] = useState(0)
  useEffect(() => { api.requests({ greeting_id: id, status: 'active' }).then((r) => setOpenRequests(r.length)).catch(() => {}) }, [id])
  const dirty = useRef(false)
  const latest = useRef('') // the text in the editor right now
  const timer = useRef<number>(0)
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') === 'history' ? 'history' : params.get('tab') === 'timeline' ? 'timeline' : 'edit'
  const [revisions, setRevisions] = useState<Revision[] | null>(null)

  const loadRevisions = useCallback(() => api.revisions(id).then((r) => { setRevisions(r); return r }), [id])
  const showHistory = (rev?: string, compare?: 'current' | 'previous') => {
    const p = new URLSearchParams({ tab: 'history' })
    if (rev) p.set('v', rev)
    if (compare === 'current') p.set('cmp', 'current')
    setParams(p)
  }

  const apply = useCallback((next: Greeting) => {
    setG(next)
    if (!dirty.current) {
      setDraft(next.script)
      base.current = next.version
    }
  }, [])

  const load = useCallback(() => api.greeting(id).then(apply).catch(fail), [id, apply, fail])

  useEffect(() => {
    dirty.current = false
    setConflict(null)
    api.greeting(id).then((x) => { setG(x); setDraft(x.script); base.current = x.version }).catch(fail)
    api.providers('tts').then(setProviders).catch(fail)
    return () => stop()
  }, [id, fail, stop])

  // Each save or generation can add to the history.
  const stamp = g ? `${g.updated_at}:${g.version}:${g.summary.generating}` : ''
  useEffect(() => {
    if (stamp) loadRevisions().catch(() => {})
  }, [stamp, loadRevisions])
  useEffect(() => setRevisions(null), [id])

  // Poll while anything is generating.
  const generating = g?.summary.generating ?? 0
  useEffect(() => {
    if (!generating) return
    const t = setInterval(load, 1500)
    return () => clearInterval(t)
  }, [generating, load])

  // Say so when a batch finishes with failures, even where older audio is kept.
  const wasGenerating = useRef(0)
  useEffect(() => {
    if (wasGenerating.current > 0 && generating === 0 && g && g.summary.errors > 0) {
      const first = g.sections.flatMap((x) => x.blocks).find((b) => b.last_error)
      fail(new Error(`${g.summary.errors} block${g.summary.errors === 1 ? '' : 's'} failed to generate${first?.last_error ? `: ${first.last_error}` : ''}`))
    }
    wasGenerating.current = generating
  }, [generating, g, fail])

  // Pick up teammates' changes while this tab is idle.
  useEffect(() => {
    const t = setInterval(() => {
      if (!dirty.current && document.visibilityState === 'visible') api.greeting(id).then(apply).catch(() => {})
    }, 10000)
    return () => clearInterval(t)
  }, [id, apply])

  // force skips the version check ("keep my version" after a conflict).
  const saveScript = useCallback(async (script: string, force = false) => {
    window.clearTimeout(timer.current)
    setSaving('saving')
    try {
      const next = await api.updateGreeting(id, force ? { script } : { script, base_version: base.current })
      base.current = next.version
      setConflict(null)
      // Only drop the dirty flag if nothing was typed while saving.
      if (latest.current === script) dirty.current = false
      setG(next)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'script_conflict') setConflict(e.message)
      else fail(e)
    } finally {
      setSaving(dirty.current ? 'pending' : 'idle')
    }
  }, [id, fail])

  const onDraft = (v: string) => {
    latest.current = v
    setDraft(v)
    dirty.current = true
    setSaving('pending')
    window.clearTimeout(timer.current)
    // While a conflict is open, wait for the user to choose.
    if (!conflict) timer.current = window.setTimeout(() => saveScript(v), 900)
  }

  const flush = async () => {
    if (conflict) throw new Error('Resolve the script conflict first')
    if (dirty.current) await saveScript(draft)
  }

  const loadTheirs = async () => {
    window.clearTimeout(timer.current)
    dirty.current = false
    setConflict(null)
    setSaving('idle')
    await load()
  }

  // Leave for another greeting without losing unsaved typing.
  const goTo = async (to: string) => {
    try { await flush() } catch (e) { fail(e); return }
    nav(to)
  }

  const update = async (patch: Parameters<typeof api.updateGreeting>[1]) => {
    try {
      await flush()
      apply(await api.updateGreeting(id, patch))
    } catch (e) {
      fail(e)
    }
  }

  // adopt takes a greeting the server rewrote from its blocks (an edit on the
  // blocks or the timeline): its script replaces the editor's.
  const adopt = useCallback((next: Greeting) => {
    dirty.current = false
    latest.current = next.script
    setG(next)
    setDraft(next.script)
    base.current = next.version
  }, [])

  // runEdit saves any typing first, then makes a block edit. It resolves to
  // the updated greeting, or null when the edit failed (already reported).
  const runEdit = async (edit: () => Promise<Greeting>): Promise<Greeting | null> => {
    try {
      await flush()
      const next = await edit()
      adopt(next)
      return next
    } catch (err) {
      fail(err)
      return null
    }
  }

  const editBlock = async (blockId: string, e: BlockEdit) => { await runEdit(() => api.editBlock(blockId, e)) }

  const generate = async (opts: Parameters<typeof api.generate>[1]) => {
    try {
      await flush()
      const { queued } = await api.generate(id, opts)
      const p = providers.find((x) => x.id === g?.provider)
      const via = p && builtin(p) ? ` with ${p.label.toLowerCase()}` : ''
      toast(queued ? `Generating ${queued} block${queued === 1 ? '' : 's'}${via}…` : 'Everything is already recorded')
      load()
      loadRevisions()
    } catch (e) {
      fail(e)
    }
  }

  const regenBlock = async (blockId: string) => {
    try {
      await flush()
      await api.generateBlock(blockId)
      load()
      loadRevisions()
    } catch (e) {
      fail(e)
    }
  }

  const restore = async (r: Revision) => {
    if (!window.confirm(`Replace the script with version ${r.number}? The script you have now stays in the history, so you can switch back.`)) return
    try {
      await flush()
      const next = await api.restoreRevision(id, r.id, base.current)
      dirty.current = false
      latest.current = next.script
      setG(next)
      setDraft(next.script)
      base.current = next.version
      const revs = await loadRevisions()
      showHistory(revs[0]?.id)
      toast(`Restored version ${r.number}. Changed blocks are marked out of date.`)
    } catch (e) {
      fail(e)
    }
  }

  const restoreTimeline = async (r: Revision) => {
    if (!window.confirm(`Go back to version ${r.number}? This returns the script, recordings, cuts, tracks and file splits as they were. What you have now stays in the history, so you can switch back.`)) return
    if (!await runEdit(() => api.restoreTimeline(id, r.id, base.current))) return
    const revs = await loadRevisions().catch(() => null)
    showHistory(revs?.[0]?.id)
    toast(revs?.[0]?.note ?? `Restored the timeline from version ${r.number}`)
  }

  const label = async (r: Revision, text: string) => {
    try {
      const next = await api.labelRevision(id, r.id, text)
      setRevisions((rs) => rs && rs.map((x) => x.id === next.id ? { ...x, label: next.label } : x))
    } catch (e) {
      fail(e)
    }
  }

  if (!g) return <div className="page-loading"><Spinner /></div>

  const s = g.summary
  const needed = s.empty + s.stale + s.failed
  const provider = providers.find((p) => p.id === g.provider)
  const clips = g.sections.reduce((n, x) => n + x.blocks.filter((b) => b.kind === 'clip').length, 0)
  const audible = s.speech + clips
  const complete = s.speech > 0 && s.ready + s.stale === s.speech
  const v = g.updated_at
  const files = split === 'part' && !g.splits ? 'none' : split ?? (g.splits ? 'part' : 'none')

  return (
    <div className="editor">
      <header className="editor-head">
        <div className="crumbs">
          {g.customer_id
            ? <Link to={`/customers/${g.customer_id}`}>{g.customer_name}</Link>
            : <Link to="/greetings">Greetings</Link>}
          <span aria-hidden="true">/</span>
          {g.project_id && <><Link to={`/projects/${g.project_id}`}>{g.project_name}</Link><span aria-hidden="true">/</span></>}
        </div>
        <div className="title-row">
          <input className="title-input" defaultValue={g.name} key={g.id + g.name} aria-label="Greeting name" readOnly={!canEdit}
            onBlur={(e) => e.target.value.trim() && e.target.value !== g.name && update({ name: e.target.value.trim() })} />
          <GreetingSwitcher g={g} onPick={(gid) => goTo(`/greetings/${gid}`)} onNew={canEdit ? () => setCreating(true) : undefined} />
          <div className="spacer" />
          <div className="status-line">
            <StatusSummary g={g} />
          </div>
          {openRequests > 0 && <Link className="chip chip-stale" to={`/requests?greeting=${g.id}`} title="Change requests waiting for this greeting">
            <Icon name="flag" size={12} /> {openRequests} request{openRequests === 1 ? '' : 's'}</Link>}
          <PlayButton playKey={`g:${g.id}`} url={greetingAudioUrl(g.id, { v })} label="Play full greeting" disabled={!complete} />
          {canEdit && (
            <button className="btn btn-primary" disabled={!needed} onClick={() => generate({ scope: 'needed' })}>
              <Icon name="wave" /> {needed ? `Generate ${needed}` : 'All recorded'}
            </button>
          )}
          <span className="export-menu">
            <Menu label="Export" className="btn" align="right">
              {(close) => (
                <>
                  <div className="menu-head">
                    <div className="segmented" role="radiogroup" aria-label="Files">
                      {([['none', 'One file'], ...(g.splits ? [['part', 'At splits']] : []), ['section', 'Per section'], ['block', 'Per block']] as [ExportSplit, string][]).map(([k, label]) => (
                        <button key={k} role="radio" aria-checked={files === k} className={files === k ? 'is-on' : ''} onClick={() => setSplit(k)}>{label}</button>
                      ))}
                    </div>
                    <p className="muted small">
                      {!complete ? 'Record every block to export.'
                        : files === 'none' ? `Everything joined in order with pauses: ${fmtDuration(s.duration_ms)}.`
                        : files === 'part' ? `A zip with one file for each part between the timeline's splits (${g.splits} split${g.splits === 1 ? '' : 's'}), music included.`
                        : files === 'section' ? `A zip with ${g.sections.length} file${g.sections.length === 1 ? '' : 's'}, one per section, pauses included.`
                        : `A zip with ${audible} file${audible === 1 ? '' : 's'}, one per block${clips ? ' and clip' : ''}. Pauses are left out; index.csv lists each file's text.`}
                      {complete && ` Loudness ${g.settings.normalize ? 'normalised' : 'as recorded'}.`}
                    </p>
                  </div>
                  {meta?.formats.map((f) => (
                    <a key={f.ID} role="menuitem" className={complete ? 'menu-item' : 'menu-item is-disabled'} onClick={close}
                      href={complete ? greetingAudioUrl(g.id, { format: f.ID, v, split: files }) : undefined} download>
                      <Icon name="download" /> {f.Label}{files !== 'none' && <span className="muted menu-suffix">.zip</span>}
                    </a>
                  ))}
                </>
              )}
            </Menu>
          </span>
          {canEdit && <Menu label="More actions">
            {(close) => (
              <>
                <button role="menuitem" className="menu-item" onClick={() => { close(); generate({ scope: 'all' }) }}><Icon name="regen" /> Regenerate every block</button>
                <button role="menuitem" className="menu-item" onClick={async () => {
                  close()
                  const name = window.prompt('Name for the copy', `${g.name} (copy)`)
                  if (!name) return
                  try {
                    const copy = await api.duplicateGreeting(g.id, name)
                    nav(`/greetings/${copy.id}`)
                  } catch (e) { fail(e) }
                }}><Icon name="copy" /> Duplicate</button>
                <button role="menuitem" className="menu-item" onClick={() => { close(); flush().then(() => setModal('copy')).catch(fail) }}><Icon name="copy" /> Copy to another customer or project…</button>
                <button role="menuitem" className="menu-item" onClick={() => { close(); flush().then(() => setModal('move')).catch(fail) }}><Icon name="folder" /> Move to…</button>
                <button role="menuitem" className="menu-item" onClick={() => { close(); flush().then(() => setModal('share')).catch(fail) }}><Icon name="upload" /> Share with customer…</button>
                <button role="menuitem" className="menu-item danger" onClick={async () => {
                  close()
                  if (!confirmDelete(`"${g.name}" and all its recordings`)) return
                  try {
                    await api.deleteGreeting(g.id)
                    nav(g.customer_id ? `/customers/${g.customer_id}` : '/greetings')
                  } catch (e) { fail(e) }
                }}><Icon name="trash" /> Delete greeting</button>
              </>
            )}
          </Menu>}
        </div>
        <div className="voice-bar">
        <fieldset className="voice-bar-group" disabled={!canEdit}>
          <label className="field-inline">
            <span>Voice provider</span>
            <ProviderSelect providers={providers} value={g.provider} onChange={(p) => update({ provider: p, voice: '' })} />
          </label>
          <label className="field-inline">
            <span>Voice</span>
            <VoicePicker provider={g.provider} value={g.voice} onChange={(voice) => update({ voice })}
              providerLabel={provider?.label} speed={g.settings.speed || 1}
              sampleText={g.sections.flatMap((s) => s.blocks).find((b) => b.kind === 'speech' && b.spec.text.trim())?.spec.text}
              placeholder={provider?.default_voice ? `Default (${provider.default_voice})` : 'Default voice'} />
          </label>
          <label className="field-inline">
            <span>Speed</span>
            <input className="input input-num" type="number" min={0.5} max={2} step={0.05} defaultValue={g.settings.speed || 1} key={g.settings.speed}
              onBlur={(e) => {
                const speed = parseFloat(e.target.value)
                if (speed > 0 && speed !== g.settings.speed) update({ settings: { ...g.settings, speed } })
              }} />
          </label>
          <button className="btn btn-ghost" onClick={() => setModal('settings')}><Icon name="gear" /> Audio settings</button>
          <button className="btn btn-ghost" onClick={() => setModal('variables')}>
            {'{{ }}'} Variables{Object.keys(g.variables).length ? ` (${Object.keys(g.variables).length})` : ''}
          </button>
        </fieldset>
          <PronunciationsButton scope={{ greeting_id: g.id }} what={`"${g.name}"`} onChanged={load} />
        <fieldset className="voice-bar-group" disabled={!canEdit}>
          <div className="field-inline grow"><span>Tags</span>
            <TagInput value={g.tags} readOnly={!canEdit} onChange={(tags) => update({ tags })} />
          </div>
        </fieldset>
        </div>
        <nav className="editor-tabs" role="tablist" aria-label="Greeting views">
          <button role="tab" aria-selected={tab === 'edit'} className={tab === 'edit' ? 'is-on' : ''} onClick={() => setParams({})}>
            <Icon name="edit" /> Script &amp; recordings
          </button>
          <button role="tab" aria-selected={tab === 'timeline'} className={tab === 'timeline' ? 'is-on' : ''} onClick={() => setParams({ tab: 'timeline' })}>
            <Icon name="wave" /> Timeline
          </button>
          <button role="tab" aria-selected={tab === 'history'} className={tab === 'history' ? 'is-on' : ''} onClick={() => showHistory()}>
            <Icon name="history" /> History{revisions && revisions.length > 0 && <span className="tab-count">{revisions.length}</span>}
          </button>
        </nav>
      </header>
      {provider && builtin(provider) && (
        <div className="notice-bar">
          <Icon name="wave" />
          <span>
            <strong>This greeting uses {provider.label.toLowerCase()}.</strong>{' '}
            It's an offline voice for checking wording and timing, not for customers.{' '}
            {providers.some((p) => p.ready && !builtin(p))
              ? 'Pick a real voice provider above, then regenerate.'
              : isAdmin
                ? <>Add ElevenLabs, Deepgram, OpenAI or another service on the <Link to="/providers">Providers</Link> page for real voices.</>
                : 'Ask an admin to add a voice provider (ElevenLabs, Deepgram, OpenAI…) for real voices.'}
          </span>
        </div>
      )}
      <GenerationProblems g={g} />
      {conflict && (
        <div className="conflict-bar" role="alert">
          <Icon name="users" />
          <span><strong>{conflict}.</strong> Your text isn't saved yet. Load their version (your typing is discarded) or keep yours (theirs is replaced).</span>
          <div className="spacer" />
          <button className="btn btn-sm" onClick={loadTheirs}>Load their version</button>
          <button className="btn btn-sm btn-primary" onClick={() => saveScript(draft, true)}>Keep mine</button>
        </div>
      )}

      {tab === 'timeline' ? (
        <GreetingTimeline g={g} canEdit={canEdit} onOpenScript={() => setParams({})} runEdit={runEdit}
          revisions={revisions} onOpenHistory={(r) => showHistory(r?.id)} />
      ) : tab === 'history' ? (
        <HistoryView g={g} revisions={revisions} draft={draft} providers={providers} canEdit={canEdit}
          selected={params.get('v')} compare={params.get('cmp') === 'current' ? 'current' : 'previous'}
          onSelect={(rev) => showHistory(rev, params.get('cmp') === 'current' ? 'current' : 'previous')}
          onCompare={(c) => showHistory(params.get('v') ?? revisions?.[0]?.id, c)}
          onRestore={restore} onRestoreTimeline={restoreTimeline} onLabel={label} />
      ) : (
      <div className="editor-body">
        <section className="pane pane-script" aria-label="Script">
          <div className="pane-head">
            <h2>Script</h2>
            <span className="save-state">
              {!canEdit ? 'Read only' : conflict ? 'Not saved' : saving === 'saving' ? 'Saving…' : saving === 'pending' ? 'Unsaved' : 'Saved'}
              {g.updated_by_name && saving === 'idle' && !conflict && <> · {g.updated_by_name}, {fmtAgo(g.updated_at)}</>}
              {revisions?.[0] && <> · <button className="link-btn" onClick={() => showHistory(revisions[0].id)} title="Open the history">v{revisions[0].number}</button></>}
            </span>
            <div className="spacer" />
            <button className="btn btn-ghost btn-sm" onClick={() => setModal('help')}>Markup</button>
            {canEdit && <button className="btn btn-ghost btn-sm" onClick={() => setModal('ai')}><Icon name="sparkle" /> Draft with AI</button>}
          </div>
          <SinceRecording revisions={revisions} draft={draft} onReview={(rev) => showHistory(rev, 'current')} />
          <ScriptEditor value={draft} onChange={onDraft} onSave={() => conflict || saveScript(draft)} readOnly={!canEdit}
            placeholder={'# Welcome\nThank you for calling {{company}}. [pause 500ms]\n\n# Menu\nFor sales, press 1.\n\n[pause 1s]\n\nFor support, press 2.'} />
        </section>

        <section className="pane pane-blocks" aria-label="Blocks">
          {g.sections.length === 0 && (
            <div className="empty empty-inline">
              <h3>No blocks yet</h3>
              <p>Write the script on the left. Each paragraph becomes a block you can record and re-record on its own.</p>
            </div>
          )}
          <KeptFiles g={g} canEdit={canEdit} runEdit={runEdit} />
          {g.sections.map((sec) => (
            <SectionCard key={sec.index} g={g} sec={sec} providers={providers} readOnly={!canEdit}
              onEdit={editBlock} onRegen={regenBlock} onApply={apply}
              onRegenSection={() => generate({ scope: 'all', section: sec.index })} />
          ))}
        </section>
      </div>
      )}

      {modal === 'settings' && <SettingsModal g={g} providers={providers} onClose={() => setModal(null)} onSave={(settings) => { update({ settings }); setModal(null) }} />}
      {modal === 'variables' && <VariablesModal g={g} onClose={() => setModal(null)} onSave={(variables) => { update({ variables }); setModal(null) }} />}
      {modal === 'help' && <Modal title="Script markup" onClose={() => setModal(null)}><MarkupHelp /></Modal>}
      {modal === 'ai' && (
        <DraftWithAI greeting={g} script={draft} onClose={() => setModal(null)}
          onUse={(script) => { setModal(null); onDraft(script) }} />
      )}
      {creating && <NewGreetingModal customerId={g.customer_id ?? undefined} projectId={g.project_id ?? undefined} onClose={() => setCreating(false)} />}
      {modal === 'share' && <ShareModal scope="greetings" customerId={g.customer_id} greetingIds={[g.id]} what={g.name} onClose={() => setModal(null)} />}
      {(modal === 'copy' || modal === 'move') && (
        <CopyModal ids={[g.id]} label={g.name} from={{ customer_id: g.customer_id, project_id: g.project_id }} move={modal === 'move'}
          onClose={() => setModal(null)}
          onDone={(ids) => { setModal(null); if (ids[0] && ids[0] !== g.id) nav(`/greetings/${ids[0]}`); else load() }} />
      )}
    </div>
  )
}

// KeptFiles lists audio stored with the greeting as-is: an imported render from
// another studio, a reference recording, a customer's own announcement.
function KeptFiles({ g, canEdit, runEdit }: { g: Greeting; canEdit: boolean; runEdit: (edit: () => Promise<Greeting>) => Promise<Greeting | null> }) {
  const { fail, toast } = useApp()
  const [files, setFiles] = useState<KeptFile[] | null>(null)
  const input = useRef<HTMLInputElement>(null)
  // Re-read on every change: uses follow the script and timeline.
  useEffect(() => { api.files(g.id).then(setFiles).catch(() => setFiles([])) }, [g.id, g.updated_at, g.version])
  if (!files || (!files.length && !canEdit)) return null
  return (
    <article className={files.length ? 'section-card kept-files' : 'kept-files kept-files-empty'}>
      {files.length > 0 ? (
        <>
          <header className="section-head">
            <h3>Kept audio</h3>
            <span className="muted">Stored as uploaded, not part of the blocks</span>
            <div className="spacer" />
            {canEdit && <button className="btn btn-sm btn-ghost" onClick={() => input.current?.click()}><Icon name="upload" /> Add</button>}
          </header>
          <ul className="takes">
            {files.map((f) => (
              <li key={f.id} className="take">
                <PlayButton playKey={`f:${f.id}`} url={fileUrl(f.id)} />
                <span className="take-label">
                  {f.name}
                  <span className="muted"> · {f.source || 'upload'} · {fmtDuration(f.duration_ms)} · {fmtAgo(f.created_at)}{f.created_by_name && ` by ${f.created_by_name}`}{f.uses.clips + f.uses.layers === 0 && ' · not used'}</span>
                </span>
                <a className="btn-icon btn-xs" href={fileUrl(f.id, true)} download title="Download" aria-label={`Download ${f.name}`}><Icon name="download" size={12} /></a>
                {canEdit && <button className="btn-icon btn-xs" title="Delete" aria-label={`Delete ${f.name}`} onClick={async () => {
                  if (await deleteKeptFile(f, g.id, runEdit, fail)) setFiles((fs) => fs && fs.filter((x) => x.id !== f.id))
                }}><Icon name="trash" size={12} /></button>}
              </li>
            ))}
          </ul>
        </>
      ) : (
        <button className="link-btn small" onClick={() => input.current?.click()}><Icon name="upload" size={12} /> Keep an audio file with this greeting</button>
      )}
      <input ref={input} type="file" accept="audio/*" hidden onChange={async (e) => {
        const f = e.target.files?.[0]
        e.target.value = ''
        if (!f) return
        try { const kept = await api.uploadFile(g.id, f); setFiles([...(files ?? []), kept]); toast(`Kept ${kept.name}`) } catch (err) { fail(err) }
      }} />
    </article>
  )
}

// SinceRecording sums up how the script moved on since the last generation.
function SinceRecording({ revisions, draft, onReview }: { revisions: Revision[] | null; draft: string; onReview: (rev: string) => void }) {
  const gen = revisions?.find((r) => r.kind === 'generate')
  const counts = useMemo(() => (gen && gen.script !== draft ? diffCounts(lineDiff(gen.script, draft)) : null), [gen, draft])
  if (!gen || !counts) return null
  const n = counts.added + counts.removed + counts.changed
  if (!n) return null
  const parts = [
    counts.changed && `${counts.changed} line${counts.changed === 1 ? '' : 's'} edited`,
    counts.added && `${counts.added} added`,
    counts.removed && `${counts.removed} removed`,
  ].filter(Boolean)
  return (
    <div className="since-bar">
      <Icon name="history" size={14} />
      <span>Since the last recording ({fmtAgo(gen.updated_at)}{gen.created_by_name && `, ${gen.created_by_name}`}): {parts.join(', ')}.</span>
      <button className="link-btn" onClick={() => onReview(gen.id)}>Review changes</button>
    </div>
  )
}

// Lists the other greetings of the same customer (or the unassigned ones) to jump between.
function GreetingSwitcher({ g, onPick, onNew }: { g: Greeting; onPick: (id: string) => void; onNew?: () => void }) {
  const [items, setItems] = useState<GreetingListItem[] | null>(null)
  useEffect(() => {
    // Within a project, list that project's greetings; otherwise the customer's.
    api.greetings(g.customer_id ?? 'none', g.project_id ?? undefined).then(setItems).catch(() => setItems([]))
  }, [g.id, g.customer_id, g.project_id, g.name])
  const group = g.customer_name || 'Unassigned'
  const sorted = [...(items ?? [])].sort((a, b) => a.name.localeCompare(b.name))
  return (
    <span className="switcher">
      <Menu label={<>{items ? `${items.length} greeting${items.length === 1 ? '' : 's'}` : 'Greetings'}</>} className="btn btn-ghost btn-sm" align="left">
        {(close) => (
          <>
            <div className="menu-note">{g.project_id ? `${g.project_name} (${group})` : g.customer_id ? `${group} greetings` : 'Greetings without a customer'}</div>
            {!items && <div className="menu-note"><Spinner small /></div>}
            {sorted.map((x) => {
              const current = x.id === g.id
              return (
                <button key={x.id} role="menuitemradio" aria-checked={current} className={current ? 'menu-item switch-item is-current' : 'menu-item switch-item'}
                  onClick={() => { close(); if (!current) onPick(x.id) }}>
                  <span className="switch-check">{current && <Icon name="check" size={14} />}</span>
                  <span className="switch-name">{x.name}</span>
                  <TagList tags={x.tags} />
                  <span className="muted switch-progress">{x.speech_blocks ? `${x.recorded}/${x.speech_blocks}` : 'Empty'}</span>
                </button>
              )
            })}
            <div className="menu-sep" />
            {onNew && <button role="menuitem" className="menu-item" onClick={() => { close(); onNew() }}><Icon name="plus" /> New greeting{g.customer_id ? ` for ${group}` : ''}</button>}
            {g.project_id && <Link role="menuitem" className="menu-item" to={`/projects/${g.project_id}`} onClick={close}><Icon name="folder" /> Open {g.project_name}</Link>}
            {g.customer_id && <Link role="menuitem" className="menu-item" to={`/customers/${g.customer_id}`} onClick={close}><Icon name="users" /> Open {group}</Link>}
          </>
        )}
      </Menu>
    </span>
  )
}

// Why some of this greeting can't be (re)generated, or failed last time, in one place.
function GenerationProblems({ g }: { g: Greeting }) {
  const blocks = g.sections.flatMap((x) => x.blocks).filter((b) => b.kind === 'speech')
  const problems = [...new Set(blocks.map((b) => b.problem).filter(Boolean))] as string[]
  const errors = blocks.filter((b) => b.last_error && b.state !== 'generating')
  if (!problems.length && !errors.length) return null
  return (
    <div className="problem-bar" role="alert">
      <Icon name="x" />
      <div>
        {problems.map((p) => <div key={p}><strong>Can't generate:</strong> {p}</div>)}
        {errors.length > 0 && (
          <div>
            <strong>{errors.length} block{errors.length === 1 ? '' : 's'} failed on the last try</strong>
            {errors.some((b) => b.current_take_id) && ' (their older audio is still in use)'}: {errors[0].last_error}
            {new Set(errors.map((b) => b.last_error)).size > 1 && ' (and other errors; see each block)'}
          </div>
        )}
      </div>
    </div>
  )
}

function StatusSummary({ g }: { g: Greeting }) {
  const s = g.summary
  if (!s.speech) return <span className="muted">Empty</span>
  return (
    <span className="chips">
      <span className="chip chip-ready">{s.ready}/{s.speech} recorded</span>
      {s.stale > 0 && <span className="chip chip-stale">{s.stale} out of date</span>}
      {s.generating > 0 && <span className="chip chip-generating"><Spinner small /> {s.generating} generating</span>}
      {s.failed > 0 && <span className="chip chip-failed">{s.failed} failed</span>}
      <span className="muted">{fmtDuration(s.duration_ms)}</span>
    </span>
  )
}

function SectionCard({ g, sec, providers, readOnly, onEdit, onRegen, onRegenSection, onApply }: {
  g: Greeting
  sec: Section
  readOnly: boolean
  providers: Provider[]
  onEdit: (id: string, e: BlockEdit) => Promise<void>
  onRegen: (id: string) => void
  onRegenSection: () => void
  onApply: (g: Greeting) => void
}) {
  const speech = sec.blocks.filter((b) => b.kind === 'speech')
  const recorded = speech.every((b) => b.current_take_id)
  return (
    <article className="section-card">
      <header className="section-head">
        <h3>{sec.title || <span className="muted">Untitled section</span>}</h3>
        <span className="muted">{speech.length} block{speech.length === 1 ? '' : 's'} · {fmtDuration(sec.duration_ms)}</span>
        <div className="spacer" />
        <PlayButton playKey={`s:${g.id}:${sec.index}`} url={greetingAudioUrl(g.id, { section: sec.index, v: g.updated_at })} label="Play section" disabled={!recorded} />
        {!readOnly && <button className="btn btn-sm" onClick={onRegenSection} disabled={!speech.length}><Icon name="regen" /> Regenerate section</button>}
      </header>
      <ol className="blocks">
        {sec.blocks.map((b) => b.kind === 'pause'
          ? <PauseRow key={b.id} b={b} onEdit={onEdit} readOnly={readOnly} />
          : b.kind === 'clip'
          ? <ClipRow key={b.id} b={b} onEdit={onEdit} readOnly={readOnly} />
          : <BlockRow key={b.id} g={g} b={b} providers={providers} onEdit={onEdit} onRegen={onRegen} onApply={onApply} readOnly={readOnly} />)}
      </ol>
    </article>
  )
}

function PauseRow({ b, onEdit, readOnly }: { b: Block; onEdit: (id: string, e: BlockEdit) => Promise<void>; readOnly: boolean }) {
  return (
    <li className="pause-row">
      <span className="pause-line" />
      <span className="pause-pill">
        <Icon name="pause" />
        <input className="pause-input" type="number" min={0} max={30} step={0.25} defaultValue={b.pause_ms / 1000} key={b.pause_ms}
          aria-label="Pause length in seconds" disabled={readOnly}
          onBlur={(e) => {
            const ms = Math.round(parseFloat(e.target.value) * 1000)
            if (!isNaN(ms) && ms !== b.pause_ms) onEdit(b.id, { pause_ms: ms })
          }}
          onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
        s pause
        {!readOnly && <button className="btn-icon btn-xs" onClick={() => onEdit(b.id, { delete: true })} title="Remove pause" aria-label="Remove pause"><Icon name="x" size={12} /></button>}
      </span>
      <span className="pause-line" />
    </li>
  )
}

// ClipRow is a kept audio file placed in the greeting with [audio: …].
function ClipRow({ b, onEdit, readOnly }: { b: Block; onEdit: (id: string, e: BlockEdit) => Promise<void>; readOnly: boolean }) {
  const cut = b.trim_start_ms + b.trim_end_ms > 0
  return (
    <li className={`block block-clip block-${b.state}`}>
      <span className="clip-icon" title="Audio clip"><Icon name="wave" size={14} /></span>
      <div className="block-main">
        <div className="clip-name">{b.text}</div>
        <div className="block-meta">
          <span className="state state-clip">Audio clip</span>
          {b.duration_ms > 0 && <span>{fmtDuration(b.duration_ms)}{cut && ' (cut on the timeline)'}</span>}
          {b.state === 'failed' && <span className="error-text">{b.last_error}. Add a kept file with that name, or remove the clip.</span>}
        </div>
      </div>
      <div className="block-actions">
        <PlayButton playKey={`f:${b.file_id}`} url={b.file_id ? fileUrl(b.file_id) : ''} label="Play the file" disabled={!b.file_id} />
        {!readOnly && <Menu label="Clip actions">
          {(close) => (
            <>
              <button role="menuitem" className="menu-item" onClick={() => { close(); onEdit(b.id, { duplicate: true }) }}><Icon name="copy" /> Duplicate</button>
              <button role="menuitem" className="menu-item" onClick={() => { close(); onEdit(b.id, { insert_kind: 'pause' }) }}><Icon name="pause" /> Insert pause after</button>
              {cut && <button role="menuitem" className="menu-item" onClick={() => { close(); onEdit(b.id, { trim_start_ms: 0, trim_end_ms: 0 }) }}><Icon name="restore" /> Undo the cuts</button>}
              <button role="menuitem" className="menu-item danger" onClick={() => { close(); onEdit(b.id, { delete: true }) }}><Icon name="trash" /> Remove from greeting</button>
            </>
          )}
        </Menu>}
      </div>
    </li>
  )
}

function BlockRow({ g, b, providers, onEdit, onRegen, onApply, readOnly }: {
  g: Greeting
  b: Block
  readOnly: boolean
  providers: Provider[]
  onEdit: (id: string, e: BlockEdit) => Promise<void>
  onRegen: (id: string) => void
  onApply: (g: Greeting) => void
}) {
  const { fail } = useApp()
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(b.text)
  const [showTakes, setShowTakes] = useState(false)
  const [overrides, setOverrides] = useState(false)
  const file = useRef<HTMLInputElement>(null)
  useEffect(() => setText(b.text), [b.text])
  // The text the current recording says, when the script has moved on from it.
  const take = b.takes.find((t) => t.id === b.current_take_id)
  const recordedText = b.state === 'stale' && take && take.provider !== 'upload' && take.text !== b.spec.text ? take.text : ''

  const save = async () => {
    setEditing(false)
    if (text.trim() && text.trim() !== b.text) await onEdit(b.id, { text: text.trim() })
  }

  const chips = [
    b.provider && `provider: ${providers.find((p) => p.id === b.provider)?.label ?? b.provider}`,
    b.voice && `voice: ${b.voice}`,
    b.speed && `speed: ${b.speed}`,
    b.style && `style: ${b.style}`,
  ].filter(Boolean) as string[]

  return (
    <li className={`block block-${b.state}`}>
      <span className={`dot dot-${b.state}`} title={stateLabel[b.state]} />
      <div className="block-main">
        {editing ? (
          <textarea className="block-edit" autoFocus value={text}
            onFocus={(e) => { const n = e.currentTarget.value.length; e.currentTarget.setSelectionRange(n, n) }} rows={Math.max(2, Math.ceil(text.length / 70))}
            onChange={(e) => setText(e.target.value)} onBlur={save}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); e.currentTarget.blur() }
              if (e.key === 'Escape') { setText(b.text); setEditing(false) }
            }} />
        ) : (
          <button className="block-text" onClick={() => !readOnly && setEditing(true)} title={readOnly ? undefined : 'Click to edit'} disabled={readOnly}>
            <TextWithVars text={b.text} unresolved={b.unresolved} />
          </button>
        )}
        <div className="block-meta">
          <span className={`state state-${b.state}`}>
            {b.state === 'generating' && <Spinner small />} {stateLabel[b.state]}
          </span>
          {b.duration_ms > 0 && <span>{fmtDuration(b.duration_ms)}</span>}
          {chips.map((c) => <span key={c} className="chip chip-override">{c}</span>)}
          {b.unresolved?.length ? <span className="warn">Missing variable: {b.unresolved.join(', ')}</span> : null}
          {b.state === 'failed' && b.last_error && <span className="error-text" title={b.last_error}>{b.last_error}</span>}
          {b.state !== 'failed' && b.state !== 'generating' && b.last_error && (
            <span className="error-text" title={b.last_error}>Last try failed, older audio kept: {b.last_error}</span>
          )}
          {b.problem && b.state !== 'generating' && !b.last_error?.includes(b.problem) && <span className="warn" title={b.problem}>{b.problem}</span>}
          {b.state === 'stale' && !recordedText && <span className="muted">Voice or settings changed since this was recorded</span>}
        </div>
        {recordedText && (
          <div className="block-was">
            <span className="muted">Changed since recorded:</span> <InlineWordDiff from={recordedText} to={b.spec.text} />
          </div>
        )}
        {overrides && <OverrideEditor g={g} b={b} providers={providers} onEdit={onEdit} onClose={() => setOverrides(false)} />}
        {showTakes && <TakeList g={g} b={b} onApply={onApply} readOnly={readOnly} />}
      </div>
      <div className="block-actions">
        <PlayButton playKey={`t:${b.current_take_id}`} url={b.current_take_id ? takeUrl(b.current_take_id) : ''} disabled={!b.current_take_id} />
        {!readOnly && <button className="btn-icon" onClick={() => onRegen(b.id)} disabled={b.state === 'generating'} title="Regenerate this block" aria-label="Regenerate this block"><Icon name="regen" /></button>}
        <button className={showTakes ? 'btn-icon is-active' : 'btn-icon'} onClick={() => setShowTakes(!showTakes)} title="Takes" aria-label="Takes" aria-expanded={showTakes}>
          <Icon name="history" />{b.takes.length > 1 && <span className="badge">{b.takes.length}</span>}
        </button>
        {readOnly && b.current_take_id && <Menu label="Download block">{(close) => <DownloadFormats b={b} onPick={close} />}</Menu>}
        {!readOnly && <Menu label="Block actions">
          {(close) => (
            <>
              <button role="menuitem" className="menu-item" onClick={() => { close(); setEditing(true) }}><Icon name="edit" /> Edit text</button>
              <button role="menuitem" className="menu-item" onClick={() => { close(); setOverrides(true) }}><Icon name="gear" /> Voice for this block…</button>
              <button role="menuitem" className="menu-item" onClick={() => { close(); onEdit(b.id, { insert_kind: 'pause' }) }}><Icon name="pause" /> Insert pause after</button>
              <button role="menuitem" className="menu-item" onClick={() => { close(); onEdit(b.id, { insert_kind: 'speech' }) }}><Icon name="plus" /> Insert block after</button>
              <button role="menuitem" className="menu-item" onClick={() => { close(); file.current?.click() }}><Icon name="upload" /> Upload a recording…</button>
              <DownloadFormats b={b} onPick={close} />
              <button role="menuitem" className="menu-item danger" onClick={() => { close(); onEdit(b.id, { delete: true }) }}><Icon name="trash" /> Delete block</button>
            </>
          )}
        </Menu>}
        <input ref={file} type="file" accept="audio/*" hidden onChange={async (e) => {
          const f = e.target.files?.[0]
          e.target.value = ''
          if (!f) return
          try { onApply(await api.uploadTake(b.id, f)) } catch (err) { fail(err) }
        }} />
      </div>
    </li>
  )
}

// Format links for downloading one block's recording.
function DownloadFormats({ b, onPick }: { b: Block; onPick: () => void }) {
  const { meta } = useApp()
  if (!b.current_take_id) return null
  return (
    <div className="menu-group">
      <div className="menu-group-label"><Icon name="download" /> Download this block</div>
      <div className="format-chips">
        {meta?.formats.map((f) => (
          <a key={f.ID} role="menuitem" className="tag-chip" title={f.Label} href={blockAudioUrl(b.id, f.ID, b.current_take_id)} download onClick={onPick}>
            {formatShort[f.ID] ?? f.ID}
          </a>
        ))}
      </div>
    </div>
  )
}

function TextWithVars({ text, unresolved }: { text: string; unresolved?: string[] }) {
  const parts = text.split(/(\{\{[^}]*\}\}|\[[^\]]*\])/g)
  return (
    <>
      {parts.map((p, i) => {
        if (i % 2 === 0) return p
        if (p.startsWith('{{')) {
          const name = p.slice(2, -2).trim()
          return <span key={i} className={unresolved?.includes(name) ? 'var var-missing' : 'var'}>{p}</span>
        }
        return <span key={i} className="tag">{p}</span>
      })}
    </>
  )
}

function OverrideEditor({ g, b, providers, onEdit, onClose }: {
  g: Greeting
  b: Block
  providers: Provider[]
  onEdit: (id: string, e: BlockEdit) => Promise<void>
  onClose: () => void
}) {
  const [provider, setProvider] = useState(b.provider)
  const [voice, setVoice] = useState(b.voice)
  const [speed, setSpeed] = useState(b.speed ? String(b.speed) : '')
  const [style, setStyle] = useState(b.style)
  const effective = provider || g.provider
  return (
    <div className="override-editor">
      <label className="field-inline"><span>Provider</span>
        <ProviderSelect compact providers={providers} value={provider} onChange={(p) => { setProvider(p); setVoice('') }} allowEmpty />
      </label>
      <label className="field-inline"><span>Voice</span>
        <VoicePicker compact provider={effective} value={voice} onChange={setVoice} placeholder="Greeting default"
          providerLabel={providers.find((p) => p.id === effective)?.label} speed={parseFloat(speed) || g.settings.speed || 1} sampleText={b.spec.text} />
      </label>
      <label className="field-inline"><span>Speed</span>
        <input className="input input-sm input-num" type="number" step={0.05} min={0.5} max={2} value={speed} placeholder="default" onChange={(e) => setSpeed(e.target.value)} />
      </label>
      <label className="field-inline grow"><span>Style</span>
        <input className="input input-sm" value={style} placeholder="e.g. calm, reassuring" onChange={(e) => setStyle(e.target.value)} />
      </label>
      <div className="row-actions">
        <button className="btn btn-sm btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-sm btn-primary" onClick={async () => {
          await onEdit(b.id, { provider, voice, style, speed: parseFloat(speed) || 0 })
          onClose()
        }}>Apply</button>
      </div>
    </div>
  )
}

function TakeList({ g, b, onApply, readOnly }: { g: Greeting; b: Block; onApply: (g: Greeting) => void; readOnly: boolean }) {
  const { fail } = useApp()
  if (!b.takes.length) return <p className="takes-empty">No takes yet.</p>
  return (
    <ul className="takes">
      {b.takes.map((t, i) => {
        const current = t.id === b.current_take_id
        return (
          <li key={t.id} className={current ? 'take is-current' : 'take'}>
            {t.status === 'ready'
              ? <PlayButton playKey={`t:${t.id}`} url={takeUrl(t.id)} />
              : <span className="btn-icon is-static">{t.status === 'failed' ? <Icon name="x" /> : <Spinner small />}</span>}
            <span className="take-label">
              Take {b.takes.length - i}
              <span className="muted"> · {t.provider === 'upload' ? `uploaded ${t.voice}` : `${t.provider}${t.voice ? ` / ${t.voice}` : ''}`} · {fmtAgo(t.created_at)}{t.created_by_name && ` by ${t.created_by_name}`}</span>
              {t.status === 'ready' && <span className="muted"> · {fmtDuration(t.duration_ms)}</span>}
              {t.status === 'failed' && <span className="error-text"> · {t.error}</span>}
              {t.text !== b.spec.text && t.provider !== 'upload' && <span className="muted" title={t.text}> · different text</span>}
            </span>
            {current
              ? <span className="chip chip-ready"><Icon name="check" size={12} /> In use</span>
              : t.status === 'ready' && !readOnly && (
                <button className="btn btn-sm" onClick={async () => {
                  try { onApply(await api.setCurrentTake(b.id, t.id)) } catch (e) { fail(e) }
                }}>Use this take</button>
              )}
            {!current && !readOnly && t.status !== 'pending' && t.status !== 'processing' && (
              <button className="btn-icon btn-xs" title="Delete take" aria-label="Delete take" onClick={async () => {
                try { await api.deleteTake(t.id); onApply(await api.greeting(g.id)) } catch (e) { fail(e) }
              }}><Icon name="trash" size={12} /></button>
            )}
          </li>
        )
      })}
    </ul>
  )
}

function SettingsModal({ g, providers, onClose, onSave }: {
  g: Greeting
  providers: Provider[]
  onClose: () => void
  onSave: (s: Settings) => void
}) {
  const [s, setS] = useState<Settings>(g.settings)
  const p = providers.find((x) => x.id === g.provider)
  return (
    <Modal title="Audio settings" onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button><button className="btn btn-primary" onClick={() => onSave(s)}>Save</button></>}>
      <div className="form">
        <label className="field">
          <span>Delivery instructions</span>
          <textarea className="input" rows={3} value={s.instructions} placeholder="Warm, friendly receptionist. Unhurried, smiling."
            onChange={(e) => setS({ ...s, instructions: e.target.value })} />
          <small>{p?.supports_style ? 'Sent to the voice provider with every block. A block can override it with [style: …].' : `${p?.label ?? 'This provider'} ignores delivery instructions.`}</small>
        </label>
        <label className="field">
          <span>Model override</span>
          <input className="input" value={s.model} placeholder={p?.model || 'Provider default'} onChange={(e) => setS({ ...s, model: e.target.value })} />
        </label>
        <div className="field-row">
          <label className="field">
            <span>Gap between blocks</span>
            <div className="input-suffix"><input className="input" type="number" min={0} max={3000} step={50} value={s.gap_ms}
              onChange={(e) => setS({ ...s, gap_ms: parseInt(e.target.value) || 0 })} /><span>ms</span></div>
            <small>Added between back-to-back blocks. Explicit [pause] tags replace it.</small>
          </label>
        </div>
        <label className="check"><input type="checkbox" checked={s.trim_silence} onChange={(e) => setS({ ...s, trim_silence: e.target.checked })} />
          Trim silence the provider adds around each block</label>
        <label className="check"><input type="checkbox" checked={s.normalize} onChange={(e) => setS({ ...s, normalize: e.target.checked })} />
          Normalise loudness on export (−16 LUFS)</label>
      </div>
    </Modal>
  )
}

function VariablesModal({ g, onClose, onSave }: { g: Greeting; onClose: () => void; onSave: (v: Record<string, string>) => void }) {
  const used = Array.from(new Set(Array.from(g.script.matchAll(/\{\{\s*([\w.-]+)\s*\}\}/g)).map((m) => m[1])))
  const keys = Array.from(new Set([...used, ...Object.keys(g.variables)]))
  const [vars, setVars] = useState<[string, string][]>(keys.map((k) => [k, g.variables[k] ?? '']))
  return (
    <Modal title="Variables" onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" onClick={() => onSave(Object.fromEntries(vars.filter(([k]) => k.trim()).map(([k, v]) => [k.trim(), v])))}>Save</button></>}>
      <p className="muted">Write <code>{'{{name}}'}</code> in the script; the value here is spoken in its place, with the pronunciation lists applied to it. Blocks that use a changed variable are marked out of date.</p>
      <div className="var-table">
        {vars.map(([k, v], i) => (
          <div className="var-row" key={i}>
            <input className="input" value={k} placeholder="name" onChange={(e) => setVars(vars.map((r, j) => j === i ? [e.target.value, r[1]] : r))} />
            <input className="input" value={v} placeholder={used.includes(k) ? 'Used in script: needs a value' : 'value'} onChange={(e) => setVars(vars.map((r, j) => j === i ? [r[0], e.target.value] : r))} />
            <button className="btn-icon" aria-label="Remove" onClick={() => setVars(vars.filter((_, j) => j !== i))}><Icon name="x" /></button>
            {g.spoken_variables?.[k] && v === g.variables[k] && (
              <small className="muted var-spoken" title="From the pronunciation lists">Voice reads: {g.spoken_variables[k]}</small>
            )}
          </div>
        ))}
      </div>
      <button className="btn btn-sm" onClick={() => setVars([...vars, ['', '']])}><Icon name="plus" /> Add variable</button>
    </Modal>
  )
}
