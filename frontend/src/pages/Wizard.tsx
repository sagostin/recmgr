import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, tagFromType, emptyProfile, type Customer, type ImportTarget, type Profile, type Provider } from '../api'
import { TargetPicker, resolveProject } from '../components/Organize'
import { useApp } from '../context'
import { ScriptEditor } from '../components/ScriptEditor'
import { ProviderSelect, VoicePicker } from '../components/VoicePicker'
import { Icon, Spinner } from '../components/ui'
import { AIActivity, applyEvent, startProgress, type AIProgress } from '../components/AIActivity'
import { mergeFixes, saveFixes, VariableFixList, type FixPick } from '../components/Pronunciations'
import { templates } from '../templates'

type Draft = { key: number; type: string; title: string; script: string; notes: string; include: boolean; busy?: boolean; progress?: AIProgress }

const steps = ['Company', 'Greetings', 'Review', 'Voice']

export function Wizard() {
  const { customerId } = useParams()
  const nav = useNavigate()
  const { meta, fail, toast } = useApp()
  const [step, setStep] = useState(0)
  const [customer, setCustomer] = useState<Partial<Customer>>({ name: '', reference: '', profile: emptyProfile() })
  const [existing, setExisting] = useState<Customer[]>([])
  const [llms, setLLMs] = useState<Provider[]>([])
  const [ttsProviders, setTTS] = useState<Provider[]>([])
  const [llm, setLLM] = useState('')
  const [types, setTypes] = useState<string[]>(['day', 'after_hours', 'holiday'])
  const [holiday, setHoliday] = useState('')
  const [variants, setVariants] = useState(1)
  const [fixes, setFixes] = useState<FixPick[]>([])
  const [instructions, setInstructions] = useState('')
  const [drafts, setDrafts] = useState<Draft[]>([])
  const [busy, setBusy] = useState(false)
  const [progress, setProgress] = useState<AIProgress | null>(null)
  const [tts, setTtsProvider] = useState('')
  const [voice, setVoice] = useState('')
  const [generateNow, setGenerateNow] = useState(true)
  const [nextKey, setNextKey] = useState(1)
  // Which project the new greetings go in; a new one by default.
  const [target, setTarget] = useState<ImportTarget>({ customer_id: '', project_id: '', new_project_name: 'Phone greetings' })

  useEffect(() => {
    api.customers().then(setExisting).catch(fail)
    api.providers().then((ps) => {
      const l = ps.filter((p) => p.kind === 'llm' && p.ready)
      const t = ps.filter((p) => p.kind === 'tts')
      setLLMs(l)
      setTTS(t)
      if (l[0]) setLLM(l[0].id)
      const firstReal = t.find((p) => p.ready && p.type !== 'tone' && p.type !== 'espeak') ?? t.find((p) => p.ready)
      if (firstReal) setTtsProvider(firstReal.id)
    }).catch(fail)
  }, [fail])

  useEffect(() => {
    if (!customerId) return
    api.customer(customerId).then((c) => { setCustomer(c); setStep(1) }).catch(fail)
  }, [customerId, fail])

  const profile = customer.profile ?? emptyProfile()

  const saveCustomer = async () => {
    if (!customer.name?.trim()) {
      toast('Enter the company name', 'error')
      return false
    }
    try {
      setCustomer(await api.saveCustomer(customer))
      return true
    } catch (e) {
      fail(e)
      return false
    }
  }

  const add = (list: Omit<Draft, 'key' | 'include'>[]) => {
    let k = nextKey
    const next = list.map((d) => ({ ...d, key: k++, include: true }))
    setNextKey(k)
    return next
  }

  const draftWithAI = async () => {
    setBusy(true)
    setProgress(startProgress())
    try {
      const { suggestions, pronunciations } = await api.suggest({
        provider: llm, customer_id: customer.id, tts_provider: tts || undefined, types, variants, instructions,
        holiday_name: types.includes('holiday') ? holiday : undefined,
      }, (ev) => setProgress((p) => p && applyEvent(p, ev)))
      setProgress(null)
      setDrafts(add(suggestions))
      setFixes(mergeFixes([], pronunciations))
      setStep(2)
    } catch (e) {
      setProgress((p) => p && { ...p, error: e instanceof Error ? e.message : String(e) })
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  const useTemplates = () => {
    setDrafts(add(types.map((t) => ({ type: t, title: typeLabel(t), script: templates[t] ?? '', notes: 'Starter template: edit to suit.' }))))
    setStep(2)
  }

  const redraft = async (d: Draft) => {
    const update = (f: (x: Draft) => Partial<Draft>) => setDrafts((ds) => ds.map((x) => x.key === d.key ? { ...x, ...f(x) } : x))
    update(() => ({ busy: true, progress: startProgress() }))
    try {
      const { suggestions, pronunciations } = await api.suggest({
        provider: llm, customer_id: customer.id, tts_provider: tts || undefined, types: [d.type], instructions,
        holiday_name: d.type === 'holiday' ? holiday : undefined, current_script: d.script,
      }, (ev) => update((x) => ({ progress: x.progress && applyEvent(x.progress, ev) })))
      const s = suggestions[0]
      setFixes((fs) => mergeFixes(fs, pronunciations))
      update(() => ({ ...s, busy: false, progress: undefined }))
    } catch (e) {
      fail(e)
      update((x) => ({ busy: false, progress: x.progress && { ...x.progress, error: e instanceof Error ? e.message : String(e) } }))
    }
  }

  const typeLabel = (id: string) => meta?.greeting_types.find((t) => t.id === id)?.label ?? id

  const create = async () => {
    const chosen = drafts.filter((d) => d.include && d.script.trim())
    if (!chosen.length) {
      toast('Pick at least one greeting', 'error')
      return
    }
    setBusy(true)
    const vars: Record<string, string> = { company: customer.name ?? '' }
    if (profile.business_hours) vars.business_hours = profile.business_hours
    if (profile.website) vars.website = profile.website
    if (profile.phone) vars.phone = profile.phone
    if (profile.email) vars.email = profile.email
    if (profile.address) vars.address = profile.address
    try {
      const project_id = await resolveProject({ ...target, customer_id: customer.id ?? '' })
      await api.createGreetings(chosen.map((d) => {
        const v = { ...vars }
        if (d.type === 'holiday' && holiday) v.holiday_name = holiday
        const sameType = chosen.filter((x) => x.type === d.type)
        return {
          customer_id: customer.id, project_id: project_id || null,
          name: sameType.length > 1 ? `${typeLabel(d.type)}: ${d.title}` : typeLabel(d.type),
          tags: [tagFromType(d.type)], script: d.script, provider: tts, voice, variables: v,
        }
      }), generateNow)
      if (customer.id) {
        const n = await saveFixes(fixes, { customer_id: customer.id }, fail)
        if (n) toast(`Saved ${n} pronunciation${n === 1 ? '' : 's'} for variable values`)
      }
      toast(`Created ${chosen.length} greeting${chosen.length === 1 ? '' : 's'}`)
      nav(project_id ? `/projects/${project_id}` : `/customers/${customer.id}`)
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page wizard">
      <header className="page-head">
        <div>
          <h1>{customerId ? `Draft greetings for ${customer.name ?? '…'}` : 'New project'}</h1>
          <p className="muted">Tell us about the company, pick the greetings you need, review the drafts, then choose a voice.</p>
        </div>
      </header>
      <ol className="steps">
        {steps.map((s, i) => (
          <li key={s} className={i === step ? 'is-current' : i < step ? 'is-done' : ''}>
            <span className="step-num">{i < step ? <Icon name="check" size={12} /> : i + 1}</span>{s}
          </li>
        ))}
      </ol>

      {step === 0 && (
        <section className="card form">
          {existing.length > 0 && !customer.id && (
            <label className="field"><span>Existing customer</span>
              <select className="input" value="" onChange={(e) => { const c = existing.find((x) => x.id === e.target.value); if (c) setCustomer(c) }}>
                <option value="">New customer…</option>
                {existing.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </label>
          )}
          <ProfileFields customer={customer} setCustomer={setCustomer} />
          <div className="form-actions">
            <button className="btn btn-primary" onClick={async () => (await saveCustomer()) && setStep(1)}>Continue</button>
          </div>
        </section>
      )}

      {step === 1 && (
        <section className="card form">
          <fieldset className="field">
            <legend>Which greetings does {customer.name} need?</legend>
            <div className="type-grid">
              {meta?.greeting_types.map((t) => (
                <label key={t.id} className={types.includes(t.id) ? 'type-card is-on' : 'type-card'}>
                  <input type="checkbox" checked={types.includes(t.id)}
                    onChange={(e) => setTypes(e.target.checked ? [...types, t.id] : types.filter((x) => x !== t.id))} />
                  <strong>{t.label}</strong>
                  <span>{t.description}</span>
                </label>
              ))}
            </div>
          </fieldset>
          {types.includes('holiday') && (
            <label className="field"><span>Holiday</span>
              <input className="input" value={holiday} onChange={(e) => setHoliday(e.target.value)} placeholder="e.g. Christmas Day (leave blank to keep it as a variable)" />
            </label>
          )}
          {llms.length > 0 ? (
            <>
              <div className="field-row">
                <label className="field"><span>AI writer</span>
                  <select className="input" value={llm} onChange={(e) => setLLM(e.target.value)}>
                    {llms.map((p) => <option key={p.id} value={p.id}>{p.label} ({p.model || p.type_label})</option>)}
                  </select>
                </label>
                <label className="field"><span>Options per greeting</span>
                  <select className="input" value={variants} onChange={(e) => setVariants(parseInt(e.target.value))}>
                    <option value={1}>1</option><option value={2}>2</option><option value={3}>3</option>
                  </select>
                </label>
              </div>
              <label className="field"><span>Anything else the writer should know?</span>
                <textarea className="input" rows={2} value={instructions} onChange={(e) => setInstructions(e.target.value)}
                  placeholder="e.g. Mention free quotes. Keep the main greeting under 20 seconds." />
              </label>
            </>
          ) : (
            <p className="note">No AI writer is set up, so you'll start from templates. Add one under <Link to="/providers">Providers</Link> to get drafts written from the company profile.</p>
          )}
          <div className="form-actions">
            <button className="btn btn-ghost" onClick={() => setStep(0)}>Back</button>
            <div className="spacer" />
            <button className="btn" onClick={useTemplates} disabled={!types.length}>Start from templates</button>
            {llms.length > 0 && (
              <button className="btn btn-primary" onClick={draftWithAI} disabled={busy || !types.length}>
                {busy ? <><Spinner small /> Writing drafts…</> : <><Icon name="sparkle" /> Draft with AI</>}
              </button>
            )}
          </div>
          {progress && <AIActivity progress={progress} />}
        </section>
      )}

      {step === 2 && (
        <section className="review">
          {fixes.length > 0 && (
            <div className="card">
              <VariableFixList fixes={fixes} onChange={setFixes} scopes={[{ customer_id: customer.id }]} scope={{ customer_id: customer.id }} onScope={() => {}} />
            </div>
          )}
          {drafts.map((d) => (
            <article key={d.key} className={d.include ? 'card draft' : 'card draft is-off'}>
              <header className="draft-head">
                <label className="check"><input type="checkbox" checked={d.include} onChange={(e) => setDrafts(drafts.map((x) => x.key === d.key ? { ...x, include: e.target.checked } : x))} />
                  <strong>{typeLabel(d.type)}</strong></label>
                <input className="input input-sm draft-title" value={d.title} onChange={(e) => setDrafts(drafts.map((x) => x.key === d.key ? { ...x, title: e.target.value } : x))} aria-label="Draft title" />
                <div className="spacer" />
                {llms.length > 0 && (
                  <button className="btn btn-sm" onClick={() => redraft(d)} disabled={d.busy}>
                    {d.busy ? <Spinner small /> : <Icon name="sparkle" />} Redraft
                  </button>
                )}
              </header>
              {d.progress && <AIActivity progress={d.progress} defaultOpen={false} />}
              {d.notes && <p className="note small">{d.notes}</p>}
              <ScriptEditor value={d.script} minRows={8} onChange={(v) => setDrafts(drafts.map((x) => x.key === d.key ? { ...x, script: v } : x))} />
            </article>
          ))}
          <div className="form-actions">
            <button className="btn btn-ghost" onClick={() => setStep(1)}>Back</button>
            <div className="spacer" />
            <button className="btn btn-primary" onClick={() => setStep(3)} disabled={!drafts.some((d) => d.include)}>
              Continue with {drafts.filter((d) => d.include).length}
            </button>
          </div>
        </section>
      )}

      {step === 3 && (
        <section className="card form">
          <div className="field-row">
            <label className="field"><span>Voice provider</span>
              <ProviderSelect providers={ttsProviders} value={tts} onChange={(p) => { setTtsProvider(p); setVoice('') }} />
            </label>
            <label className="field"><span>Voice</span>
              <VoicePicker provider={tts} value={voice} onChange={setVoice} placeholder={ttsProviders.find((p) => p.id === tts)?.default_voice || 'Default voice'} />
            </label>
          </div>
          <VoiceTest provider={tts} voice={voice} company={customer.name ?? ''} />
          {customer.id && <TargetPicker value={{ ...target, customer_id: customer.id }} hideCustomer
            onChange={(t) => setTarget({ ...t, customer_id: customer.id ?? '' })} newProjectHint="Phone greetings" />}
          <label className="check"><input type="checkbox" checked={generateNow} onChange={(e) => setGenerateNow(e.target.checked)} />
            Generate the audio straight away</label>
          <div className="form-actions">
            <button className="btn btn-ghost" onClick={() => setStep(2)}>Back</button>
            <div className="spacer" />
            <button className="btn btn-primary" onClick={create} disabled={busy || !tts}>
              {busy ? <Spinner small /> : null} Create {drafts.filter((d) => d.include).length} greeting{drafts.filter((d) => d.include).length === 1 ? '' : 's'}
            </button>
          </div>
        </section>
      )}
    </div>
  )
}

function VoiceTest({ provider, voice, company }: { provider: string; voice: string; company: string }) {
  const { fail } = useApp()
  const [busy, setBusy] = useState(false)
  return (
    <button className="btn btn-sm" disabled={!provider || busy} onClick={async () => {
      setBusy(true)
      try {
        const b = await api.testTTS(provider, voice || undefined, `Thank you for calling ${company || 'us'}. This is how this voice sounds.`)
        const a = new Audio(URL.createObjectURL(b))
        a.play()
      } catch (e) { fail(e) } finally { setBusy(false) }
    }}>{busy ? <Spinner small /> : <Icon name="play" />} Hear this voice</button>
  )
}

export function ProfileFields({ customer, setCustomer }: { customer: Partial<Customer>; setCustomer: (c: Partial<Customer>) => void }) {
  const p = customer.profile ?? emptyProfile()
  const set = (patch: Partial<Profile>) => setCustomer({ ...customer, profile: { ...p, ...patch } })
  const text = (key: keyof Profile, label: string, placeholder = '') => (
    <label className="field"><span>{label}</span>
      <input className="input" value={p[key]} placeholder={placeholder} onChange={(e) => set({ [key]: e.target.value })} />
    </label>
  )
  return (
    <>
      <div className="field-row">
        <label className="field"><span>Company name</span>
          <input className="input" autoFocus value={customer.name ?? ''} onChange={(e) => setCustomer({ ...customer, name: e.target.value })} placeholder="Acme Plumbing" />
        </label>
        <label className="field"><span>Reference</span>
          <input className="input" value={customer.reference ?? ''} onChange={(e) => setCustomer({ ...customer, reference: e.target.value })} placeholder="Account or ticket number" />
        </label>
      </div>
      <div className="field-row">
        {text('industry', 'Industry', 'Plumbing and heating')}
        {text('phone', 'Main phone', '555 123 4567')}
      </div>
      <div className="field-row">
        {text('website', 'Website', 'acmeplumbing.com')}
        {text('email', 'Email', 'hello@acmeplumbing.com')}
      </div>
      <div className="field-row">
        {text('address', 'Address')}
        {text('timezone', 'Time zone', 'America/Denver')}
      </div>
      <label className="field"><span>Business hours</span>
        <input className="input" value={p.business_hours} onChange={(e) => set({ business_hours: e.target.value })} placeholder="Monday to Friday, 8 am to 5 pm; Saturday 9 to 12" />
      </label>
      <label className="field"><span>Departments and menu options</span>
        <textarea className="input" rows={3} value={p.departments} onChange={(e) => set({ departments: e.target.value })} placeholder={'Sales - press 1\nService and repairs - press 2\nAccounts - press 3'} />
      </label>
      <div className="field-row">
        {text('tone', 'Tone', 'Warm and professional')}
        {text('language', 'Language', 'English')}
      </div>
      <label className="field"><span>Notes for the writer</span>
        <textarea className="input" rows={2} value={p.notes} onChange={(e) => set({ notes: e.target.value })} placeholder="24/7 emergency line: 555 999 0000. Family-owned since 1982." />
      </label>
    </>
  )
}
