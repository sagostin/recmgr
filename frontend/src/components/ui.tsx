import { useEffect, useRef, useState, type CSSProperties, type ReactNode, useLayoutEffect } from 'react'
import { useApp } from '../context'

// Inline SVG icons, 16px, stroke = currentColor.
const paths: Record<string, ReactNode> = {
  play: <path d="M5 3.5v9l7.5-4.5z" fill="currentColor" stroke="none" />,
  stop: <rect x="4" y="4" width="8" height="8" rx="1" fill="currentColor" stroke="none" />,
  regen: <><path d="M13 8a5 5 0 1 1-1.5-3.6" /><path d="M13 2.5v3h-3" /></>,
  history: <><circle cx="8" cy="8" r="5.5" /><path d="M8 5v3l2 1.5" /></>,
  restore: <><path d="M3 8a5 5 0 1 0 1.5-3.6" /><path d="M3 2.5v3h3" /><path d="M8 5.5V8l1.8 1.2" /></>,
  music: <><path d="M6 12V3.8l7-1.6v8.3" /><circle cx="4.3" cy="12" r="1.7" /><circle cx="11.3" cy="10.5" r="1.7" /></>,
  bookmark: <path d="M4.5 2.5h7v11L8 11l-3.5 2.5z" />,
  flag: <><path d="M3.5 14V2.5" /><path d="M3.5 3h8l-1.5 3 1.5 3h-8" /></>,
  more: <><circle cx="3.5" cy="8" r="1" fill="currentColor" /><circle cx="8" cy="8" r="1" fill="currentColor" /><circle cx="12.5" cy="8" r="1" fill="currentColor" /></>,
  plus: <path d="M8 3v10M3 8h10" />,
  trash: <><path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8.5h5.8l.6-8.5" /></>,
  upload: <><path d="M8 11V3M5 6l3-3 3 3" /><path d="M3 11v2h10v-2" /></>,
  download: <><path d="M8 3v8M5 8l3 3 3-3" /><path d="M3 11v2h10v-2" /></>,
  sparkle: <path d="M8 2l1.4 4.1L13.5 8 9.4 9.4 8 13.5 6.6 9.4 2.5 8l4.1-1.9z" />,
  check: <path d="M3.5 8.5l3 3 6-7" />,
  scissors: <><circle cx="4" cy="4.5" r="1.8" /><circle cx="4" cy="11.5" r="1.8" /><path d="M5.5 5.5L13.5 11.5M5.5 10.5L13.5 4.5" /></>,
  tracks: <><path d="M2.5 4.5h7M5 8h8.5M3.5 11.5h5" /></>,
  x: <path d="M4 4l8 8M12 4l-8 8" />,
  pause: <><path d="M6 4v8M10 4v8" /></>,
  edit: <path d="M10.5 3l2.5 2.5L6 12.5H3.5V10z" />,
  copy: <><rect x="5.5" y="5.5" width="7.5" height="7.5" rx="1" /><path d="M3 10.5V3h7.5" /></>,
  back: <path d="M10 3L5 8l5 5" />,
  chevron: <path d="M4 6l4 4 4-4" />,
  gear: <><circle cx="8" cy="8" r="2" /><path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2M3.4 3.4l1.4 1.4M11.2 11.2l1.4 1.4M3.4 12.6l1.4-1.4M11.2 4.8l1.4-1.4" /></>,
  wave: <path d="M2 8h1.5M5 5v6M8 3v10M11 6v4M14 8h-1" />,
  speech: <path d="M2.5 3h11v7.5H7.5L4.5 13v-2.5h-2zM5.5 6h5M5.5 8h3" />,
  users: <><circle cx="6" cy="6" r="2.5" /><path d="M1.5 13.5c.5-2.5 2.3-3.5 4.5-3.5s4 1 4.5 3.5" /><path d="M10.5 3.6a2.5 2.5 0 0 1 0 4.8M12 10.3c1.3.5 2.2 1.5 2.5 3.2" /></>,
  user: <><circle cx="8" cy="5.5" r="2.5" /><path d="M3 13.5c.6-2.6 2.6-3.8 5-3.8s4.4 1.2 5 3.8" /></>,
  key: <><circle cx="5.5" cy="10.5" r="2.5" /><path d="M7.3 8.7L13 3M11 5l1.5 1.5M9.5 6.5L11 8" /></>,
  logout: <><path d="M6.5 2.5H3.5v11h3" /><path d="M10 5l3 3-3 3M13 8H6.5" /></>,
  plug: <><path d="M6 1.5v3M10 1.5v3M4 4.5h8v3a4 4 0 0 1-8 0z" /><path d="M8 11.5v3" /></>,
  folder: <path d="M2 4.5V12a1 1 0 0 0 1 1h10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1H8L6.5 3.5H3a1 1 0 0 0-1 1z" />,
}

export function Icon({ name, size = 16 }: { name: keyof typeof paths | string; size?: number }) {
  return (
    <svg className="icon" width={size} height={size} viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {paths[name]}
    </svg>
  )
}

export function Spinner({ small }: { small?: boolean }) {
  return <span className={small ? 'spinner spinner-sm' : 'spinner'} aria-label="Loading" />
}

export function Modal({ title, onClose, children, footer, wide }: {
  title: string
  onClose: () => void
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  return (
    <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className={wide ? 'modal modal-wide' : 'modal'} role="dialog" aria-modal="true" aria-label={title}>
        <header className="modal-head">
          <h2>{title}</h2>
          <button className="btn-icon" onClick={onClose} aria-label="Close"><Icon name="x" /></button>
        </header>
        <div className="modal-body">{children}</div>
        {footer && <footer className="modal-foot">{footer}</footer>}
      </div>
    </div>
  )
}

export function Menu({ label, icon = 'more', children, align = 'right', className }: {
  label: ReactNode
  icon?: string
  children: (close: () => void) => ReactNode
  align?: 'left' | 'right'
  className?: string
}) {
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState<CSSProperties>({ visibility: 'hidden' })
  const ref = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLDivElement>(null)
  // Place the list against the window, so scrolling panes can't clip it, and
  // open upwards when there isn't room below.
  useLayoutEffect(() => {
    if (!open || !list.current || !ref.current) return
    const r = ref.current.getBoundingClientRect()
    const h = list.current.offsetHeight
    const below = window.innerHeight - r.bottom
    const up = h + 8 > below && r.top > below
    const p: CSSProperties = { position: 'fixed', maxHeight: Math.max(160, (up ? r.top : below) - 12), overflowY: 'auto' }
    if (up) Object.assign(p, { top: 'auto', bottom: window.innerHeight - r.top + 4 })
    else Object.assign(p, { top: r.bottom + 4, bottom: 'auto' })
    if (align === 'left') Object.assign(p, { left: r.left, right: 'auto' })
    else Object.assign(p, { right: window.innerWidth - r.right, left: 'auto' })
    setPos(p)
  }, [open, align])
  // A fixed list would drift from its button, so close on scroll or resize.
  useEffect(() => {
    if (!open) return
    const close = (e: Event) => { if (!list.current?.contains(e.target as Node)) setOpen(false) }
    window.addEventListener('scroll', close, true)
    window.addEventListener('resize', close)
    return () => { window.removeEventListener('scroll', close, true); window.removeEventListener('resize', close) }
  }, [open])
  useEffect(() => {
    if (!open) return
    const onDown = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false)
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])
  return (
    <div className="menu" ref={ref}>
      <button className={className ?? 'btn-icon'} onClick={() => { setPos({ visibility: 'hidden' }); setOpen(!open) }} aria-haspopup="menu" aria-expanded={open} title={typeof label === 'string' ? label : undefined}>
        {className ? <>{label}<Icon name="chevron" /></> : <Icon name={icon} />}
      </button>
      {open && <div ref={list} className={`menu-list menu-${align}`} style={pos} role="menu">{children(() => setOpen(false))}</div>}
    </div>
  )
}

export function PlayButton({ playKey, url, label = 'Play', disabled }: { playKey: string; url: string; label?: string; disabled?: boolean }) {
  const { player, play } = useApp()
  const active = player.key === playKey
  return (
    <button className={active ? 'btn-icon is-playing' : 'btn-icon'} disabled={disabled} onClick={() => play(playKey, url)} title={active ? 'Stop' : label} aria-label={active ? 'Stop' : label}>
      {active && player.loading ? <Spinner small /> : <Icon name={active ? 'stop' : 'play'} />}
    </button>
  )
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      <h3>{title}</h3>
      {children}
    </div>
  )
}

export function confirmDelete(what: string) {
  return window.confirm(`Delete ${what}? This can't be undone.`)
}
