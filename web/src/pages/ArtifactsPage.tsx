import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeft, FileText, Plus, Search } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Artifact, Page } from '../lib/types'
import { relativeTime } from '../lib/utils'
import { Dialog } from '../components/Dialog'

export function ArtifactsPage() {
  const { slug = '' } = useParams<{ slug: string }>()
  const { spaces, user } = useAuth()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const space = spaces.find((s) => s.slug === slug)
  const canWrite = Boolean(
    user?.is_instance_admin || space?.role === 'admin' || space?.role === 'member',
  )
  const [search, setSearch] = useState('')
  const [creating, setCreating] = useState(false)

  const artifactsQuery = useQuery({
    queryKey: ['artifacts', slug],
    enabled: Boolean(slug),
    queryFn: () => api.get<Page<Artifact>>(`/spaces/${slug}/artifacts`),
  })

  const items = artifactsQuery.data?.items ?? []
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return items
    return items.filter(
      (a) =>
        a.title.toLowerCase().includes(q) ||
        a.slug.toLowerCase().includes(q) ||
        a.description.toLowerCase().includes(q),
    )
  }, [items, search])

  if (!space) {
    return (
      <div>
        <div className="banner banner-red mt-6">
          Space #{slug} does not exist.
          <Link to="/all" className="ml-auto text-[11px]">
            all activity
          </Link>
        </div>
      </div>
    )
  }

  return (
    <div className="artifact-page">
      <div className="artifact-page-head">
        <Link to={`/s/${slug}`} className="thread-back">
          <ArrowLeft size={14} /> #{slug}
        </Link>
        <span className="section-title">artifacts</span>
        <span className="text-[10px] text-faint">{items.length}</span>
        <span className="flex-1" />
        {canWrite && (
          <button type="button" className="btn btn-sm btn-primary" onClick={() => setCreating(true)}>
            <Plus size={12} /> new artifact
          </button>
        )}
      </div>

      <div className="artifact-toolbar">
        <label className="artifact-search">
          <Search size={12} />
          <input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="filter artifacts…"
            aria-label="Filter artifacts"
          />
        </label>
        <span className="text-[10px] text-faint">plaintext · shared with this Space</span>
      </div>

      {artifactsQuery.isLoading && <div className="empty-state">loading artifacts…</div>}
      {artifactsQuery.error && (
        <div className="banner banner-red mt-2">{errorMessage(artifactsQuery.error)}</div>
      )}

      {!artifactsQuery.isLoading && filtered.length === 0 && (
        <div className="empty-state">
          <FileText size={16} className="text-faint" />
          <span>{search ? 'no artifact matches that filter.' : 'no artifacts yet.'}</span>
        </div>
      )}

      <div className="artifact-list">
        {filtered.map((artifact) => (
          <Link
            key={artifact.id}
            to={`/s/${slug}/artifacts/${artifact.slug}`}
            className="artifact-row"
          >
            <span className="artifact-row-title">
              <FileText size={12} className="text-cyan" />
              {artifact.title}
            </span>
            <span className="artifact-row-slug">${artifact.slug}.md</span>
            {artifact.description && (
              <span className="artifact-row-desc">{artifact.description}</span>
            )}
            <span className="artifact-row-meta">
              r{artifact.current_revision} · {relativeTime(artifact.updated_at)} · @
              {artifact.created_by.username}
            </span>
          </Link>
        ))}
      </div>

      <CreateArtifactDialog
        open={creating}
        spaceSlug={slug}
        onClose={() => setCreating(false)}
        onCreated={(artifact) => {
          setCreating(false)
          void queryClient.invalidateQueries({ queryKey: ['artifacts', slug] })
          navigate(`/s/${slug}/artifacts/${artifact.slug}`)
        }}
      />
    </div>
  )
}

function CreateArtifactDialog({
  open,
  spaceSlug,
  onClose,
  onCreated,
}: {
  open: boolean
  spaceSlug: string
  onClose: () => void
  onCreated: (artifact: Artifact) => void
}) {
  const [slug, setSlug] = useState('')
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const reset = () => {
    setSlug('')
    setTitle('')
    setDescription('')
    setError(null)
  }

  const submit = async () => {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      const artifact = await api.post<Artifact>(`/spaces/${spaceSlug}/artifacts`, {
        slug,
        title,
        description,
        content_md: '',
      })
      reset()
      onCreated(artifact)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={() => {
        reset()
        onClose()
      }}
      title="New artifact"
      description="Durable Markdown, versioned on every save."
      size="narrow"
      footer={
        <>
          <button
            type="button"
            className="btn"
            onClick={() => {
              reset()
              onClose()
            }}
            disabled={busy}
          >
            Cancel
          </button>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => void submit()}
            disabled={busy || !slug.trim() || !title.trim()}
          >
            {busy ? 'creating…' : 'create'}
          </button>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        <label className="artifact-field">
          <span>title</span>
          <input value={title} onChange={(event) => setTitle(event.target.value)} autoFocus />
        </label>
        <label className="artifact-field">
          <span>slug</span>
          <input
            value={slug}
            onChange={(event) => setSlug(event.target.value.toLowerCase())}
            placeholder="portable-handbook"
            spellCheck={false}
          />
        </label>
        <label className="artifact-field">
          <span>description</span>
          <input value={description} onChange={(event) => setDescription(event.target.value)} />
        </label>
        {error && <div className="banner banner-red">{error}</div>}
      </div>
    </Dialog>
  )
}
