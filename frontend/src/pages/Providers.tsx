import { useEffect, useState } from 'react'
import { api, type Provider, type ProviderType } from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { clearVoiceCache } from '../components/VoicePicker'
import { Icon, Modal, Spinner, confirmDelete } from '../components/ui'

export function ProvidersPage() {
  const { fail } = useApp()
  const [items, setItems] = useState<Provider[] | null>(null)
  const [editing, setEditing] = useState<{ kind: 'tts' | 'llm'; p?: Provider } | null>(null)
  const load = () => api.providers().then(setItems).catch(fail)
  useEffect(() => { load() }, []) // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1>Providers</h1>
          <p className="muted">The AI services this portal talks to. Add as many endpoints as you like, including self-hosted and OpenAI-compatible ones.{!useAuth().isAdmin && ' Only admins can add or change them.'}</p>
        </div>
      </header>
      {!items ? <Spinner /> : (
        <>
          <ProviderGroup title="Voices (text-to-speech)" kind="tts" items={items} onAdd={() => setEditing({ kind: 'tts' })} onEdit={(p) => setEditing({ kind: 'tts', p })} onChange={load} />
          <ProviderGroup title="AI writers (script drafting)" kind="llm" items={items} onAdd={() => setEditing({ kind: 'llm' })} onEdit={(p) => setEditing({ kind: 'llm', p })} onChange={load} />
        </>
      )}
      {editing && <ProviderModal kind={editing.kind} existing={editing.p} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); load() }} />}
    </div>
  )
}

function ProviderGroup({ title, kind, items, onAdd, onEdit, onChange }: {
  title: string
  kind: 'tts' | 'llm'
  items: Provider[]
  onAdd: () => void
  onEdit: (p: Provider) => void
  onChange: () => void
}) {
  const { isAdmin } = useAuth()
  const list = items.filter((p) => p.kind === kind)
  return (
    <section className="provider-group">
      <header className="group-head">
        <h2>{title}</h2>
        <div className="spacer" />
        {isAdmin && <button className="btn btn-sm" onClick={onAdd}><Icon name="plus" /> Add</button>}
      </header>
      {list.length === 0 && <p className="muted">None yet.</p>}
      <div className="provider-grid">
        {list.map((p) => <ProviderCard key={p.id} p={p} onEdit={() => onEdit(p)} onChange={onChange} />)}
      </div>
    </section>
  )
}

function ProviderCard({ p, onEdit, onChange }: { p: Provider; onEdit: () => void; onChange: () => void }) {
  const { fail, toast } = useApp()
  const { canEdit, isAdmin } = useAuth()
  const [testing, setTesting] = useState(false)
  const test = async () => {
    setTesting(true)
    try {
      if (p.kind === 'tts') {
        const b = await api.testTTS(p.id)
        new Audio(URL.createObjectURL(b)).play()
      } else {
        await api.testLLM(p.id)
        toast(`${p.label} replied`)
      }
    } catch (e) { fail(e) } finally { setTesting(false) }
  }
  return (
    <article className={p.ready ? 'card provider-card' : 'card provider-card is-off'}>
      <header>
        <span className={p.ready ? 'dot dot-ready' : 'dot dot-failed'} />
        <h3>{p.label}</h3>
        <span className="chip">{p.type_label}</span>
      </header>
      <dl>
        <div><dt>ID</dt><dd><code>{p.id}</code></dd></div>
        {p.base_url && <div><dt>Endpoint</dt><dd className="truncate" title={p.base_url}>{p.base_url}</dd></div>}
        {p.model && <div><dt>Model</dt><dd>{p.model}</dd></div>}
        {p.has_key && <div><dt>Key</dt><dd>saved {p.key_hint}</dd></div>}
        {p.default_voice && <div><dt>Default voice</dt><dd>{p.default_voice}</dd></div>}
      </dl>
      {!p.ready && <p className="error-text">{p.problem}</p>}
      <footer>
        {canEdit && <button className="btn btn-sm" onClick={test} disabled={!p.ready || testing}>
          {testing ? <Spinner small /> : <Icon name={p.kind === 'tts' ? 'play' : 'check'} />} Test
        </button>}
        {isAdmin && <button className="btn btn-sm btn-ghost" onClick={onEdit}><Icon name="edit" /> Edit</button>}
        <div className="spacer" />
        {isAdmin && <button className="btn-icon" title="Delete" aria-label={`Delete ${p.label}`} onClick={async () => {
          if (!confirmDelete(p.label)) return
          try { await api.deleteProvider(p.id); onChange() } catch (e) { fail(e) }
        }}><Icon name="trash" /></button>}
      </footer>
    </article>
  )
}

function ProviderModal({ kind, existing, onClose, onSaved }: {
  kind: 'tts' | 'llm'
  existing?: Provider
  onClose: () => void
  onSaved: () => void
}) {
  const { meta, fail } = useApp()
  const types: ProviderType[] = (kind === 'tts' ? meta?.tts_types : meta?.llm_types) ?? []
  const [type, setType] = useState(existing?.type ?? types[0]?.id ?? '')
  const [label, setLabel] = useState(existing?.label ?? '')
  const [baseURL, setBaseURL] = useState(existing?.base_url ?? '')
  const [model, setModel] = useState(existing?.model ?? '')
  const [apiKey, setApiKey] = useState('')
  const [options, setOptions] = useState<Record<string, string>>(existing?.options ?? {})
  const [enabled, setEnabled] = useState(existing?.enabled ?? true)
  const [busy, setBusy] = useState(false)
  const t = types.find((x) => x.id === type)

  const save = async () => {
    setBusy(true)
    const body: Record<string, unknown> = {
      label: label || t?.label, base_url: baseURL, model, options, enabled,
    }
    if (apiKey) body.api_key = apiKey
    try {
      if (existing) await api.updateProvider(existing.id, body)
      else await api.createProvider({ ...body, kind, type })
      clearVoiceCache(existing?.id)
      onSaved()
    } catch (e) { fail(e) } finally { setBusy(false) }
  }

  return (
    <Modal title={existing ? `Edit ${existing.label}` : kind === 'tts' ? 'Add a voice provider' : 'Add an AI writer'} onClose={onClose}
      footer={<><button className="btn btn-ghost" onClick={onClose}>Cancel</button><button className="btn btn-primary" onClick={save} disabled={busy}>{busy && <Spinner small />} Save</button></>}>
      <div className="form">
        {!existing && (
          <label className="field"><span>Type</span>
            <select className="input" value={type} onChange={(e) => setType(e.target.value)}>
              {types.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
            </select>
            {t && <small>{t.description}</small>}
          </label>
        )}
        <label className="field"><span>Name</span>
          <input className="input" value={label} onChange={(e) => setLabel(e.target.value)} placeholder={t?.label} />
          {!existing && <small>Its ID is made from the name and can't change later.</small>}
        </label>
        {(t?.default_base_url !== undefined) && type !== 'espeak' && type !== 'tone' && (
          <label className="field"><span>Base URL</span>
            <input className="input" value={baseURL} onChange={(e) => setBaseURL(e.target.value)} placeholder={t?.default_base_url || 'Provider default'} />
          </label>
        )}
        {type !== 'espeak' && type !== 'tone' && (
          <>
            <label className="field"><span>API key</span>
              <input className="input" type="password" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)}
                placeholder={existing?.has_key ? `Saved (${existing.key_hint || 'hidden'}). Leave blank to keep` : t?.needs_key ? 'Required' : 'Optional'} />
            </label>
            {(t?.default_model || kind === 'llm' || type === 'openai' || type === 'elevenlabs') && (
              <label className="field"><span>Model</span>
                <input className="input" value={model} onChange={(e) => setModel(e.target.value)} placeholder={t?.default_model || 'Provider default'} />
              </label>
            )}
          </>
        )}
        {kind === 'tts' && (
          <label className="field"><span>Default voice</span>
            <input className="input" value={options.default_voice ?? ''} onChange={(e) => setOptions({ ...options, default_voice: e.target.value })} placeholder={t?.default_voice} />
          </label>
        )}
        {t?.options?.map((f) => (
          <label className="field" key={f.key}><span>{f.label}</span>
            <input className="input" value={options[f.key] ?? ''} placeholder={f.placeholder} onChange={(e) => setOptions({ ...options, [f.key]: e.target.value })} />
            {f.help && <small>{f.help}</small>}
          </label>
        ))}
        {existing && <label className="check"><input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> Enabled</label>}
      </div>
    </Modal>
  )
}
