import type { ReactNode } from 'react'

// A textarea with a syntax-highlighted layer behind it. Both sit in the same
// grid cell of one scroller: the layer's text sets the height and the textarea
// fills it, so neither scrolls on its own and both always wrap at the same width.

const tagRe = /(\[[^\]\n]*\]|\{\{[^}\n]*\}\})/g
const directiveRe = /^\[\s*(voice|provider|speed|style)\b/i
const pauseRe = /^\[\s*(pause|wait|silence)\b/i
const breakRe = /^\[\s*break\s*\]$/i
const clipRe = /^\[\s*(audio|clip|sound)\b/i

function highlightLine(line: string, key: number): ReactNode {
  if (/^#{1,6}(\s|$)/.test(line.trim())) {
    return <span key={key} className="hl-heading">{line}</span>
  }
  const parts = line.split(tagRe)
  return (
    <span key={key}>
      {parts.map((p, i) => {
        if (i % 2 === 0) return p
        let cls = 'hl-tag'
        if (p.startsWith('{{')) cls = 'hl-var'
        else if (pauseRe.test(p)) cls = 'hl-pause'
        else if (breakRe.test(p)) cls = 'hl-break'
        else if (directiveRe.test(p)) cls = 'hl-directive'
        else if (clipRe.test(p)) cls = 'hl-clip'
        return <span key={i} className={cls}>{p}</span>
      })}
    </span>
  )
}

export function ScriptEditor({ value, onChange, onSave, placeholder, minRows = 14, readOnly }: {
  value: string
  onChange: (v: string) => void
  onSave?: () => void
  placeholder?: string
  minRows?: number
  readOnly?: boolean
}) {
  const lines = value.split('\n')
  return (
    <div className="script-editor" style={{ minHeight: `calc(${minRows} * 1.6em + 24px)` }}>
      <div className="script-scroll">
        <pre className="script-layer" aria-hidden="true">
          {lines.map((l, i) => (
            <span key={i}>{highlightLine(l, i)}{i < lines.length - 1 && '\n'}</span>
          ))}
          {/* Gives a last empty line its height. */}
          {'\u200b'}
        </pre>
        <textarea
          className="script-input"
          value={value}
          readOnly={readOnly}
          spellCheck
          placeholder={placeholder}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 's') {
              e.preventDefault()
              onSave?.()
            }
          }}
        />
      </div>
    </div>
  )
}

export function MarkupHelp() {
  return (
    <dl className="markup-help">
      <dt><code className="hl-heading"># Menu</code></dt><dd>Starts a section</dd>
      <dt><code>blank line</code></dt><dd>Starts a new block</dd>
      <dt><code className="hl-pause">[pause 1.5s]</code></dt><dd>Silence. Also <code>500ms</code>, or <code>[pause]</code> for 1s</dd>
      <dt><code className="hl-break">[break]</code></dt><dd>Splits a block mid-line</dd>
      <dt><code className="hl-clip">[audio: Chime.mp3]</code></dt><dd>Plays one of the greeting's kept audio files here. Drag files onto the Timeline to add them</dd>
      <dt><code className="hl-directive">[voice: nova]</code></dt><dd>Voice for the rest of the paragraph. Also <code>[speed: 0.9]</code>, <code>[style: calm]</code>, <code>[provider: id]</code></dd>
      <dt><code className="hl-var">{'{{company}}'}</code></dt><dd>Variable, set under Variables</dd>
      <dt><code className="hl-tag">[laughs]</code></dt><dd>Any other tag passes through to the provider (ElevenLabs audio tags). Other providers drop it.</dd>
    </dl>
  )
}
