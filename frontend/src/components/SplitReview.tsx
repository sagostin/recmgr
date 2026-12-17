import type { ImportLine, PlanGreeting, SplitPlan } from '../api'
import { useApp } from '../context'
import { Icon } from './ui'

// Shows variable values as the {{names}} they will become, longest value first.
function preview(text: string, vars: PlanGreeting['variables']) {
  let out = text
  for (const v of [...vars].sort((a, b) => b.value.length - a.value.length)) {
    if (v.value) out = out.split(v.value).join(`{{${v.name}}}`)
  }
  return out
}

// Review and adjust how an import will be split into greetings before importing.
export function SplitReview({ lines, plan, onChange }: { lines: ImportLine[]; plan: SplitPlan; onChange: (p: SplitPlan) => void }) {
  const { meta } = useApp()
  const gs = plan.greetings
  const set = (next: PlanGreeting[]) => onChange({ ...plan, greetings: next })
  const patch = (i: number, p: Partial<PlanGreeting>) => set(gs.map((g, j) => j === i ? { ...g, ...p } : g))
  const endOf = (i: number) => i + 1 < gs.length ? gs[i + 1].start : lines.length

  const merge = (i: number) => {
    const prev = gs[i - 1], g = gs[i]
    const vars = [...prev.variables, ...g.variables.filter((v) => !prev.variables.some((p) => p.name === v.name))]
    const merged = { ...prev, sections: [...prev.sections, ...g.sections], block_starts: [...prev.block_starts, ...g.block_starts], variables: vars,
      notes: [prev.notes, g.notes].filter(Boolean).join(' ') }
    set([...gs.slice(0, i - 1), merged, ...gs.slice(i + 1)])
  }
  const splitAt = (i: number, si: number) => {
    const g = gs[i], sec = g.sections[si]
    const head = { ...g, sections: g.sections.slice(0, si), block_starts: g.block_starts.filter((b) => b < sec.start) }
    const tail: PlanGreeting = { name: sec.title || 'New greeting', type: g.type, start: sec.start, notes: '', include: true,
      sections: g.sections.slice(si), block_starts: g.block_starts.filter((b) => b >= sec.start), variables: [...g.variables] }
    set([...gs.slice(0, i), head, tail, ...gs.slice(i + 1)])
  }

  return (
    <div className="split-review">
      {gs.map((g, i) => {
        const end = endOf(i)
        const blocks = g.block_starts.filter((b) => b >= g.start && b < end)
        return (
          <article key={`${g.start}-${i}`} className={g.include ? 'card split-greeting' : 'card split-greeting is-off'}>
            <header className="draft-head">
              <input type="checkbox" checked={g.include} onChange={(e) => patch(i, { include: e.target.checked })} aria-label={`Import ${g.name}`} />
              <input className="input input-sm draft-title" value={g.name} onChange={(e) => patch(i, { name: e.target.value })} aria-label="Greeting name" />
              <select className="input input-sm split-type" value={g.type} onChange={(e) => patch(i, { type: e.target.value })} aria-label="Greeting type">
                {meta?.greeting_types.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}
                <option value="other">Other</option>
                {g.type && g.type !== 'other' && !meta?.greeting_types.some((t) => t.id === g.type) && <option value={g.type}>{g.type}</option>}
              </select>
              <span className="muted small">{blocks.length} block{blocks.length === 1 ? '' : 's'}</span>
              <div className="spacer" />
              {i > 0 && <button className="btn btn-sm btn-ghost" onClick={() => merge(i)} title="Join this greeting onto the one above">Merge with previous</button>}
            </header>
            {g.notes && <p className="note small">{g.notes}</p>}
            {g.variables.length > 0 && (
              <div className="split-vars">
                <span className="muted small">Variables</span>
                {g.variables.map((v) => (
                  <span key={v.name} className="split-var" title={`"${v.value}" becomes {{${v.name}}}`}>
                    <code>{`{{${v.name}}}`}</code> {v.value}
                    <button className="btn-icon btn-xs" aria-label={`Keep "${v.value}" as text`} title="Keep as text"
                      onClick={() => patch(i, { variables: g.variables.filter((x) => x.name !== v.name) })}><Icon name="x" size={12} /></button>
                  </span>
                ))}
              </div>
            )}
            {g.sections.map((s, si) => {
              const sEnd = si + 1 < g.sections.length ? g.sections[si + 1].start : end
              const sb = blocks.filter((b) => b >= s.start && b < sEnd)
              return (
                <div key={s.start} className="split-section">
                  <div className="split-section-head">
                    <span className="muted">#</span>
                    <input className="input input-sm" value={s.title} placeholder="Untitled section"
                      onChange={(e) => patch(i, { sections: g.sections.map((x, k) => k === si ? { ...x, title: e.target.value } : x) })} aria-label="Section title" />
                    {si > 0 && <button className="btn btn-sm btn-ghost" onClick={() => splitAt(i, si)} title="Import this section and the ones after it as a separate greeting">Make its own greeting</button>}
                  </div>
                  <ol className="split-blocks">
                    {sb.map((b, bi) => {
                      const bEnd = bi + 1 < sb.length ? sb[bi + 1] : sEnd
                      const ls = lines.slice(b, bEnd)
                      const pause = ls[0]?.pause_ms
                      return <li key={b} className={pause ? 'is-pause' : ''}>{pause ? `[pause ${pause / 1000}s]` : preview(ls.map((l) => l.text.trim()).join(' '), g.variables)}</li>
                    })}
                  </ol>
                </div>
              )
            })}
          </article>
        )
      })}
    </div>
  )
}
