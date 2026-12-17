import { StrictMode, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { SpeechPage } from './components/Pronunciations'
import { BrowserRouter, Link, Navigate, NavLink, Route, Routes } from 'react-router-dom'
import { AuthGate, useAuth } from './auth'
import { AppProvider } from './context'
import { Icon, Menu } from './components/ui'
import { GreetingEditor } from './pages/GreetingEditor'
import { CustomerPage, CustomersPage, GreetingsPage } from './pages/Lists'
import { ProvidersPage } from './pages/Providers'
import { ProjectPage, ProjectsPage } from './pages/Projects'
import { ImportPage } from './pages/Import'
import { AccountModal, UsersPage } from './pages/Users'
import { Wizard } from './pages/Wizard'
import { SharePage } from './pages/Share'
import { ReviewPage } from './pages/Review'
import { RequestsPage } from './pages/Requests'
import { LibraryPage } from './pages/Library'
import { useRequestCounts } from './components/Sharing'
import './styles.css'

function UserMenu() {
  const { user, logout } = useAuth()
  const [account, setAccount] = useState(false)
  return (
    <div className="user-box">
      <span className="avatar" aria-hidden="true">{(user.name || user.email).slice(0, 1).toUpperCase()}</span>
      <span className="user-text">
        <strong>{user.name}</strong>
        <span className="muted">{user.role}</span>
      </span>
      <Menu label="Account" align="left">
        {(close) => (
          <>
            <div className="menu-note">{user.email}</div>
            <button role="menuitem" className="menu-item" onClick={() => { close(); setAccount(true) }}><Icon name="user" /> Account</button>
            <button role="menuitem" className="menu-item" onClick={() => { close(); logout() }}><Icon name="logout" /> Sign out</button>
          </>
        )}
      </Menu>
      {account && <AccountModal onClose={() => setAccount(false)} />}
    </div>
  )
}

function App() {
  const { canEdit, isAdmin } = useAuth()
  const counts = useRequestCounts()
  return (
    <div className="shell">
      <nav className="sidebar" aria-label="Main">
        <Link to="/" className="brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="wave" size={18} /></span>
          Recording Manager
        </Link>
        {canEdit && <Link to="/new" className="btn btn-primary btn-block"><Icon name="sparkle" /> New project</Link>}
        <NavLink to="/greetings" className="nav-item"><Icon name="wave" /> Greetings</NavLink>
        <NavLink to="/customers" className="nav-item"><Icon name="users" /> Customers</NavLink>
        <NavLink to="/projects" className="nav-item"><Icon name="folder" /> Projects</NavLink>
        <NavLink to="/requests" className="nav-item"><Icon name="flag" /> Requests
          {counts.open > 0 && <span className="nav-count" title={`${counts.open} new`}>{counts.open}</span>}
        </NavLink>
        <NavLink to="/library" className="nav-item"><Icon name="music" /> Library</NavLink>
        {canEdit && <NavLink to="/import" className="nav-item"><Icon name="upload" /> Import</NavLink>}
        <NavLink to="/speech" className="nav-item"><Icon name="speech" /> Speech rules</NavLink>
        <NavLink to="/providers" className="nav-item"><Icon name="plug" /> Providers</NavLink>
        {isAdmin && <NavLink to="/users" className="nav-item"><Icon name="key" /> Users</NavLink>}
        <div className="spacer-v" />
        <UserMenu />
      </nav>
      <main className="main">
        <Routes>
          <Route path="/" element={<Navigate to="/greetings" replace />} />
          <Route path="/greetings" element={<GreetingsPage />} />
          <Route path="/greetings/:id" element={<GreetingEditor />} />
          <Route path="/customers" element={<CustomersPage />} />
          <Route path="/customers/:id" element={<CustomerPage />} />
          <Route path="/projects" element={<ProjectsPage />} />
          <Route path="/projects/:id" element={<ProjectPage />} />
          <Route path="/requests" element={<RequestsPage />} />
          <Route path="/requests/:id" element={<RequestsPage />} />
          <Route path="/library" element={<LibraryPage />} />
          {canEdit && <Route path="/import" element={<ImportPage />} />}
          {canEdit && <Route path="/customers/:customerId/draft" element={<Wizard />} />}
          {canEdit && <Route path="/new" element={<Wizard />} />}
          <Route path="/speech" element={<SpeechPage />} />
          <Route path="/pronunciations" element={<Navigate to="/speech" replace />} />
          <Route path="/providers" element={<ProvidersPage />} />
          {isAdmin && <Route path="/users" element={<UsersPage />} />}
          <Route path="*" element={<div className="page"><h1>Not found</h1><Link to="/">Go home</Link></div>} />
        </Routes>
      </main>
    </div>
  )
}

// Share links are opened by customers, who have no account: they skip sign-in.
const shareToken = window.location.pathname.match(/^\/share\/([A-Za-z0-9_-]+)\/?$/)?.[1]
const reviewToken = window.location.pathname.match(/^\/review\/([A-Za-z0-9_-]+)\/?$/)?.[1]

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    {shareToken ? <SharePage token={shareToken} /> : reviewToken ? <ReviewPage token={reviewToken} /> : (
      <BrowserRouter>
        <AuthGate>
          <AppProvider>
            <App />
          </AppProvider>
        </AuthGate>
      </BrowserRouter>
    )}
  </StrictMode>,
)
