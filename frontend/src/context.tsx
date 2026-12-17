import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, type Meta } from './api'

// ---- Toasts ----------------------------------------------------------------------

type Toast = { id: number; kind: 'error' | 'info'; text: string }

// ---- Player: one audio element for the whole app ------------------------------------

type PlayerState = { key: string | null; loading: boolean }

type Ctx = {
  meta: Meta | null
  toast: (text: string, kind?: 'error' | 'info') => void
  fail: (e: unknown) => void
  player: PlayerState
  play: (key: string, url: string) => void
  stop: () => void
}

const AppContext = createContext<Ctx | null>(null)

export function AppProvider({ children }: { children: ReactNode }) {
  const [meta, setMeta] = useState<Meta | null>(null)
  const [toasts, setToasts] = useState<Toast[]>([])
  const [player, setPlayer] = useState<PlayerState>({ key: null, loading: false })
  const audio = useRef<HTMLAudioElement | null>(null)
  const nextId = useRef(1)

  const toast = useCallback((text: string, kind: 'error' | 'info' = 'info') => {
    const id = nextId.current++
    setToasts((t) => [...t, { id, kind, text }])
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === 'error' ? 7000 : 3500)
  }, [])

  const fail = useCallback((e: unknown) => toast(e instanceof Error ? e.message : String(e), 'error'), [toast])

  useEffect(() => {
    api.meta().then(setMeta).catch(fail)
  }, [fail])

  useEffect(() => {
    const a = new Audio()
    audio.current = a
    const done = () => setPlayer({ key: null, loading: false })
    a.addEventListener('ended', done)
    a.addEventListener('playing', () => setPlayer((p) => ({ ...p, loading: false })))
    a.addEventListener('error', () => {
      if (a.src) {
        // Ask the API for the reason (e.g. "3 block(s) have no recording yet").
        fetch(a.src).then((r) => r.json()).then((b) => toast(b.error ?? 'Could not play audio', 'error')).catch(() => toast('Could not play audio', 'error'))
      }
      done()
    })
    return () => a.pause()
  }, [toast])

  const stop = useCallback(() => {
    audio.current?.pause()
    setPlayer({ key: null, loading: false })
  }, [])

  const play = useCallback((key: string, url: string) => {
    const a = audio.current
    if (!a) return
    if (player.key === key) {
      stop()
      return
    }
    a.src = url
    setPlayer({ key, loading: true })
    a.play().catch(() => { /* error event handles it */ })
  }, [player.key, stop])

  return (
    <AppContext.Provider value={{ meta, toast, fail, player, play, stop }}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.kind}`}>{t.text}</div>
        ))}
      </div>
    </AppContext.Provider>
  )
}

export function useApp(): Ctx {
  const c = useContext(AppContext)
  if (!c) throw new Error('useApp outside AppProvider')
  return c
}
