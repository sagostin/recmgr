import { useEffect, useMemo, useState } from 'react'
import { createPortal } from 'react-dom'
import { api, sampleUrl, type Voice } from '../api'
import { useApp } from '../context'
import { Icon, Modal, Spinner } from './ui'
import { useVoices } from './VoicePicker'

const maxSample = 300 // as on the server
const maxShown = 150

// Samples fetched this session, by URL, so replaying one never waits.
const blobs = new Map<string, string>()

// Favourite voices, per provider, kept in this browser.
const favKey = (provider: string) => `voice-favourites:${provider}`
function loadFavs(provider: string): Set<string> {
  try { return new Set(JSON.parse(localStorage.getItem(favKey(provider)) ?? '[]')) } catch { return new Set() }
}

// The opening of a script line, cut at a sentence end where one falls in reach.
export function sampleFrom(text: string | undefined) {
  const t = (text ?? '').replace(/\[[^\]]*\]/g, ' ').replace(/\s+/g, ' ').trim()
  if (t.length <= maxSample) return t
  const cut = t.slice(0, maxSample)
  const end = Math.max(cut.lastIndexOf('. '), cut.lastIndexOf('? '), cut.lastIndexOf('! '))
  return end > 80 ? cut.slice(0, end + 1) : cut.slice(0, cut.lastIndexOf(' ')).trim()
}

type Source = 'standard' | 'script' | 'custom'

// VoiceAudition lists a provider's voices to hear side by side. Samples are
// made once on the server and kept, so a voice anyone has heard plays at once
// and without spending credits again.
export function VoiceAudition({ provider, providerLabel, value, speed = 1, scriptText, canPick, onPick, onClose }: {
  provider: string
  providerLabel?: string
  value: string
  speed?: number
  scriptText?: string // the greeting's own words, to hear them in each voice
  canPick: boolean
  onPick: (voice: string) => void
  onClose: () => void
}) {
  const { fail, play, player, stop } = useApp()
  const { voices: listed, error } = useVoices(provider)
  const script = sampleFrom(scriptText)
  const [source, setSource] = useState<Source>(script ? 'script' : 'standard')
  const [custom, setCustom] = useState('')
  const [query, setQuery] = useState('')
  const [language, setLanguage] = useState('')
  const [gender, setGender] = useState('')
  const [favOnly, setFavOnly] = useState(false)
  const [favs, setFavs] = useState(() => loadFavs(provider))
  const [favsAtOpen] = useState(favs)
  const [cached, setCached] = useState<Set<string>>(new Set())
  const [loading, setLoading] = useState<string | null>(null) // voice id being made
  const [failed, setFailed] = useState<Record<string, string>>({})
  const [added, setAdded] = useState<string[]>([])
  const [newId, setNewId] = useState('')

  // The listed voices, plus any the list lacks: the current one, starred ones
  // and IDs typed here. Some keys can't list voices at all, yet can speak.
  const voices = useMemo(() => {
    const known = new Set(listed.map((v) => v.id))
    const more = [...new Set([value, ...favs, ...added])].filter((id) => id && !known.has(id))
    return [...listed, ...more.map((id): Voice => ({ id, name: id, description: 'Not in the voice list' }))]
  }, [listed, value, favs, added])

  const text = source === 'script' ? script : source === 'custom' ? custom.trim() : ''
  const s = Math.round((speed || 1) * 100) / 100

  // Which voices already have this sample; re-asked when the text settles.
  useEffect(() => {
    if (source === 'custom' && !text) { setCached(new Set()); return }
    let live = true
    const t = window.setTimeout(() => {
      api.cachedSamples(provider, text, s).then((r) => live && setCached(new Set(r.voices))).catch(() => live && setCached(new Set()))
    }, source === 'custom' ? 400 : 0)
    setFailed({})
    return () => { live = false; window.clearTimeout(t) }
  }, [provider, text, s, source])

  useEffect(() => () => stop(), [stop])

  const toggleFav = (id: string) => {
    const next = new Set(favs)
    if (!next.delete(id)) next.add(id)
    setFavs(next)
    localStorage.setItem(favKey(provider), JSON.stringify([...next]))
  }

  const languages = useMemo(() => [...new Set(voices.map((v) => v.language).filter(Boolean) as string[])].sort(), [voices])
  const genders = useMemo(() => [...new Set(voices.map((v) => v.gender?.toLowerCase()).filter(Boolean) as string[])].sort(), [voices])
  const q = query.trim().toLowerCase()
  const found = voices.filter((v) =>
    (!q || `${v.name} ${v.id} ${v.description ?? ''} ${v.language ?? ''}`.toLowerCase().includes(q)) &&
    (!language || v.language === language) &&
    (!gender || v.gender?.toLowerCase() === gender) &&
    (!favOnly || favs.has(v.id)))
  // The chosen voice and favourites first, then as the provider lists them. Ranked by
  // the stars there were on opening, so starring a voice doesn't move it under the pointer.
  const rank = (v: Voice) => (v.id === value ? 0 : favsAtOpen.has(v.id) ? 1 : 2)
  const shown = [...found].sort((a, b) => rank(a) - rank(b)).slice(0, maxShown)

  const hear = async (v: Voice) => {
    const url = sampleUrl(provider, v.id, text, s)
    const key = `sample:${url}`
    if (player.key === key) return stop()
    let blob = blobs.get(url)
    if (!blob) {
      if (loading) return
      setLoading(v.id)
      setFailed(({ [v.id]: _, ...rest }) => rest)
      try {
        const res = await fetch(url)
        if (!res.ok) {
          const body = await res.json().catch(() => null)
          throw new Error(body?.error ?? `Couldn't make a sample (${res.status})`)
        }
        blob = URL.createObjectURL(await res.blob())
        blobs.set(url, blob)
        setCached((c) => new Set(c).add(v.id))
      } catch (e) {
        setFailed((f) => ({ ...f, [v.id]: e instanceof Error ? e.message : String(e) }))
        fail(e)
        return
      } finally {
        setLoading(null)
      }
    }
    play(key, blob)
  }

  const nCached = voices.filter((v) => cached.has(v.id)).length
  const total = listed.length || voices.length
  return createPortal(
    <Modal title={`Hear voices${providerLabel ? ` · ${providerLabel}` : ''}`} onClose={onClose} wide>
      <div className="audition">
        <fieldset className="audition-source">
          <legend className="muted small">What the voices say</legend>
          <label><input type="radio" name="sample" checked={source === 'standard'} onChange={() => setSource('standard')} /> A standard line</label>
          {script && <label><input type="radio" name="sample" checked={source === 'script'} onChange={() => setSource('script')} /> This greeting's words</label>}
          <label><input type="radio" name="sample" checked={source === 'custom'} onChange={() => setSource('custom')} /> My own line</label>
          {source === 'custom' && (
            <textarea className="input" rows={2} maxLength={maxSample} value={custom} autoFocus
              placeholder="Type what each voice should say" onChange={(e) => setCustom(e.target.value)} />
          )}
          {source === 'script' && <p className="audition-quote">“{script}”</p>}
          {source === 'standard' && <p className="audition-quote muted">The same short call-greeting line for every voice, so comparisons are fair.</p>}
        </fieldset>

        <div className="audition-filters">
          <input className="input input-sm grow" type="search" placeholder="Search by name, accent, style…" value={query} onChange={(e) => setQuery(e.target.value)} aria-label="Search voices" />
          {languages.length > 1 && (
            <select className="input input-sm" value={language} onChange={(e) => setLanguage(e.target.value)} aria-label="Language">
              <option value="">Any language</option>
              {languages.map((l) => <option key={l} value={l}>{l}</option>)}
            </select>
          )}
          {genders.length > 1 && (
            <select className="input input-sm" value={gender} onChange={(e) => setGender(e.target.value)} aria-label="Gender">
              <option value="">Any gender</option>
              {genders.map((g) => <option key={g} value={g}>{g}</option>)}
            </select>
          )}
          <label className="small audition-fav-only"><input type="checkbox" checked={favOnly} onChange={(e) => setFavOnly(e.target.checked)} /> Favourites ({favs.size})</label>
        </div>

        <p className="muted small audition-note">
          {nCached > 0 ? `${nCached} of ${total} voices are ready to play now. ` : ''}
          A voice nobody has heard with this line yet is made once with the provider (using its credits), then kept for everyone.
        </p>

        {error && (
          <p className="error-text small audition-error" title={error}>
            The provider wouldn't list its voices{/\b40[13]\b|permission/i.test(error) ? ' (its API key may lack permission to read voices)' : ''}. You can still hear any voice by its ID.
          </p>
        )}
        {(error || !listed.length) && (
          <form className="audition-add" onSubmit={(e) => {
            e.preventDefault()
            const id = newId.trim()
            if (id) setAdded((a) => (a.includes(id) ? a : [...a, id]))
            setNewId('')
          }}>
            <input className="input input-sm grow" value={newId} onChange={(e) => setNewId(e.target.value)} placeholder="Paste a voice ID to hear it" aria-label="Voice ID" />
            <button className="btn btn-sm" disabled={!newId.trim()}><Icon name="plus" /> Add</button>
          </form>
        )}
        {!error && !voices.length && <div className="audition-empty"><Spinner /></div>}
        <ul className="audition-list">
          {shown.map((v) => {
            const url = sampleUrl(provider, v.id, text, s)
            const playing = player.key === `sample:${url}`
            const ready = cached.has(v.id) || blobs.has(url)
            const meta = [v.language, v.gender].filter(Boolean).join(' · ')
            return (
              <li key={v.id} className={'audition-row' + (v.id === value ? ' is-chosen' : '') + (playing ? ' is-playing' : '')}>
                <button className={playing ? 'btn-icon is-playing' : 'btn-icon'} onClick={() => hear(v)}
                  disabled={(loading !== null && loading !== v.id) || (source === 'custom' && !text)}
                  aria-label={playing ? `Stop ${v.name}` : `Hear ${v.name}`} title={ready ? 'Play' : 'Make a sample and play it'}>
                  {loading === v.id || (playing && player.loading) ? <Spinner small /> : <Icon name={playing ? 'stop' : 'play'} />}
                </button>
                <div className="audition-who">
                  <span className="audition-name">
                    {v.name}
                    {v.id === value && <span className="chip chip-override">Current</span>}
                    {ready ? <span className="chip chip-ready" title="Plays at once, no credits used">Ready</span> : <span className="chip" title="Made with the provider the first time">New</span>}
                  </span>
                  <span className="muted small">{[meta, v.description].filter(Boolean).join(' — ') || v.id}</span>
                  {failed[v.id] && <span className="error-text small">{failed[v.id]}</span>}
                </div>
                <button className={'btn-icon' + (favs.has(v.id) ? ' is-fav' : '')} onClick={() => toggleFav(v.id)}
                  aria-pressed={favs.has(v.id)} aria-label={`${favs.has(v.id) ? 'Unstar' : 'Star'} ${v.name}`} title="Favourite">
                  <Icon name="bookmark" />
                </button>
                {canPick && (
                  <button className="btn btn-sm" disabled={v.id === value} onClick={() => { onPick(v.id); onClose() }}>
                    {v.id === value ? 'In use' : 'Use voice'}
                  </button>
                )}
              </li>
            )
          })}
          {voices.length > 0 && !shown.length && <li className="muted small audition-empty">No voices match.</li>}
        </ul>
        {found.length > maxShown && <p className="muted small">{found.length - maxShown} more; search to narrow the list.</p>}
      </div>
    </Modal>,
    document.body,
  )
}
