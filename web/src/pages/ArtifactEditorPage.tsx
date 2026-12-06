import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  ArrowLeft,
  Clock,
  Columns2,
  Copy,
  Eye,
  FileText,
  Link2,
  Paperclip,
  Save,
  Trash2,
} from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, ApiError, errorMessage } from '../lib/api'
import { artifactReference, detectArtifactToken, filterArtifacts } from '../lib/artifactAutocomplete'
import type {
  Artifact,
  ArtifactBacklink,
  ArtifactRef,
  ArtifactRevision,
  Attachment,
  Page,
} from '../lib/types'
import { cn, relativeTime } from '../lib/utils'
import { Attachments } from '../components/Attachments'
import { ConfirmDialog } from '../components/Dialog'
import { Markdown } from '../components/Markdown'

type ArtifactView = 'source' | 'preview' | 'split'

const ARTIFACT_VIEW_KEY = 'relay.artifactView'

function storedArtifactView(): ArtifactView | null {
  try {
    const value = window.localStorage.getItem(ARTIFACT_VIEW_KEY)
    if (value === 'source' || value === 'preview' || value === 'split') return value
  } catch {
    // Storage is optional.
  }
  return null
}

export function ArtifactEditorPage() {
  const { slug = '', artifactSlug = '' } = useParams<{ slug: string; artifactSlug: string }>()
  const { spaces, user } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const space = spaces.find((s) => s.slug === slug)
  const normalizedSlug = artifactSlug.toLowerCase().replace(/\.md$/, '')
  const canWrite = Boolean(
    user?.is_instance_admin || space?.role === 'admin' || space?.role === 'member',
  )

  const listQuery = useQuery({
    queryKey: ['artifacts', slug],
    enabled: Boolean(slug),
    queryFn: () => api.get<Page<Artifact>>(`/spaces/${slug}/artifacts`),
  })
  const activeSummary = listQuery.data?.items.find((a) => a.slug === normalizedSlug)
  const archivedQuery = useQuery({
    queryKey: ['artifacts-archived', slug],
    enabled: Boolean(slug) && !listQuery.isLoading && !activeSummary,
    queryFn: () => api.get<Page<Artifact>>(`/spaces/${slug}/artifacts?archived=1`),
  })
  const summary =
    activeSummary ?? archivedQuery.data?.items.find((a) => a.slug === normalizedSlug)
  const detailQuery = useQuery({
    queryKey: ['artifact', summary?.id],
    enabled: Boolean(summary?.id),
    queryFn: () => api.get<Artifact>(`/artifacts/${summary?.id}`),
  })
  const artifact = detailQuery.data

  const revisionsQuery = useQuery({
    queryKey: ['artifact-revisions', artifact?.id],
    enabled: Boolean(artifact?.id),
    queryFn: () => api.get<Page<ArtifactRevision>>(`/artifacts/${artifact?.id}/revisions`),
  })
  const backlinksQuery = useQuery({
    queryKey: ['artifact-backlinks', artifact?.id],
    enabled: Boolean(artifact?.id),
    queryFn: () => api.get<Page<ArtifactBacklink>>(`/artifacts/${artifact?.id}/backlinks`),
  })

  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [content, setContent] = useState('')
  const [baseRevision, setBaseRevision] = useState(0)
  const [loadedID, setLoadedID] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [conflict, setConflict] = useState(false)
  const [viewRevision, setViewRevision] = useState<number | null>(null)
  const [viewMode, setViewMode] = useState<ArtifactView>(() => {
    const stored = storedArtifactView()
    if (stored) return stored
    return canWrite ? 'source' : 'preview'
  })
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [removeAttachment, setRemoveAttachment] = useState<Attachment | null>(null)
  const [attachBusy, setAttachBusy] = useState(false)
  const [suggestion, setSuggestion] = useState<ReturnType<typeof detectArtifactToken>>(null)
  const [activeSuggestion, setActiveSuggestion] = useState(0)
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const changeView = (mode: ArtifactView) => {
    setViewMode(mode)
    try {
      window.localStorage.setItem(ARTIFACT_VIEW_KEY, mode)
    } catch {
      // Persisting is best-effort.
    }
  }

  useEffect(() => {
    if (!artifact || artifact.id === loadedID) return
    setTitle(artifact.title)
    setDescription(artifact.description)
    setContent(artifact.content_md ?? '')
    setBaseRevision(artifact.current_revision)
    setLoadedID(artifact.id)
    setError(null)
    setNotice(null)
  }, [artifact, loadedID])

  const allArtifacts = listQuery.data?.items ?? []
  const artifactOptions = useMemo(
    () => (suggestion ? filterArtifacts(allArtifacts, suggestion.query) : []),
    [allArtifacts, suggestion],
  )
  const previewRefs: ArtifactRef[] = useMemo(
    () =>
      allArtifacts.map((a) => ({
        id: a.id,
        slug: a.slug,
        title: a.title,
        space_slug: slug,
      })),
    [allArtifacts, slug],
  )

  useEffect(() => {
    setActiveSuggestion(0)
  }, [suggestion?.query])

  const dirty = Boolean(
    artifact &&
      (title !== artifact.title ||
        description !== artifact.description ||
        content !== (artifact.content_md ?? '')),
  )

  if (!space) {
    return <div className="banner banner-red mt-6">Space #{slug} does not exist.</div>
  }

  if (!listQuery.isLoading && !archivedQuery.isLoading && !summary) {
    return (
      <div>
        <Link to={`/s/${slug}/artifacts`} className="thread-back">
          <ArrowLeft size={14} /> artifacts
        </Link>
        <div className="banner banner-yellow mt-3">
          Artifact ${normalizedSlug}.md does not exist in #{slug}.
        </div>
      </div>
    )
  }

  const replaceRange = (start: number, end: number, text: string) => {
    const next = content.slice(0, start) + text + content.slice(end)
    setContent(next)
    setSuggestion(null)
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      const pos = start + text.length
      el.focus()
      el.setSelectionRange(pos, pos)
    })
  }

  const chooseSuggestion = (index: number) => {
    if (!suggestion) return
    const picked = artifactOptions[index]
    if (!picked) return
    replaceRange(suggestion.start, suggestion.end, artifactReference(picked.slug))
  }

  const onEditorKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (suggestion && artifactOptions.length > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault()
        setActiveSuggestion((n) => (n + 1) % artifactOptions.length)
        return
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault()
        setActiveSuggestion((n) => (n - 1 + artifactOptions.length) % artifactOptions.length)
        return
      }
      if ((event.key === 'Enter' || event.key === 'Tab') && !event.metaKey && !event.ctrlKey) {
        event.preventDefault()
        chooseSuggestion(activeSuggestion)
        return
      }
      if (event.key === 'Escape') {
        event.preventDefault()
        setSuggestion(null)
        return
      }
    }
    if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
      event.preventDefault()
      void save()
    }
  }

  const save = async () => {
    if (!artifact || saving || !canWrite) return
    setSaving(true)
    setError(null)
    setNotice(null)
    setConflict(false)
    try {
      const updated = await api.put<Artifact>(`/artifacts/${artifact.id}`, {
        title,
        description,
        content_md: content,
        base_revision: baseRevision,
      })
      queryClient.setQueryData(['artifact', artifact.id], updated)
      setBaseRevision(updated.current_revision)
      setTitle(updated.title)
      setDescription(updated.description)
      setContent(updated.content_md ?? '')
      setLoadedID(updated.id)
      setNotice(`saved revision ${updated.current_revision}`)
      await queryClient.invalidateQueries({ queryKey: ['artifacts', slug] })
      await queryClient.invalidateQueries({ queryKey: ['artifact-revisions', artifact.id] })
      await queryClient.invalidateQueries({ queryKey: ['artifact-backlinks', artifact.id] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setConflict(true)
        setError('Someone saved a newer revision. Reload before saving again.')
      } else {
        setError(errorMessage(err))
      }
    } finally {
      setSaving(false)
    }
  }

  const reload = async () => {
    setConflict(false)
    setError(null)
    setLoadedID('')
    await detailQuery.refetch()
  }

  const copyReference = async () => {
    try {
      await navigator.clipboard.writeText(artifactReference(normalizedSlug).trim())
      toast('Artifact reference copied.')
    } catch {
      toast('Could not copy the reference.', 'error')
    }
  }

  const remove = async () => {
    if (!artifact) return
    try {
      await api.del(`/artifacts/${artifact.id}`)
      await queryClient.invalidateQueries({ queryKey: ['artifacts', slug] })
      toast('Artifact deleted.')
      navigate(`/s/${slug}/artifacts`)
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const uploadFiles = async (files: FileList | null) => {
    if (!files || files.length === 0 || !artifact) return
    setAttachBusy(true)
    setError(null)
    try {
      const ids: string[] = []
      for (const file of Array.from(files)) {
        if (file.size > 8 * 1024 * 1024) {
          throw new Error(`${file.name} is larger than 8 MB.`)
        }
        const form = new FormData()
        form.append('file', file)
        const attachment = await api.upload<Attachment>('/media', form)
        ids.push(attachment.id)
      }
      if (ids.length > 0) {
        const updated = await api.post<Artifact>(`/artifacts/${artifact.id}/attachments`, {
          attachment_ids: ids,
        })
        queryClient.setQueryData(['artifact', artifact.id], updated)
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setAttachBusy(false)
      if (fileRef.current) fileRef.current.value = ''
    }
  }

  const detach = async () => {
    if (!artifact || !removeAttachment) return
    setAttachBusy(true)
    setError(null)
    try {
      await api.del(`/artifacts/${artifact.id}/attachments/${removeAttachment.id}`)
      setRemoveAttachment(null)
      await detailQuery.refetch()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setAttachBusy(false)
    }
  }

  if (!artifact) {
    return <div className="empty-state">loading artifact…</div>
  }

  const revisions = revisionsQuery.data?.items ?? []
  const backlinks = backlinksQuery.data?.items ?? []
  const shownRevision =
    viewRevision === null ? null : revisions.find((r) => r.revision === viewRevision) ?? null

  return (
    <div className="artifact-editor">
      <div className="artifact-page-head">
        <Link to={`/s/${slug}/artifacts`} className="thread-back">
          <ArrowLeft size={14} /> artifacts
        </Link>
        <span className="text-faint">/</span>
        <span className="text-[11px] text-cyan">${artifact.slug}.md</span>
        <span className="text-[10px] text-faint">r{artifact.current_revision}</span>
        <span className="flex-1" />
        <button type="button" className="btn btn-sm" onClick={() => void copyReference()}>
          <Copy size={11} /> copy ref
        </button>
        {canWrite && (
          <button
            type="button"
            className="btn btn-sm btn-danger"
            onClick={() => setConfirmDelete(true)}
          >
            <Trash2 size={11} />
          </button>
        )}
      </div>

      {!canWrite && (
        <div className="banner banner-yellow mt-2">
          Read-only: #{slug} membership is required to edit this artifact.
        </div>
      )}
      {error && <div className="banner banner-red mt-2">{error}</div>}
      {notice && <div className="banner banner-green mt-2">{notice}</div>}
      {conflict && (
        <button type="button" className="btn btn-sm mt-1" onClick={() => void reload()}>
          reload latest revision
        </button>
      )}

      <div className="artifact-editor-meta">
        <label className="artifact-field">
          <span>title</span>
          <input
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            readOnly={!canWrite}
          />
        </label>
        <label className="artifact-field">
          <span>description</span>
          <input
            value={description}
            onChange={(event) => setDescription(event.target.value)}
            readOnly={!canWrite}
          />
        </label>
      </div>

      <div className="artifact-view-bar">
        <span className="artifact-view-label">view</span>
        <div className="artifact-view-toggle" role="group" aria-label="Artifact view">
          <button
            type="button"
            className={cn(viewMode === 'source' && 'active')}
            aria-pressed={viewMode === 'source'}
            onClick={() => changeView('source')}
          >
            <FileText size={11} />
            source
          </button>
          <button
            type="button"
            className={cn(viewMode === 'preview' && 'active')}
            aria-pressed={viewMode === 'preview'}
            onClick={() => changeView('preview')}
          >
            <Eye size={11} />
            preview
          </button>
          <button
            type="button"
            className={cn(viewMode === 'split' && 'active')}
            aria-pressed={viewMode === 'split'}
            onClick={() => changeView('split')}
          >
            <Columns2 size={11} />
            side by side
          </button>
        </div>
      </div>

      <div className={cn('artifact-split', `is-${viewMode}`)}>
        {viewMode !== 'preview' && (
        <div className="artifact-editor-pane">
          <div className="artifact-pane-head">
            <span>markdown</span>
            <span className="text-[9px] text-faint">
              $ artifact · ⌘↵ save · {content.length.toLocaleString()} chars
            </span>
          </div>
          <textarea
            ref={textareaRef}
            value={content}
            readOnly={!canWrite}
            onChange={(event) => {
              setContent(event.target.value)
              setSuggestion(detectArtifactToken(event.target.value, event.target.selectionStart))
            }}
            onClick={(event) =>
              setSuggestion(detectArtifactToken(content, event.currentTarget.selectionStart))
            }
            onKeyDown={onEditorKeyDown}
            onBlur={() => setSuggestion(null)}
            placeholder="Write Markdown. Reference another artifact with $slug.md."
            spellCheck={false}
          />
          {suggestion && artifactOptions.length > 0 && (
            <div className="composer-suggest artifact-suggest" role="listbox" aria-label="Artifacts">
              <div className="composer-suggest-head">
                artifact
                <span className="ml-auto text-[9px] text-faint">↑↓ · enter</span>
              </div>
              {artifactOptions.map((option, index) => (
                <button
                  type="button"
                  key={option.id}
                  role="option"
                  aria-selected={index === activeSuggestion}
                  className={cn('composer-suggest-item', index === activeSuggestion && 'active')}
                  onMouseDown={(event) => {
                    event.preventDefault()
                    chooseSuggestion(index)
                  }}
                >
                  <FileText size={12} className="text-cyan" />
                  <span className="text-fg">${option.slug}.md</span>
                  <span className="ml-auto truncate text-[10px] text-faint">{option.title}</span>
                </button>
              ))}
            </div>
          )}
        </div>
        )}

        {viewMode !== 'source' && (
        <div className="artifact-editor-pane artifact-preview">
          <div className="artifact-pane-head">
            <span>preview</span>
            {dirty && <span className="text-[9px] text-yellow">unsaved draft</span>}
          </div>
          <div className="artifact-preview-body">
            <Markdown artifacts={previewRefs} spaceSlug={slug}>
              {content || '_empty artifact_'}
            </Markdown>
          </div>
        </div>
        )}
      </div>

      {canWrite && (
        <div className="artifact-save-bar">
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => fileRef.current?.click()}
            disabled={attachBusy}
          >
            <Paperclip size={12} /> {attachBusy ? 'uploading…' : 'attach file'}
          </button>
          <input
            ref={fileRef}
            type="file"
            hidden
            multiple
            accept="image/png,image/jpeg,image/gif,image/webp,application/pdf,text/plain,text/markdown,application/zip"
            onChange={(event) => void uploadFiles(event.target.files)}
          />
          <span className="flex-1" />
          {dirty && <span className="text-[10px] text-yellow">draft changed</span>}
          <button
            type="button"
            className="btn btn-sm btn-primary"
            onClick={() => void save()}
            disabled={saving || !dirty || !title.trim()}
          >
            <Save size={12} /> {saving ? 'saving…' : `save r${baseRevision + 1}`}
          </button>
        </div>
      )}

      <Attachments
        attachments={artifact.attachments ?? []}
        onRemove={canWrite ? setRemoveAttachment : undefined}
      />

      <div className="artifact-side">
        <section className="artifact-side-section">
          <h2 className="section-title">
            <Clock size={11} /> history
          </h2>
          <div className="artifact-history">
            {revisions.map((revision) => (
              <div key={revision.id} className="artifact-history-row">
                <button
                  type="button"
                  className={cn('artifact-rev', viewRevision === revision.revision && 'active')}
                  onClick={() =>
                    setViewRevision((current) =>
                      current === revision.revision ? null : revision.revision,
                    )
                  }
                >
                  r{revision.revision}
                </button>
                <span className="text-[10px] text-faint">
                  @{revision.created_by.username} · {relativeTime(revision.created_at)}
                </span>
              </div>
            ))}
            {shownRevision && (
              <pre className="artifact-revision-body">{shownRevision.content_md}</pre>
            )}
          </div>
        </section>

        <section className="artifact-side-section">
          <h2 className="section-title">
            <Link2 size={11} /> referenced by
          </h2>
          {backlinks.length === 0 && (
            <div className="text-[10.5px] text-faint">no references yet.</div>
          )}
          <div className="artifact-backlinks">
            {backlinks.map((backlink) => {
              const href =
                backlink.source_type === 'artifact'
                  ? `/s/${backlink.space_slug}/artifacts/${backlink.slug ?? ''}`
                  : `/s/${backlink.space_slug}/p/${backlink.post_id ?? ''}`
              return (
                <Link
                  key={`${backlink.source_type}-${backlink.source_id}`}
                  to={href}
                  className="artifact-backlink"
                >
                  <span className="artifact-backlink-kind">{backlink.source_type}</span>
                  <span className="truncate">{backlink.title}</span>
                  <span className="ml-auto shrink-0 text-[9px] text-faint">
                    {relativeTime(backlink.created_at)}
                  </span>
                  {backlink.snippet && (
                    <span className="artifact-backlink-snippet">{backlink.snippet}</span>
                  )}
                </Link>
              )
            })}
          </div>
        </section>

      </div>

      {confirmDelete && (
        <ConfirmDialog
          open={confirmDelete}
          title="Delete artifact?"
          message="The artifact becomes unreadable by slug. Revisions stay in the database."
          confirmLabel="Delete"
          danger
          onConfirm={() => void remove()}
          onCancel={() => setConfirmDelete(false)}
        />
      )}
      {removeAttachment && (
        <ConfirmDialog
          open={Boolean(removeAttachment)}
          title="Remove attachment?"
          message={`${removeAttachment.filename} will be deleted.`}
          confirmLabel="Remove"
          danger
          busy={attachBusy}
          onConfirm={() => void detach()}
          onCancel={() => setRemoveAttachment(null)}
        />
      )}
    </div>
  )
}
