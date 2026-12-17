import { useEffect, useId, useState } from 'react'
import { api, suggestedTags, type TagCount } from '../api'
import { useApp } from '../context'
import { Icon } from './ui'

let tagCache: Promise<TagCount[]> | null = null
export const invalidateTags = () => { tagCache = null }

function useKnownTags() {
  const { meta } = useApp()
  const [known, setKnown] = useState<string[]>([])
  useEffect(() => {
    if (!tagCache) tagCache = api.tags().catch(() => [])
    tagCache.then((t) => {
      const used = t.map((x) => x.tag)
      setKnown(Array.from(new Set([...used, ...suggestedTags(meta?.greeting_types)])))
    })
  }, [meta])
  return known
}

export function normalizeTag(t: string) {
  return t.trim().replace(/^#/, '').toLowerCase().split(/\s+/).join('-').replace(/^-+|-+$/g, '').slice(0, 32)
}

export function TagList({ tags, onClick, active }: { tags: string[]; onClick?: (t: string) => void; active?: string }) {
  if (!tags.length) return null
  return (
    <span className="tags">
      {tags.map((t) => onClick
        ? <button key={t} className={t === active ? 'tag-chip is-on' : 'tag-chip'} onClick={(e) => { e.stopPropagation(); onClick(t) }}>{t}</button>
        : <span key={t} className="tag-chip">{t}</span>)}
    </span>
  )
}

// Editable tag chips. Enter or comma adds; Backspace on empty removes the last.
export function TagInput({ value, onChange, readOnly }: { value: string[]; onChange: (tags: string[]) => void; readOnly?: boolean }) {
  const id = useId()
  const known = useKnownTags()
  const [draft, setDraft] = useState('')
  const add = (raw: string) => {
    const t = normalizeTag(raw)
    setDraft('')
    if (t && !value.includes(t)) {
      onChange([...value, t])
      invalidateTags()
    }
  }
  if (readOnly) return <TagList tags={value} />
  return (
    <span className="tag-input">
      {value.map((t) => (
        <span key={t} className="tag-chip">
          {t}
          <button aria-label={`Remove tag ${t}`} onClick={() => onChange(value.filter((x) => x !== t))}><Icon name="x" size={10} /></button>
        </span>
      ))}
      <input list={id} value={draft} placeholder={value.length ? 'Add tag' : 'Add tags, e.g. after-hours'} aria-label="Add tag"
        onChange={(e) => {
          const v = e.target.value
          // Picking from the suggestion list fills the whole value at once.
          if (known.includes(v)) add(v)
          else setDraft(v)
        }}
        onKeyDown={(e) => {
          if ((e.key === 'Enter' || e.key === ',') && draft.trim()) { e.preventDefault(); add(draft) }
          if (e.key === 'Backspace' && !draft && value.length) onChange(value.slice(0, -1))
        }}
        onBlur={() => draft.trim() && add(draft)} />
      <datalist id={id}>
        {known.filter((t) => !value.includes(t)).map((t) => <option key={t} value={t} />)}
      </datalist>
    </span>
  )
}

// A row of tag filters for lists.
export function TagFilter({ tags, active, onChange }: { tags: string[]; active: string; onChange: (t: string) => void }) {
  if (!tags.length) return null
  return (
    <div className="tag-filter" role="group" aria-label="Filter by tag">
      <button className={!active ? 'tag-chip is-on' : 'tag-chip'} onClick={() => onChange('')}>All</button>
      {tags.map((t) => (
        <button key={t} className={t === active ? 'tag-chip is-on' : 'tag-chip'} onClick={() => onChange(t === active ? '' : t)}>{t}</button>
      ))}
    </div>
  )
}
