import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, fmtAgo, requestStatusLabel, reviewUrl, type ChangeRequest, type RequestStatus, type ReviewSummary, type WorkMode } from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { RequestRows, RequestsEmpty, StatusChip, copyText, requestsChanged } from '../components/Sharing'
import { Icon, Menu, Modal, Spinner } from '../components/ui'

const filters = [['active', 'Open'], ['open', 'New'], ['in_progress', 'In progress'], ['in_review', 'Waiting for approval'], ['done', 'Done'], ['declined', 'Declined'], ['', 'All']] as const

export function RequestsPage() {
  const { id } = useParams()
  const { fail } = useApp()
  const [status, setStatus] = useState<string>('active')
  const [q, setQ] = useState('')
  const [items, setItems] = useState<ChangeRequest[] | null>(null)
  const [params, setParams] = useSearchParams()
  const greeting = params.get('greeting') ?? ''
  const load = useCallback(() => { api.requests({ status, greeting_id: greeting }).then(setItems).catch(fail) }, [status, greeting, fail])
  useEffect(() => { load() }, [load])
  const shown = items?.filter((r) => `#${r.number} ${r.customer_name} ${r.greeting_name} ${r.message} ${r.requester_name}`.toLowerCase().includes(q.toLowerCase()))
  return (
    <div className="page page-wide">
      <header className="page-head">
        <div>
          <h1>Requests</h1>
          <p className="muted">Changes customers asked for from share links, and ones you logged for them.</p>
        </div>
        <div className="spacer" />
        <input className="input search" placeholder="Search requests" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search" />
      </header>
      <div className="tag-filter" role="group" aria-label="Filter by status">
        {filters.map(([k, l]) => <button key={k} className={status === k ? 'tag-chip is-on' : 'tag-chip'} onClick={() => setStatus(k)}>{l}</button>)}
        {greeting && <button className="tag-chip is-on" onClick={() => setParams({})} title="Show every greeting">
          One greeting <Icon name="x" size={12} /></button>}
      </div>
      <div className="requests-layout">
        <section>
          {!shown ? <Spinner /> : shown.length ? <RequestRows items={shown} activeId={id} search={greeting ? `?greeting=${greeting}` : ''} /> : items?.length ? <p className="muted">No matches.</p> : <RequestsEmpty />}
        </section>
        <section>
          {id ? <RequestDetail key={id} id={id} onChanged={load} /> : <div className="card muted request-placeholder">Pick a request to see it here.</div>}
        </section>
      </div>
    </div>
  )
}

const nextSteps: Record<RequestStatus, RequestStatus[]> = {
  open: ['in_progress', 'done', 'declined'],
  in_progress: ['done', 'declined', 'open'],
  in_review: ['done', 'in_progress'],
  done: ['open'],
  declined: ['open'],
}
const stepLabel: Record<RequestStatus, string> = { open: 'Reopen', in_progress: 'Mark in progress', in_review: 'Waiting for approval', done: 'Mark done', declined: 'Decline' }

export function RequestDetail({ id, onChanged }: { id: string; onChanged?: () => void }) {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const nav = useNavigate()
  const [r, setR] = useState<ChangeRequest | null>(null)
  const [reply, setReply] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { api.request(id).then(setR).catch(fail) }, [id, fail])
  if (!r) return <Spinner />

  const changed = (next: ChangeRequest, msg?: string) => {
    setR(next)
    onChanged?.()
    requestsChanged()
    if (msg) toast(msg)
  }
  const setStatus = async (s: RequestStatus) => {
    try { changed(await api.setRequestStatus(r.id, s), requestStatusLabel[s]) } catch (e) { fail(e) }
  }
  const send = async (e: FormEvent, then?: RequestStatus) => {
    e.preventDefault()
    setBusy(true)
    try {
      let next = await api.commentRequest(r.id, reply)
      if (then) next = await api.setRequestStatus(r.id, then)
      setReply('')
      changed(next, then ? `Reply sent and marked ${requestStatusLabel[then].toLowerCase()}` : 'Reply sent')
    } catch (err) {
      fail(err)
    } finally {
      setBusy(false)
    }
  }
  const vars = Object.entries(r.variables ?? {})
  const visibleToCustomer = !!r.share_link_id
  return (
    <article className="card request-detail">
      <header className="request-detail-head">
        <div>
          <h2>#{r.number} · {r.greeting_id ? <Link to={`/greetings/${r.greeting_id}`}>{r.greeting_name}</Link> : (r.greeting_name || 'General request')}</h2>
          <p className="muted small">
            {r.customer_id ? <Link to={`/customers/${r.customer_id}`}>{r.customer_name}</Link> : 'No customer'}
            {' · '}{r.source === 'customer' ? `from ${r.requester_name || 'customer'}${r.requester_email ? ` (${r.requester_email})` : ''} via “${r.share_title || 'share link'}”` : `logged by ${r.created_by_name || 'the team'}${r.requester_name ? ` for ${r.requester_name}` : ''}`}
            {' · '}{fmtAgo(r.created_at)}
          </p>
        </div>
        <div className="spacer" />
        <StatusChip status={r.status} />
        {canEdit && (
          <Menu label="Request actions">
            {(close) => (
              <button role="menuitem" className="menu-item danger" onClick={async () => {
                close()
                if (!window.confirm(`Delete request #${r.number}? This can't be undone.`)) return
                try { await api.deleteRequest(r.id); onChanged?.(); requestsChanged(); nav('/requests') } catch (e) { fail(e) }
              }}><Icon name="trash" /> Delete request</button>
            )}
          </Menu>
        )}
      </header>

      {r.quote && <blockquote className="share-quote">{r.section && <span className="muted small">{r.section}</span>}{r.quote}</blockquote>}
      {r.message && <p className="pre request-message">{r.message}</p>}

      {vars.length > 0 && (
        <div className="request-vars">
          <h3>Suggested details</h3>
          <dl>{vars.map(([k, v]) => <div key={k}><dt><code>{`{{${k}}}`}</code></dt><dd>{v}</dd></div>)}</dl>
          {canEdit && (r.greeting_id || r.target_greeting_id) && (
            <button className="btn btn-sm" onClick={async () => {
              const where = r.work_mode === 'clone_project' ? `the greetings in “${r.target_project_name}” that use them` : `“${r.target_greeting_name || r.greeting_name}”`
              if (!window.confirm(`Copy these values into ${where}? The blocks that use them will need recording again.`)) return
              try { changed(await api.applyRequestVariables(r.id), 'Details updated on the greeting') } catch (e) { fail(e) }
            }}><Icon name="check" /> Apply to greeting</button>
          )}
        </div>
      )}

      {r.greeting_id && r.greeting_version > 0 && <p className="muted small">They were looking at script version {r.greeting_version}.</p>}

      <WorkPanel r={r} onChanged={changed} />

      <h3 className="thread-title">Conversation</h3>
      {(r.comments ?? []).length === 0 && <p className="muted small">No replies yet.</p>}
      <ol className="thread">
        {(r.comments ?? []).map((c) => (
          <li key={c.id} className={`thread-item thread-${c.author}`}>
            <span className="muted small">{c.author_name || (c.author === 'staff' ? 'Team' : 'Customer')} · {fmtAgo(c.created_at)}</span>
            <p className="pre">{c.body}</p>
          </li>
        ))}
      </ol>
      {canEdit && (
        <form className="request-reply" onSubmit={(e) => send(e)}>
          <textarea className="input" rows={3} value={reply} onChange={(e) => setReply(e.target.value)}
            placeholder={visibleToCustomer ? 'Reply to the customer. They see it on their link.' : 'Add a note. This request has no link, so only your team sees it.'} />
          <div className="row-actions">
            {r.resolved_at && <span className="muted small">{requestStatusLabel[r.status]} by {r.resolved_by_name || 'someone'} {fmtAgo(r.resolved_at)}</span>}
            <div className="spacer" />
            {nextSteps[r.status].map((s) => (
              <button key={s} type="button" className="btn btn-sm" onClick={(e) => reply.trim() ? send(e, s) : setStatus(s)}>
                {reply.trim() ? `Reply and ${stepLabel[s].toLowerCase()}` : stepLabel[s]}
              </button>
            ))}
            <button className="btn btn-sm btn-primary" disabled={busy || !reply.trim()}>{busy && <Spinner small />} {visibleToCustomer ? 'Send reply' : 'Add note'}</button>
          </div>
        </form>
      )}
    </article>
  )
}

const workLabel: Record<Exclude<WorkMode, ''>, string> = {
  in_place: 'Editing the greeting itself',
  new_greeting: 'Making a new version of the greeting',
  clone_project: 'Working in a copy of the project',
}

const reviewLabel: Record<ReviewSummary['status'], string> = {
  pending: 'Waiting', approved: 'Approved', changes_requested: 'Changes asked for', withdrawn: 'Replaced',
}

// WorkPanel is where the team makes the change: choose where to work, then send
// the result to the customer to approve.
function WorkPanel({ r, onChanged }: { r: ChangeRequest; onChanged: (next: ChangeRequest, msg?: string) => void }) {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const [modal, setModal] = useState<'start' | 'review' | null>(null)
  const [sent, setSent] = useState<ReviewSummary | null>(null)
  const closed = r.status === 'done' || r.status === 'declined'
  const reload = async (msg?: string) => { try { onChanged(await api.request(r.id), msg) } catch (e) { fail(e) } }
  const reviews = r.reviews ?? []
  if (!r.greeting_id && !r.work_mode) return null
  return (
    <section className="work-panel">
      <h3>Making the change</h3>
      {!r.work_mode ? (
        <>
          <p className="muted small">Choose where to make the change. What the customer has now is kept, so you can send them a before and after to approve.</p>
          {canEdit && !closed && (
            <div className="row-actions">
              <button className="btn btn-sm btn-primary" onClick={() => setModal('start')}><Icon name="edit" /> Start work…</button>
              <Link className="btn btn-sm btn-ghost" to={`/greetings/${r.greeting_id}`}>Just open the greeting</Link>
            </div>
          )}
        </>
      ) : (
        <>
          <p className="small">
            {workLabel[r.work_mode]}:{' '}
            {r.work_mode === 'clone_project' && r.target_project_id
              ? <><Link to={`/projects/${r.target_project_id}`}>{r.target_project_name}</Link>{r.target_greeting_id && <> · <Link to={`/greetings/${r.target_greeting_id}`}>{r.target_greeting_name}</Link></>}</>
              : r.target_greeting_id ? <Link to={`/greetings/${r.target_greeting_id}`}>{r.target_greeting_name}</Link> : <span className="warn">it was deleted</span>}
          </p>
          {canEdit && !closed && (
            <div className="row-actions">
              {r.target_greeting_id && <Link className="btn btn-sm" to={`/greetings/${r.target_greeting_id}`}><Icon name="edit" /> Open to edit</Link>}
              <button className="btn btn-sm btn-primary" onClick={() => setModal('review')}><Icon name="upload" /> {reviews.some((v) => v.status === 'pending') ? 'Send a new review' : 'Send for review'}</button>
            </div>
          )}
        </>
      )}
      {reviews.length > 0 && (
        <ul className="review-list">
          {reviews.map((v) => (
            <li key={v.id} className={`review-row review-row-${v.status}`}>
              <span className={`chip chip-rev-${v.status}`}>{reviewLabel[v.status]}</span>
              <span className="review-row-main small">
                Sent {fmtAgo(v.created_at)} by {v.created_by_name || 'someone'} · {v.items} greeting{v.items === 1 ? '' : 's'}
                {v.views > 0 && ` · opened ${v.views}×`}
                {v.decided_at && ` · ${v.decided_name} answered ${fmtAgo(v.decided_at)}`}
                {v.decision_note && <span className="pre muted"> “{v.decision_note}”</span>}
              </span>
              {v.status === 'pending' && <>
                <button className="btn btn-sm" onClick={async () => { if (await copyText(reviewUrl(v.token))) toast('Copied') }}><Icon name="copy" /> Copy link</button>
                {canEdit && <button className="btn btn-sm btn-ghost" onClick={async () => {
                  if (!window.confirm('Withdraw this review? Its link stops working.')) return
                  try { await api.withdrawReview(v.id); reload('Review withdrawn') } catch (e) { fail(e) }
                }}>Withdraw</button>}
              </>}
              {v.status !== 'pending' && v.status !== 'withdrawn' && <a className="btn btn-sm btn-ghost" href={reviewUrl(v.token)} target="_blank" rel="noreferrer">View</a>}
            </li>
          ))}
        </ul>
      )}
      {modal === 'start' && <StartWorkModal r={r} onClose={() => setModal(null)} onDone={(next) => { setModal(null); onChanged(next, 'Work started') }} />}
      {modal === 'review' && <SendReviewModal r={r} onClose={() => setModal(null)} onSent={(v) => { setModal(null); setSent(v); reload() }} />}
      {sent && (
        <Modal title="Review link ready" onClose={() => setSent(null)} footer={<button className="btn btn-primary" onClick={() => setSent(null)}>Done</button>}>
          <p>Send this link to the customer. They'll see before and after for each changed greeting and can approve or ask for more changes.{r.share_link_id && ' It also shows on their share link.'}</p>
          <div className="share-url">
            <input className="input" readOnly value={reviewUrl(sent.token)} onFocus={(e) => e.target.select()} aria-label="Review link" />
            <button className="btn" onClick={async () => { if (await copyText(reviewUrl(sent.token))) toast('Copied') }}><Icon name="copy" /> Copy</button>
            <a className="btn" href={reviewUrl(sent.token)} target="_blank" rel="noreferrer">Open</a>
          </div>
        </Modal>
      )}
    </section>
  )
}

function StartWorkModal({ r, onClose, onDone }: { r: ChangeRequest; onClose: () => void; onDone: (r: ChangeRequest) => void }) {
  const { fail } = useApp()
  const [mode, setMode] = useState<Exclude<WorkMode, ''>>('in_place')
  const [name, setName] = useState('')
  const [recordings, setRecordings] = useState(true)
  const [applyVars, setApplyVars] = useState(Object.keys(r.variables ?? {}).length > 0)
  const [project, setProject] = useState<{ id: string; name: string } | null>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!r.greeting_id) return
    api.greeting(r.greeting_id).then((g) => setProject(g.project_id ? { id: g.project_id, name: g.project_name } : null)).catch(fail)
  }, [r.greeting_id, fail])
  const options: [Exclude<WorkMode, ''>, string, string][] = [
    ['in_place', 'Edit the greeting', 'Change it directly. Its history keeps the old version.'],
    ['new_greeting', 'Make a new version', 'Copy the greeting and change the copy, so the one in use stays as it is until approved.'],
    ...(project ? [['clone_project', 'Clone the whole project', `Copy “${project.name}” with all its greetings and work in the copy. Use this for a new season or a set of related changes.`] as [Exclude<WorkMode, ''>, string, string]] : []),
  ]
  const placeholder = mode === 'clone_project' ? `${project?.name} (revised)` : `${r.greeting_name} (revised)`
  const start = async () => {
    setBusy(true)
    try {
      onDone(await api.startWork(r.id, { mode, name: name.trim() || undefined, recordings, apply_variables: applyVars }))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={`Start work on #${r.number}`} onClose={onClose} footer={<>
      <button className="btn btn-ghost" onClick={onClose}>Cancel</button>
      <button className="btn btn-primary" onClick={start} disabled={busy}>{busy && <Spinner small />} Start</button>
    </>}>
      <div className="form">
        <div className="choice-list" role="radiogroup" aria-label="Where to make the change">
          {options.map(([k, label, help]) => (
            <label key={k} className={mode === k ? 'choice is-on' : 'choice'}>
              <input type="radio" name="mode" checked={mode === k} onChange={() => setMode(k)} />
              <span><strong>{label}</strong><span className="muted small">{help}</span></span>
            </label>
          ))}
        </div>
        {mode !== 'in_place' && <>
          <label className="field"><span>{mode === 'clone_project' ? 'New project name' : 'New greeting name'}</span>
            <input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder={placeholder} />
          </label>
          <label className="check"><input type="checkbox" checked={recordings} onChange={(e) => setRecordings(e.target.checked)} /> Copy the recordings, so only changed blocks need recording again</label>
        </>}
        {Object.keys(r.variables ?? {}).length > 0 && (
          <label className="check"><input type="checkbox" checked={applyVars} onChange={(e) => setApplyVars(e.target.checked)} />
            Apply the details they suggested ({Object.keys(r.variables).join(', ')}){mode === 'clone_project' ? ' to every greeting that uses them' : ''}</label>
        )}
        <p className="muted small">A copy of what the customer has now is kept for the before and after.</p>
      </div>
    </Modal>
  )
}

function SendReviewModal({ r, onClose, onSent }: { r: ChangeRequest; onClose: () => void; onSent: (v: ReviewSummary) => void }) {
  const { fail } = useApp()
  const [message, setMessage] = useState('')
  const [days, setDays] = useState(14)
  const [busy, setBusy] = useState(false)
  const [warning, setWarning] = useState('')
  useEffect(() => {
    if (!r.target_greeting_id) return
    api.greeting(r.target_greeting_id).then((g) => {
      const s = g.summary
      if (s.stale + s.empty + s.failed + s.generating > 0) setWarning(`“${g.name}” has ${s.stale + s.empty + s.failed + s.generating} block${s.stale + s.empty + s.failed + s.generating === 1 ? '' : 's'} not recorded or out of date. The customer will hear the recording as it is now, or none if it's incomplete.`)
    }).catch(() => {})
  }, [r.target_greeting_id])
  const send = async () => {
    setBusy(true)
    try {
      onSent(await api.sendReview(r.id, { message, expires_in_days: days }))
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title="Send for review" onClose={onClose} footer={<>
      <button className="btn btn-ghost" onClick={onClose}>Cancel</button>
      <button className="btn btn-primary" onClick={send} disabled={busy}>{busy && <Spinner small />} Create review link</button>
    </>}>
      <div className="form">
        <p className="muted">This saves the greetings as they are now and makes a link showing the customer what changed. Edits after this don't change what they see.{r.reviews?.some((v) => v.status === 'pending') && ' The review already waiting will be replaced.'}</p>
        {warning && <p className="note small warn-note"><Icon name="flag" /> {warning}</p>}
        <label className="field"><span>Message (optional)</span>
          <textarea className="input" rows={3} value={message} onChange={(e) => setMessage(e.target.value)} placeholder="We've updated your hours and added the service option. Have a listen and let us know." />
        </label>
        <label className="field"><span>Link expires after</span>
          <select className="input" value={days} onChange={(e) => setDays(Number(e.target.value))}>
            {[[7, '7 days'], [14, '14 days'], [30, '30 days'], [0, 'Never']].map(([d, l]) => <option key={d} value={d}>{l}</option>)}
          </select>
        </label>
      </div>
    </Modal>
  )
}
