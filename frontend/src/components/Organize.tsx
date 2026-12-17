import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, type Customer, type ImportTarget, type Project } from '../api'
import { useApp } from '../context'
import { Icon, Modal } from './ui'

const NEW = '__new__'

// TargetPicker chooses a customer and one of its projects, or names a new customer and/or project.
export function TargetPicker({ value, onChange, allowNoCustomer = true, hideCustomer, newProjectHint }: {
  value: ImportTarget
  onChange: (t: ImportTarget) => void
  allowNoCustomer?: boolean
  hideCustomer?: boolean
  newProjectHint?: string
}) {
  const { fail } = useApp()
  const [customers, setCustomers] = useState<Customer[]>([])
  const [projects, setProjects] = useState<Project[] | null>(null)
  useEffect(() => { api.customers().then(setCustomers).catch(fail) }, [fail])
  const newCustomer = !hideCustomer && value.new_customer_name !== undefined
  useEffect(() => {
    // A customer that doesn't exist yet has no projects to choose from.
    if (newCustomer) { setProjects([]); return }
    setProjects(null)
    api.projects(value.customer_id || 'none').then(setProjects).catch(fail)
  }, [value.customer_id, newCustomer, fail])
  const creating = value.project_id === '' && value.new_project_name !== ''
  return (
    <div className="field-row">
      {!hideCustomer && <label className="field"><span>Customer</span>
        <select className="input" value={newCustomer ? NEW : value.customer_id}
          onChange={(e) => e.target.value === NEW
            // A new customer starts with a new project, so the import lands somewhere of theirs.
            ? onChange({ customer_id: '', new_customer_name: '', project_id: '', new_project_name: value.new_project_name || newProjectHint || 'New project' })
            : onChange({ customer_id: e.target.value, project_id: '', new_project_name: '' })}>
          {allowNoCustomer && <option value="">No customer</option>}
          {!allowNoCustomer && !value.customer_id && !newCustomer && <option value="">Choose a customer…</option>}
          {customers.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          <option value={NEW}>New customer…</option>
        </select>
      </label>}
      {newCustomer && (
        <label className="field"><span>New customer name</span>
          <input className="input" autoFocus value={value.new_customer_name} placeholder="Acme Dental"
            onChange={(e) => onChange({ ...value, new_customer_name: e.target.value })} />
        </label>
      )}
      <label className="field"><span>Project</span>
        <select className="input" value={creating ? NEW : value.project_id} disabled={!projects}
          onChange={(e) => e.target.value === NEW
            ? onChange({ ...value, project_id: '', new_project_name: newProjectHint || 'New project' })
            : onChange({ ...value, project_id: e.target.value, new_project_name: '' })}>
          <option value="">No project</option>
          {projects?.map((p) => <option key={p.id} value={p.id}>{p.name} ({p.greeting_count})</option>)}
          <option value={NEW}>New project…</option>
        </select>
      </label>
      {creating && (
        <label className="field"><span>New project name</span>
          <input className="input" autoFocus={!newCustomer} value={value.new_project_name} onChange={(e) => onChange({ ...value, new_project_name: e.target.value })} />
        </label>
      )}
    </div>
  )
}

// resolveProject creates the named new project if the picker asked for one.
export async function resolveProject(t: ImportTarget): Promise<string> {
  if (t.project_id || !t.new_project_name.trim()) return t.project_id
  const p = await api.createProject({ customer_id: t.customer_id, name: t.new_project_name.trim() })
  return p.id
}

// needsCustomerName is true while the picker is set to a new customer with no name yet.
export const needsCustomerName = (t: ImportTarget) => t.new_customer_name !== undefined && !t.new_customer_name.trim()

// resolveCustomer creates the named new customer if the picker asked for one, and returns
// the target pointing at it. Hand the result back to the picker's state, so a retry after a
// later failure reuses the customer instead of creating it twice.
export async function resolveCustomer(t: ImportTarget): Promise<ImportTarget> {
  if (t.new_customer_name === undefined) return t
  const name = t.new_customer_name.trim()
  if (!name) throw new Error('Name the new customer first')
  const c = await api.saveCustomer({ name })
  return { customer_id: c.id, project_id: t.project_id, new_project_name: t.new_project_name }
}

// CopyModal copies or moves greetings to another customer and/or project.
export function CopyModal({ ids, label, from, move: startMove = false, onClose, onDone }: {
  ids: string[]
  label: string // "Main greeting" or "3 greetings"
  from: { customer_id: string | null; project_id?: string | null }
  move?: boolean
  onClose: () => void
  onDone: (ids: string[], target: ImportTarget) => void
}) {
  const { fail, toast } = useApp()
  const [move, setMove] = useState(startMove)
  const [target, setTarget] = useState<ImportTarget>({ customer_id: from.customer_id ?? '', project_id: from.project_id ?? '', new_project_name: '' })
  const [recordings, setRecordings] = useState(true)
  const [fill, setFill] = useState(true)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const otherCustomer = target.new_customer_name !== undefined || target.customer_id !== (from.customer_id ?? '')
  const samePlace = !otherCustomer && target.project_id === (from.project_id ?? '') && !target.new_project_name
  const go = async () => {
    setBusy(true)
    try {
      const t = await resolveCustomer(target)
      setTarget(t)
      const project_id = await resolveProject(t)
      const res = await api.copyGreetings(ids, {
        customer_id: t.customer_id, project_id, move, recordings: !move && recordings,
        fill_variables: otherCustomer && fill, name: ids.length === 1 && !move ? name.trim() : undefined,
      })
      toast(`${move ? 'Moved' : 'Copied'} ${label}`)
      onDone(res.ids, { ...t, project_id })
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={`${move ? 'Move' : 'Copy'} ${label}`} onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" disabled={busy || (move && samePlace) || needsCustomerName(target)} onClick={go}>{move ? 'Move' : 'Copy'}</button></>}>
      <div className="form">
        <div className="segmented" role="radiogroup" aria-label="Copy or move">
          <button role="radio" aria-checked={!move} className={!move ? 'is-on' : ''} onClick={() => setMove(false)}>Make a copy</button>
          <button role="radio" aria-checked={move} className={move ? 'is-on' : ''} onClick={() => setMove(true)}>Move</button>
        </div>
        <TargetPicker value={target} onChange={setTarget} />
        {!move && ids.length === 1 && (
          <label className="field"><span>Name of the copy</span>
            <input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder={samePlace ? `${label} (copy)` : label} />
          </label>
        )}
        {!move && (
          <label className="check"><input type="checkbox" checked={recordings} onChange={(e) => setRecordings(e.target.checked)} />
            Copy the recordings too, so the copy is ready to export</label>
        )}
        {otherCustomer && (target.customer_id || target.new_customer_name !== undefined) && (
          <label className="check"><input type="checkbox" checked={fill} onChange={(e) => setFill(e.target.checked)} />
            Fill {'{{company}}'}, {'{{phone}}'} and other details from the new customer</label>
        )}
        {otherCustomer && (target.customer_id || target.new_customer_name !== undefined) && fill && (move || recordings) && (
          <p className="muted small">Blocks that say a different company name or number will be marked out of date, ready to regenerate.</p>
        )}
        {move && samePlace && <p className="muted small">Choose another customer or project to move to.</p>}
      </div>
    </Modal>
  )
}

export function CloneProjectModal({ project, onClose }: { project: Project; onClose: () => void }) {
  const { fail, toast } = useApp()
  const nav = useNavigate()
  const [customer, setCustomer] = useState(project.customer_id ?? '')
  const [customers, setCustomers] = useState<Customer[]>([])
  const [name, setName] = useState('')
  const [recordings, setRecordings] = useState(true)
  const [fill, setFill] = useState(true)
  const [busy, setBusy] = useState(false)
  useEffect(() => { api.customers().then(setCustomers).catch(fail) }, [fail])
  const other = customer !== (project.customer_id ?? '')
  return (
    <Modal title={`Clone ${project.name}`} onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" disabled={busy} onClick={async () => {
          setBusy(true)
          try {
            const p = await api.cloneProject(project.id, { customer_id: customer, name: name.trim() || undefined, recordings, fill_variables: other && fill })
            toast(`Cloned ${project.greeting_count} greeting${project.greeting_count === 1 ? '' : 's'}`)
            nav(`/projects/${p.id}`)
          } catch (e) { fail(e) } finally { setBusy(false) }
        }}><Icon name="copy" /> Clone project</button></>}>
      <div className="form">
        <p className="muted">Copies the project and its {project.greeting_count} greeting{project.greeting_count === 1 ? '' : 's'}. Handy for starting a new customer from a set that works.</p>
        <div className="field-row">
          <label className="field"><span>For customer</span>
            <select className="input" value={customer} onChange={(e) => setCustomer(e.target.value)}>
              <option value="">No customer</option>
              {customers.map((c) => <option key={c.id} value={c.id}>{c.name}{c.id === project.customer_id ? ' (same)' : ''}</option>)}
            </select>
          </label>
          <label className="field"><span>Project name</span>
            <input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder={other ? project.name : `${project.name} (copy)`} />
          </label>
        </div>
        <label className="check"><input type="checkbox" checked={recordings} onChange={(e) => setRecordings(e.target.checked)} />
          Copy the recordings too</label>
        {other && customer && (
          <label className="check"><input type="checkbox" checked={fill} onChange={(e) => setFill(e.target.checked)} />
            Fill {'{{company}}'}, {'{{phone}}'} and other details from the new customer</label>
        )}
      </div>
    </Modal>
  )
}

// ProjectModal creates or edits a project.
export function ProjectModal({ project, customerId, onClose, onSaved }: {
  project?: Project
  customerId?: string
  onClose: () => void
  onSaved: (p: Project) => void
}) {
  const { fail } = useApp()
  const [customers, setCustomers] = useState<Customer[]>([])
  const [customer, setCustomer] = useState(project?.customer_id ?? customerId ?? '')
  const [name, setName] = useState(project?.name ?? '')
  const [description, setDescription] = useState(project?.description ?? '')
  useEffect(() => { api.customers().then(setCustomers).catch(fail) }, [fail])
  const moving = project && customer !== (project.customer_id ?? '') && project.greeting_count > 0
  const save = async () => {
    try {
      const input = { customer_id: customer, name: name.trim(), description }
      onSaved(project ? await api.updateProject(project.id, input) : await api.createProject(input))
    } catch (e) { fail(e) }
  }
  return (
    <Modal title={project ? 'Project details' : 'New project'} onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" disabled={!name.trim()} onClick={save}>{project ? 'Save' : 'Create project'}</button></>}>
      <div className="form">
        <label className="field"><span>Name</span>
          <input className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="Main line 2027" onKeyDown={(e) => e.key === 'Enter' && name.trim() && save()} />
        </label>
        <label className="field"><span>Customer</span>
          <select className="input" value={customer} onChange={(e) => setCustomer(e.target.value)}>
            <option value="">No customer</option>
            {customers.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
          {moving && <small>Its {project.greeting_count} greeting{project.greeting_count === 1 ? '' : 's'} move with it.</small>}
        </label>
        <label className="field"><span>Notes</span>
          <textarea className="input" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="What this set is for, go-live date…" />
        </label>
      </div>
    </Modal>
  )
}
