import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'

export function VerifyPage() {
  const [params] = useSearchParams()
  const token = params.get('token') ?? ''
  const { refresh } = useAuth()
  const navigate = useNavigate()
  const [state, setState] = useState<'working' | 'error'>('working')
  const [error, setError] = useState<string | null>(null)
  const ran = useRef(false)

  useEffect(() => {
    if (ran.current) return
    ran.current = true
    if (!token) {
      setState('error')
      setError('This link has no token.')
      return
    }
    api
      .post('/auth/verify', { token })
      .then(async () => {
        await refresh()
        navigate('/', { replace: true })
      })
      .catch((err) => {
        setState('error')
        setError(errorMessage(err))
      })
  }, [token, refresh, navigate])

  return (
    <div className="auth-wrap">
      <main className="auth-panel">
        <h1 className="auth-wordmark">
          relay<span className="text-purple">.</span>
        </h1>
        {state === 'working' ? (
          <p className="text-[12px] text-muted" role="status">
            Verifying magic link…
          </p>
        ) : (
          <div className="stack-12">
            <div className="banner banner-red" role="alert">
              {error}
            </div>
            <Link to="/login" className="btn w-fit">
              Back to sign in
            </Link>
          </div>
        )}
      </main>
    </div>
  )
}
