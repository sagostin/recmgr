import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, fmtAgo, type GreetingListItem, type Project } from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { CloneProjectModal, ProjectModal } from '../components/Organize'
import { Empty, Icon, Menu, Spinner } from '../components/ui'
import { GreetingTable, NewGreetingModal, SelectionBar } from './Lists'
import { RequestsPanel, ShareLinks, ShareModal } from '../components/Sharing'
import { PronunciationsButton } from '../components/Pronunciations'

export function ProjectCards({ projects, showCustomer }: { projects: Project[]; showCustomer?: boolean }) {
  return (
    <ul className="project-cards">
      {projects.map((p) => (
        <li key={p.id}>
          <Link to={`/projects/${p.id}`} className="project-card">
            <span className="project-card-icon"><Icon name="folder" /></span>
            <span className="project-card-main">
              <strong>{p.name}</strong>
              {showCustomer && <span className="muted small">{p.customer_name || 'No customer'}</span>}
              <span className="muted small">
                {p.greeting_count} greeting{p.greeting_count === 1 ? '' : 's'}
                {p.speech_blocks > 0 && ` · ${Math.round((p.recorded / p.speech_blocks) * 100)}% recorded`}
                {' · '}{fmtAgo(p.last_activity)}
              </span>
            </span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

export function ProjectsPage() {
  const { fail } = useApp()
  const { canEdit } = useAuth()
  const nav = useNavigate()
  const [items, setItems] = useState<Project[] | null>(null)
  const [q, setQ] = useState('')
  const [creating, setCreating] = useState(false)
  useEffect(() => { api.projects().then(setItems).catch(fail) }, [fail])
  const filtered = items?.filter((p) => `${p.name} ${p.customer_name} ${p.description}`.toLowerCase().includes(q.toLowerCase()))
  const groups = new Map<string, Project[]>()
  filtered?.forEach((p) => {
    const k = p.customer_name || 'No customer'
    groups.set(k, [...(groups.get(k) ?? []), p])
  })
  return (
    <div className="page">
      <header className="page-head">
        <h1>Projects</h1>
        <div className="spacer" />
        <input className="input search" placeholder="Search projects or customers" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search" />
        {canEdit && <Link className="btn" to="/import"><Icon name="upload" /> Import</Link>}
        {canEdit && <button className="btn btn-primary" onClick={() => setCreating(true)}><Icon name="plus" /> New project</button>}
      </header>
      {!filtered ? <Spinner /> : filtered.length ? (
        [...groups.entries()].map(([customer, ps]) => (
          <section key={customer} className="project-group">
            <h2 className="section-title">
              {ps[0].customer_id ? <Link to={`/customers/${ps[0].customer_id}`}>{customer}</Link> : customer}
            </h2>
            <ProjectCards projects={ps} />
          </section>
        ))
      ) : (
        <Empty title={q ? 'No matches' : 'No projects yet'}>
          {!q && <p>Projects group a customer's greetings, such as "Main line" or "Holiday season 2027". Clone a project to start another customer from it.</p>}
          {!q && canEdit && <button className="btn btn-primary" onClick={() => setCreating(true)}><Icon name="plus" /> New project</button>}
        </Empty>
      )}
      {creating && <ProjectModal onClose={() => setCreating(false)} onSaved={(p) => nav(`/projects/${p.id}`)} />}
    </div>
  )
}

export function ProjectPage() {
  const { id = '' } = useParams()
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const nav = useNavigate()
  const [p, setP] = useState<Project | null>(null)
  const [greetings, setGreetings] = useState<GreetingListItem[] | null>(null)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [modal, setModal] = useState<'edit' | 'clone' | 'greeting' | 'share' | null>(null)
  const [shareKey, setShareKey] = useState(0)
  const reload = useCallback(() => {
    api.project(id).then(setP).catch(fail)
    api.greetings(undefined, id).then(setGreetings).catch(fail)
  }, [id, fail])
  useEffect(() => { setSelected(new Set()); reload() }, [reload])
  const busy = greetings?.some((g) => g.generating > 0)
  useEffect(() => {
    if (!busy) return
    const t = setInterval(() => api.greetings(undefined, id).then(setGreetings).catch(() => {}), 2000)
    return () => clearInterval(t)
  }, [busy, id])
  if (!p) return <div className="page-loading"><Spinner /></div>
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <div className="crumbs">
            {p.customer_id ? <Link to={`/customers/${p.customer_id}`}>{p.customer_name}</Link> : <Link to="/projects">Projects</Link>}
            <span aria-hidden="true">/</span>
          </div>
          <h1>{p.name}</h1>
          <p className="muted">
            {p.greeting_count} greeting{p.greeting_count === 1 ? '' : 's'}
            {p.speech_blocks > 0 && ` · ${p.recorded}/${p.speech_blocks} blocks recorded`}
            {p.description && ` · ${p.description}`}
          </p>
        </div>
        <div className="spacer" />
        <PronunciationsButton className="btn" scope={{ project_id: p.id }} what={p.name} />
        {canEdit && <>
          <button className="btn" onClick={() => setModal('greeting')}><Icon name="plus" /> New greeting</button>
          <Link className="btn" to={`/import?customer=${p.customer_id ?? ''}&project=${p.id}`}><Icon name="upload" /> Import</Link>
          <button className="btn" onClick={() => setModal('share')} disabled={!p.greeting_count}><Icon name="upload" /> Share</button>
          <button className="btn btn-primary" onClick={() => setModal('clone')} disabled={!p.greeting_count}><Icon name="copy" /> Clone project</button>
          <Menu label="More actions">
            {(close) => (
              <>
                <button role="menuitem" className="menu-item" onClick={() => { close(); setModal('edit') }}><Icon name="edit" /> Rename or move…</button>
                <button role="menuitem" className="menu-item" onClick={async () => {
                  close()
                  if (!window.confirm(`Delete the project "${p.name}"? Its greetings are kept and show as not in a project.`)) return
                  try { await api.deleteProject(p.id, false); toast('Project deleted'); nav(p.customer_id ? `/customers/${p.customer_id}` : '/projects') } catch (e) { fail(e) }
                }}><Icon name="folder" /> Delete project, keep greetings</button>
                <button role="menuitem" className="menu-item danger" onClick={async () => {
                  close()
                  if (!window.confirm(`Delete "${p.name}" and its ${p.greeting_count} greeting${p.greeting_count === 1 ? '' : 's'} with all recordings? This can't be undone.`)) return
                  try { await api.deleteProject(p.id, true); toast('Project and greetings deleted'); nav(p.customer_id ? `/customers/${p.customer_id}` : '/projects') } catch (e) { fail(e) }
                }}><Icon name="trash" /> Delete project and greetings</button>
              </>
            )}
          </Menu>
        </>}
      </header>
      {canEdit && greetings && <SelectionBar items={greetings} selected={selected} onClear={() => setSelected(new Set())} onChanged={reload} />}
      {!greetings ? <Spinner /> : greetings.length ? (
        <GreetingTable items={greetings} selected={canEdit ? selected : undefined} onSelect={setSelected} />
      ) : (
        <Empty title="No greetings in this project">
          <p>Create one, import from ElevenLabs Studio or Murf, or move greetings here from another list.</p>
          {canEdit && <div className="row-actions center">
            <button className="btn" onClick={() => setModal('greeting')}><Icon name="plus" /> New greeting</button>
            <Link className="btn btn-primary" to={`/import?customer=${p.customer_id ?? ''}&project=${p.id}`}><Icon name="upload" /> Import</Link>
          </div>}
        </Empty>
      )}
      {greetings && greetings.length > 0 && <>
        <h2 className="section-title">Change requests</h2>
        <RequestsPanel filter={{ project_id: p.id }} customerId={p.customer_id} />
        <h2 className="section-title">Share links</h2>
        <ShareLinks key={shareKey} filter={{ project_id: p.id }} empty="Not shared yet. Share the project to let the customer listen and ask for changes." />
      </>}
      {modal === 'share' && <ShareModal scope="project" customerId={p.customer_id} projectId={p.id} what={p.name}
        onClose={() => setModal(null)} onCreated={() => setShareKey((k) => k + 1)} />}
      {modal === 'edit' && <ProjectModal project={p} onClose={() => setModal(null)} onSaved={() => { setModal(null); reload() }} />}
      {modal === 'clone' && <CloneProjectModal project={p} onClose={() => setModal(null)} />}
      {modal === 'greeting' && <NewGreetingModal customerId={p.customer_id ?? undefined} projectId={p.id} onClose={() => setModal(null)} />}
    </div>
  )
}
