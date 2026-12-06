import { Navigate } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { getLastSpace } from '../lib/preferences'

export function HomeRedirect() {
  const { spaces, loading } = useAuth()
  const { openCreateSpace } = useUI()

  if (loading) return <div className="empty-state">loading…</div>

  if (spaces.length === 0) {
    return (
      <div>
        <h1 className="sr-only">Relay</h1>
        <div className="stream-head">
          <div>
            <h2 className="m-0 text-[13px] font-semibold">No Spaces yet</h2>
            <p className="stream-description">Create the first Space to start the stream.</p>
          </div>
        </div>
        <button type="button" className="btn btn-primary" onClick={openCreateSpace}>
          Create Space
        </button>
      </div>
    )
  }

  const last = getLastSpace()
  const target = spaces.find((s) => s.slug === last) ?? spaces.find((s) => s.slug === 'general') ?? spaces[0]
  return <Navigate to={`/s/${target.slug}`} replace />
}
