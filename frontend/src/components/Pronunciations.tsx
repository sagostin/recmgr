import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type PronScope, type Pronunciation, type Provider, type VariableFix, type WritingRule } from '../api'
import { useAuth } from '../auth'
import { useApp } from '../context'
import { ProviderSelect } from './VoicePicker'
import { Icon, Modal, Spinner } from './ui'

const listenKey = 'pronunciation-listen-provider'

type Level = 'greeting' | 'project' | 'customer' | 'shared'
const levelOf = (p: Pronunciation): Level => p.greeting_id ? 'greeting' : p.project_id ? 'project' : p.customer_id ? 'customer' : 'shared'
const scopeLevel = (s: PronScope): Level => s.greeting_id ? 'greeting' : s.project_id ? 'project' : s.customer_id ? 'customer' : 'shared'
const levelName: Record<Level, string> = { greeting: 'This greeting', project: 'Project', customer: 'Customer', shared: 'Shared (Speech rules)' }
const ownHelp: Record<Level, string> = {
  greeting: 'Only this greeting. Wins over its project, customer and shared entries for the same word.',
  project: 'Every greeting in this project. Wins over the customer and shared entries; a greeting can still override it.',
  customer: "Every one of this customer's greetings. Wins over shared entries; a project or greeting can still override it.",
  shared: 'Swapped into every greeting just before it is sent to a voice; the AI writer is told about them too. Customers, projects and greetings can add their own, which win for the same word.',
}

export type FixPick = VariableFix & { on: boolean }

// mergeFixes adds newly proposed variable fixes to a list, one per word, ticked.
export const mergeFixes = (have: FixPick[], add: VariableFix[]): FixPick[] => {
  const seen = new Set(have.map((f) => f.word.toLowerCase()))
  return [...have, ...add.filter((f) => !seen.has(f.word.toLowerCase())).map((f) => ({ ...f, on: true }))]
}

// saveFixes saves the ticked fixes as pronunciations in one list and returns how many were saved.
export async function saveFixes(fixes: FixPick[], scope: PronScope, fail: (e: unknown) => void): Promise<number> {
  let n = 0
  for (const f of fixes.filter((f) => f.on)) {
    try {
      await api.savePronunciation({ word: f.word, say_as: f.say_as, match_case: false, customer_id: scope.customer_id ?? null, project_id: scope.project_id ?? null, greeting_id: scope.greeting_id ?? null })
      n++
    } catch (e) {
      fail(e)
    }
  }
  return n
}

// VariableFixList shows the pronunciations the AI writer proposes for variable values, so the
// script keeps {{variables}} while the voice reads their values properly.
export function VariableFixList({ fixes, onChange, scopes, scope, onScope }: {
  fixes: FixPick[]
  onChange: (f: FixPick[]) => void
  scopes: PronScope[]
  scope: PronScope
  onScope: (s: PronScope) => void
}) {
  if (!fixes.length) return null
  const on = fixes.filter((f) => f.on).length
  return (
    <div className="var-fixes">
      <div className="var-fixes-head">
        <strong>Fix how variables are read</strong>
        {scopes.length > 1 && (
          <label className="field-inline">Save to
            <select className="input input-sm" value={scopeLevel(scope)} onChange={(e) => onScope(scopes.find((s) => scopeLevel(s) === e.target.value) ?? scope)}>
              {scopes.map((s) => <option key={scopeLevel(s)} value={scopeLevel(s)}>{levelName[scopeLevel(s)]}</option>)}
            </select>
          </label>
        )}
      </div>
      <p className="muted small">The script keeps the {'{{variables}}'}; these pronunciations make the voice read their values properly. {on ? `${on} will be saved` : 'None will be saved'} when you use the draft.</p>
      {fixes.map((f, i) => (
        <label className="check var-fix" key={f.word}>
          <input type="checkbox" checked={f.on} onChange={(e) => onChange(fixes.map((x, j) => j === i ? { ...x, on: e.target.checked } : x))} />
          <span><code>{`{{${f.variable}}}`}</code> {f.word !== f.value && <span className="muted">{f.value}: </span>}
            <strong>{f.word}</strong> → <input className="input input-sm" value={f.say_as} aria-label={`Say ${f.word} as`}
              onChange={(e) => onChange(fixes.map((x, j) => j === i ? { ...x, say_as: e.target.value } : x))} /></span>
        </label>
      ))}
    </div>
  )
}

// Editable list of pronunciation overrides at one level (shared, a customer, a project or a
// greeting), with the entries it inherits from the levels above shown read-only.
// The words are swapped for their "say as" text just before each block is sent to a voice.
export function PronunciationList({ scope = {}, onChanged, onCount }: {
  scope?: PronScope
  onChanged?: () => void
  onCount?: (own: number, total: number) => void
}) {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const level = scopeLevel(scope)
  const [all, setAll] = useState<Pronunciation[] | null>(null)
  const [draft, setDraft] = useState({ word: '', say_as: '', match_case: false })
  const [tts, setTTS] = useState<Provider[]>([])
  const [listen, setListen] = useState(() => localStorage.getItem(listenKey) ?? '')
  const [playing, setPlaying] = useState('')
  const key = JSON.stringify(scope)

  const load = () => api.pronunciations(scope).then(setAll).catch(fail)
  useEffect(() => { load() }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!canEdit) return
    api.providers('tts').then((ps) => {
      setTTS(ps)
      if (!ps.some((p) => p.id === listen && p.ready)) {
        const first = ps.find((p) => p.ready && p.type !== 'tone' && p.type !== 'espeak') ?? ps.find((p) => p.ready)
        if (first) setListen(first.id)
      }
    }).catch(() => {})
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const rows = all?.filter((p) => levelOf(p) === level) ?? null
  const inherited = all?.filter((p) => levelOf(p) !== level) ?? []
  useEffect(() => { if (all) onCount?.(rows!.length, all.length) }, [all]) // eslint-disable-line react-hooks/exhaustive-deps
  // The first entry for a word wins (the list comes narrowest level first).
  const winner = new Map<string, string>()
  all?.forEach((p) => { if (!winner.has(p.word.toLowerCase())) winner.set(p.word.toLowerCase(), p.id) })

  const own: Partial<Pronunciation> = {
    customer_id: level === 'customer' ? scope.customer_id : null,
    project_id: level === 'project' ? scope.project_id : null,
    greeting_id: level === 'greeting' ? scope.greeting_id : null,
  }
  const save = async (p: Partial<Pronunciation>) => {
    try {
      const saved = await api.savePronunciation({ ...p, ...own })
      setAll((rs) => rs && (p.id ? rs.map((r) => r.id === saved.id ? saved : r) : [saved, ...rs]))
      onChanged?.()
      return true
    } catch (e) { fail(e); load(); return false }
  }
  const add = async () => {
    if (await save(draft)) setDraft({ word: '', say_as: '', match_case: false })
  }
  const hear = async (key: string, text: string) => {
    if (!listen || !text.trim()) return
    localStorage.setItem(listenKey, listen)
    setPlaying(key)
    try {
      const a = new Audio(URL.createObjectURL(await api.testTTS(listen, undefined, text)))
      a.onended = () => setPlaying('')
      await a.play()
    } catch (e) { fail(e); setPlaying('') }
  }
  const edit = (id: string, patch: Partial<Pronunciation>) => setAll((rs) => rs && rs.map((r) => r.id === id ? { ...r, ...patch } : r))
  // Listening makes a test recording, which only editors may do.
  const play = (k: string, text: string, label: string) => canEdit && (
    <button className="btn-icon" title="Listen" aria-label={`Listen to ${label}`} disabled={!listen || !text} onClick={() => hear(k, text)}>
      {playing === k ? <Spinner small /> : <Icon name="play" />}
    </button>
  )

  return (
    <div className="pron">
      <p className="muted">
        {ownHelp[level]}
        {level === 'shared' && ' Changing an entry marks affected audio as out of date.'}
        {level !== 'shared' && <> Shared entries live on the <Link to="/speech">Speech rules</Link> page.</>}
      </p>
      {canEdit && <div className="pron-listen">
        <span className="muted">Listen with</span>
        <ProviderSelect providers={tts} value={listen} onChange={setListen} compact />
      </div>}
      {!rows ? <Spinner /> : (
        <table className="table pron-table">
          <thead><tr><th>Word or phrase</th><th>Say it as</th><th title="Only match this exact capitalisation">Match case</th><th /></tr></thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id}>
                <td>{canEdit ? <input className="input input-sm" value={r.word} onChange={(e) => edit(r.id, { word: e.target.value })} onBlur={() => save(r)} aria-label="Word" /> : r.word}</td>
                <td>{canEdit ? <input className="input input-sm" value={r.say_as} onChange={(e) => edit(r.id, { say_as: e.target.value })} onBlur={() => save(r)} aria-label="Say it as" /> : r.say_as}</td>
                <td><input type="checkbox" checked={r.match_case} disabled={!canEdit} onChange={(e) => { const n = { ...r, match_case: e.target.checked }; edit(r.id, n); save(n) }} aria-label="Match case" /></td>
                <td className="cell-actions">
                  {play(r.id, r.say_as, r.word)}
                  {canEdit && <button className="btn-icon" title="Delete" aria-label={`Delete ${r.word}`} onClick={async () => {
                    try { await api.deletePronunciation(r.id); setAll((rs) => rs && rs.filter((x) => x.id !== r.id)); onChanged?.(); toast('Removed') } catch (e) { fail(e) }
                  }}><Icon name="trash" /></button>}
                </td>
              </tr>
            ))}
            {canEdit && (
              <tr className="pron-new">
                <td><input className="input input-sm" value={draft.word} placeholder="e.g. Nguyen" onChange={(e) => setDraft({ ...draft, word: e.target.value })} aria-label="New word" /></td>
                <td><input className="input input-sm" value={draft.say_as} placeholder="e.g. win" onChange={(e) => setDraft({ ...draft, say_as: e.target.value })}
                  onKeyDown={(e) => { if (e.key === 'Enter') add() }} aria-label="New say it as" /></td>
                <td><input type="checkbox" checked={draft.match_case} onChange={(e) => setDraft({ ...draft, match_case: e.target.checked })} aria-label="New match case" /></td>
                <td className="cell-actions">
                  {play('new', draft.say_as, 'new entry')}
                  <button className="btn btn-sm" disabled={!draft.word.trim() || !draft.say_as.trim()} onClick={add}><Icon name="plus" /> Add</button>
                </td>
              </tr>
            )}
            {!canEdit && rows.length === 0 && <tr><td colSpan={4} className="muted">No entries yet.</td></tr>}
          </tbody>
        </table>
      )}
      {inherited.length > 0 && (
        <details className="pron-inherited">
          <summary>Also applies here: {inherited.length} {inherited.length === 1 ? 'entry' : 'entries'} from {
            [...new Set(inherited.map(levelOf))].map((l) => levelName[l].toLowerCase()).join(', ')}</summary>
          <table className="table pron-table">
            <thead><tr><th>Word or phrase</th><th>Say it as</th><th>From</th><th /></tr></thead>
            <tbody>
              {inherited.map((r) => {
                const overridden = winner.get(r.word.toLowerCase()) !== r.id
                return (
                  <tr key={r.id} className={overridden ? 'is-overridden' : undefined} title={overridden ? 'Overridden by a narrower entry for the same word' : undefined}>
                    <td>{r.word}</td>
                    <td>{r.say_as}{overridden && <span className="muted small"> (overridden)</span>}</td>
                    <td className="muted small">{levelName[levelOf(r)]}</td>
                    <td className="cell-actions">{play(r.id, r.say_as, r.word)}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </details>
      )}
    </div>
  )
}

// A button that shows how many pronunciations apply at a level and opens its list.
export function PronunciationsButton({ scope, what, onChanged, className = 'btn btn-ghost' }: {
  scope: PronScope
  what: string // "Acme", "the Holiday project": for the dialog title
  onChanged?: () => void
  className?: string
}) {
  const [open, setOpen] = useState(false)
  const [count, setCount] = useState<[number, number] | null>(null)
  const key = JSON.stringify(scope)
  useEffect(() => {
    const level = scopeLevel(scope)
    api.pronunciations(scope).then((all) => setCount([all.filter((p) => levelOf(p) === level).length, all.length])).catch(() => {})
  }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <>
      <button className={className} onClick={() => setOpen(true)} title={count ? `${count[0]} here, ${count[1]} in effect including inherited entries` : undefined}>
        <Icon name="speech" /> Pronunciations{count && count[0] > 0 ? ` (${count[0]})` : ''}
      </button>
      {open && (
        <Modal title={`Pronunciations for ${what}`} wide onClose={() => setOpen(false)}>
          <PronunciationList scope={scope} onChanged={onChanged} onCount={(own, total) => setCount([own, total])} />
        </Modal>
      )}
    </>
  )
}

// Starting points for common things voices read badly.
const suggestedRules = [
  'Write website addresses the way they are said, for example "acme dot com", not "acme.com" or "www.acme.com".',
  'Write email addresses the way they are said, for example "info at acme dot com".',
  'Write street words in full: Street, Avenue, Road, Boulevard, Drive, Suite, North, South. Never St, Ave, Rd, Blvd, Dr, Ste, N or S.',
  'Write house and suite numbers the way people say them, for example "twelve thirty-four Main Street" for 1234 Main Street.',
  'Write times so they read naturally, for example "nine A M to five thirty P M", never "9:00am-5:30pm".',
  'Write days and months in full, for example "Monday to Friday", never "Mon-Fri".',
  'Write phone and extension numbers digit by digit, grouped with commas, for example "five five five, one two three, four five six seven".',
  'Do not use symbols such as &, %, #, / or @. Write them as words.',
]

// Instructions for the AI writer, shared or tied to particular voice providers.
export function WritingRuleList() {
  const { fail, toast } = useApp()
  const { canEdit } = useAuth()
  const [rules, setRules] = useState<WritingRule[] | null>(null)
  const [tts, setTTS] = useState<Provider[]>([])
  const [draft, setDraft] = useState('')

  useEffect(() => {
    api.writingRules().then(setRules).catch(fail)
    api.providers('tts').then((ps) => setTTS(ps.filter((p) => p.type !== 'tone'))).catch(() => {})
  }, [fail])

  const save = async (r: Partial<WritingRule>) => {
    try {
      const saved = await api.saveWritingRule(r)
      setRules((rs) => rs && (r.id ? rs.map((x) => x.id === saved.id ? saved : x) : [...rs, saved]))
      return true
    } catch (e) { fail(e); api.writingRules().then(setRules).catch(() => {}); return false }
  }
  const edit = (id: string, patch: Partial<WritingRule>) => setRules((rs) => rs && rs.map((x) => x.id === id ? { ...x, ...patch } : x))
  const toggleProvider = (r: WritingRule, id: string) => {
    const providers = r.providers.includes(id) ? r.providers.filter((p) => p !== id) : [...r.providers, id]
    edit(r.id, { providers })
    save({ ...r, providers })
  }
  const missing = suggestedRules.filter((t) => !rules?.some((r) => r.instruction === t))
  const addSuggested = async () => {
    for (const instruction of missing) await save({ instruction, providers: [], enabled: true })
    toast(`Added ${missing.length} suggested rule${missing.length === 1 ? '' : 's'}`)
  }

  if (!rules) return <Spinner />
  return (
    <div className="rules">
      <p className="muted">The AI writer follows these when it drafts, revises or fixes a script for speech, so voices read websites, addresses and numbers properly. A rule with no voices picked applies to all of them.</p>
      {rules.map((r) => (
        <div key={r.id} className={r.enabled ? 'card rule' : 'card rule is-off'}>
          {canEdit
            ? <textarea className="input" rows={2} value={r.instruction} onChange={(e) => edit(r.id, { instruction: e.target.value })} onBlur={() => save(r)} aria-label="Rule" />
            : <p>{r.instruction}</p>}
          <div className="rule-foot">
            <span className="muted">For</span>
            <button className={r.providers.length === 0 ? 'tag-chip is-on' : 'tag-chip'} disabled={!canEdit}
              onClick={() => { edit(r.id, { providers: [] }); save({ ...r, providers: [] }) }}>All voices</button>
            {tts.map((p) => (
              <button key={p.id} className={r.providers.includes(p.id) ? 'tag-chip is-on' : 'tag-chip'} disabled={!canEdit} onClick={() => toggleProvider(r, p.id)}>{p.label}</button>
            ))}
            {r.providers.filter((id) => !tts.some((p) => p.id === id)).map((id) => (
              <button key={id} className="tag-chip is-on" disabled={!canEdit} onClick={() => toggleProvider(r, id)} title="This provider no longer exists">{id} (missing)</button>
            ))}
            <div className="spacer" />
            <label className="check"><input type="checkbox" checked={r.enabled} disabled={!canEdit}
              onChange={(e) => { const n = { ...r, enabled: e.target.checked }; edit(r.id, n); save(n) }} /> On</label>
            {canEdit && <button className="btn-icon" title="Delete" aria-label="Delete rule" onClick={async () => {
              try { await api.deleteWritingRule(r.id); setRules((rs) => rs && rs.filter((x) => x.id !== r.id)) } catch (e) { fail(e) }
            }}><Icon name="trash" /></button>}
          </div>
        </div>
      ))}
      {rules.length === 0 && !canEdit && <p className="muted">No rules yet.</p>}
      {canEdit && (
        <div className="rule-new">
          <textarea className="input" rows={2} value={draft} placeholder='e.g. Say "Saint" for St. in church names.' onChange={(e) => setDraft(e.target.value)} aria-label="New rule" />
          <div className="rule-foot">
            <button className="btn btn-sm" disabled={!draft.trim()} onClick={async () => { if (await save({ instruction: draft, providers: [], enabled: true })) setDraft('') }}><Icon name="plus" /> Add rule</button>
            {missing.length > 0 && <button className="btn btn-sm btn-ghost" onClick={addSuggested}><Icon name="sparkle" /> Add {missing.length} suggested rule{missing.length === 1 ? '' : 's'}</button>}
          </div>
        </div>
      )}
    </div>
  )
}

export function SpeechPage() {
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1>Speech rules</h1>
          <p className="muted">Help the voices read scripts properly: rules the AI writer follows, and words swapped just before audio is made.</p>
        </div>
      </header>
      <h2 className="section-title">Writing rules</h2>
      <WritingRuleList />
      <h2 className="section-title">Pronunciations</h2>
      <PronunciationList />
    </div>
  )
}
