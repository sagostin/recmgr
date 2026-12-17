import { useCallback, useEffect, useState } from 'react'
import { PronunciationsButton } from '../components/Pronunciations'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, fmtAgo, tagFromType, type Customer, type GreetingListItem, type Project, type Provider } from '../api'
import { useAuth } from '../auth'
import { TagFilter, TagInput, TagList } from '../components/Tags'
import { useApp } from '../context'
import { Empty, Icon, Modal, Spinner, confirmDelete } from '../components/ui'
import { ProviderSelect } from '../components/VoicePicker'
import { ProfileFields } from './Wizard'
import { CopyModal, ProjectModal } from '../components/Organize'
import { ProjectCards } from './Projects'
import { RequestsPanel, ShareLinks, ShareModal } from '../components/Sharing'
import { templates } from '../templates'

export function GreetingTable({ items, showCustomer, showProject, tag, onTag, selected, onSelect }: {
  items: GreetingListItem[]
  showCustomer?: boolean
  showProject?: boolean
  tag?: string
  onTag?: (t: string) => void
  selected?: Set<string>
  onSelect?: (s: Set<string>) => void
}) {
  const nav = useNavigate()
  const all = selected && items.length > 0 && items.every((g) => selected.has(g.id))
  const toggle = (id: string) => {
    if (!selected || !onSelect) return
    const next = new Set(selected)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    onSelect(next)
  }
  return (
    <table className="table">
      <thead>
        <tr>
          {selected && (
            <th className="col-check">
              <input type="checkbox" aria-label="Select all" checked={!!all}
                onChange={() => onSelect?.(all ? new Set() : new Set(items.map((g) => g.id)))} />
            </th>
          )}
          <th>Greeting</th>
          {showCustomer && <th>Customer</th>}
          {showProject && <th>Project</th>}
          <th>Tags</th>
          <th>Voice</th>
          <th>Recorded</th>
          <th>Updated</th>
        </tr>
      </thead>
      <tbody>
        {items.map((g) => (
          <tr key={g.id} className={selected?.has(g.id) ? 'row-link is-selected' : 'row-link'} onClick={() => nav(`/greetings/${g.id}`)}>
            {selected && (
              <td className="col-check" onClick={(e) => { e.stopPropagation(); toggle(g.id) }}>
                <input type="checkbox" aria-label={`Select ${g.name}`} checked={selected.has(g.id)} onChange={() => toggle(g.id)} onClick={(e) => e.stopPropagation()} />
              </td>
            )}
            <td><Link to={`/greetings/${g.id}`} onClick={(e) => e.stopPropagation()}>{g.name}</Link></td>
            {showCustomer && <td>{g.customer_name || <span className="muted">None</span>}</td>}
            {showProject && <td>{g.project_id
              ? <Link to={`/projects/${g.project_id}`} onClick={(e) => e.stopPropagation()}>{g.project_name}</Link>
              : <span className="muted">None</span>}</td>}
            <td>{g.tags.length ? <TagList tags={g.tags} active={tag} onClick={onTag} /> : <span className="muted">None</span>}</td>
            <td className="muted">{g.provider}{g.voice ? ` / ${g.voice}` : ''}</td>
            <td><Progress done={g.recorded} total={g.speech_blocks} generating={g.generating} /></td>
            <td className="muted">{fmtAgo(g.updated_at)}{g.updated_by_name && <> · {g.updated_by_name}</>}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

// SelectionBar acts on the greetings ticked in a GreetingTable.
export function SelectionBar({ items, selected, onClear, onChanged }: {
  items: GreetingListItem[]
  selected: Set<string>
  onClear: () => void
  onChanged: () => void
}) {
  const [mode, setMode] = useState<'copy' | 'move' | 'share' | null>(null)
  const chosen = items.filter((g) => selected.has(g.id))
  if (!chosen.length) return null
  const customers = new Set(chosen.map((g) => g.customer_id ?? ''))
  const projects = new Set(chosen.map((g) => g.project_id ?? ''))
  const from = {
    customer_id: customers.size === 1 ? chosen[0].customer_id : null,
    project_id: projects.size === 1 ? chosen[0].project_id : null,
  }
  const label = chosen.length === 1 ? chosen[0].name : `${chosen.length} greetings`
  return (
    <div className="selection-bar" role="toolbar" aria-label="Selected greetings">
      <strong>{chosen.length} selected</strong>
      <button className="btn btn-sm" onClick={() => setMode('copy')}><Icon name="copy" /> Copy to…</button>
      <button className="btn btn-sm" onClick={() => setMode('move')}><Icon name="folder" /> Move to…</button>
      <button className="btn btn-sm" onClick={() => setMode('share')} disabled={customers.size > 1}
        title={customers.size > 1 ? 'Share one customer\'s greetings at a time' : 'Make a link the customer can open'}><Icon name="upload" /> Share…</button>
      <div className="spacer" />
      <button className="btn btn-sm btn-ghost" onClick={onClear}>Clear</button>
      {mode === 'share' && <ShareModal scope="greetings" customerId={from.customer_id} greetingIds={chosen.map((g) => g.id)} what={label}
        onClose={() => { setMode(null); onClear() }} />}
      {(mode === 'copy' || mode === 'move') && <CopyModal ids={chosen.map((g) => g.id)} label={label} from={from} move={mode === 'move'}
        onClose={() => setMode(null)} onDone={() => { setMode(null); onClear(); onChanged() }} />}
    </div>
  )
}

function Progress({ done, total, generating }: { done: number; total: number; generating: number }) {
  if (!total) return <span className="muted">Empty</span>
  return (
    <span className="progress-cell">
      <span className="progress"><span style={{ width: `${(done / total) * 100}%` }} /></span>
      <span className="muted">{done}/{total}</span>
      {generating > 0 && <Spinner small />}
    </span>
  )
}

export function GreetingsPage() {
  const { fail } = useApp()
  const { canEdit } = useAuth()
  const [items, setItems] = useState<GreetingListItem[] | null>(null)
  const [q, setQ] = useState('')
  const [tag, setTag] = useState('')
  const [creating, setCreating] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const reload = () => api.greetings().then(setItems).catch(fail)
  useEffect(() => { api.greetings().then(setItems).catch(fail) }, [fail])
  const allTags = tagsByUse(items ?? [])
  const filtered = items?.filter((g) => `${g.name} ${g.customer_name} ${g.project_name} ${g.tags.join(' ')}`.toLowerCase().includes(q.toLowerCase()) && (!tag || g.tags.includes(tag)))
  return (
    <div className="page">
      <header className="page-head">
        <h1>Greetings</h1>
        <div className="spacer" />
        <input className="input search" placeholder="Search greetings, customers, projects" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search" />
        {canEdit && <button className="btn" onClick={() => setCreating(true)}><Icon name="plus" /> Blank greeting</button>}
        {canEdit && <Link className="btn btn-primary" to="/new"><Icon name="sparkle" /> New project</Link>}
      </header>
      <TagFilter tags={allTags} active={tag} onChange={setTag} />
      {canEdit && items && <SelectionBar items={items} selected={selected} onClear={() => setSelected(new Set())} onChanged={reload} />}
      {!filtered ? <Spinner /> : filtered.length ? <GreetingTable items={filtered} showCustomer showProject tag={tag} onTag={(t) => setTag(t === tag ? '' : t)}
        selected={canEdit ? selected : undefined} onSelect={setSelected} /> : (
        <Empty title={q || tag ? 'No matches' : 'No greetings yet'}>
          {!q && !tag && canEdit && <p>Start a new project: enter the company's details and get day, after-hours and holiday scripts drafted for you.</p>}
          {!q && !tag && canEdit && <Link className="btn btn-primary" to="/new"><Icon name="sparkle" /> New project</Link>}
        </Empty>
      )}
      {creating && <NewGreetingModal onClose={() => setCreating(false)} />}
    </div>
  )
}

export function NewGreetingModal({ customerId, projectId, onClose }: { customerId?: string; projectId?: string; onClose: () => void }) {
  const { meta, fail } = useApp()
  const nav = useNavigate()
  const [name, setName] = useState('')
  const [template, setTemplate] = useState('day')
  const [tags, setTags] = useState<string[]>(['day'])
  const [customer, setCustomer] = useState(customerId ?? '')
  const [project, setProject] = useState(projectId ?? '')
  const [projects, setProjects] = useState<Project[]>([])
  const [customers, setCustomers] = useState<Customer[]>([])
  useEffect(() => { api.projects(customer || 'none').then(setProjects).catch(fail) }, [customer, fail])
  const [providers, setProviders] = useState<Provider[]>([])
  const [provider, setProvider] = useState('')
  useEffect(() => {
    api.customers().then(setCustomers).catch(fail)
    api.providers('tts').then((ps) => {
      setProviders(ps)
      setProvider((ps.find((p) => p.ready && p.type !== 'tone' && p.type !== 'espeak') ?? ps.find((p) => p.ready))?.id ?? '')
    }).catch(fail)
  }, [fail])
  const create = async () => {
    const c = customers.find((x) => x.id === customer)
    try {
      const g = await api.createGreeting({
        name: name.trim() || (meta?.greeting_types.find((t) => t.id === template)?.label ?? 'Greeting'),
        tags, customer_id: customer || null, project_id: project || null, provider,
        script: templates[template] ?? '',
        variables: c ? { company: c.name, ...(c.profile.business_hours ? { business_hours: c.profile.business_hours } : {}), ...(c.profile.website ? { website: c.profile.website } : {}) } : {},
      })
      nav(`/greetings/${g.id}`)
    } catch (e) { fail(e) }
  }
  return (
    <Modal title="New greeting" onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button><button className="btn btn-primary" onClick={create}>Create</button></>}>
      <div className="form">
        <label className="field"><span>Name</span><input className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Main greeting" /></label>
        <div className="field-row">
          <label className="field"><span>Start from</span>
            <select className="input" value={template} onChange={(e) => {
              const next = e.target.value
              // Swap the template's own tag, keep any the user added.
              setTags((ts) => {
                const rest = ts.filter((t) => t !== tagFromType(template))
                return templates[next] ? [tagFromType(next), ...rest] : rest
              })
              setTemplate(next)
            }}>
              {meta?.greeting_types.filter((t) => templates[t.id]).map((t) => <option key={t.id} value={t.id}>{t.label} template</option>)}
              <option value="">Blank script</option>
            </select>
          </label>
          <label className="field"><span>Customer</span>
            <select className="input" value={customer} onChange={(e) => { setCustomer(e.target.value); setProject('') }}>
              <option value="">None</option>
              {customers.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </label>
          <label className="field"><span>Project</span>
            <select className="input" value={project} onChange={(e) => setProject(e.target.value)}>
              <option value="">No project</option>
              {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </label>
        </div>
        <label className="field"><span>Voice provider</span><ProviderSelect providers={providers} value={provider} onChange={setProvider} /></label>
        <div className="field"><span>Tags</span><TagInput value={tags} onChange={setTags} /></div>
      </div>
    </Modal>
  )
}

// tagsByUse lists the tags on these greetings, most used first.
export function tagsByUse(items: { tags: string[] }[]) {
  const n = new Map<string, number>()
  items.forEach((g) => g.tags.forEach((t) => n.set(t, (n.get(t) ?? 0) + 1)))
  return [...n.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([t]) => t)
}

export function CustomersPage() {
  const { fail } = useApp()
  const { canEdit } = useAuth()
  const [items, setItems] = useState<Customer[] | null>(null)
  const [q, setQ] = useState('')
  useEffect(() => { api.customers().then(setItems).catch(fail) }, [fail])
  const filtered = items?.filter((c) => `${c.name} ${c.reference}`.toLowerCase().includes(q.toLowerCase()))
  return (
    <div className="page">
      <header className="page-head">
        <h1>Customers</h1>
        <div className="spacer" />
        <input className="input search" placeholder="Search customers" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search" />
        {canEdit && <Link className="btn btn-primary" to="/new"><Icon name="sparkle" /> New project</Link>}
      </header>
      {!filtered ? <Spinner /> : filtered.length ? (
        <table className="table">
          <thead><tr><th>Customer</th><th>Reference</th><th>Phone</th><th>Greetings</th><th>Updated</th></tr></thead>
          <tbody>
            {filtered.map((c) => (
              <tr key={c.id} className="row-link">
                <td><Link to={`/customers/${c.id}`}>{c.name}</Link></td>
                <td className="muted">{c.reference}</td>
                <td className="muted">{c.profile.phone}</td>
                <td>{c.greeting_count ?? 0}</td>
                <td className="muted">{fmtAgo(c.updated_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : <Empty title="No customers yet"><Link className="btn btn-primary" to="/new">Start a new project</Link></Empty>}
    </div>
  )
}

export function CustomerPage() {
  const { id = '' } = useParams()
  const { fail, toast, meta } = useApp()
  const { canEdit } = useAuth()
  const nav = useNavigate()
  const [tag, setTag] = useState('')
  const [c, setC] = useState<Customer | null>(null)
  const [greetings, setGreetings] = useState<GreetingListItem[] | null>(null)
  const [editing, setEditing] = useState<Partial<Customer> | null>(null)
  const [creating, setCreating] = useState(false)
  const [projects, setProjects] = useState<Project[] | null>(null)
  const [newProject, setNewProject] = useState(false)
  const [projectFilter, setProjectFilter] = useState('') // '' all, 'none', or a project id
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [sharing, setSharing] = useState(false)
  const [shareKey, setShareKey] = useState(0)
  const reload = useCallback(() => {
    api.greetings(id).then(setGreetings).catch(fail)
    api.projects(id).then(setProjects).catch(fail)
  }, [id, fail])
  useEffect(() => {
    api.customer(id).then(setC).catch(fail)
    reload()
  }, [id, fail, reload])
  // Keep progress bars moving while audio is generating.
  const busy = greetings?.some((g) => g.generating > 0)
  useEffect(() => {
    if (!busy) return
    const t = setInterval(() => api.greetings(id).then(setGreetings).catch(() => {}), 2000)
    return () => clearInterval(t)
  }, [busy, id])
  if (!c) return <div className="page-loading"><Spinner /></div>
  const p = c.profile
  const missing = meta?.greeting_types.filter((t) => ['day', 'after_hours', 'holiday'].includes(t.id) && !greetings?.some((g) => g.tags.includes(tagFromType(t.id))))
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <div className="crumbs"><Link to="/customers">Customers</Link><span aria-hidden="true">/</span></div>
          <h1>{c.name}</h1>
          <p className="muted">{[c.reference, p.industry, p.phone, p.website].filter(Boolean).join(' · ') || 'No details yet'}</p>
        </div>
        <div className="spacer" />
        <PronunciationsButton className="btn" scope={{ customer_id: c.id }} what={c.name} />
        {canEdit && <>
          <button className="btn" onClick={() => setEditing(c)}><Icon name="edit" /> Edit details</button>
          <button className="btn" onClick={() => setSharing(true)} disabled={!greetings?.length}><Icon name="upload" /> Share</button>
          <button className="btn" onClick={() => setNewProject(true)}><Icon name="folder" /> New project</button>
          <button className="btn" onClick={() => setCreating(true)}><Icon name="plus" /> Blank greeting</button>
          <Link className="btn btn-primary" to={`/customers/${c.id}/draft`}><Icon name="sparkle" /> Draft greetings</Link>
        </>}
      </header>
      {canEdit && missing && missing.length > 0 && greetings && greetings.length > 0 && (
        <p className="note">No {missing.map((t) => t.label.toLowerCase()).join(', ')} greeting yet. <Link to={`/customers/${c.id}/draft`}>Draft {missing.length === 1 ? 'it' : 'them'}</Link></p>
      )}
      <div className="split">
        <section>
          {projects && projects.length > 0 && (
            <>
              <h2 className="section-title">Projects</h2>
              <ProjectCards projects={projects} />
              <h2 className="section-title">Greetings</h2>
              <div className="tag-filter project-filter" role="group" aria-label="Filter by project">
                {[['', 'All'], ...projects.map((p) => [p.id, p.name]), ['none', 'Not in a project']].map(([k, l]) => (
                  <button key={k} className={projectFilter === k ? 'tag-chip is-on' : 'tag-chip'} onClick={() => setProjectFilter(k)}>{l}</button>
                ))}
              </div>
            </>
          )}
          <TagFilter tags={tagsByUse(greetings ?? [])} active={tag} onChange={setTag} />
          {canEdit && greetings && <SelectionBar items={greetings} selected={selected} onClear={() => setSelected(new Set())} onChanged={reload} />}
          {!greetings ? <Spinner /> : greetings.length ? <GreetingTable showProject={!!projects?.length}
            items={greetings.filter((g) => (!tag || g.tags.includes(tag)) && (!projectFilter || (projectFilter === 'none' ? !g.project_id : g.project_id === projectFilter)))}
            tag={tag} onTag={(t) => setTag(t === tag ? '' : t)} selected={canEdit ? selected : undefined} onSelect={setSelected} /> : (
            <Empty title="No greetings for this customer">
              <p>Draft day, after-hours and holiday greetings from the details on file.</p>
              <Link className="btn btn-primary" to={`/customers/${c.id}/draft`}><Icon name="sparkle" /> Draft greetings</Link>
            </Empty>
          )}
          <h2 className="section-title">Change requests</h2>
          <RequestsPanel filter={{ customer_id: c.id }} customerId={c.id} />
          <h2 className="section-title">Share links</h2>
          <ShareLinks key={shareKey} filter={{ customer_id: c.id }} empty="Nothing shared yet. Share a project, some greetings, or everything for this customer." />
        </section>
        <aside className="card profile-card">
          <h3>Details</h3>
          <dl>
            {([['Business hours', p.business_hours], ['Departments', p.departments], ['Address', p.address], ['Email', p.email], ['Time zone', p.timezone], ['Tone', p.tone], ['Language', p.language], ['Notes', p.notes]] as const)
              .filter(([, v]) => v).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
          </dl>
          {canEdit && <button className="btn btn-sm btn-ghost danger" onClick={async () => {
            if (!confirmDelete(`${c.name}? Its greetings are kept but unlinked`)) return
            try { await api.deleteCustomer(c.id); nav('/customers') } catch (e) { fail(e) }
          }}><Icon name="trash" /> Delete customer</button>}
        </aside>
      </div>
      {editing && (
        <Modal title="Customer details" wide onClose={() => setEditing(null)}
          footer={<><button className="btn btn-ghost" onClick={() => setEditing(null)}>Cancel</button>
            <button className="btn btn-primary" onClick={async () => {
              try { setC(await api.saveCustomer(editing)); setEditing(null); toast('Saved') } catch (e) { fail(e) }
            }}>Save</button></>}>
          <div className="form"><ProfileFields customer={editing} setCustomer={setEditing} /></div>
        </Modal>
      )}
      {creating && <NewGreetingModal customerId={c.id} projectId={projectFilter && projectFilter !== 'none' ? projectFilter : undefined} onClose={() => setCreating(false)} />}
      {sharing && <ShareModal scope="customer" customerId={c.id} what={`all of ${c.name}'s greetings`}
        onClose={() => setSharing(false)} onCreated={() => setShareKey((k) => k + 1)} />}
      {newProject && <ProjectModal customerId={c.id} onClose={() => setNewProject(false)} onSaved={(p) => nav(`/projects/${p.id}`)} />}
    </div>
  )
}
