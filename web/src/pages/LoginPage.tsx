import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { api, ApiError, errorMessage } from '../lib/api'
import { getCachedDevMode, setCachedDevMode } from '../lib/preferences'

export function LoginPage() {
  const { me, loading, refresh } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const [email, setEmail] = useState('')
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [devEmail, setDevEmail] = useState('')
  const [devBusy, setDevBusy] = useState(false)
  const [showDev, setShowDev] = useState(import.meta.env.DEV || getCachedDevMode())
  const probed = useRef(false)

  const from = (location.state as { from?: string } | null)?.from ?? '/'

  // Public instance config tells the login screen whether the dev-only login is
  // available; no authenticated request is needed.
  useEffect(() => {
    if (probed.current) return
    probed.current = true
    api
      .get<{ dev_mode?: boolean }>('/auth/config')
      .then((config) => {
        setCachedDevMode(Boolean(config.dev_mode))
        setShowDev(Boolean(import.meta.env.DEV || config.dev_mode))
      })
      .catch(() => undefined)
  }, [])

  if (!loading && me) return <Navigate to={from} replace />

  const requestLink = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      await api.post('/auth/request-link', { email: email.trim() })
      setSent(true)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const devLogin = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    setDevBusy(true)
    try {
      await api.post('/auth/dev-login', { email: devEmail.trim() })
      await refresh()
      navigate(from, { replace: true })
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        setShowDev(false)
        setError('Development login is not enabled on this instance.')
      } else {
        setError(errorMessage(err))
      }
    } finally {
      setDevBusy(false)
    }
  }

  return (
    <div className="auth-wrap">
      <main className="auth-panel">
        <h1 className="auth-wordmark">
          relay<span className="text-purple">.</span>
        </h1>
        <p className="auth-tagline">one stream. many Spaces. humans and agents.</p>

        {sent ? (
          <div className="stack-12">
            <div className="banner banner-green" role="status">
              Magic link requested. Check your inbox.
            </div>
            <p className="text-[11px] text-faint">
              If <span className="text-fg">{email}</span> is allowed on this instance, a link is on its
              way. Links expire quickly and work once.
            </p>
            <button type="button" className="btn" onClick={() => setSent(false)}>
              Use another address
            </button>
          </div>
        ) : (
          <form onSubmit={requestLink} className="stack-12">
            <div className="field">
              <label htmlFor="login-email">Email</label>
              <input
                id="login-email"
                type="email"
                autoComplete="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="you@example.com"
                autoFocus
              />
            </div>
            <button type="submit" className="btn btn-primary w-full" disabled={busy || !email.trim()}>
              {busy ? 'requesting…' : 'email me a magic link'}
            </button>
            <p className="auth-note">
              No password. Relay emails a single-use link; the session is a cookie on this device.
            </p>
          </form>
        )}

        {error && <div className="banner banner-red mt-3">{error}</div>}

        {showDev && (
          <form onSubmit={devLogin} className="mt-8 border-t border-border pt-4">
            <div className="section-title mb-2">Development quick login</div>
            <div className="flex gap-2">
              <input
                aria-label="Development email"
                type="email"
                required
                value={devEmail}
                onChange={(e) => setDevEmail(e.target.value)}
                placeholder="dev@localhost"
                className="h-8 flex-1 rounded border border-border bg-bg px-2 text-[12px]"
              />
              <button type="submit" className="btn" disabled={devBusy || !devEmail.trim()}>
                {devBusy ? 'signing in…' : 'dev sign in'}
              </button>
            </div>
            <p className="auth-note">Only works when the server runs with RELAY_DEV_MODE=true.</p>
          </form>
        )}
      </main>
    </div>
  )
}
