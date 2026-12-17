import { useEffect, useRef, useState } from 'react'
import type { SuggestEvent } from '../api'
import { Spinner } from './ui'

// What an AI drafting call has produced so far.
export type AIProgress = { started: number; thinking: string; text: string; error?: string; finished?: number }

export const startProgress = (): AIProgress => ({ started: Date.now(), thinking: '', text: '' })

export function applyEvent(p: AIProgress, e: SuggestEvent): AIProgress {
  if (e.type === 'thinking') return { ...p, thinking: p.thinking + e.text }
  if (e.type === 'text') return { ...p, text: p.text + e.text }
  return p
}

const clock = (ms: number) => {
  const s = Math.max(0, Math.floor(ms / 1000))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

// A live view of the model at work: elapsed time, what stage it is at, and its raw thinking and output.
export function AIActivity({ progress, defaultOpen = true }: { progress: AIProgress; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen)
  const [now, setNow] = useState(Date.now())
  const running = !progress.finished && !progress.error
  useEffect(() => {
    if (!running) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [running])

  const elapsed = (progress.finished ?? (running ? now : Date.now())) - progress.started
  const status = progress.error
    ? 'Stopped with an error'
    : progress.finished
      ? 'Finished'
      : progress.text
        ? `Writing… ${progress.text.length.toLocaleString()} characters`
        : progress.thinking
          ? 'Thinking…'
          : 'Waiting for the model to start…'

  return (
    <div className={`ai-activity${progress.error ? ' is-error' : ''}`}>
      <div className="ai-activity-head">
        {running && <Spinner small />}
        <span>{status}</span>
        <span className="ai-activity-clock">{clock(elapsed)}</span>
        <div className="spacer" />
        {(progress.thinking || progress.text) && (
          <button className="btn btn-ghost btn-sm" onClick={() => setOpen(!open)}>{open ? 'Hide output' : 'Show output'}</button>
        )}
      </div>
      {progress.error && <p className="ai-activity-error">{progress.error}</p>}
      {running && !progress.thinking && !progress.text && elapsed > 20000 && (
        <p className="muted small">Nothing has come back yet. Some models think silently before they write, so this can take a few minutes.</p>
      )}
      {open && progress.thinking && <Stream label="Thinking" text={progress.thinking} muted />}
      {open && progress.text && <Stream label="Output" text={progress.text} />}
    </div>
  )
}

// A scrolling box that stays pinned to the bottom while text streams in, unless the user scrolls up.
function Stream({ label, text, muted }: { label: string; text: string; muted?: boolean }) {
  const ref = useRef<HTMLPreElement>(null)
  const pinned = useRef(true)
  useEffect(() => {
    const el = ref.current
    if (el && pinned.current) el.scrollTop = el.scrollHeight
  }, [text])
  return (
    <div className="ai-stream">
      <div className="ai-stream-label">{label}</div>
      <pre ref={ref} className={muted ? 'is-muted' : ''}
        onScroll={(e) => { const el = e.currentTarget; pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24 }}>{text}</pre>
    </div>
  )
}
