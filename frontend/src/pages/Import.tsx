import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, type ELChapter, type ELProject, type ImportLine, type ImportResult, type ImportTarget, type Provider, type SplitPlan } from '../api'
import { AIActivity, applyEvent, startProgress, type AIProgress } from '../components/AIActivity'
import { SplitReview } from '../components/SplitReview'
import { useApp } from '../context'
import { TargetPicker, needsCustomerName, resolveCustomer } from '../components/Organize'
import { TagInput } from '../components/Tags'
import { ProviderSelect, VoicePicker } from '../components/VoicePicker'
import { Icon, Spinner } from '../components/ui'

type Source = 'elevenlabs' | 'files'

export function ImportPage() {
  const [params] = useSearchParams()
  const [source, setSource] = useState<Source>(params.get('from') === 'files' ? 'files' : 'elevenlabs')
  const [target, setTarget] = useState<ImportTarget>({ customer_id: params.get('customer') ?? '', project_id: params.get('project') ?? '', new_project_name: '' })
  const [result, setResult] = useState<ImportResult | null>(null)
  const [tags, setTags] = useState<string[]>([])

  return (
    <div className="page import-page">
      <header className="page-head">
        <div>
          <h1>Import</h1>
          <p className="muted">Bring greetings made in another studio into the portal, with their audio, so you keep your own copy and can re-record any block here.</p>
        </div>
      </header>

      <div className="import-sources" role="tablist" aria-label="Import from">
        <button role="tab" aria-selected={source === 'elevenlabs'} className={source === 'elevenlabs' ? 'import-source is-on' : 'import-source'} onClick={() => { setSource('elevenlabs'); setResult(null) }}>
          <strong>ElevenLabs Studio</strong>
          <span className="muted small">Pick projects and chapters straight from your account.</span>
        </button>
        <button role="tab" aria-selected={source === 'files'} className={source === 'files' ? 'import-source is-on' : 'import-source'} onClick={() => { setSource('files'); setResult(null) }}>
          <strong>Murf or exported files</strong>
          <span className="muted small">Upload audio with its subtitles or script: Murf Studio, ElevenLabs downloads, anything.</span>
        </button>
      </div>

      <section className="card import-card">
        <h2>Where should it go?</h2>
        <TargetPicker value={target} onChange={setTarget} newProjectHint={source === 'elevenlabs' ? '' : 'Imported greetings'} />
        <div className="field"><span>Tags for the imported greetings</span><TagInput value={tags} onChange={setTags} /></div>
      </section>

      {result ? <ImportDone result={result} onAgain={() => setResult(null)} />
        : source === 'elevenlabs'
          ? <ElevenLabsImport target={target} onTarget={setTarget} tags={tags} onDone={setResult} />
          : <FileImport target={target} onTarget={setTarget} tags={tags} onDone={setResult} />}
    </div>
  )
}

function ImportDone({ result, onAgain }: { result: ImportResult; onAgain: () => void }) {
  return (
    <section className="card import-card import-done">
      <h2><Icon name="check" /> Imported {result.greetings.length} greeting{result.greetings.length === 1 ? '' : 's'}</h2>
      <ul className="import-list">
        {result.greetings.map((g) => <li key={g.id}><Link to={`/greetings/${g.id}`}>{g.name}</Link></li>)}
      </ul>
      {result.notes.length > 0 && (
        <div className="notice-inline">
          <strong>Worth checking</strong>
          <ul>{result.notes.map((n, i) => <li key={i}>{n}</li>)}</ul>
        </div>
      )}
      <div className="row-actions">
        {result.project_id && <Link className="btn" to={`/projects/${result.project_id}`}><Icon name="folder" /> Open project</Link>}
        <button className="btn btn-ghost" onClick={onAgain}>Import more</button>
      </div>
    </section>
  )
}

function ElevenLabsImport({ target, onTarget, tags, onDone }: { target: ImportTarget; onTarget: (t: ImportTarget) => void; tags: string[]; onDone: (r: ImportResult) => void }) {
  const { fail } = useApp()
  const [providers, setProviders] = useState<Provider[] | null>(null)
  const [provider, setProvider] = useState('')
  const [projects, setProjects] = useState<ELProject[] | null>(null)
  const [loadErr, setLoadErr] = useState('')
  const [project, setProject] = useState('')
  const [chapters, setChapters] = useState<ELChapter[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [audio, setAudio] = useState(true)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    api.providers('tts').then((ps) => {
      const el = ps.filter((p) => p.type === 'elevenlabs')
      setProviders(el)
      setProvider(el.find((p) => p.ready)?.id ?? el[0]?.id ?? '')
    }).catch(fail)
  }, [fail])
  useEffect(() => {
    if (!provider) return
    setProjects(null); setProject(''); setChapters(null); setLoadErr('')
    api.elProjects(provider).then(setProjects).catch((e) => { setLoadErr(e.message); setProjects([]) })
  }, [provider])
  useEffect(() => {
    if (!project) return
    setChapters(null)
    api.elProject(provider, project).then((p) => { setChapters(p.chapters); setPicked(new Set(p.chapters.map((c) => c.id))) }).catch(fail)
  }, [provider, project, fail])

  if (!providers) return <Spinner />
  if (!providers.length) {
    return (
      <section className="card import-card">
        <h2>Connect ElevenLabs first</h2>
        <p className="muted">Add ElevenLabs on the <Link to="/providers">Providers</Link> page with an API key that can read Studio projects. Imports use the same key.</p>
      </section>
    )
  }
  const proj = projects?.find((p) => p.id === project)
  const go = async () => {
    setBusy(true)
    try {
      const t = await resolveCustomer(target)
      onTarget(t)
      onDone(await api.elImport(provider, {
        ...t, new_project_name: t.project_id ? '' : t.new_project_name || (t.customer_id ? '-' : ''),
        project, chapters: [...picked], audio, tags,
      }))
    } catch (e) { fail(e) } finally { setBusy(false) }
  }
  return (
    <section className="card import-card">
      <h2>Choose what to import</h2>
      {providers.length > 1 && (
        <label className="field"><span>ElevenLabs account</span><ProviderSelect providers={providers} value={provider} onChange={setProvider} /></label>
      )}
      {loadErr && <p className="error-text">{loadErr}</p>}
      {!projects ? <p className="muted"><Spinner small /> Loading your Studio projects…</p> : projects.length === 0 && !loadErr ? (
        <p className="muted">No Studio projects in this ElevenLabs account.</p>
      ) : (
        <ul className="el-projects" role="listbox" aria-label="Studio projects">
          {projects.map((p) => (
            <li key={p.id}>
              <button role="option" aria-selected={p.id === project} className={p.id === project ? 'el-project is-on' : 'el-project'} onClick={() => setProject(p.id)}>
                <Icon name="folder" /> <span className="grow">{p.name}</span>
                <span className="muted small">{new Date(p.created_at * 1000).toLocaleDateString()}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {project && (
        <div className="el-chapters">
          <h3>{proj?.name}: chapters</h3>
          {!chapters ? <Spinner small /> : chapters.map((c) => (
            <label key={c.id} className="check">
              <input type="checkbox" checked={picked.has(c.id)} onChange={() => {
                const n = new Set(picked)
                if (n.has(c.id)) n.delete(c.id)
                else n.add(c.id)
                setPicked(n)
              }} />
              {c.name}{!c.converted && <span className="muted small"> · not converted yet (script only)</span>}
            </label>
          ))}
          <label className="check"><input type="checkbox" checked={audio} onChange={(e) => setAudio(e.target.checked)} /> Bring over the latest rendered audio</label>
          <p className="muted small">
            Each chapter becomes a greeting, and each Studio paragraph becomes a block with its voice. ElevenLabs only gives out audio for a whole
            chapter, so that render is kept with the greeting as a file. Regenerate here to get a recording per block.
            {!target.project_id && !target.new_project_name && (target.customer_id || target.new_customer_name !== undefined) && ` A project named "${proj?.name}" is created for them.`}
          </p>
          <div className="row-actions">
            <button className="btn btn-primary" disabled={busy || !picked.size || needsCustomerName(target)} onClick={go}>
              {busy ? <><Spinner small /> Importing…</> : <><Icon name="download" /> Import {picked.size} chapter{picked.size === 1 ? '' : 's'}</>}
            </button>
          </div>
        </div>
      )}
    </section>
  )
}

function FileImport({ target, onTarget, tags, onDone }: { target: ImportTarget; onTarget: (t: ImportTarget) => void; tags: string[]; onDone: (r: ImportResult) => void }) {
  const { fail } = useApp()
  const [kind, setKind] = useState<'murf' | 'elevenlabs' | 'other'>('murf')
  const [files, setFiles] = useState<File[]>([])
  const [script, setScript] = useState('')
  const [name, setName] = useState('')
  const [providers, setProviders] = useState<Provider[]>([])
  const [provider, setProvider] = useState('')
  const [voice, setVoice] = useState('')
  const [busy, setBusy] = useState(false)
  const [drag, setDrag] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  // Optional AI split into several greetings: analyse first, review, then import.
  const [llms, setLLMs] = useState<Provider[]>([])
  const [split, setSplit] = useState(false)
  const [llm, setLLM] = useState('')
  const [splitNotes, setSplitNotes] = useState('')
  const [progress, setProgress] = useState<AIProgress | null>(null)
  const [analysis, setAnalysis] = useState<{ lines: ImportLine[]; plan: SplitPlan } | null>(null)
  useEffect(() => { setAnalysis(null); setProgress(null) }, [files, script])
  useEffect(() => {
    api.providers().then((ps) => {
      const l = ps.filter((p) => p.kind === 'llm' && p.ready)
      setLLMs(l)
      if (l[0]) setLLM(l[0].id)
      ps = ps.filter((p) => p.kind === 'tts')
      setProviders(ps)
      setProvider((ps.find((p) => p.type === 'murf' && p.ready) ?? ps.find((p) => p.ready && p.type !== 'tone' && p.type !== 'espeak') ?? ps[0])?.id ?? '')
    }).catch(fail)
  }, [fail])
  useEffect(() => {
    if (kind === 'murf') {
      const m = providers.find((p) => p.type === 'murf' && p.ready)
      if (m) setProvider(m.id)
    } else if (kind === 'elevenlabs') {
      const e = providers.find((p) => p.type === 'elevenlabs' && p.ready)
      if (e) setProvider(e.id)
    }
  }, [kind, providers])

  const add = (list: FileList | null) => {
    if (!list) return
    const next = [...files]
    for (const f of Array.from(list)) if (!next.some((x) => x.name === f.name && x.size === f.size)) next.push(f)
    setFiles(next)
  }
  const ext = (f: File) => f.name.split('.').pop()?.toLowerCase() ?? ''
  const audioN = files.filter((f) => ['wav', 'mp3', 'm4a', 'aac', 'ogg', 'oga', 'opus', 'flac', 'webm', 'aif', 'aiff'].includes(ext(f))).length
  const subsN = files.filter((f) => ['srt', 'vtt'].includes(ext(f))).length
  const zipN = files.filter((f) => ext(f) === 'zip').length
  const scriptFile = files.some((f) => ['txt', 'docx'].includes(ext(f)))
  const plan = zipN ? 'Zips are unpacked and treated like the files inside them.'
    : audioN === 1 && subsN === 1 ? 'The audio is cut at each subtitle, so every line becomes a block with its own recording.'
    : subsN > 1 && subsN === audioN ? 'Each subtitle file is paired with the audio file of the same position.'
    : audioN > 1 && (script.trim() || scriptFile) ? 'Audio files are matched to the script\'s blocks in file-name order.'
    : audioN > 1 ? 'Each audio file becomes a block, named after the file, until you add the words.'
    : audioN === 1 && (script.trim() || scriptFile) ? 'The script becomes blocks; the audio is kept as a file unless the script is one block.'
    : audioN === 1 ? 'One block with this recording.'
    : files.length || script.trim() ? 'Script only: blocks are created, ready to generate.' : ''

  const form = (t: ImportTarget = target) => {
    const fd = new FormData()
    files.forEach((f) => fd.append('files', f))
    fd.append('source', kind)
    fd.append('script', script)
    fd.append('name', name)
    fd.append('provider', provider)
    fd.append('voice', voice)
    fd.append('tags', tags.join(','))
    fd.append('customer_id', t.customer_id)
    fd.append('project_id', t.project_id)
    fd.append('new_project_name', t.project_id ? '' : t.new_project_name)
    return fd
  }
  const go = async () => {
    setBusy(true)
    try {
      const t = await resolveCustomer(target)
      onTarget(t)
      const fd = form(t)
      if (split && analysis) fd.append('plan', JSON.stringify(analysis.plan))
      onDone(await api.fileImport(fd))
    } catch (e) { fail(e) } finally { setBusy(false) }
  }
  const analyse = async () => {
    const fd = form()
    fd.append('llm', llm)
    fd.append('split_instructions', splitNotes)
    setBusy(true)
    setAnalysis(null)
    setProgress(startProgress())
    try {
      const res = await api.analyzeImport(fd, (ev) => setProgress((p) => p && applyEvent(p, ev)))
      setProgress(null)
      setAnalysis({ lines: res.lines, plan: res.plan })
    } catch (e) {
      setProgress((p) => p && { ...p, error: e instanceof Error ? e.message : String(e) })
      fail(e)
    } finally { setBusy(false) }
  }
  const picked = analysis?.plan.greetings.filter((g) => g.include).length ?? 0

  return (
    <section className="card import-card">
      <h2>Upload the export</h2>
      <div className="segmented" role="radiogroup" aria-label="Exported from">
        {([['murf', 'Murf Studio'], ['elevenlabs', 'ElevenLabs'], ['other', 'Other']] as const).map(([k, l]) => (
          <button key={k} role="radio" aria-checked={kind === k} className={kind === k ? 'is-on' : ''} onClick={() => setKind(k)}>{l}</button>
        ))}
      </div>
      {kind === 'murf' && (
        <ol className="howto">
          <li>In Murf Studio, choose <strong>Export → Voice only</strong>, as a single WAV or MP3 file.</li>
          <li>Then <strong>Export → Script</strong> as <strong>SRT</strong>, as a single file.</li>
          <li>Drop both files here. Each Murf block becomes its own block here, cut from the audio, so you can re-record any line on its own later.</li>
        </ol>
      )}
      {kind === 'elevenlabs' && (
        <p className="muted small">For Studio projects, the ElevenLabs Studio tab above imports straight from your account. Use this for downloaded files: text-to-speech downloads, or a chapter's audio with its captions.</p>
      )}
      <div className={drag ? 'dropzone is-over' : 'dropzone'}
        onDragOver={(e) => { e.preventDefault(); setDrag(true) }} onDragLeave={() => setDrag(false)}
        onDrop={(e) => { e.preventDefault(); setDrag(false); add(e.dataTransfer.files) }}>
        <Icon name="upload" size={20} />
        <span>Drop audio, subtitles (SRT/VTT), a script (TXT/DOCX) or a zip</span>
        <button className="btn btn-sm" onClick={() => input.current?.click()}>Choose files</button>
        <input ref={input} type="file" multiple hidden accept="audio/*,.srt,.vtt,.txt,.docx,.zip" onChange={(e) => { add(e.target.files); e.target.value = '' }} />
      </div>
      {files.length > 0 && (
        <ul className="file-list">
          {files.map((f) => (
            <li key={f.name + f.size}>
              <span className="grow">{f.name}</span>
              <span className="muted small">{(f.size / 1024 / 1024).toFixed(1)} MB</span>
              <button className="btn-icon btn-xs" aria-label={`Remove ${f.name}`} onClick={() => setFiles(files.filter((x) => x !== f))}><Icon name="x" size={12} /></button>
            </li>
          ))}
        </ul>
      )}
      <label className="field"><span>Script <span className="muted">(optional, if it isn't in the files)</span></span>
        <textarea className="input mono" rows={4} value={script} onChange={(e) => setScript(e.target.value)} placeholder={'Thank you for calling Acme.\nFor sales, press 1.'} />
      </label>
      <div className="field-row">
        {!split && <label className="field"><span>Greeting name</span><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="From the audio file name" /></label>}
        <label className="field"><span>Voice for re-recording</span><ProviderSelect providers={providers} value={provider} onChange={(p) => { setProvider(p); setVoice('') }} /></label>
        <label className="field"><span>Voice</span><VoicePicker provider={provider} value={voice} onChange={setVoice} placeholder="Provider default" /></label>
      </div>
      {plan && <p className="plan"><Icon name="sparkle" size={14} /> {plan}</p>}
      {llms.length > 0 && (
        <div className="split-options">
          <label className="check"><input type="checkbox" checked={split} onChange={(e) => setSplit(e.target.checked)} />
            Split into separate greetings with AI <span className="muted small">(names, sections, sentences and variables)</span></label>
          {split && (
            <div className="field-row">
              <label className="field"><span>AI writer</span>
                <select className="input" value={llm} onChange={(e) => setLLM(e.target.value)}>
                  {llms.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                </select>
              </label>
              <label className="field grow"><span>Anything it should know? <span className="muted">(optional)</span></span>
                <input className="input" value={splitNotes} onChange={(e) => setSplitNotes(e.target.value)} placeholder="e.g. There are three greetings: day, night and holiday." />
              </label>
            </div>
          )}
        </div>
      )}
      {split && progress && <AIActivity progress={progress} />}
      {split && analysis && (
        <>
          <p className="muted small">Check the split below. Recordings follow their lines, and joined lines get their recordings joined too. Untick anything you don't want.</p>
          <SplitReview lines={analysis.lines} plan={analysis.plan} onChange={(p) => setAnalysis({ ...analysis, plan: p })} />
        </>
      )}
      <div className="row-actions">
        {split && (
          <button className={analysis ? 'btn' : 'btn btn-primary'} disabled={busy || !llm || (!files.length && !script.trim())} onClick={analyse}>
            {busy && !analysis ? <><Spinner small /> Analysing…</> : <><Icon name="sparkle" /> {analysis ? 'Analyse again' : 'Analyse'}</>}
          </button>
        )}
        {(!split || analysis) && (
          <button className="btn btn-primary" disabled={busy || (!files.length && !script.trim()) || (split && !picked) || needsCustomerName(target)} onClick={go}>
            {busy && (!split || analysis) ? <><Spinner small /> Importing…</> : <><Icon name="download" /> {split ? `Import ${picked} greeting${picked === 1 ? '' : 's'}` : 'Import'}</>}
          </button>
        )}
      </div>
    </section>
  )
}
