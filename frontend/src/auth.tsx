import { createContext, useCallback, useContext, useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { api, setUnauthorizedHandler, type User } from './api'
import { Icon, Spinner } from './components/ui'

type Auth = {
  user: User
  canEdit: boolean
  isAdmin: boolean
  setUser: (u: User) => void
  logout: () => Promise<void>
}

const AuthContext = createContext<Auth | null>(null)

export function useAuth(): Auth {
  const a = useContext(AuthContext)
  if (!a) throw new Error('useAuth outside AuthGate')
  return a
}

// AuthGate shows first-run setup or sign-in until there is a session, then the app.
export function AuthGate({ children }: { children: ReactNode }) {
  const [state, setState] = useState<{ loading: boolean; setup: boolean; user: User | null; expired: boolean }>({
    loading: true, setup: false, user: null, expired: false,
  })

  const refresh = useCallback(() => {
    api.authStatus()
      .then((s) => setState({ loading: false, setup: s.setup_required, user: s.user, expired: false }))
      .catch(() => setState((p) => ({ ...p, loading: false })))
  }, [])

  useEffect(() => {
    refresh()
    setUnauthorizedHandler(() => setState((p) => (p.user ? { ...p, user: null, expired: true } : p)))
  }, [refresh])

  const signedIn = (user: User) => setState({ loading: false, setup: false, user, expired: false })

  if (state.loading) return <div className="page-loading"><Spinner /></div>
  if (!state.user) {
    return <SignIn setup={state.setup} expired={state.expired} onDone={signedIn} />
  }
  const user = state.user
  const value: Auth = {
    user,
    canEdit: user.role === 'admin' || user.role === 'editor',
    isAdmin: user.role === 'admin',
    setUser: (u) => setState((p) => ({ ...p, user: u })),
    logout: async () => {
      await api.logout().catch(() => {})
      setState({ loading: false, setup: false, user: null, expired: false })
    },
  }
  // Re-mount the app per user so no state leaks between accounts.
  return <AuthContext.Provider value={value}><div key={user.id} style={{ display: 'contents' }}>{children}</div></AuthContext.Provider>
}

function SignIn({ setup, expired, onDone }: { setup: boolean; expired: boolean; onDone: (u: User) => void }) {
  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState(expired ? 'Your session ended. Sign in again.' : '')
  const [busy, setBusy] = useState(false)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const { user } = setup ? await api.setup({ name, email, password }) : await api.login(email, password)
      onDone(user)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="auth-screen">
      <form className="auth-card" onSubmit={submit}>
        <div className="brand auth-brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="wave" size={18} /></span>
          Recording Manager
        </div>
        <h1>{setup ? 'Create the admin account' : 'Sign in'}</h1>
        {setup && <p className="muted">This is a new installation. The first account manages users and providers; you can add your team afterwards.</p>}
        {setup && (
          <label className="field"><span>Your name</span>
            <input className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
          </label>
        )}
        <label className="field"><span>Email</span>
          <input className="input" type="email" required autoFocus={!setup} value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="username" />
        </label>
        <label className="field"><span>Password</span>
          <input className="input" type="password" required minLength={setup ? 8 : undefined} value={password}
            onChange={(e) => setPassword(e.target.value)} autoComplete={setup ? 'new-password' : 'current-password'} />
          {setup && <small>At least 8 characters.</small>}
        </label>
        {error && <p className="error-text" role="alert">{error}</p>}
        <button className="btn btn-primary btn-block" disabled={busy}>{busy && <Spinner small />} {setup ? 'Create account' : 'Sign in'}</button>
        {!setup && <p className="muted small">No account? Ask an admin to add you.</p>}
      </form>
    </div>
  )
}
