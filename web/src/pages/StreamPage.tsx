import { useEffect } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { Stream } from '../components/Stream'
import { setLastSpace } from '../lib/preferences'

export function StreamPage() {
  const { slug } = useParams<{ slug: string }>()
  const { spaces, loading } = useAuth()
  const space = spaces.find((s) => s.slug === slug)

  useEffect(() => {
    if (space) setLastSpace(space.slug)
  }, [space])

  if (loading) {
    return <div className="empty-state">loading…</div>
  }

  if (!space) {
    return (
      <div>
        <h1 className="sr-only">Space not found</h1>
        <div className="banner banner-red mt-6">
          <span>Space #{slug} does not exist.</span>
          <Link to="/all" className="ml-auto text-[11px]">
            all activity
          </Link>
        </div>
      </div>
    )
  }

  return <Stream space={space} />
}
