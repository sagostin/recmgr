import { useEffect, useId, useRef, useState } from 'react'
import { Icon } from './ui'
import { VoiceAudition } from './VoiceAudition'
import { api, type Provider, type Voice } from '../api'

const cache = new Map<string, Promise<Voice[]>>()

export function useVoices(providerId: string) {
  const [voices, setVoices] = useState<Voice[]>([])
  const [error, setError] = useState('')
  useEffect(() => {
    if (!providerId) {
      setVoices([])
      return
    }
    let p = cache.get(providerId)
    if (!p) {
      p = api.voices(providerId)
      cache.set(providerId, p)
      p.catch(() => cache.delete(providerId))
    }
    let live = true
    setError('')
    p.then((v) => live && setVoices(v)).catch((e) => live && setError(e.message))
    return () => { live = false }
  }, [providerId])
  return { voices, error }
}

export function clearVoiceCache(id?: string) {
  if (id) cache.delete(id)
  else cache.clear()
}

const maxShown = 80

// Voice combobox. Shows the chosen voice's name; focus it to search the provider's voices by
// name, language or ID, see the chosen voice's ID, or paste any voice ID that isn't listed.
export function VoicePicker({ provider, value, onChange, placeholder, compact, providerLabel, speed, sampleText }: {
  provider: string
  value: string
  onChange: (v: string) => void
  placeholder?: string
  compact?: boolean
  providerLabel?: string
  speed?: number
  sampleText?: string // words to hear each voice say in the audition
}) {
  const [audition, setAudition] = useState(false)
  const listId = useId()
  const { voices, error } = useVoices(provider)
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const match = voices.find((v) => v.id === value)
  const unknown = !!value && voices.length > 0 && !match

  const q = query.trim().toLowerCase()
  const found = q
    ? voices.filter((v) => `${v.name} ${v.id} ${v.language ?? ''} ${v.gender ?? ''} ${v.description ?? ''}`.toLowerCase().includes(q))
    : voices
  const shown = found.slice(0, maxShown)
  // Options: the default (when one is set), the listed voices, and the typed text as a custom ID.
  type Opt = { kind: 'default' } | { kind: 'voice'; v: Voice } | { kind: 'custom'; id: string }
  const opts: Opt[] = [
    ...(value && !q ? [{ kind: 'default' } as Opt] : []),
    ...shown.map((v) => ({ kind: 'voice', v }) as Opt),
    ...(q && !voices.some((v) => v.id === query.trim()) ? [{ kind: 'custom', id: query.trim() } as Opt] : []),
  ]
  useEffect(() => setActive(0), [query, open])
  useEffect(() => {
    list.current?.querySelector<HTMLElement>(`[data-i="${active}"]`)?.scrollIntoView({ block: 'nearest' })
  }, [active])

  const pick = (o: Opt) => {
    const next = o.kind === 'default' ? '' : o.kind === 'voice' ? o.v.id : o.id
    setOpen(false)
    setQuery('')
    if (next !== value) onChange(next)
    input.current?.blur()
  }
  const close = () => { setOpen(false); setQuery('') }

  const shownText = match ? match.name : value
  return (
    <span className={compact ? 'voice-picker is-compact' : 'voice-picker'}>
      <span className="vp-box">
        <input
          ref={input}
          className={(compact ? 'input input-sm' : 'input') + (unknown ? ' is-warn' : '')}
          role="combobox"
          aria-expanded={open}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={open && opts[active] ? `${listId}-${active}` : undefined}
          value={open ? query : shownText}
          placeholder={open ? (shownText ? `${shownText}: type to search or paste an ID` : 'Search voices or paste an ID') : (placeholder ?? 'Default voice')}
          title={error || (match ? `${describe(match)}\nID: ${match.id}` : unknown ? `Voice ID ${value} is not in this provider's voice list` : undefined)}
          onFocus={() => setOpen(true)}
          onClick={() => setOpen(true)}
          onBlur={close}
          onChange={(e) => { setQuery(e.target.value); setOpen(true) }}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') { e.preventDefault(); setOpen(true); setActive((a) => Math.min(a + 1, opts.length - 1)) }
            else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(a - 1, 0)) }
            else if (e.key === 'Enter') { e.preventDefault(); if (open && opts[active]) pick(opts[active]) }
            else if (e.key === 'Escape' && open) { e.stopPropagation(); close(); input.current?.blur() }
          }}
        />
        {open && (
          <div className="vp-pop" onMouseDown={(e) => e.preventDefault()}>
            {value && (
              <div className="vp-current">
                <span className="muted small">Selected</span>
                <strong>{match ? match.name : 'Custom voice ID'}</strong>
                <code className="vp-id" title="Voice ID">{value}</code>
                <button type="button" className="link-btn small" onClick={() => navigator.clipboard?.writeText(value)}>Copy ID</button>
              </div>
            )}
            <ul className="vp-list" id={listId} role="listbox" ref={list}>
              {opts.map((o, i) => (
                <li key={o.kind === 'voice' ? o.v.id : o.kind} id={`${listId}-${i}`} data-i={i} role="option" aria-selected={i === active}
                  className={'vp-opt' + (i === active ? ' is-active' : '') + (o.kind === 'voice' && o.v.id === value ? ' is-chosen' : '')}
                  onMouseEnter={() => setActive(i)} onClick={() => pick(o)}>
                  {o.kind === 'default' && <span className="vp-name">{placeholder ?? 'Default voice'}</span>}
                  {o.kind === 'voice' && <>
                    <span className="vp-name">{o.v.name}{o.v.id === value && <Icon name="check" />}</span>
                    {[o.v.language, o.v.gender].some(Boolean) && <span className="vp-meta">{[o.v.language, o.v.gender].filter(Boolean).join(' · ')}</span>}
                    {o.v.name !== o.v.id && <code className="vp-id">{o.v.id}</code>}
                  </>}
                  {o.kind === 'custom' && <span className="vp-name">Use <code className="vp-id">{o.id}</code> as a custom voice ID</span>}
                </li>
              ))}
              {!opts.length && <li className="vp-empty muted small">{provider ? (voices.length ? 'No voices match' : 'No voice list; type a voice ID') : 'Choose a voice provider first'}</li>}
            </ul>
            {found.length > maxShown && <div className="vp-more muted small">{found.length - maxShown} more; type to narrow the list</div>}
            {error && <div className="vp-more error-text">Couldn't load voices: {error}</div>}
          </div>
        )}
      </span>
      <button type="button" className={compact ? 'btn-icon btn-xs vp-hear' : 'btn btn-sm btn-ghost vp-hear'} disabled={!provider}
        onClick={() => setAudition(true)} title="Hear and compare this provider's voices" aria-label="Hear voices">
        <Icon name="wave" size={compact ? 12 : 16} />{!compact && ' Hear voices'}
      </button>
      {audition && (
        <VoiceAudition provider={provider} providerLabel={providerLabel} value={value} speed={speed} scriptText={sampleText}
          canPick onPick={onChange} onClose={() => setAudition(false)} />
      )}
      {!compact && match && match.name !== match.id && <span className="hint">{[match.language, match.gender].filter(Boolean).join(' · ')}</span>}
      {unknown && !open && <span className="hint warn" title="It may have been deleted or replaced, or be a voice from a shared library">Not in this provider's voices</span>}
    </span>
  )
}

function describe(v: Voice) {
  return [v.name, v.language, v.gender].filter(Boolean).join(' · ')
}

export function ProviderSelect({ providers, value, onChange, allowEmpty, emptyLabel = 'Greeting default', compact }: {
  providers: Provider[]
  value: string
  onChange: (v: string) => void
  allowEmpty?: boolean
  emptyLabel?: string
  compact?: boolean
}) {
  const known = providers.some((p) => p.id === value)
  return (
    <select className={compact ? 'input input-sm' : 'input'} value={value} onChange={(e) => onChange(e.target.value)}>
      {allowEmpty && <option value="">{emptyLabel}</option>}
      {!known && value && <option value={value}>{value} (missing)</option>}
      {providers.map((p) => (
        <option key={p.id} value={p.id} disabled={!p.ready}>
          {p.label}{p.ready ? '' : ` (${p.problem ?? 'unavailable'})`}
        </option>
      ))}
    </select>
  )
}
