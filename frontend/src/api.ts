// Typed client for the Go API.

export type Profile = {
  industry: string
  phone: string
  email: string
  website: string
  address: string
  timezone: string
  business_hours: string
  departments: string
  tone: string
  language: string
  notes: string
}

export const emptyProfile = (): Profile => ({
  industry: '', phone: '', email: '', website: '', address: '', timezone: '',
  business_hours: '', departments: '', tone: '', language: '', notes: '',
})

export type Customer = {
  id: string
  name: string
  reference: string
  profile: Profile
  created_at: string
  updated_at: string
  greeting_count?: number
}

export type Project = {
  id: string
  customer_id: string | null
  customer_name: string
  name: string
  description: string
  greeting_count: number
  speech_blocks: number
  recorded: number
  last_activity: string
  created_at: string
  updated_at: string
}

export type ProjectInput = { customer_id?: string; name?: string; description?: string }

// Where copied or moved greetings go. customer_id/project_id "" mean none.
export type CopyOptions = {
  customer_id?: string
  project_id?: string
  name?: string
  recordings?: boolean
  fill_variables?: boolean
  move?: boolean
}

// Audio kept with a greeting as-is (an imported render, a reference take).
export type KeptFile = {
  id: string
  greeting_id: string
  name: string
  source: string
  mime: string
  size: number
  duration_ms: number
  created_by_name: string
  created_at: string
  uses: { clips: number; layers: number } // where this greeting plays it
  asset_id: string | null // the library audio it was copied from
}

export const assetKinds = ['music', 'jingle', 'effect', 'voice', 'other'] as const
export type AssetKind = typeof assetKinds[number]
export const assetKindLabel: Record<AssetKind, string> = { music: 'Music', jingle: 'Jingle', effect: 'Sound effect', voice: 'Voice', other: 'Other' }

// Audio kept once in the library, for any greeting (or one customer's).
export type LibraryAsset = {
  id: string
  name: string
  ext: string
  kind: AssetKind
  tags: string[]
  customer_id: string | null
  customer_name: string
  mime: string
  size: number
  duration_ms: number
  source: string
  license: string
  attribution: string
  license_url: string
  source_url: string // the page it was downloaded from
  notes: string
  created_by_name: string
  created_at: string
  greetings: number // greetings holding a copy
}
export type AssetInput = Partial<{
  name: string; kind: AssetKind; tags: string[]; customer_id: string
  source: string; license: string; attribution: string; license_url: string; source_url: string; notes: string
}>
export type AssetUpload = { added: LibraryAsset[]; failed: { name: string; error: string }[] }

export type ELProject = { id: string; name: string; created_at: number; state: string; can_be_downloaded: boolean }
export type ELChapter = { id: string; name: string; can_be_downloaded: boolean; converted: boolean }
// new_customer_name, when set, names a customer to create first (see resolveTarget); the server never sees it.
export type ImportTarget = { customer_id: string; project_id: string; new_project_name: string; new_customer_name?: string }
// One block of an import being split, and the AI's proposed split.
export type ImportLine = { text: string; pause_ms?: number; section?: string }
export type PlanGreeting = {
  name: string; type: string; start: number; notes: string; include: boolean
  sections: { title: string; start: number }[]
  block_starts: number[]
  variables: { name: string; value: string }[]
}
export type SplitPlan = { line_count: number; greetings: PlanGreeting[] }
export type ImportResult = { project_id: string; greetings: { id: string; name: string }[]; notes: string[] }

export type Field = { key: string; label: string; placeholder?: string; help?: string }

export type ProviderType = {
  id: string
  label: string
  description: string
  needs_key: boolean
  default_base_url: string
  default_model: string
  default_voice?: string
  options: Field[] | null
  supports_style?: boolean
}

export type Provider = {
  id: string
  label: string
  kind: 'tts' | 'llm'
  type: string
  base_url: string
  model: string
  options: Record<string, string>
  enabled: boolean
  has_key: boolean
  key_hint: string
  type_label: string
  ready: boolean
  problem?: string
  default_voice?: string
  supports_style?: boolean
}

export type Voice = { id: string; name: string; language?: string; gender?: string; description?: string }

export type Format = { ID: string; Label: string; Ext: string }

export type GreetingType = { id: string; label: string; description: string }

export type Meta = {
  tts_types: ProviderType[]
  llm_types: ProviderType[]
  formats: Format[]
  greeting_types: GreetingType[]
}

export type Settings = {
  speed: number
  model: string
  instructions: string
  gap_ms: number
  trim_silence: boolean
  normalize: boolean
  lead_in_ms?: number // silence before the first block, for tracks to play alone
  tail_ms?: number // and after the last
}

export type Role = 'admin' | 'editor' | 'viewer'

export type User = {
  id: string
  email: string
  name: string
  role: Role
  disabled: boolean
  last_login_at: string | null
  created_at: string
}

export type AuthStatus = { setup_required: boolean; user: User | null }

export type TagCount = { tag: string; count: number }

export type Take = {
  id: string
  block_id: string
  status: 'pending' | 'processing' | 'ready' | 'failed'
  provider: string
  voice: string
  text: string
  speed: number
  model: string
  instructions: string
  duration_ms: number
  error: string
  created_at: string
  finished_at: string | null
  created_by_name: string
}

export type BlockState = 'pause' | 'empty' | 'generating' | 'failed' | 'stale' | 'ready'

export type Spec = { provider: string; voice: string; text: string; speed: number; model: string; instructions: string }

export type Block = {
  id: string
  section_index: number
  section_title: string
  position: number
  kind: 'speech' | 'pause' | 'clip'
  text: string // a clip: the kept file's name
  pause_ms: number
  provider: string
  voice: string
  speed: number | null
  style: string
  current_take_id: string | null
  state: BlockState
  spec: Spec
  last_error?: string // the latest attempt failed, even when older audio is kept
  problem?: string // why it can't be generated as set up (provider removed, off, no key)
  unresolved?: string[]
  duration_ms: number
  takes: Take[]
  trim_start_ms: number
  trim_end_ms: number
  file_id?: string // clips
}

export type TimelineClip = {
  kind: 'speech' | 'clip' | 'pause' | 'gap'
  block_id?: string
  section_index: number
  text?: string
  state?: string
  start_ms: number
  duration_ms: number
  estimated?: boolean
  peaks?: number[]
  trim_start_ms: number
  trim_end_ms: number
  source_ms: number
  file_id?: string
  take_id?: string
  error?: string
}
export type Timeline = {
  duration_ms: number
  complete: boolean
  peak_ms: number
  settings: Settings
  sections: { index: number; title: string; start_ms: number; duration_ms: number }[]
  clips: TimelineClip[]
  layers: TimelineLayer[]
  lead_in_ms: number
  tail_ms: number
  splits: TimelineSplit[] // in order
  parts: TimelinePart[] // the files it exports to at its splits; one when there are none
}

// A point where the greeting is cut into separate files, across every track.
// cuts is false when it falls on another split or past the end, and does nothing.
export type TimelineSplit = { id: string; at_ms: number; cuts: boolean }
export type TimelinePart = { name: string; start_ms: number; duration_ms: number }

// A kept file on a track under the voice, with its ducking and fades.
export type Layer = {
  id: string
  greeting_id: string
  file_id: string
  track: number
  anchor_block_id: string | null
  offset_ms: number
  trim_start_ms: number
  length_ms: number // 0: the file once, or to the end when looping
  loop: boolean
  volume_db: number
  fade_in_ms: number
  fade_out_ms: number
  duck: boolean
  duck_db: number
  attack_ms: number
  release_ms: number
  duck_under_tracks: boolean
  muted: boolean
}
export type LayerInput = Partial<Omit<Layer, 'id' | 'greeting_id' | 'anchor_block_id'>> & { anchor_block_id?: string }
export type TimelineLayer = Layer & {
  name: string
  start_ms: number
  duration_ms: number
  source_ms: number
  play_trim_ms: number
  peaks: number[] // level at its volume, before ducking
  gain: number[] // ducking and fades, 0–1, one per peak
}

export type Section = { index: number; title: string; duration_ms: number; blocks: Block[] }

export type Summary = {
  speech: number
  ready: number
  stale: number
  generating: number
  failed: number
  empty: number
  errors: number // speech blocks whose latest attempt failed
  problems: number // speech blocks that can't be generated as set up
  duration_ms: number
}

export type Greeting = {
  id: string
  customer_id: string | null
  customer_name: string
  project_id: string | null
  project_name: string
  name: string
  tags: string[]
  script: string
  provider: string
  voice: string
  settings: Settings
  variables: Record<string, string>
  // How the voice reads each variable value that a pronunciation changes.
  spoken_variables?: Record<string, string>
  version: number
  created_by_name: string
  updated_by_name: string
  created_at: string
  updated_at: string
  sections: Section[]
  summary: Summary
  splits: number // points it is cut into files at
}

export type GreetingListItem = {
  id: string
  customer_id: string | null
  customer_name: string
  project_id: string | null
  project_name: string
  name: string
  tags: string[]
  provider: string
  voice: string
  speech_blocks: number
  recorded: number
  generating: number
  updated_at: string
  updated_by_name: string
}

export type GreetingInput = Partial<Pick<Greeting, 'customer_id' | 'project_id' | 'name' | 'tags' | 'script' | 'provider' | 'voice' | 'settings' | 'variables'>> & {
  base_version?: number
}

export type RevisionKind = 'created' | 'edit' | 'timeline' | 'generate' | 'restore' | 'baseline'

// A saved snapshot of a greeting. Back-to-back saves by one person are folded
// into one revision; every generation leaves a checkpoint.
export type Revision = {
  id: string
  greeting_id: string
  number: number
  kind: RevisionKind
  note: string
  label: string
  name: string
  script: string
  provider: string
  voice: string
  settings: Settings
  variables: Record<string, string>
  tags: string[]
  added: number
  removed: number
  saves: number
  takes: number
  generated: string[]
  timeline: TimelineState | null // null: from before the history kept timelines
  created_by: string | null
  created_by_name: string
  created_at: string
  updated_at: string
}

// What a version keeps of the timeline beyond its script.
export type TimelineState = {
  blocks: { id: string; take_id?: string; trim_start_ms?: number; trim_end_ms?: number }[]
  layers: (Layer & { name: string })[]
  splits: { id: string; anchor_block_id: string | null; offset_ms: number; from_end: boolean }[]
}

// An instruction the AI writer follows so voices read scripts well. providers empty: every voice.
export type WritingRule = { id: string; instruction: string; providers: string[]; enabled: boolean }

// A word or phrase rewritten before it is sent to a voice. It belongs to one of a customer,
// a project or a greeting; with none it applies to everyone. The narrowest entry wins.
export type Pronunciation = {
  id: string; customer_id: string | null; project_id: string | null; greeting_id: string | null
  word: string; say_as: string; match_case: boolean
}
export type PronScope = { customer_id?: string; project_id?: string; greeting_id?: string }

export type Suggestion = { type: string; title: string; script: string; notes: string }
// A pronunciation the AI writer proposes for a variable's value: the script keeps {{variable}}.
export type VariableFix = { variable: string; value: string; word: string; say_as: string }
export type SuggestResult = { suggestions: Suggestion[]; pronunciations: VariableFix[] }

export type SuggestInput = {
  provider: string
  customer_id?: string
  greeting_id?: string
  company_name?: string
  profile?: Profile
  types: string[]
  holiday_name?: string
  variants?: number
  instructions?: string
  current_script?: string
  fix_for_speech?: boolean
  tts_provider?: string
  // Values for {{variables}}; the server adds a greeting's saved ones.
  variables?: Record<string, string>
}

export type BlockEdit = {
  text?: string
  pause_ms?: number
  provider?: string
  voice?: string
  speed?: number
  style?: string
  delete?: boolean
  insert_kind?: 'pause' | 'speech'
  insert_text?: string
  trim_start_ms?: number
  trim_end_ms?: number
  duplicate?: boolean
  move?: Anchor
  split_at_ms?: number
}

// Where a block goes: before or after another block, or at the end of a section.
export type Anchor = { block_id?: string; after?: boolean; section?: number }

// ---- Sharing with customers -----------------------------------------------------

export type ShareScope = 'greetings' | 'project' | 'customer'

export type ShareLink = {
  id: string
  token: string
  customer_id: string | null
  customer_name: string
  scope: ShareScope
  project_id: string | null
  project_name: string
  greeting_ids: string[]
  title: string
  message: string
  allow_requests: boolean
  allowed_emails: string[]
  expires_at: string | null
  revoked_at: string | null
  views: number
  last_viewed_at: string | null
  created_by_name: string
  created_at: string
}

export type ShareInput = {
  customer_id?: string
  scope?: ShareScope
  project_id?: string
  greeting_ids?: string[]
  title?: string
  message?: string
  allow_requests?: boolean
  allowed_emails?: string[]
  expires_in_days?: number
  revoked?: boolean
}

export type RequestStatus = 'open' | 'in_progress' | 'in_review' | 'done' | 'declined'

export type WorkMode = '' | 'in_place' | 'new_greeting' | 'clone_project'

export type ReviewStatus = 'pending' | 'approved' | 'changes_requested' | 'withdrawn'

export type ReviewSummary = {
  id: string
  token: string
  message: string
  status: ReviewStatus
  expires_at: string | null
  decided_at: string | null
  decided_name: string
  decided_email: string
  decision_note: string
  views: number
  items: number
  created_by_name: string
  created_at: string
}

export type RequestComment = {
  id: string
  author: 'staff' | 'customer'
  author_name: string
  body: string
  created_at: string
}

export type ChangeRequest = {
  id: string
  number: number
  customer_id: string | null
  customer_name: string
  share_link_id: string | null
  share_title: string
  greeting_id: string | null
  greeting_name: string
  greeting_version: number
  status: RequestStatus
  source: 'customer' | 'staff'
  requester_name: string
  requester_email: string
  message: string
  section: string
  quote: string
  variables: Record<string, string>
  created_by_name: string
  resolved_by_name: string
  resolved_at: string | null
  comment_count: number
  comments?: RequestComment[]
  work_mode: WorkMode
  target_greeting_id: string | null
  target_greeting_name: string
  target_project_id: string | null
  target_project_name: string
  reviews?: ReviewSummary[]
  created_at: string
  updated_at: string
}

export type RequestInput = {
  customer_id?: string
  greeting_id?: string
  name?: string
  email?: string
  message: string
  section?: string
  quote?: string
  variables?: Record<string, string>
}

export const requestStatusLabel: Record<RequestStatus, string> = {
  open: 'New', in_progress: 'In progress', in_review: 'Waiting for approval', done: 'Done', declined: 'Declined',
}

export const reviewUrl = (token: string) => `${window.location.origin}/review/${token}`

export const shareUrl = (token: string) => `${window.location.origin}/share/${token}`

export const shareActive = (l: ShareLink) => !l.revoked_at && (!l.expires_at || new Date(l.expires_at) > new Date())

export class ApiError extends Error {
  status: number
  body: Record<string, unknown>
  constructor(status: number, body: Record<string, unknown>) {
    super(typeof body.error === 'string' ? body.error : `Request failed (${status})`)
    this.status = status
    this.body = body
  }
  get code() { return typeof this.body.code === 'string' ? this.body.code : '' }
}

// Called when a request comes back 401 (session expired or signed out elsewhere).
let onUnauthorized: () => void = () => {}
export const setUnauthorizedHandler = (fn: () => void) => { onUnauthorized = fn }

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const init: RequestInit = { method, headers: {} }
  if (body instanceof FormData) {
    init.body = body
  } else if (body !== undefined) {
    init.body = JSON.stringify(body)
    ;(init.headers as Record<string, string>)['Content-Type'] = 'application/json'
  }
  const res = await fetch('/api' + path, init)
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let data: unknown = undefined
  try {
    data = text ? JSON.parse(text) : undefined
  } catch {
    data = { error: text }
  }
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/auth/')) onUnauthorized()
    throw new ApiError(res.status, (data as Record<string, unknown>) ?? {})
  }
  return data as T
}

// The model's output as it streams in while drafting.
export type SuggestEvent = { type: 'thinking' | 'text'; text: string } | { type: 'ping'; elapsed: number }

// streamNDJSON posts a request whose reply is one JSON object per line: progress events
// go to onEvent, and it resolves with the final {"type":"done"} object or throws on {"type":"error"}.
async function streamNDJSON<T>(path: string, body: BodyInit, headers: Record<string, string>, onEvent?: (e: SuggestEvent) => void): Promise<T> {
  const res = await fetch('/api' + path, { method: 'POST', headers, body })
  if (!res.ok || !res.body) {
    let data: Record<string, unknown> = {}
    try { data = await res.json() } catch { /* not json */ }
    if (res.status === 401) onUnauthorized()
    throw new ApiError(res.status, data)
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
  let buf = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buf += value
    let nl: number
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim()
      buf = buf.slice(nl + 1)
      if (!line) continue
      const ev = JSON.parse(line)
      if (ev.type === 'done') return ev as T
      if (ev.type === 'error') throw new ApiError(422, { error: ev.error })
      onEvent?.(ev)
    }
  }
  throw new Error('The connection to the server closed before the AI writer finished.')
}

// suggestStream drafts greetings, passing the model's thinking and output to onEvent as they arrive.
async function suggestStream(input: SuggestInput, onEvent?: (e: SuggestEvent) => void): Promise<SuggestResult> {
  const done = await streamNDJSON<Partial<SuggestResult>>('/suggest/stream', JSON.stringify(input), { 'Content-Type': 'application/json' }, onEvent)
  return { suggestions: done.suggestions ?? [], pronunciations: done.pronunciations ?? [] }
}

async function blob(method: string, path: string, body?: unknown): Promise<Blob> {
  const res = await fetch('/api' + path, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
  })
  if (!res.ok) {
    let data: Record<string, unknown> = {}
    try { data = await res.json() } catch { /* not json */ }
    throw new ApiError(res.status, data)
  }
  return res.blob()
}

export const api = {
  authStatus: () => req<AuthStatus>('GET', '/auth/status'),
  setup: (u: { name: string; email: string; password: string }) => req<{ user: User }>('POST', '/auth/setup', u),
  login: (email: string, password: string) => req<{ user: User }>('POST', '/auth/login', { email, password }),
  logout: () => req<void>('POST', '/auth/logout'),
  updateMe: (u: { name?: string; password?: string; current_password?: string }) => req<{ user: User }>('PUT', '/me', u),
  users: () => req<User[]>('GET', '/users'),
  createUser: (u: { name: string; email: string; role: Role; password: string }) => req<User>('POST', '/users', u),
  updateUser: (id: string, u: Partial<{ name: string; email: string; role: Role; password: string; disabled: boolean }>) => req<User>('PUT', `/users/${id}`, u),
  deleteUser: (id: string) => req<void>('DELETE', `/users/${id}`),
  tags: (customerId?: string) => req<TagCount[]>('GET', '/tags' + (customerId ? `?customer_id=${customerId}` : '')),

  meta: () => req<Meta>('GET', '/meta'),

  providers: (kind?: 'tts' | 'llm') => req<Provider[]>('GET', '/providers' + (kind ? `?kind=${kind}` : '')),
  createProvider: (p: Record<string, unknown>) => req<Provider>('POST', '/providers', p),
  updateProvider: (id: string, p: Record<string, unknown>) => req<Provider>('PUT', `/providers/${id}`, p),
  deleteProvider: (id: string) => req<void>('DELETE', `/providers/${id}`),
  voices: (id: string) => req<Voice[]>('GET', `/providers/${id}/voices`),
  testTTS: (id: string, voice?: string, text?: string) => blob('POST', `/providers/${id}/test`, { voice, text }),
  testLLM: (id: string) => req<{ reply: string }>('POST', `/providers/${id}/test`, {}),

  customers: () => req<Customer[]>('GET', '/customers'),
  customer: (id: string) => req<Customer>('GET', `/customers/${id}`),
  saveCustomer: (c: Partial<Customer>) =>
    c.id ? req<Customer>('PUT', `/customers/${c.id}`, c) : req<Customer>('POST', '/customers', c),
  deleteCustomer: (id: string) => req<void>('DELETE', `/customers/${id}`),

  writingRules: () => req<WritingRule[]>('GET', '/writing-rules'),
  saveWritingRule: (r: Partial<WritingRule>) =>
    r.id ? req<WritingRule>('PUT', `/writing-rules/${r.id}`, r) : req<WritingRule>('POST', '/writing-rules', r),
  deleteWritingRule: (id: string) => req<void>('DELETE', `/writing-rules/${id}`),
  // The entries that apply in a scope: its own and those of the levels above it.
  pronunciations: (scope: PronScope = {}) => {
    const q = new URLSearchParams(Object.entries(scope).filter(([, v]) => v) as [string, string][]).toString()
    return req<Pronunciation[]>('GET', '/pronunciations' + (q ? `?${q}` : ''))
  },
  savePronunciation: (p: Partial<Pronunciation>) =>
    p.id ? req<Pronunciation>('PUT', `/pronunciations/${p.id}`, p) : req<Pronunciation>('POST', '/pronunciations', p),
  deletePronunciation: (id: string) => req<void>('DELETE', `/pronunciations/${id}`),

  suggest: (input: SuggestInput, onEvent?: (e: SuggestEvent) => void) => suggestStream(input, onEvent),

  greetings: (customerId?: string, projectId?: string) => {
    const q = new URLSearchParams()
    if (customerId) q.set('customer_id', customerId)
    if (projectId) q.set('project_id', projectId)
    const qs = q.toString()
    return req<GreetingListItem[]>('GET', '/greetings' + (qs ? `?${qs}` : ''))
  },
  copyGreetings: (ids: string[], opts: CopyOptions) => req<{ ids: string[] }>('POST', '/greetings/copy', { ids, ...opts }),

  projects: (customerId?: string) => req<Project[]>('GET', '/projects' + (customerId ? `?customer_id=${customerId}` : '')),
  project: (id: string) => req<Project>('GET', `/projects/${id}`),
  createProject: (p: ProjectInput) => req<Project>('POST', '/projects', p),
  updateProject: (id: string, p: ProjectInput) => req<Project>('PUT', `/projects/${id}`, p),
  deleteProject: (id: string, withGreetings: boolean) => req<void>('DELETE', `/projects/${id}${withGreetings ? '?greetings=delete' : ''}`),
  cloneProject: (id: string, opts: { customer_id?: string; name?: string; recordings: boolean; fill_variables: boolean }) =>
    req<Project>('POST', `/projects/${id}/clone`, opts),

  files: (greetingId: string) => req<KeptFile[]>('GET', `/greetings/${greetingId}/files`),
  uploadFile: (greetingId: string, file: File) => {
    const fd = new FormData()
    fd.append('file', file)
    return req<KeptFile>('POST', `/greetings/${greetingId}/files`, fd)
  },
  // force also removes the tracks that play the file; clip blocks must go first.
  saveFileToLibrary: (fileId: string) => req<LibraryAsset>('POST', `/files/${fileId}/library`),
  library: () => req<LibraryAsset[]>('GET', '/library'),
  // fields apply to every file: kind ('auto' guesses from length), tags (comma-separated), customer_id, licence fields.
  uploadAssets: (files: File[], fields: Record<string, string>) => {
    const fd = new FormData()
    files.forEach((f) => fd.append('file', f))
    Object.entries(fields).forEach(([k, v]) => fd.append(k, v))
    return req<AssetUpload>('POST', '/library', fd)
  },
  updateAsset: (id: string, a: AssetInput) => req<LibraryAsset>('PATCH', `/library/${id}`, a),
  deleteAsset: (id: string) => req<void>('DELETE', `/library/${id}`),
  useAsset: (greetingId: string, assetId: string) => req<KeptFile>('POST', `/greetings/${greetingId}/library/${assetId}`),
  deleteFile: (id: string, force = false) => req<void>('DELETE', `/files/${id}${force ? '?force' : ''}`),

  elProjects: (provider: string) => req<ELProject[]>('GET', `/import/elevenlabs/${provider}/projects`),
  elProject: (provider: string, id: string) => req<{ id: string; name: string; chapters: ELChapter[] }>('GET', `/import/elevenlabs/${provider}/projects/${id}`),
  elImport: (provider: string, body: ImportTarget & { project: string; chapters: string[]; audio: boolean; tags: string[] }) =>
    req<ImportResult>('POST', `/import/elevenlabs/${provider}`, body),
  fileImport: (fd: FormData) => req<ImportResult>('POST', '/import/files', fd),
  analyzeImport: (fd: FormData, onEvent?: (e: SuggestEvent) => void) =>
    streamNDJSON<{ lines: ImportLine[]; plan: SplitPlan }>('/import/files/analyze', fd, {}, onEvent),
  greeting: (id: string) => req<Greeting>('GET', `/greetings/${id}`),
  cachedSamples: (provider: string, text: string, speed: number) =>
    req<{ voices: string[]; text: string }>('GET', `/providers/${encodeURIComponent(provider)}/samples?${sampleQuery(text, speed)}`),
  createGreeting: (g: GreetingInput) => req<Greeting>('POST', '/greetings', g),
  createGreetings: (greetings: GreetingInput[], generate: boolean) =>
    req<{ ids: string[] }>('POST', '/greetings/batch', { greetings, generate }),
  updateGreeting: (id: string, g: GreetingInput) => req<Greeting>('PUT', `/greetings/${id}`, g),
  deleteGreeting: (id: string) => req<void>('DELETE', `/greetings/${id}`),
  duplicateGreeting: (id: string, name: string, customer_id?: string | null) =>
    req<Greeting>('POST', `/greetings/${id}/duplicate`, { name, customer_id }),
  generate: (id: string, opts: { scope?: 'needed' | 'all'; section?: number; blocks?: string[] }) =>
    req<{ queued: number }>('POST', `/greetings/${id}/generate`, opts),

  timeline: (id: string) => req<Timeline>('GET', `/greetings/${id}/timeline`),
  revisions: (id: string) => req<Revision[]>('GET', `/greetings/${id}/revisions`),
  restoreRevision: (id: string, rev: string, base_version?: number) =>
    req<Greeting>('POST', `/greetings/${id}/revisions/${rev}/restore`, { base_version }),
  // Everything on the timeline as that version had it, not just the script.
  restoreTimeline: (id: string, rev: string, base_version?: number) =>
    req<Greeting>('POST', `/greetings/${id}/revisions/${rev}/restore`, { base_version, timeline: true }),
  labelRevision: (id: string, rev: string, label: string) =>
    req<Revision>('PATCH', `/greetings/${id}/revisions/${rev}`, { label }),

  editBlock: (id: string, e: BlockEdit) => req<Greeting>('PATCH', `/blocks/${id}`, e),
  addLayer: (greetingId: string, l: LayerInput) => req<Greeting>('POST', `/greetings/${greetingId}/layers`, l),
  updateLayer: (id: string, l: LayerInput) => req<Greeting>('PATCH', `/layers/${id}`, l),
  deleteLayer: (id: string) => req<Greeting>('DELETE', `/layers/${id}`),
  addSplit: (greetingId: string, at_ms: number) => req<Greeting>('POST', `/greetings/${greetingId}/splits`, { at_ms }),
  moveSplit: (id: string, at_ms: number) => req<Greeting>('PATCH', `/splits/${id}`, { at_ms }),
  deleteSplit: (id: string) => req<Greeting>('DELETE', `/splits/${id}`),
  insertClip: (greetingId: string, fileId: string, at: Anchor) => req<Greeting>('POST', `/greetings/${greetingId}/clips`, { file_id: fileId, at }),
  generateBlock: (id: string) => req<{ queued: number }>('POST', `/blocks/${id}/generate`),
  setCurrentTake: (blockId: string, takeId: string) => req<Greeting>('PUT', `/blocks/${blockId}/current`, { take_id: takeId }),
  uploadTake: (blockId: string, file: File) => {
    const fd = new FormData()
    fd.append('file', file)
    return req<Greeting>('POST', `/blocks/${blockId}/upload`, fd)
  },
  deleteTake: (id: string) => req<void>('DELETE', `/takes/${id}`),

  shares: (f: { customer_id?: string; project_id?: string; greeting_id?: string } = {}) =>
    req<ShareLink[]>('GET', '/shares?' + new URLSearchParams(f as Record<string, string>)),
  createShare: (s: ShareInput) => req<ShareLink>('POST', '/shares', s),
  updateShare: (id: string, s: ShareInput) => req<ShareLink>('PUT', `/shares/${id}`, s),
  deleteShare: (id: string) => req<void>('DELETE', `/shares/${id}`),

  requests: (f: { status?: string; customer_id?: string; greeting_id?: string; project_id?: string; share_link_id?: string } = {}) =>
    req<ChangeRequest[]>('GET', '/requests?' + new URLSearchParams(f as Record<string, string>)),
  requestCounts: () => req<{ open: number; in_progress: number }>('GET', '/requests/counts'),
  request: (id: string) => req<ChangeRequest>('GET', `/requests/${id}`),
  createRequest: (r: RequestInput) => req<ChangeRequest>('POST', '/requests', r),
  setRequestStatus: (id: string, status: RequestStatus) => req<ChangeRequest>('PATCH', `/requests/${id}`, { status }),
  deleteRequest: (id: string) => req<void>('DELETE', `/requests/${id}`),
  commentRequest: (id: string, body: string) => req<ChangeRequest>('POST', `/requests/${id}/comments`, { body }),
  applyRequestVariables: (id: string) => req<ChangeRequest>('POST', `/requests/${id}/apply-variables`),
  startWork: (id: string, w: { mode: WorkMode; name?: string; recordings?: boolean; apply_variables?: boolean }) =>
    req<ChangeRequest>('POST', `/requests/${id}/start`, w),
  sendReview: (id: string, r: { message?: string; expires_in_days?: number }) => req<ReviewSummary>('POST', `/requests/${id}/reviews`, r),
  withdrawReview: (id: string) => req<void>('POST', `/reviews/${id}/withdraw`),
}

export const takeUrl = (id: string) => `/api/takes/${id}/audio`
const sampleQuery = (text: string, speed: number) => `text=${encodeURIComponent(text)}&speed=${speed}`
// A voice saying text: cached on the server, or made once (spending the provider's credits).
export const sampleUrl = (provider: string, voice: string, text: string, speed: number) =>
  `/api/providers/${encodeURIComponent(provider)}/sample?voice=${encodeURIComponent(voice)}&${sampleQuery(text, speed)}`
export const assetUrl = (id: string, download = false) => `/api/library/${id}/audio${download ? '?download' : ''}`
export const fileUrl = (id: string, download = false) => `/api/files/${id}/audio${download ? '?download' : ''}`
// One block's current recording, encoded in an export format. v busts the cache after a new take.
export const blockAudioUrl = (id: string, format: string, v?: string | null) =>
  `/api/blocks/${id}/audio?format=${format}${v ? `&v=${v}` : ''}`

// Short names for formats where space is tight (block menu).
export const formatShort: Record<string, string> = {
  wav8k: 'WAV 8k', ulaw: 'µ-law', alaw: 'A-law', wav16k: 'WAV 16k', wav: 'WAV 24k', mp3: 'MP3',
}
export type ExportSplit = 'none' | 'part' | 'section' | 'block'

export const greetingAudioUrl = (id: string, opts: { section?: number; format?: string; v?: string; split?: ExportSplit } = {}) => {
  const q = new URLSearchParams()
  if (opts.section !== undefined) q.set('section', String(opts.section))
  if (opts.split && opts.split !== 'none') q.set('split', opts.split)
  if (opts.format) q.set('format', opts.format)
  if (opts.v) q.set('v', opts.v)
  return `/api/greetings/${id}/audio?${q}`
}

export function fmtDuration(ms: number): string {
  if (!ms) return '0:00'
  const s = Math.round(ms / 100) / 10
  if (s < 60) return `${s.toFixed(1)}s`
  const m = Math.floor(s / 60)
  return `${m}:${String(Math.round(s % 60)).padStart(2, '0')}`
}

export function fmtAgo(iso: string): string {
  const d = (Date.now() - new Date(iso).getTime()) / 1000
  if (d < 60) return 'just now'
  if (d < 3600) return `${Math.floor(d / 60)}m ago`
  if (d < 86400) return `${Math.floor(d / 3600)}h ago`
  if (d < 86400 * 7) return `${Math.floor(d / 86400)}d ago`
  return new Date(iso).toLocaleDateString()
}

// Greeting types (used by the AI drafter) become tags: after_hours -> after-hours.
export const tagFromType = (type: string) => type.replace(/_/g, '-')

// Tags offered before any are in use.
export const suggestedTags = (types: GreetingType[] | undefined) => (types ?? []).map((t) => tagFromType(t.id))
