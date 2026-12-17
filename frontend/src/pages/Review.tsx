// The page a customer opens to check a change before it goes live: each changed
// greeting before and after, with the words that changed, then approve or ask
// for more changes. No sign-in.
import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { fmtAgo, fmtDuration } from '../api'
import { lineDiff } from '../diff'
import { Icon, Spinner } from '../components/ui'

type Snap = { id: string; name: string; text: string; variables: Record<string, string>; duration_ms: number; has_audio: boolean }
type Item = { name: string; before: Snap | null; after: Snap }
type Review = {
  status: 'pending' | 'approved' | 'changes_requested' | 'withdrawn'
  message: string
  customer_name: string
  sent_by: string
  sent_at: string
  expires_at: string | null
  decided_at: string | null
  decided_name: string
  decision_note: string
  request: {
    number: number
    greeting_name: string
    requester_name: string
    message: string
    section: string
    quote: string
    variables: Record<string, string> | null
    created_at: string
  }
  items: Item[]
}

class ReviewError extends Error {
  constructor(message: string, public status: number, public code: string) { super(message) }
}

async function call<T>(token: string, method: string, path = '', body?: unknown): Promise<T> {
  const res = await fetch(`/api/review/${encodeURIComponent(token)}${path}`, {
    method,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ReviewError(data.error ?? `Something went wrong (${res.status})`, res.status, data.code ?? '')
  return data as T
}

const nameKey = 'recmgr_share_name'
const humanVar = (name: string) => name.replace(/[_.-]+/g, ' ').replace(/^\w/, (c) => c.toUpperCase())

export function ReviewPage({ token }: { token: string }) {
  const [data, setData] = useState<Review | null>(null)
  const [error, setError] = useState<ReviewError | null>(null)
  useEffect(() => {
    call<Review>(token, 'GET').then(setData).catch((e) => setError(e instanceof ReviewError ? e : new ReviewError(String(e), 0, '')))
  }, [token])
  useEffect(() => { if (data) document.title = `Check your changes · ${data.customer_name || 'Greetings'}` }, [data])

  if (error) {
    return (
      <div className="share-shell">
        <div className="share-notice card">
          <h1>{error.code === 'expired' ? 'This link is no longer open' : error.status === 404 ? 'Link not found' : 'Something went wrong'}</h1>
          <p className="muted">{error.code === 'expired' || error.status === 404 ? error.message : 'Try again in a moment.'}</p>
        </div>
      </div>
    )
  }
  if (!data) return <div className="page-loading"><Spinner /></div>
  const r = data.request
  const vars = Object.entries(r.variables ?? {})
  return (
    <div className="share-shell">
      <header className="share-head">
        <div className="brand share-brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="wave" size={18} /></span>
          {data.customer_name || 'Your greetings'}
        </div>
        <h1>Check your changes</h1>
        <p className="muted">
          Request #{r.number}{r.greeting_name && ` · ${r.greeting_name}`}
          {data.sent_by && ` · sent by ${data.sent_by}`} · {fmtAgo(data.sent_at)}
          {data.status === 'pending' && data.expires_at && ` · open until ${new Date(data.expires_at).toLocaleDateString()}`}
        </p>
        {data.message && <p className="share-message">{data.message}</p>}
        <details className="card review-asked">
          <summary>What you asked for</summary>
          {r.quote && <blockquote className="share-quote">{r.section && <span className="muted small">{r.section}</span>}{r.quote}</blockquote>}
          {r.message && <p className="pre">{r.message}</p>}
          {vars.length > 0 && <dl className="share-req-vars">{vars.map(([k, v]) => <div key={k}><dt>{humanVar(k)}</dt><dd>{v}</dd></div>)}</dl>}
          <p className="muted small">{r.requester_name} · {fmtAgo(r.created_at)}</p>
        </details>
      </header>

      <main className="share-main">
        {data.status !== 'pending' && <Outcome review={data} />}
        {data.items.map((it) => <ReviewItemCard key={it.after.id} token={token} item={it} />)}
        {data.status === 'pending' && <Decision token={token} onDone={setData} />}
      </main>
    </div>
  )
}

function Outcome({ review }: { review: Review }) {
  const approved = review.status === 'approved'
  return (
    <div className={approved ? 'card review-outcome is-approved' : 'card review-outcome'}>
      <Icon name={approved ? 'check' : 'speech'} />
      <div>
        <strong>{approved ? 'Approved' : 'More changes requested'}</strong>
        <p className="muted small">{review.decided_name}{review.decided_at && ` · ${fmtAgo(review.decided_at)}`}</p>
        {review.decision_note && <p className="pre">{review.decision_note}</p>}
      </div>
    </div>
  )
}

function Player({ token, snap, label }: { token: string; snap: Snap; label: string }) {
  return (
    <div className="review-player">
      <span className="review-side">{label}{snap.has_audio && <span className="muted"> · {fmtDuration(snap.duration_ms)}</span>}</span>
      {snap.has_audio
        ? <audio controls preload="none" src={`/api/review/${encodeURIComponent(token)}/audio/${snap.id}`} aria-label={`${label}: ${snap.name}`} />
        : <span className="muted small">{label === 'Before' ? 'No recording' : 'Not recorded yet'}</span>}
    </div>
  )
}

function ReviewItemCard({ token, item }: { token: string; item: Item }) {
  const { before, after } = item
  const lines = useMemo(() => before ? lineDiff(before.text, after.text) : after.text.split('\n').map((text) => ({ type: 'eq' as const, text, segs: undefined })), [before, after])
  const changedVars = Object.keys({ ...before?.variables, ...after.variables })
    .filter((k) => (before?.variables[k] ?? '') !== (after.variables[k] ?? ''))
  const textChanged = lines.some((l) => l.type !== 'eq')
  return (
    <article className="card share-greeting">
      <header className="share-greeting-head">
        <div>
          {/* The team may work in a renamed copy; the customer knows it by its old name. */}
          <h2>{before?.name ?? after.name}</h2>
          {!before && <p className="muted small"><span className="chip chip-ready">New greeting</span></p>}
        </div>
      </header>
      <div className="review-players">
        {before && <Player token={token} snap={before} label="Before" />}
        <Player token={token} snap={after} label={before ? 'After' : 'Recording'} />
      </div>
      {changedVars.length > 0 && (
        <table className="review-vars">
          <thead><tr><th>Detail</th>{before && <th>Before</th>}<th>After</th></tr></thead>
          <tbody>
            {changedVars.map((k) => (
              <tr key={k}>
                <td>{humanVar(k)}</td>
                {before && <td><del>{before.variables[k] || '—'}</del></td>}
                <td><ins>{after.variables[k] || '—'}</ins></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <div className="review-script" aria-label="Script with changes marked">
        {before && !textChanged && changedVars.length === 0 && <p className="muted small">The words are the same; only the recording changed.</p>}
        {lines.map((l, i) => {
          if (l.type === 'eq' && !l.text) return <div key={i} className="review-gap" />
          const heading = l.text.startsWith('# ')
          const cls = `review-line review-${l.type}${heading ? ' review-heading' : ''}`
          const text = (t: string) => heading ? t.slice(2) : t
          if (l.type === 'mod') {
            return (
              <p key={i} className={cls}>
                {l.segs!.map((s, j) => s.type === 'eq' ? <span key={j}>{s.text}</span> : s.type === 'add' ? <ins key={j}>{s.text}</ins> : <del key={j}>{s.text}</del>)}
              </p>
            )
          }
          if (l.type === 'del') return <p key={i} className={cls}><del>{text(l.text)}</del></p>
          if (l.type === 'add' && before) return <p key={i} className={cls}><ins>{text(l.text)}</ins></p>
          return <p key={i} className={cls}>{text(l.text)}</p>
        })}
      </div>
    </article>
  )
}

function Decision({ token, onDone }: { token: string; onDone: (r: Review) => void }) {
  const [name, setName] = useState(() => localStorage.getItem(nameKey) ?? '')
  const [email, setEmail] = useState('')
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState<'approve' | 'changes' | null>(null)
  const [error, setError] = useState('')
  const decide = async (e: FormEvent, approve: boolean) => {
    e.preventDefault()
    if (!name.trim()) { setError('Add your name.'); return }
    if (!approve && !note.trim()) { setError('Say what still needs changing.'); return }
    setBusy(approve ? 'approve' : 'changes')
    setError('')
    try {
      localStorage.setItem(nameKey, name.trim())
      onDone(await call<Review>(token, 'POST', '/decision', { approve, name, email, note }))
      window.scrollTo({ top: 0, behavior: 'smooth' })
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(null)
    }
  }
  return (
    <form className="card review-decision" onSubmit={(e) => decide(e, true)}>
      <h2>Are these changes right?</h2>
      <p className="muted">Approve them and we'll put them live, or tell us what still needs changing.</p>
      <label className="field"><span>Anything else? (needed if you're asking for changes)</span>
        <textarea className="input" rows={3} value={note} onChange={(e) => setNote(e.target.value)} placeholder="For example: please say “8am” rather than “8”" />
      </label>
      <div className="field-row">
        <label className="field"><span>Your name</span>
          <input className="input" required value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
        </label>
        <label className="field"><span>Email (optional)</span>
          <input className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" />
        </label>
      </div>
      {error && <p className="error-text" role="alert">{error}</p>}
      <div className="row-actions">
        <button type="button" className="btn" disabled={!!busy} onClick={(e) => decide(e, false)}>{busy === 'changes' && <Spinner small />} Ask for more changes</button>
        <button className="btn btn-primary" disabled={!!busy}>{busy === 'approve' ? <Spinner small /> : <Icon name="check" />} Approve changes</button>
      </div>
    </form>
  )
}
