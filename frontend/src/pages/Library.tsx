import { useCallback, useEffect, useId, useMemo, useRef, useState, type DragEvent } from 'react'
import { Link } from 'react-router-dom'
import {
  api, assetKindLabel, assetKinds, assetUrl, fmtAgo, fmtDuration,
  type AssetInput, type AssetKind, type Customer, type KeptFile, type LibraryAsset,
} from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { TagInput, TagList } from '../components/Tags'
import { Empty, Icon, Menu, Modal, PlayButton, Spinner } from '../components/ui'

const audioExt = /\.(mp3|wav|m4a|aac|ogg|oga|opus|flac|aif|aiff|webm)$/i
const fmtSize = (b: number) => (b < 1048576 ? `${Math.max(1, Math.round(b / 1024))} KB` : `${(b / 1048576).toFixed(1)} MB`)
const isAudio = (f: File) => f.type.startsWith('audio/') || audioExt.test(f.name)

// Common answers, offered as suggestions; any text is allowed.
const licenseSuggestions = [
  'CC0 (public domain)', 'CC BY 4.0', 'Royalty-free licence (purchased)', 'Subscription licence',
  'Customer supplied', 'Made in-house',
]

// Licences that usually rule out a business phone line.
export const nonCommercial = (license: string) => /\bNC\b|non-?commercial/i.test(license)

function LicenseNote({ a }: { a: LibraryAsset }) {
  if (!a.license) return <span className="chip chip-stale" title="Add where this came from and what it allows">No licence noted</span>
  return (
    <span className="lib-license">
      <span className={nonCommercial(a.license) ? 'chip chip-failed' : 'chip'} title={nonCommercial(a.license) ? 'Non-commercial licences usually don\'t allow use on a business phone line' : a.license}>
        {a.license}
      </span>
      {a.source && (a.source_url
        ? <a className="small" href={a.source_url} target="_blank" rel="noreferrer noopener" title="Open the page it was downloaded from">{a.source} ↗</a>
        : <span className="muted small">{a.source}</span>)}
    </span>
  )
}

// ---- Shared fields -------------------------------------------------------------------------

type Fields = {
  kind: AssetKind | 'auto'; customer_id: string; tags: string[]
  source: string; license: string; attribution: string; license_url: string; source_url: string
}

// Sources a team downloads from by hand, with the licence each one gives. Pixabay has no
// audio API and forbids automated downloads; Freesound's API is free only for
// non-commercial use. So people search these sites themselves, and the library
// fills in the paperwork.
type Site = {
  id: string
  label: string
  fill: Pick<Fields, 'source' | 'license' | 'license_url'>
  help: string
  search?: (q: string) => string
  searchLabel?: string
}
const freesound = (license: string) => (q: string) =>
  `https://freesound.org/search/?q=${encodeURIComponent(q)}&f=${encodeURIComponent(`license:"${license}"`)}`
export const sites: Site[] = [
  {
    id: 'pixabay', label: 'Pixabay', searchLabel: 'Pixabay music',
    fill: { source: 'Pixabay', license: 'Pixabay Content License', license_url: 'https://pixabay.com/service/license-summary/' },
    help: 'Free for commercial use and no credit needed. Don\'t resell or share the file on its own. Paste the track\'s page so anyone can check it later.',
    search: (q) => `https://pixabay.com/music/search/${encodeURIComponent(q)}/`,
  },
  {
    id: 'freesound-cc0', label: 'Freesound, CC0', searchLabel: 'Freesound (CC0)',
    fill: { source: 'Freesound', license: 'CC0 (public domain)', license_url: 'https://creativecommons.org/publicdomain/zero/1.0/' },
    help: 'No conditions. Only for sounds whose Freesound page says "Creative Commons 0".',
    search: freesound('Creative Commons 0'),
  },
  {
    id: 'freesound-by', label: 'Freesound, Attribution', searchLabel: 'Freesound (Attribution)',
    fill: { source: 'Freesound', license: 'CC BY 4.0', license_url: 'https://creativecommons.org/licenses/by/4.0/' },
    help: 'Commercial use is fine with credit: put "Sound name by username (freesound.org)" in Attribution. Some sounds are CC BY 3.0; check the sound\'s page.',
    search: freesound('Attribution'),
  },
  {
    id: 'purchased', label: 'Purchased or subscription',
    fill: { source: '', license: 'Royalty-free licence (purchased)', license_url: '' },
    help: 'Name the seller in Source and keep the licence or receipt link, so a renewal or audit has something to point at.',
  },
  {
    id: 'customer', label: 'From the customer',
    fill: { source: 'Customer supplied', license: 'Customer supplied', license_url: '' },
    help: 'The customer confirms they may use it. Usually best kept for that customer only.',
  },
  {
    id: 'inhouse', label: 'Made in-house',
    fill: { source: 'Made in-house', license: 'Made in-house', license_url: '' },
    help: 'Ours to use anywhere.',
  },
]

function AssetFieldset({ v, set, customers, allowAuto, site, onSite }: {
  v: Fields
  set: (p: Partial<Fields>) => void
  customers: Customer[]
  allowAuto?: boolean
  site?: string
  onSite?: (id: string) => void
}) {
  const list = useId()
  const chosen = sites.find((s) => s.id === site)
  return (
    <>
      {onSite && (
        <div className="field">
          <span>Where it's from</span>
          <div className="lib-sites" role="radiogroup" aria-label="Where it's from">
            {sites.map((s) => (
              <button key={s.id} type="button" role="radio" aria-checked={s.id === site}
                className={s.id === site ? 'btn btn-sm is-on' : 'btn btn-sm'}
                onClick={() => {
                  onSite(s.id)
                  set(s.fill)
                }}>{s.label}</button>
            ))}
          </div>
          {chosen && <p className="muted small lib-site-help">{chosen.help}</p>}
        </div>
      )}
      <div className="field-row">
        <label className="field"><span>Kind</span>
          <select className="input" value={v.kind} onChange={(e) => set({ kind: e.target.value as Fields['kind'] })}>
            {allowAuto && <option value="auto">Guess from length</option>}
            {assetKinds.map((k) => <option key={k} value={k}>{assetKindLabel[k]}</option>)}
          </select>
        </label>
        <label className="field"><span>Who can use it</span>
          <select className="input" value={v.customer_id} onChange={(e) => set({ customer_id: e.target.value })}>
            <option value="">Every customer</option>
            {customers.map((c) => <option key={c.id} value={c.id}>Only {c.name}</option>)}
          </select>
        </label>
      </div>
      <div className="field"><span>Tags</span><TagInput value={v.tags} onChange={(tags) => set({ tags })} /></div>
      <div className="field-row">
        <label className="field"><span>Licence</span>
          <input className="input" list={list} value={v.license} placeholder="e.g. CC0, purchased pack" onChange={(e) => set({ license: e.target.value })} />
          <datalist id={list}>{licenseSuggestions.map((l) => <option key={l} value={l} />)}</datalist>
        </label>
        <label className="field"><span>Source</span>
          <input className="input" value={v.source} placeholder="Where it came from" onChange={(e) => set({ source: e.target.value })} />
        </label>
      </div>
      {nonCommercial(v.license) && (
        <p className="error-text small">Non-commercial licences usually don't allow use on a business phone line. Check before using it in a customer's greeting.</p>
      )}
      <div className="field-row">
        <label className="field"><span>Attribution</span>
          <input className="input" value={v.attribution} placeholder="Credit the licence asks for, if any" onChange={(e) => set({ attribution: e.target.value })} />
        </label>
        <label className="field"><span>Licence link</span>
          <input className="input" type="url" value={v.license_url} placeholder="https://…" onChange={(e) => set({ license_url: e.target.value })} />
        </label>
      </div>
      {/\bBY\b|attribution/i.test(v.license) && !nonCommercial(v.license) && !v.attribution.trim() && (
        <p className="warn lib-warn">This licence needs a credit. Fill in Attribution{allowAuto ? ', or add each file\'s credit after uploading' : ''}.</p>
      )}
      <label className="field"><span>Track page</span>
        <input className="input" type="url" value={v.source_url} placeholder="https://pixabay.com/music/… (the page you downloaded it from)" onChange={(e) => set({ source_url: e.target.value })} />
      </label>
    </>
  )
}

const blankFields: Fields = { kind: 'auto', customer_id: '', tags: [], source: '', license: '', attribution: '', license_url: '', source_url: '' }

// ---- Bulk upload ---------------------------------------------------------------------------

function UploadModal({ files, customers, site: initialSite, onClose, onDone }: {
  files: File[]
  customers: Customer[]
  site?: string // the site last searched, as a starting guess
  onClose: () => void
  onDone: (added: LibraryAsset[]) => void
}) {
  const [site, setSite] = useState(initialSite)
  const [v, setV] = useState<Fields>(() => ({ ...blankFields, ...sites.find((x) => x.id === initialSite)?.fill }))
  const [progress, setProgress] = useState<number | null>(null)
  const [added, setAdded] = useState<LibraryAsset[]>([])
  const [failed, setFailed] = useState<{ name: string; error: string }[]>([])
  const audio = files.filter(isAudio)
  const skipped = files.length - audio.length
  const total = audio.reduce((n, f) => n + f.size, 0)
  const done = progress !== null && progress >= audio.length

  // One request per file: progress shows, and one bad file can't sink the rest.
  const upload = async () => {
    const fields: Record<string, string> = { ...v, tags: v.tags.join(',') }
    const got: LibraryAsset[] = []
    for (let i = 0; i < audio.length; i++) {
      setProgress(i)
      try {
        const r = await api.uploadAssets([audio[i]], fields)
        got.push(...r.added)
        setAdded([...got])
        if (r.failed.length) setFailed((f) => [...f, ...r.failed])
      } catch (e) {
        setFailed((f) => [...f, { name: audio[i].name, error: e instanceof Error ? e.message : String(e) }])
      }
    }
    setProgress(audio.length)
    onDone(got)
  }

  return (
    <Modal title={`Add ${audio.length} file${audio.length === 1 ? '' : 's'} to the library`} onClose={progress === null || done ? onClose : () => {}} wide
      footer={done ? <button className="btn btn-primary" onClick={onClose}>Done</button> : <>
        <button className="btn" onClick={onClose} disabled={progress !== null}>Cancel</button>
        <button className="btn btn-primary" onClick={upload} disabled={progress !== null || !audio.length}>
          {progress !== null ? <><Spinner small /> Uploading {progress + 1} of {audio.length}…</> : <><Icon name="upload" /> Upload</>}
        </button>
      </>}>
      {done ? (
        <div className="lib-result">
          <p><strong>{added.length}</strong> added to the library.{failed.length > 0 && ` ${failed.length} couldn't be added:`}</p>
          {failed.length > 0 && <ul className="lib-failed">{failed.map((f, i) => <li key={i}><strong>{f.name}</strong> <span className="error-text">{f.error}</span></li>)}</ul>}
        </div>
      ) : <>
        <ul className="lib-upload-list">
          {audio.map((f, i) => (
            <li key={i} className={progress !== null && i < progress ? 'is-done' : progress === i ? 'is-active' : ''}>
              <Icon name={progress !== null && i < progress ? 'check' : 'music'} size={14} /> {f.name}
              <span className="muted small">{fmtSize(f.size)}</span>
            </li>
          ))}
        </ul>
        <p className="muted small">
          {fmtSize(total)} in all.{skipped > 0 && ` ${skipped} file${skipped === 1 ? ' isn\'t' : 's aren\'t'} audio and will be skipped.`}
          {' '}These details apply to every file; you can change each one afterwards.
        </p>
        <fieldset className="lib-fields" disabled={progress !== null}>
          <AssetFieldset v={v} set={(p) => setV({ ...v, ...p })} customers={customers} allowAuto site={site} onSite={setSite} />
        </fieldset>
      </>}
    </Modal>
  )
}

// ---- Edit ------------------------------------------------------------------------------------

function EditModal({ a, customers, onClose, onSaved }: { a: LibraryAsset; customers: Customer[]; onClose: () => void; onSaved: (a: LibraryAsset) => void }) {
  const { fail } = useApp()
  const [name, setName] = useState(a.name)
  const [notes, setNotes] = useState(a.notes)
  const [site, setSite] = useState(() => sites.find((x) => x.fill.license === a.license && x.fill.source === a.source)?.id)
  const [v, setV] = useState<Fields>({ kind: a.kind, customer_id: a.customer_id ?? '', tags: a.tags, source: a.source, license: a.license, attribution: a.attribution, license_url: a.license_url, source_url: a.source_url })
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const input: AssetInput = { ...v, kind: v.kind as AssetKind, name, notes }
      onSaved(await api.updateAsset(a.id, input))
      onClose()
    } catch (e) { fail(e) } finally { setBusy(false) }
  }
  return (
    <Modal title="Library audio" onClose={onClose} wide
      footer={<><button className="btn" onClick={onClose}>Cancel</button><button className="btn btn-primary" onClick={save} disabled={busy || !name.trim()}>Save</button></>}>
      <div className="lib-fields">
        <label className="field"><span>Name</span><input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus /></label>
        <AssetFieldset v={v} set={(p) => setV({ ...v, ...p })} customers={customers} site={site} onSite={setSite} />
        <label className="field"><span>Notes</span><textarea className="input" rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} placeholder="Anything worth knowing: where it fits, edits made, renewal dates" /></label>
        <p className="muted small">
          {fmtDuration(a.duration_ms)} · {a.ext.replace('.', '').toUpperCase() || 'audio'} · {fmtSize(a.size)} · added {fmtAgo(a.created_at)}{a.created_by_name && ` by ${a.created_by_name}`}.
          {' '}Changes here don't affect greetings that already use it: each keeps its own copy.
        </p>
      </div>
    </Modal>
  )
}

// ---- Page --------------------------------------------------------------------------------------

export function LibraryPage() {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const [items, setItems] = useState<LibraryAsset[] | null>(null)
  const [customers, setCustomers] = useState<Customer[]>([])
  const [q, setQ] = useState('')
  const [kind, setKind] = useState('')
  const [scope, setScope] = useState('') // '' all, 'shared', or a customer id
  const [tag, setTag] = useState('')
  const [pending, setPending] = useState<File[] | null>(null)
  const [editing, setEditing] = useState<LibraryAsset | null>(null)
  const [over, setOver] = useState(false)
  const [find, setFind] = useState('')
  const [lastSite, setLastSite] = useState<string>()
  const input = useRef<HTMLInputElement>(null)
  const load = useCallback(() => { api.library().then(setItems).catch(fail) }, [fail])
  useEffect(() => { load(); api.customers().then(setCustomers).catch(() => {}) }, [load])

  const ql = q.trim().toLowerCase()
  const shown = (items ?? []).filter((a) =>
    (!ql || `${a.name} ${a.tags.join(' ')} ${a.source} ${a.license} ${a.notes} ${a.customer_name}`.toLowerCase().includes(ql)) &&
    (!kind || a.kind === kind) &&
    (!scope || (scope === 'shared' ? !a.customer_id : a.customer_id === scope)) &&
    (!tag || a.tags.includes(tag)))
  const unlicensed = (items ?? []).filter((a) => !a.license).length

  const drop = (e: DragEvent) => {
    e.preventDefault()
    setOver(false)
    if (canEdit && e.dataTransfer.files.length) setPending(Array.from(e.dataTransfer.files))
  }
  const remove = async (a: LibraryAsset) => {
    if (!window.confirm(`Delete "${a.name}" from the library?${a.greetings ? ` The ${a.greetings} greeting${a.greetings === 1 ? '' : 's'} using it keep their own copy.` : ''} This can't be undone.`)) return
    try { await api.deleteAsset(a.id); setItems((xs) => xs && xs.filter((x) => x.id !== a.id)); toast(`Deleted ${a.name}`) } catch (e) { fail(e) }
  }

  return (
    <div className="page page-wide" onDragOver={(e) => { if (canEdit && e.dataTransfer.types.includes('Files')) { e.preventDefault(); setOver(true) } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setOver(false) }} onDrop={drop}>
      <header className="page-head">
        <div>
          <h1>Audio library</h1>
          <p className="muted">Hold music, jingles and sound effects to use in any greeting. Adding one to a greeting gives it its own copy.</p>
        </div>
        <div className="spacer" />
        {canEdit && <button className="btn btn-primary" onClick={() => input.current?.click()}><Icon name="upload" /> Upload audio</button>}
        <input ref={input} type="file" accept="audio/*" multiple hidden onChange={(e) => {
          const list = Array.from(e.target.files ?? [])
          e.target.value = ''
          if (list.length) setPending(list)
        }} />
      </header>

      {canEdit && (
        <div className={over ? 'dropzone is-over lib-drop' : 'dropzone lib-drop'}>
          <Icon name="upload" /> Drop audio files anywhere on this page to add them in bulk
        </div>
      )}

      {canEdit && (
        <section className="lib-find" aria-label="Find music">
          <div className="lib-find-head">
            <strong>Find music and sounds</strong>
            <span className="muted small">Search a free library in a new tab, download what you like, then drop the files here. The upload fills in that site's licence.</span>
          </div>
          <form className="lib-find-row" onSubmit={(e) => e.preventDefault()}>
            <input className="input input-sm grow" type="search" value={find} onChange={(e) => setFind(e.target.value)} placeholder="e.g. calm piano, upbeat corporate, phone chime" aria-label="What to search for" />
            {sites.filter((x) => x.search).map((x) => (
              <a key={x.id} className={find.trim() ? 'btn btn-sm' : 'btn btn-sm is-disabled'} aria-disabled={!find.trim()}
                href={find.trim() ? x.search!(find.trim()) : undefined} target="_blank" rel="noreferrer noopener"
                onClick={() => setLastSite(x.id)}>
                {x.searchLabel} ↗
              </a>
            ))}
          </form>
          <p className="muted small lib-find-note">
            These sites don't offer an import for business use (Pixabay has no music API; Freesound's API is free only for non-commercial use), so downloading stays a manual step.
          </p>
        </section>
      )}

      <div className="lib-filters">
        <input className="input search grow" type="search" placeholder="Search names, tags, licences…" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search the library" />
        <select className="input" value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Kind">
          <option value="">All kinds</option>
          {assetKinds.map((k) => <option key={k} value={k}>{assetKindLabel[k]}</option>)}
        </select>
        <select className="input" value={scope} onChange={(e) => setScope(e.target.value)} aria-label="Customer">
          <option value="">All customers</option>
          <option value="shared">Shared with everyone</option>
          {customers.map((c) => <option key={c.id} value={c.id}>{c.name} only</option>)}
        </select>
        {tag && <button className="btn btn-sm btn-ghost" onClick={() => setTag('')}><Icon name="x" /> Tag: {tag}</button>}
        {unlicensed > 0 && <span className="muted small">{unlicensed} with no licence noted</span>}
      </div>

      {!items ? <Spinner /> : shown.length ? (
        <div className="lib-table-wrap">
        <table className="table lib-table">
          <thead><tr><th aria-label="Play" /><th>Name</th><th>Kind</th><th>For</th><th>Length</th><th>Licence</th><th>Used in</th><th aria-label="Actions" /></tr></thead>
          <tbody>
            {shown.map((a) => (
              <tr key={a.id}>
                <td className="lib-play"><PlayButton playKey={`asset:${a.id}`} url={assetUrl(a.id)} label={`Play ${a.name}`} /></td>
                <td>
                  <div className="lib-name">{a.name}<span className="muted small">{a.ext}</span></div>
                  {a.tags.length > 0 && <TagList tags={a.tags} onClick={setTag} active={tag} />}
                </td>
                <td><span className="chip">{assetKindLabel[a.kind]}</span></td>
                <td className="small">{a.customer_id ? a.customer_name || 'One customer' : <span className="muted">Everyone</span>}</td>
                <td className="small num">{fmtDuration(a.duration_ms)}</td>
                <td><LicenseNote a={a} /></td>
                <td className="small">{a.greetings ? `${a.greetings} greeting${a.greetings === 1 ? '' : 's'}` : <span className="muted">Not yet</span>}</td>
                <td className="lib-actions">
                  <Menu label={`Actions for ${a.name}`}>
                    {(close) => <>
                      {canEdit && <button role="menuitem" className="menu-item" onClick={() => { close(); setEditing(a) }}><Icon name="edit" /> Edit details</button>}
                      <a role="menuitem" className="menu-item" href={assetUrl(a.id, true)} download onClick={close}><Icon name="download" /> Download</a>
                      {a.source_url && <a role="menuitem" className="menu-item" href={a.source_url} target="_blank" rel="noreferrer noopener" onClick={close}><Icon name="music" /> Open track page</a>}
                      {a.license_url && <a role="menuitem" className="menu-item" href={a.license_url} target="_blank" rel="noreferrer noopener" onClick={close}><Icon name="flag" /> Open licence</a>}
                      {canEdit && <button role="menuitem" className="menu-item danger" onClick={() => { close(); remove(a) }}><Icon name="trash" /> Delete</button>}
                    </>}
                  </Menu>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      ) : (
        <Empty title={items.length ? 'No matches' : 'The library is empty'}>
          {!items.length && <p>Upload hold music, jingles and sound effects once, note their licence, and use them in any greeting from its timeline.</p>}
          {!items.length && canEdit && <button className="btn btn-primary" onClick={() => input.current?.click()}><Icon name="upload" /> Upload audio</button>}
        </Empty>
      )}

      {pending && <UploadModal files={pending} customers={customers} site={lastSite} onClose={() => setPending(null)}
        onDone={(added) => { if (added.length) load() }} />}
      {editing && <EditModal a={editing} customers={customers} onClose={() => setEditing(null)}
        onSaved={(a) => setItems((xs) => xs && xs.map((x) => (x.id === a.id ? { ...x, ...a } : x)))} />}
    </div>
  )
}

// ---- Picker, for a greeting's timeline ----------------------------------------------------------

// LibraryPicker lists the library audio a greeting may use (shared, or kept for
// its customer). Adding copies it into the greeting's clips; music can go
// straight onto a track under the voice.
export function LibraryPicker({ greetingId, customerId, files, onAdded, onTrack, onClose }: {
  greetingId: string
  customerId: string | null
  files: KeptFile[]
  onAdded: (f: KeptFile) => void
  onTrack: (f: KeptFile) => Promise<void>
  onClose: () => void
}) {
  const { fail } = useApp()
  const [items, setItems] = useState<LibraryAsset[] | null>(null)
  const [q, setQ] = useState('')
  const [kind, setKind] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  useEffect(() => { api.library().then(setItems).catch((e) => { fail(e); setItems([]) }) }, [fail])
  const have = useMemo(() => new Set(files.map((f) => f.asset_id).filter(Boolean)), [files])
  const ql = q.trim().toLowerCase()
  const usable = (items ?? []).filter((a) => !a.customer_id || a.customer_id === customerId)
  const shown = usable.filter((a) => (!kind || a.kind === kind) && (!ql || `${a.name} ${a.tags.join(' ')} ${a.source}`.toLowerCase().includes(ql)))

  const add = async (a: LibraryAsset, track: boolean) => {
    setBusy(a.id)
    try {
      const f = await api.useAsset(greetingId, a.id)
      onAdded(f)
      if (track) { await onTrack(f); onClose() }
    } catch (e) { fail(e) } finally { setBusy(null) }
  }

  return (
    <Modal title="Add from the library" onClose={onClose} wide>
      <div className="audition">
        <div className="audition-filters">
          <input className="input input-sm grow" type="search" placeholder="Search the library" value={q} onChange={(e) => setQ(e.target.value)} autoFocus aria-label="Search the library" />
          <select className="input input-sm" value={kind} onChange={(e) => setKind(e.target.value)} aria-label="Kind">
            <option value="">All kinds</option>
            {assetKinds.map((k) => <option key={k} value={k}>{assetKindLabel[k]}</option>)}
          </select>
        </div>
        {!items ? <div className="audition-empty"><Spinner /></div> : (
          <ul className="audition-list">
            {shown.map((a) => (
              <li key={a.id} className="audition-row">
                <PlayButton playKey={`asset:${a.id}`} url={assetUrl(a.id)} label={`Play ${a.name}`} />
                <div className="audition-who">
                  <span className="audition-name">
                    {a.name}
                    <span className="chip">{assetKindLabel[a.kind]}</span>
                    {a.customer_id && <span className="chip chip-override">{a.customer_name || 'This customer'}</span>}
                    {nonCommercial(a.license) && <span className="chip chip-failed" title="Non-commercial licences usually don't allow use on a business phone line">Non-commercial</span>}
                    {!a.license && <span className="chip chip-stale">No licence noted</span>}
                  </span>
                  <span className="muted small">{[fmtDuration(a.duration_ms), a.license, a.attribution && `Credit: ${a.attribution}`].filter(Boolean).join(' · ')}</span>
                </div>
                {have.has(a.id) && <span className="muted small">In clips</span>}
                <button className="btn btn-sm" disabled={busy !== null} onClick={() => add(a, false)} title="Add to this greeting's audio clips, to drag onto the track">
                  {busy === a.id ? <Spinner small /> : <Icon name="plus" />} Clips
                </button>
                <button className="btn btn-sm" disabled={busy !== null} onClick={() => add(a, true)} title="Play it under the voice, from the start, ducking while the voice speaks">
                  <Icon name="music" /> Add as track
                </button>
              </li>
            ))}
            {!shown.length && (
              <li className="audition-empty muted small">
                {usable.length ? 'No matches.' : <>The library has nothing for this greeting yet. <Link to="/library">Open the library</Link> to upload audio.</>}
              </li>
            )}
          </ul>
        )}
      </div>
    </Modal>
  )
}
