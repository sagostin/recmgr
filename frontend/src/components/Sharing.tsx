// Staff side of sharing: making share links and working through change requests.
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import {
  api, fmtAgo, requestStatusLabel, shareActive, shareUrl,
  type ChangeRequest, type RequestStatus, type ShareInput, type ShareLink, type ShareScope,
} from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { Empty, Icon, Menu, Modal, Spinner } from './ui'

// ---- Request counts for the sidebar ----------------------------------------------------

const changedEvent = 'recmgr:requests-changed'
export const requestsChanged = () => window.dispatchEvent(new Event(changedEvent))

export function useRequestCounts() {
  const [counts, setCounts] = useState({ open: 0, in_progress: 0 })
  useEffect(() => {
    const load = () => api.requestCounts().then(setCounts).catch(() => {})
    load()
    const t = setInterval(load, 60_000)
    window.addEventListener(changedEvent, load)
    return () => { clearInterval(t); window.removeEventListener(changedEvent, load) }
  }, [])
  return counts
}

// ---- Share links --------------------------------------------------------------------

const expiryChoices = [[7, '7 days'], [14, '14 days'], [30, '30 days'], [90, '90 days'], [0, 'Never']] as const

export async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    window.prompt('Copy this link', text)
    return false
  }
}

function describeShare(l: Pick<ShareLink, 'scope' | 'greeting_ids' | 'project_name' | 'customer_name'>) {
  switch (l.scope) {
    case 'project': return `Project: ${l.project_name || 'deleted project'}`
    case 'customer': return `All greetings for ${l.customer_name || 'this customer'}`
    default: return `${l.greeting_ids.length} greeting${l.greeting_ids.length === 1 ? '' : 's'}`
  }
}

// ShareModal makes a link for a project, some greetings, or all of a customer's greetings.
export function ShareModal({ scope, customerId, projectId, greetingIds, what, onClose, onCreated }: {
  scope: ShareScope
  customerId?: string | null
  projectId?: string
  greetingIds?: string[]
  what: string // "Main line", "3 greetings"
  onClose: () => void
  onCreated?: (l: ShareLink) => void
}) {
  const { fail, toast } = useApp()
  const [title, setTitle] = useState('')
  const [message, setMessage] = useState('')
  const [days, setDays] = useState(30)
  const [allowRequests, setAllowRequests] = useState(true)
  const [restrict, setRestrict] = useState(false)
  const [emails, setEmails] = useState('')
  const [busy, setBusy] = useState(false)
  const [link, setLink] = useState<ShareLink | null>(null)

  const create = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      const input: ShareInput = {
        scope, customer_id: customerId ?? undefined, project_id: projectId, greeting_ids: greetingIds,
        title, message, expires_in_days: days, allow_requests: allowRequests,
        allowed_emails: restrict ? [emails] : [],
      }
      const l = await api.createShare(input)
      setLink(l)
      onCreated?.(l)
      if (await copyText(shareUrl(l.token))) toast('Link created and copied')
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }

  if (link) {
    const url = shareUrl(link.token)
    return (
      <Modal title="Link ready" onClose={onClose} footer={<button className="btn btn-primary" onClick={onClose}>Done</button>}>
        <p>Send this link to your customer. {link.expires_at ? `It stops working on ${new Date(link.expires_at).toLocaleDateString()}.` : 'It works until you turn it off.'}</p>
        <div className="share-url">
          <input className="input" readOnly value={url} onFocus={(e) => e.target.select()} aria-label="Share link" />
          <button className="btn" onClick={async () => { if (await copyText(url)) toast('Copied') }}><Icon name="copy" /> Copy</button>
          <a className="btn" href={url} target="_blank" rel="noreferrer">Open</a>
        </div>
        <p className="muted small">They'll see {describeShare(link).toLowerCase()} as {link.scope === 'greetings' ? 'they are' : 'it is'} whenever they open the link, including later edits. {link.allow_requests ? 'They can ask for changes but not edit anything.' : 'They can listen and read only.'}</p>
      </Modal>
    )
  }

  return (
    <Modal title={`Share ${what}`} onClose={onClose} footer={<>
      <button className="btn btn-ghost" onClick={onClose}>Cancel</button>
      <button className="btn btn-primary" form="share-form" disabled={busy}>{busy && <Spinner small />} Create link</button>
    </>}>
      <form id="share-form" className="form" onSubmit={create}>
        <p className="muted">Anyone with the link can read the scripts and listen to the recordings, without an account. Nothing can be edited from it.</p>
        <label className="field"><span>Title they'll see</span>
          <input className="input" value={title} onChange={(e) => setTitle(e.target.value)} placeholder={what} />
        </label>
        <label className="field"><span>Message (optional)</span>
          <textarea className="input" rows={2} value={message} onChange={(e) => setMessage(e.target.value)} placeholder="Here are your new greetings. Let us know if anything needs changing." />
        </label>
        <div className="field-row">
          <label className="field"><span>Link expires after</span>
            <select className="input" value={days} onChange={(e) => setDays(Number(e.target.value))}>
              {expiryChoices.map(([d, l]) => <option key={d} value={d}>{l}</option>)}
            </select>
          </label>
        </div>
        <label className="check"><input type="checkbox" checked={allowRequests} onChange={(e) => setAllowRequests(e.target.checked)} /> Let them request changes</label>
        <label className="check"><input type="checkbox" checked={restrict} onChange={(e) => setRestrict(e.target.checked)} /> Only people with these emails</label>
        {restrict && (
          <label className="field"><span>Emails</span>
            <textarea className="input" rows={2} required value={emails} onChange={(e) => setEmails(e.target.value)} placeholder="jane@acme.com, @acme.com" />
            <small>Separate with commas. Write @acme.com to allow anyone at that domain. Visitors type their email once; it isn't verified, so treat this as a light check.</small>
          </label>
        )}
      </form>
    </Modal>
  )
}

// ShareLinks lists links made for a customer, project or greeting, with copy, extend and turn off.
export function ShareLinks({ filter, empty }: { filter: { customer_id?: string; project_id?: string; greeting_id?: string }; empty?: string }) {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const [links, setLinks] = useState<ShareLink[] | null>(null)
  const key = JSON.stringify(filter)
  const load = useCallback(() => { api.shares(JSON.parse(key)).then(setLinks).catch(fail) }, [key, fail])
  useEffect(() => { load() }, [load])
  const update = async (l: ShareLink, input: ShareInput, msg: string) => {
    try { await api.updateShare(l.id, input); toast(msg); load() } catch (e) { fail(e) }
  }
  if (!links) return <Spinner />
  if (!links.length) return empty ? <p className="muted small">{empty}</p> : null
  return (
    <ul className="share-list">
      {links.map((l) => {
        const active = shareActive(l)
        return (
          <li key={l.id} className={active ? 'share-item' : 'share-item is-off'}>
            <span className="share-item-main">
              <strong className="truncate">{l.title}</strong>
              <span className="muted small">
                {describeShare(l)}
                {' · '}{!active ? (l.revoked_at ? 'turned off' : 'expired') : l.expires_at ? `until ${new Date(l.expires_at).toLocaleDateString()}` : 'no expiry'}
                {' · '}{l.views ? `opened ${l.views}×, last ${fmtAgo(l.last_viewed_at!)}` : 'not opened yet'}
                {l.allowed_emails.length > 0 && ` · ${l.allowed_emails.length} email${l.allowed_emails.length === 1 ? '' : 's'}`}
              </span>
            </span>
            {active && <button className="btn btn-sm" onClick={async () => { if (await copyText(shareUrl(l.token))) toast('Copied') }}><Icon name="copy" /> Copy link</button>}
            {canEdit && (
              <Menu label="Link actions">
                {(close) => (
                  <>
                    <div className="menu-note">Made by {l.created_by_name || 'someone'} {fmtAgo(l.created_at)}</div>
                    {active && <a role="menuitem" className="menu-item" href={shareUrl(l.token)} target="_blank" rel="noreferrer" onClick={close}><Icon name="play" /> Open as customer</a>}
                    <button role="menuitem" className="menu-item" onClick={() => { close(); update(l, { expires_in_days: 30, revoked: false }, 'Link open for 30 more days') }}><Icon name="history" /> {active ? 'Extend' : 'Reopen'} for 30 days</button>
                    <button role="menuitem" className="menu-item" onClick={() => { close(); update(l, { allow_requests: !l.allow_requests }, l.allow_requests ? 'Requests turned off' : 'Requests turned on') }}><Icon name="speech" /> {l.allow_requests ? 'Turn off requests' : 'Allow requests'}</button>
                    {active && <button role="menuitem" className="menu-item" onClick={() => { close(); update(l, { revoked: true }, 'Link turned off') }}><Icon name="x" /> Turn off link</button>}
                    <button role="menuitem" className="menu-item danger" onClick={async () => {
                      close()
                      if (!window.confirm(`Delete the link "${l.title}"? Requests sent from it are kept.`)) return
                      try { await api.deleteShare(l.id); load() } catch (e) { fail(e) }
                    }}><Icon name="trash" /> Delete link</button>
                  </>
                )}
              </Menu>
            )}
          </li>
        )
      })}
    </ul>
  )
}

// ---- Change requests ------------------------------------------------------------------

export function StatusChip({ status }: { status: RequestStatus }) {
  return <span className={`chip chip-req-${status}`}>{requestStatusLabel[status]}</span>
}

export function RequestRows({ items, activeId, search = '' }: { items: ChangeRequest[]; activeId?: string; search?: string }) {
  return (
    <ul className="request-list">
      {items.map((r) => (
        <li key={r.id}>
          <Link to={`/requests/${r.id}${search}`} className={r.id === activeId ? 'request-row is-active' : 'request-row'}>
            <span className="request-row-top">
              <strong>#{r.number}</strong>
              <span className="truncate">{r.greeting_name || 'General'}</span>
              <span className="spacer" />
              <StatusChip status={r.status} />
            </span>
            <span className="request-row-msg truncate">{r.message || Object.entries(r.variables).map(([k, v]) => `${k}: ${v}`).join(', ')}</span>
            <span className="muted small truncate">
              {r.customer_name || 'No customer'} · {r.requester_name || r.created_by_name || 'Unknown'} · {fmtAgo(r.created_at)}
              {r.comment_count > 0 && ` · ${r.comment_count} repl${r.comment_count === 1 ? 'y' : 'ies'}`}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

// RequestsPanel shows the open requests for a customer, project or greeting.
export function RequestsPanel({ filter, customerId, greetingId }: {
  filter: { customer_id?: string; project_id?: string; greeting_id?: string }
  customerId?: string | null
  greetingId?: string
}) {
  const { fail } = useApp()
  const { canEdit } = useAuth()
  const [items, setItems] = useState<ChangeRequest[] | null>(null)
  const [all, setAll] = useState(false)
  const [logging, setLogging] = useState(false)
  const key = JSON.stringify(filter)
  const load = useCallback(() => {
    api.requests({ ...JSON.parse(key), status: all ? '' : 'active' }).then(setItems).catch(fail)
  }, [key, all, fail])
  useEffect(() => { load() }, [load])
  return (
    <div className="requests-panel">
      <div className="requests-panel-head">
        <div className="segmented">
          <button className={!all ? 'is-on' : ''} onClick={() => setAll(false)}>Open</button>
          <button className={all ? 'is-on' : ''} onClick={() => setAll(true)}>All</button>
        </div>
        <div className="spacer" />
        {canEdit && customerId && <button className="btn btn-sm" onClick={() => setLogging(true)}><Icon name="plus" /> Log a request</button>}
      </div>
      {!items ? <Spinner /> : items.length ? <RequestRows items={items} /> : <p className="muted small">{all ? 'No requests yet.' : 'No open requests.'}</p>}
      {logging && customerId && <LogRequestModal customerId={customerId} greetingId={greetingId}
        onClose={() => setLogging(false)} onSaved={() => { setLogging(false); load(); requestsChanged() }} />}
    </div>
  )
}

// LogRequestModal records a change a customer asked for by phone or email.
export function LogRequestModal({ customerId, greetingId, onClose, onSaved }: {
  customerId: string
  greetingId?: string
  onClose: () => void
  onSaved: (r: ChangeRequest) => void
}) {
  const { fail } = useApp()
  const [greetings, setGreetings] = useState<{ id: string; name: string }[]>([])
  const [gid, setGid] = useState(greetingId ?? '')
  const [name, setName] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { api.greetings(customerId).then(setGreetings).catch(fail) }, [customerId, fail])
  const save = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      onSaved(await api.createRequest({ customer_id: customerId, greeting_id: gid || undefined, name, message }))
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title="Log a request" onClose={onClose} footer={<>
      <button className="btn btn-ghost" onClick={onClose}>Cancel</button>
      <button className="btn btn-primary" form="log-request" disabled={busy || !message.trim()}>{busy && <Spinner small />} Save request</button>
    </>}>
      <form id="log-request" className="form" onSubmit={save}>
        <p className="muted">For changes the customer asked for by phone or email, so they're tracked with the rest.</p>
        <label className="field"><span>Greeting</span>
          <select className="input" value={gid} onChange={(e) => setGid(e.target.value)}>
            <option value="">General, not one greeting</option>
            {greetings.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </select>
        </label>
        <label className="field"><span>Who asked</span>
          <input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="Jane at Acme" />
        </label>
        <label className="field"><span>What they asked for</span>
          <textarea className="input" rows={4} autoFocus value={message} onChange={(e) => setMessage(e.target.value)} />
        </label>
      </form>
    </Modal>
  )
}

export function RequestsEmpty() {
  return (
    <Empty title="No requests">
      <p>Share a project or greetings with a customer and they can ask for changes from the link. Their requests show up here.</p>
    </Empty>
  )
}
