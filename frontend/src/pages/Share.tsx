// The page a customer sees when they open a share link. No sign-in: they can
// read and listen, and (when the link allows) ask for changes. Nothing here edits a greeting.
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { fmtAgo, fmtDuration, requestStatusLabel, type RequestStatus } from '../api'
import { Icon, Spinner } from '../components/ui'

type PublicBlock = { kind: 'speech' | 'pause' | 'clip'; text: string; pause_ms: number }
type PublicSection = { index: number; title: string; duration_ms: number; complete: boolean; blocks: PublicBlock[] }
type PublicGreeting = {
  id: string
  name: string
  project_name: string
  tags: string[]
  version: number
  updated_at: string
  duration_ms: number
  complete: boolean
  updating: boolean
  variables: { name: string; value: string }[]
  sections: PublicSection[]
}
type PublicComment = { author: 'staff' | 'customer'; author_name: string; body: string; created_at: string }
type PublicRequest = {
  id: string
  number: number
  greeting_id: string | null
  greeting_name: string
  status: RequestStatus
  requester_name: string
  message: string
  section: string
  quote: string
  variables: Record<string, string> | null
  created_at: string
  resolved_at: string | null
  comments: PublicComment[]
  review_token?: string
}
type PublicShare = {
  title: string
  message: string
  customer_name: string
  shared_by: string
  expires_at: string | null
  allow_requests: boolean
  email: string
  greetings: PublicGreeting[]
  requests: PublicRequest[]
}

class ShareError extends Error {
  constructor(message: string, public status: number, public code: string) { super(message) }
}

async function call<T>(token: string, method: string, path = '', body?: unknown): Promise<T> {
  const res = await fetch(`/api/share/${encodeURIComponent(token)}${path}`, {
    method,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ShareError(data.error ?? `Something went wrong (${res.status})`, res.status, data.code ?? '')
  return data as T
}

const audioUrl = (token: string, greetingId: string, section?: number) =>
  `/api/share/${encodeURIComponent(token)}/greetings/${greetingId}/audio${section === undefined ? '' : `?section=${section}`}`

const nameKey = 'recmgr_share_name'

const humanVar = (name: string) => name.replace(/[_.-]+/g, ' ').replace(/^\w/, (c) => c.toUpperCase())

export function SharePage({ token }: { token: string }) {
  const [data, setData] = useState<PublicShare | null>(null)
  const [error, setError] = useState<ShareError | null>(null)
  const [asking, setAsking] = useState<{ greeting: PublicGreeting; section?: string; quote?: string } | null>(null)

  const load = useCallback((refresh = false) => {
    call<PublicShare>(token, 'GET', refresh ? '?refresh=1' : '')
      .then((d) => { setData(d); setError(null) })
      .catch((e) => setError(e instanceof ShareError ? e : new ShareError(String(e), 0, '')))
  }, [token])
  useEffect(() => { load() }, [load])
  useEffect(() => { if (data) document.title = `${data.title} · ${data.customer_name || 'Greetings'}` }, [data])

  if (error?.code === 'email_required') return <EmailGate token={token} onDone={() => load()} />
  if (error) {
    return (
      <div className="share-shell">
        <div className="share-notice card">
          <h1>{error.code === 'expired' ? 'This link has expired' : error.status === 404 ? 'Link not found' : 'Something went wrong'}</h1>
          <p className="muted">{error.code === 'expired' || error.status === 404 ? 'Ask your contact to send you a new link.' : error.message}</p>
        </div>
      </div>
    )
  }
  if (!data) return <div className="page-loading"><Spinner /></div>

  const open = data.requests.filter((r) => r.status === 'open' || r.status === 'in_progress' || r.status === 'in_review').length
  const toReview = data.requests.filter((r) => r.review_token)
  return (
    <div className="share-shell">
      <header className="share-head">
        <div className="brand share-brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="wave" size={18} /></span>
          {data.customer_name || 'Your greetings'}
        </div>
        <h1>{data.title}</h1>
        <p className="muted">
          {data.greetings.length} greeting{data.greetings.length === 1 ? '' : 's'}
          {data.shared_by && ` · shared by ${data.shared_by}`}
          {data.expires_at && ` · link open until ${new Date(data.expires_at).toLocaleDateString()}`}
        </p>
        {data.message && <p className="share-message">{data.message}</p>}
        {toReview.length > 0 && (
          <a className="note review-callout" href={`/review/${toReview[0].review_token}`}>
            <Icon name="check" /> <span><strong>{toReview.length === 1 ? 'A change is' : `${toReview.length} changes are`} ready for you to check.</strong> Open it to compare before and after.</span>
          </a>
        )}
        {data.allow_requests && (
          <p className="note small"><Icon name="speech" /> Listen and read through each greeting. To change something, press <strong>Request a change</strong>, or click a sentence to point at it. We'll make the change and let you know here.</p>
        )}
      </header>

      <main className="share-main">
        {data.greetings.length === 0 && <div className="empty"><h3>Nothing to show yet</h3><p>Your greetings will appear here once they're ready.</p></div>}
        {data.greetings.map((g) => (
          <SharedGreeting key={g.id} token={token} g={g} canAsk={data.allow_requests}
            requests={data.requests.filter((r) => r.greeting_id === g.id && (r.status === 'open' || r.status === 'in_progress' || r.status === 'in_review')).length}
            onAsk={(section, quote) => setAsking({ greeting: g, section, quote })} />
        ))}

        {data.requests.length > 0 && (
          <section className="share-requests">
            <h2>Your requests {open > 0 && <span className="chip chip-stale">{open} open</span>}</h2>
            {data.requests.map((r) => <SharedRequest key={r.id} token={token} r={r} canReply={data.allow_requests} onChanged={setData} />)}
          </section>
        )}
      </main>
      {asking && <RequestForm token={token} email={data.email} {...asking} onClose={() => setAsking(null)}
        onSent={(d) => { setData(d); setAsking(null) }} />}
    </div>
  )
}

function SharedGreeting({ token, g, canAsk, requests, onAsk }: {
  token: string
  g: PublicGreeting
  canAsk: boolean
  requests: number
  onAsk: (section?: string, quote?: string) => void
}) {
  const vars = g.variables.filter((v) => v.value)
  return (
    <article className="card share-greeting">
      <header className="share-greeting-head">
        <div>
          <h2>{g.name}</h2>
          <p className="muted small">
            {[g.project_name, g.complete ? fmtDuration(g.duration_ms) : 'Recording in progress', `updated ${fmtAgo(g.updated_at)}`].filter(Boolean).join(' · ')}
            {requests > 0 && <> · <span className="chip chip-stale">{requests} change{requests === 1 ? '' : 's'} requested</span></>}
          </p>
        </div>
        <div className="spacer" />
        {canAsk && <button className="btn" onClick={() => onAsk()}><Icon name="edit" /> Request a change</button>}
      </header>
      {g.complete ? (
        <>
          <audio className="share-audio" controls preload="none" src={audioUrl(token, g.id)} aria-label={`Play ${g.name}`} />
          {g.updating && <p className="note small">We're updating this greeting. The recording may not match the text below until it's re-recorded.</p>}
        </>
      ) : (
        <p className="note small">This greeting is still being recorded. You can read the script below.</p>
      )}
      {g.sections.map((s) => (
        <section key={s.index} className="share-section">
          {(s.title || g.sections.length > 1) && (
            <h3>
              {s.title || `Part ${s.index + 1}`}
              {g.complete && s.complete && g.sections.length > 1 && <span className="share-section-len"> · {fmtDuration(s.duration_ms)}</span>}
            </h3>
          )}
          <div className="share-script">
            {s.blocks.map((b, i) => b.kind === 'pause'
              ? <span key={i} className="share-pause" title="Pause">{fmtDuration(b.pause_ms)} pause</span>
              : b.kind === 'clip'
                ? <span key={i} className="share-pause share-clip" title="A sound or recording played here">♪ {b.text}</span>
              : canAsk
                ? <button key={i} className="share-line" onClick={() => onAsk(s.title, b.text)} title="Request a change to this">{b.text}</button>
                : <p key={i} className="share-line is-static">{b.text}</p>)}
          </div>
        </section>
      ))}
      {vars.length > 0 && (
        <details className="share-vars">
          <summary>Details used in this greeting</summary>
          <dl>{vars.map((v) => <div key={v.name}><dt>{humanVar(v.name)}</dt><dd>{v.value}</dd></div>)}</dl>
        </details>
      )}
    </article>
  )
}

function RequestForm({ token, email, greeting, section, quote, onClose, onSent }: {
  token: string
  email: string
  greeting: PublicGreeting
  section?: string
  quote?: string
  onClose: () => void
  onSent: (d: PublicShare) => void
}) {
  const [name, setName] = useState(() => localStorage.getItem(nameKey) ?? '')
  const [mail, setMail] = useState(email)
  const [message, setMessage] = useState('')
  const [vars, setVars] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const editable = greeting.variables

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const changed = Object.fromEntries(Object.entries(vars).filter(([k, v]) => v.trim() && v.trim() !== (editable.find((x) => x.name === k)?.value ?? '')))
    if (!message.trim() && !Object.keys(changed).length) { setError('Describe the change you would like.'); return }
    setBusy(true)
    setError('')
    try {
      localStorage.setItem(nameKey, name.trim())
      const d = await call<PublicShare>(token, 'POST', '/requests', {
        greeting_id: greeting.id, name, email: mail, message, section: section ?? '', quote: quote ?? '', variables: changed,
      })
      onSent(d)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <form className="modal" role="dialog" aria-modal="true" aria-label="Request a change" onSubmit={submit}>
        <header className="modal-head">
          <h2>Request a change to {greeting.name}</h2>
          <button type="button" className="btn-icon" onClick={onClose} aria-label="Close"><Icon name="x" /></button>
        </header>
        <div className="modal-body form">
          {quote && (
            <blockquote className="share-quote">
              {section && <span className="muted small">{section}</span>}
              {quote}
            </blockquote>
          )}
          <label className="field"><span>What would you like changed?</span>
            <textarea className="input" rows={4} autoFocus value={message} onChange={(e) => setMessage(e.target.value)}
              placeholder={quote ? 'For example: say "Monday to Friday" instead of "weekdays"' : 'For example: add our new opening hours over the holidays'} />
          </label>
          {editable.length > 0 && (
            <details className="share-vars-edit" open={!quote && !!editable.length}>
              <summary>Update details (phone number, hours…)</summary>
              <p className="muted small">Change only what's wrong. Leave the rest as it is.</p>
              {editable.map((v) => (
                <label key={v.name} className="field"><span>{humanVar(v.name)}</span>
                  <input className="input" value={vars[v.name] ?? v.value} onChange={(e) => setVars({ ...vars, [v.name]: e.target.value })} />
                </label>
              ))}
            </details>
          )}
          <div className="field-row">
            <label className="field"><span>Your name</span>
              <input className="input" required value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
            </label>
            <label className="field"><span>Email (optional)</span>
              <input className="input" type="email" value={mail} disabled={!!email} onChange={(e) => setMail(e.target.value)} autoComplete="email" />
            </label>
          </div>
          {error && <p className="error-text" role="alert">{error}</p>}
        </div>
        <footer className="modal-foot">
          <button type="button" className="btn btn-ghost" onClick={onClose}>Cancel</button>
          <button className="btn btn-primary" disabled={busy}>{busy && <Spinner small />} Send request</button>
        </footer>
      </form>
    </div>
  )
}

function SharedRequest({ token, r, canReply, onChanged }: {
  token: string
  r: PublicRequest
  canReply: boolean
  onChanged: (d: PublicShare) => void
}) {
  const [reply, setReply] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const send = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const d = await call<PublicShare>(token, 'POST', `/requests/${r.id}/comments`, { body: reply, name: localStorage.getItem(nameKey) ?? '' })
      setReply('')
      onChanged(d)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  const vars = Object.entries(r.variables ?? {})
  return (
    <article className="card share-request">
      <header className="share-request-head">
        <strong>#{r.number} · {r.greeting_name || 'General'}</strong>
        <span className={`chip chip-req-${r.status}`}>{requestStatusLabel[r.status]}</span>
        <div className="spacer" />
        <span className="muted small">{r.requester_name} · {fmtAgo(r.created_at)}</span>
      </header>
      {r.review_token && (
        <a className="note review-callout" href={`/review/${r.review_token}`}>
          <Icon name="check" /> <span><strong>Your changes are ready to check.</strong> Compare before and after, then approve or ask for more changes.</span>
        </a>
      )}
      {r.quote && <blockquote className="share-quote">{r.section && <span className="muted small">{r.section}</span>}{r.quote}</blockquote>}
      {r.message && <p className="pre">{r.message}</p>}
      {vars.length > 0 && <dl className="share-req-vars">{vars.map(([k, v]) => <div key={k}><dt>{humanVar(k)}</dt><dd>{v}</dd></div>)}</dl>}
      {r.comments.length > 0 && (
        <ol className="thread">
          {r.comments.map((c, i) => (
            <li key={i} className={`thread-item thread-${c.author}`}>
              <span className="muted small">{c.author === 'staff' ? (c.author_name || 'Our team') : (c.author_name || 'You')} · {fmtAgo(c.created_at)}</span>
              <p className="pre">{c.body}</p>
            </li>
          ))}
        </ol>
      )}
      {canReply && (
        <form className="thread-reply" onSubmit={send}>
          <input className="input" value={reply} onChange={(e) => setReply(e.target.value)} placeholder="Add a reply" aria-label="Reply" />
          <button className="btn" disabled={busy || !reply.trim()}>{busy && <Spinner small />} Reply</button>
        </form>
      )}
      {error && <p className="error-text" role="alert">{error}</p>}
    </article>
  )
}

function EmailGate({ token, onDone }: { token: string; onDone: () => void }) {
  const [email, setEmail] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await call<void>(token, 'POST', '/access', { email })
      onDone()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="auth-screen">
      <form className="auth-card" onSubmit={submit}>
        <div className="brand auth-brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="wave" size={18} /></span>
          Your greetings
        </div>
        <h1>Enter your email</h1>
        <p className="muted">This link was shared with specific people. Enter the email address it was sent to.</p>
        <label className="field"><span>Email</span>
          <input className="input" type="email" required autoFocus value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" />
        </label>
        {error && <p className="error-text" role="alert">{error}</p>}
        <button className="btn btn-primary btn-block" disabled={busy}>{busy && <Spinner small />} Continue</button>
      </form>
    </div>
  )
}
