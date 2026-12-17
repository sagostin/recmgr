import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, tagFromType, type Greeting, type PronScope, type Provider, type Suggestion } from '../api'
import { useApp } from '../context'
import { ScriptEditor } from '../components/ScriptEditor'
import { Icon, Modal, Spinner } from '../components/ui'
import { AIActivity, applyEvent, startProgress, type AIProgress } from '../components/AIActivity'
import { mergeFixes, saveFixes, VariableFixList, type FixPick } from '../components/Pronunciations'

// Redraft or revise one greeting's script with an LLM, from inside the editor.
export function DraftWithAI({ greeting, script, onClose, onUse }: {
  greeting: Greeting
  script: string
  onClose: () => void
  onUse: (script: string) => void
}) {
  const { meta, fail, toast } = useApp()
  const [llms, setLLMs] = useState<Provider[] | null>(null)
  const [provider, setProvider] = useState('')
  // Start from the first tag that names a greeting type (after-hours -> after_hours).
  const [type, setType] = useState(() => meta?.greeting_types.find((t) => greeting.tags.includes(tagFromType(t.id)))?.id ?? 'day')
  const [mode, setMode] = useState<'revise' | 'new' | 'speech'>(script.trim() ? 'revise' : 'new')
  const [instructions, setInstructions] = useState('')
  const [holiday, setHoliday] = useState(greeting.variables.holiday_name ?? '')
  const [busy, setBusy] = useState(false)
  const [results, setResults] = useState<Suggestion[]>([])
  const [pick, setPick] = useState(0)
  const [progress, setProgress] = useState<AIProgress | null>(null)
  const [fixes, setFixes] = useState<FixPick[]>([])
  // Where proposed variable pronunciations are saved. Values like the phone or website are
  // usually the customer's, so they default to the customer's list when there is one.
  const scopes: PronScope[] = [
    ...(greeting.customer_id ? [{ customer_id: greeting.customer_id }] : []),
    ...(greeting.project_id ? [{ project_id: greeting.project_id }] : []),
    { greeting_id: greeting.id },
  ]
  const [fixScope, setFixScope] = useState<PronScope>(scopes[0])
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    api.providers('llm').then((ps) => {
      const ready = ps.filter((p) => p.ready)
      setLLMs(ready)
      if (ready[0]) setProvider(ready[0].id)
    }).catch(fail)
  }, [fail])

  const run = async () => {
    setBusy(true)
    setProgress(startProgress())
    try {
      const { suggestions, pronunciations } = await api.suggest({
        provider,
        customer_id: greeting.customer_id ?? undefined,
        greeting_id: greeting.id,
        company_name: greeting.customer_id ? undefined : greeting.variables.company || greeting.name,
        types: [type],
        variants: mode === 'new' ? 2 : 1,
        tts_provider: greeting.provider || undefined,
        fix_for_speech: mode === 'speech' || undefined,
        holiday_name: type === 'holiday' ? holiday : undefined,
        instructions,
        current_script: mode !== 'new' ? script : undefined,
      }, (ev) => setProgress((p) => p && applyEvent(p, ev)))
      setProgress((p) => p && { ...p, finished: Date.now() })
      setResults(suggestions)
      setFixes(mergeFixes([], pronunciations))
      setPick(0)
    } catch (e) {
      setProgress((p) => p && { ...p, error: e instanceof Error ? e.message : String(e) })
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  if (llms && llms.length === 0) {
    return (
      <Modal title="Draft with AI" onClose={onClose}>
        <p>No AI writer is set up yet. Add an Anthropic or OpenAI-compatible endpoint under <Link to="/providers" onClick={onClose}>Providers</Link>, then come back here.</p>
      </Modal>
    )
  }

  const chosen = results[pick]
  return (
    <Modal title="Draft with AI" onClose={onClose} wide
      footer={chosen ? (
        <>
          <button className="btn btn-ghost" onClick={() => setResults([])}>Back</button>
          <button className="btn btn-primary" disabled={saving} onClick={async () => {
            setSaving(true)
            const n = await saveFixes(fixes, fixScope, fail)
            setSaving(false)
            if (n) toast(`Saved ${n} pronunciation${n === 1 ? '' : 's'} for variable values`)
            onUse(chosen.script)
          }}>{saving ? <><Spinner small /> Saving…</> : 'Replace script'}</button>
        </>
      ) : (
        <>
          <button className="btn btn-ghost" onClick={onClose}>Cancel</button>
          <button className="btn btn-primary" onClick={run} disabled={busy || !provider}>
            {busy ? <><Spinner small /> Writing…</> : <><Icon name="sparkle" /> Draft</>}
          </button>
        </>
      )}>
      {!chosen ? (
        <div className="form">
          {!greeting.customer_id && <p className="muted">This greeting has no customer, so the AI only knows its name and variables. Link it to a customer for better drafts.</p>}
          <div className="field-row">
            <label className="field"><span>Greeting type</span>
              <select className="input" value={type} onChange={(e) => setType(e.target.value)}>
                {meta?.greeting_types.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}
              </select>
            </label>
            <label className="field"><span>AI writer</span>
              <select className="input" value={provider} onChange={(e) => setProvider(e.target.value)}>
                {llms?.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
              </select>
            </label>
          </div>
          {type === 'holiday' && (
            <label className="field"><span>Holiday</span>
              <input className="input" value={holiday} placeholder="e.g. Christmas Day" onChange={(e) => setHoliday(e.target.value)} />
            </label>
          )}
          <div className="segmented" role="radiogroup">
            <button role="radio" aria-checked={mode === 'revise'} className={mode === 'revise' ? 'is-on' : ''} disabled={!script.trim()} onClick={() => setMode('revise')}>Revise current script</button>
            <button role="radio" aria-checked={mode === 'speech'} className={mode === 'speech' ? 'is-on' : ''} disabled={!script.trim()} onClick={() => setMode('speech')}
              title="Only fix how websites, numbers, addresses and the like are written, using your writing rules">Fix for speech</button>
            <button role="radio" aria-checked={mode === 'new'} className={mode === 'new' ? 'is-on' : ''} onClick={() => setMode('new')}>Write new (2 options)</button>
          </div>
          {mode === 'speech' && <p className="muted">Keeps your wording and fixes only what the voice would read badly, using the <Link to="/speech" onClick={onClose}>writing rules</Link> for this greeting's voice and the pronunciation list.</p>}
          <label className="field"><span>Instructions</span>
            <textarea className="input" rows={3} value={instructions} onChange={(e) => setInstructions(e.target.value)}
              placeholder="e.g. Shorter. Mention we now open Saturdays 9 to 12. More upbeat." />
          </label>
          {progress && <AIActivity progress={progress} />}
        </div>
      ) : (
        <div className="form">
          {results.length > 1 && (
            <div className="segmented">
              {results.map((r, i) => (
                <button key={i} className={i === pick ? 'is-on' : ''} onClick={() => setPick(i)}>{r.title || `Option ${i + 1}`}</button>
              ))}
            </div>
          )}
          {chosen.notes && <p className="note"><Icon name="sparkle" /> {chosen.notes}</p>}
          <VariableFixList fixes={fixes} onChange={setFixes} scopes={scopes} scope={fixScope} onScope={setFixScope} />
          <ScriptEditor value={chosen.script} onChange={(v) => setResults(results.map((r, i) => i === pick ? { ...r, script: v } : r))} minRows={12} />
        </div>
      )}
    </Modal>
  )
}
