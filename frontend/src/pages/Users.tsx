import { useEffect, useState } from 'react'
import { api, fmtAgo, type Role, type User } from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { Empty, Icon, Modal, Spinner, confirmDelete } from '../components/ui'

const roleHelp: Record<Role, string> = {
  admin: 'Everything, plus users and providers',
  editor: 'Write scripts, generate audio, manage customers',
  viewer: 'Listen and export only',
}

export function UsersPage() {
  const { fail, toast } = useApp()
  const { user: me } = useAuth()
  const [users, setUsers] = useState<User[] | null>(null)
  const [editing, setEditing] = useState<User | 'new' | null>(null)
  const load = () => api.users().then(setUsers).catch(fail)
  useEffect(() => { load() }, []) // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1>Users</h1>
          <p className="muted">Everyone here sees every customer. Roles control what they can change.</p>
        </div>
        <div className="spacer" />
        <button className="btn btn-primary" onClick={() => setEditing('new')}><Icon name="plus" /> Add user</button>
      </header>
      {!users ? <Spinner /> : users.length === 0 ? <Empty title="No users" /> : (
        <table className="table">
          <thead><tr><th>Name</th><th>Email</th><th>Role</th><th>Last sign-in</th><th /></tr></thead>
          <tbody>
            {users.map((u) => (
              <tr key={u.id} className={u.disabled ? 'is-disabled-row' : ''}>
                <td><strong>{u.name}</strong>{u.id === me.id && <span className="muted"> (you)</span>}</td>
                <td className="muted">{u.email}</td>
                <td>{u.disabled ? <span className="chip chip-failed">Disabled</span> : <span className={`chip role-${u.role}`}>{u.role}</span>}</td>
                <td className="muted">{u.last_login_at ? fmtAgo(u.last_login_at) : 'Never'}</td>
                <td className="cell-actions">
                  <button className="btn btn-sm btn-ghost" onClick={() => setEditing(u)}><Icon name="edit" /> Edit</button>
                  {u.id !== me.id && (
                    <button className="btn-icon" aria-label={`Delete ${u.name}`} title="Delete" onClick={async () => {
                      if (!confirmDelete(`${u.name}'s account`)) return
                      try { await api.deleteUser(u.id); toast('User deleted'); load() } catch (e) { fail(e) }
                    }}><Icon name="trash" /></button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {editing && <UserModal user={editing === 'new' ? null : editing} self={editing !== 'new' && editing.id === me.id}
        onClose={() => setEditing(null)} onSaved={() => { setEditing(null); load() }} />}
    </div>
  )
}

function UserModal({ user, self, onClose, onSaved }: { user: User | null; self: boolean; onClose: () => void; onSaved: () => void }) {
  const { fail, toast } = useApp()
  const [name, setName] = useState(user?.name ?? '')
  const [email, setEmail] = useState(user?.email ?? '')
  const [role, setRole] = useState<Role>(user?.role ?? 'editor')
  const [password, setPassword] = useState('')
  const [disabled, setDisabled] = useState(user?.disabled ?? false)
  const [busy, setBusy] = useState(false)

  const save = async () => {
    setBusy(true)
    try {
      if (user) {
        await api.updateUser(user.id, { name, email, role, disabled, ...(password ? { password } : {}) })
        toast(password ? 'Saved. Their other sessions were signed out.' : 'Saved')
      } else {
        await api.createUser({ name, email, role, password })
        toast(`Added ${name || email}. Share the password with them; they can change it under Account.`)
      }
      onSaved()
    } catch (e) { fail(e) } finally { setBusy(false) }
  }

  return (
    <Modal title={user ? `Edit ${user.name}` : 'Add user'} onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button className="btn btn-primary" onClick={save} disabled={busy || !email || (!user && password.length < 8)}>{busy && <Spinner small />} Save</button></>}>
      <div className="form">
        <div className="field-row">
          <label className="field"><span>Name</span><input className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} /></label>
          <label className="field"><span>Email</span><input className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} /></label>
        </div>
        <fieldset className="field">
          <legend>Role</legend>
          <div className="role-options">
            {(Object.keys(roleHelp) as Role[]).map((r) => (
              <label key={r} className={role === r ? 'type-card is-on' : 'type-card'}>
                <input type="radio" name="role" checked={role === r} onChange={() => setRole(r)} disabled={self && r !== 'admin'} />
                <strong>{r[0].toUpperCase() + r.slice(1)}</strong>
                <span>{roleHelp[r]}</span>
              </label>
            ))}
          </div>
          {self && <small>You can't remove your own admin role.</small>}
        </fieldset>
        <label className="field"><span>{user ? 'New password' : 'Password'}</span>
          <input className="input" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)}
            placeholder={user ? 'Leave blank to keep their password' : 'At least 8 characters'} />
        </label>
        {user && !self && (
          <label className="check"><input type="checkbox" checked={disabled} onChange={(e) => setDisabled(e.target.checked)} /> Disable this account (signs them out)</label>
        )}
      </div>
    </Modal>
  )
}

export function AccountModal({ onClose }: { onClose: () => void }) {
  const { user, setUser } = useAuth()
  const { fail, toast } = useApp()
  const [name, setName] = useState(user.name)
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async () => {
    setBusy(true)
    try {
      const { user: u } = await api.updateMe({ name, ...(password ? { password, current_password: current } : {}) })
      setUser(u)
      toast(password ? 'Password changed. Other sessions were signed out.' : 'Saved')
      onClose()
    } catch (e) { fail(e) } finally { setBusy(false) }
  }
  return (
    <Modal title="Your account" onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button><button className="btn btn-primary" onClick={save} disabled={busy}>Save</button></>}>
      <div className="form">
        <p className="muted">{user.email} · {user.role}</p>
        <label className="field"><span>Name</span><input className="input" value={name} onChange={(e) => setName(e.target.value)} /></label>
        <label className="field"><span>Current password</span>
          <input className="input" type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} placeholder="Needed only to change your password" />
        </label>
        <label className="field"><span>New password</span>
          <input className="input" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="Leave blank to keep it" />
        </label>
      </div>
    </Modal>
  )
}
