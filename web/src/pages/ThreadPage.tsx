import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Archive, ArrowLeft, Bell, BellOff, MessageSquare, Pin, PinOff, Reply } from 'lucide-react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Comment, Thread } from '../lib/types'
import { pluralize } from '../lib/utils'
import { CommentComposer } from '../components/CommentComposer'
import { CommentItem } from '../components/CommentItem'
import { PostRow } from '../components/PostRow'

export function ThreadPage() {
  const { slug = '', postId = '' } = useParams<{ slug: string; postId: string }>()
  const { user, spaces } = useAuth()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const location = useLocation()
  const [target, setTarget] = useState<Comment | null>(null)
  const [composerOpen, setComposerOpen] = useState(false)
  const [focusSignal, setFocusSignal] = useState(0)
  const [watchBusy, setWatchBusy] = useState(false)
  const [pinBusy, setPinBusy] = useState(false)
  const [showArchived, setShowArchived] = useState(false)

  const query = useQuery({
    queryKey: ['thread', postId, showArchived],
    queryFn: () => api.get<Thread>(`/posts/${postId}${showArchived ? '?archived=1' : ''}`),
    enabled: Boolean(postId),
  })

  const thread = query.data
  const comments = thread?.comments ?? []
  const space = spaces.find((s) => s.slug === slug)
  const canPin = Boolean(user?.is_instance_admin || space?.role === 'admin')
  const canArchive = Boolean(user?.is_instance_admin || user?.id === thread?.post.author.id || space?.role === 'admin')
  const canMove = Boolean(user?.is_instance_admin || user?.id === thread?.post.author.id || space?.role === 'admin')

  const toggleWatch = async () => {
    if (!thread) return
    setWatchBusy(true)
    try {
      if (thread.watching) await api.del(`/posts/${postId}/watch`)
      else await api.post(`/posts/${postId}/watch`)
      queryClient.setQueryData<Thread>(['thread', postId, showArchived], { ...thread, watching: !thread.watching })
    } catch {
      // Keep the previous state; the next refetch will reconcile.
    } finally {
      setWatchBusy(false)
    }
  }

  const togglePin = async () => {
    if (!thread) return
    setPinBusy(true)
    try {
      if (thread.post.pinned_at) await api.del(`/posts/${postId}/pin`)
      else await api.post(`/posts/${postId}/pin`)
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['pinned', slug] })
    } finally {
      setPinBusy(false)
    }
  }

  const focusReply = () => {
    setTarget(null)
    setComposerOpen(true)
    setFocusSignal((n) => n + 1)
  }

  useEffect(() => {
    setTarget(null)
    setComposerOpen(false)
    setFocusSignal(0)
  }, [postId])

  useEffect(() => {
    const state = location.state as { focusReply?: boolean } | null
    if (state?.focusReply) {
      focusReply()
      navigate(location.pathname, { replace: true, state: null })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.state, location.pathname])

  useEffect(() => {
    const onReply = () => focusReply()
    const onCompose = () => focusReply()
    const onEscape = () => {
      if (composerOpen || target) {
        setTarget(null)
        setComposerOpen(false)
      } else {
        navigate(`/s/${slug}`)
      }
    }
    window.addEventListener('relay:reply', onReply)
    window.addEventListener('relay:compose', onCompose)
    window.addEventListener('relay:escape', onEscape)
    return () => {
      window.removeEventListener('relay:reply', onReply)
      window.removeEventListener('relay:compose', onCompose)
      window.removeEventListener('relay:escape', onEscape)
    }
  }, [navigate, slug, target, composerOpen])

  const backTo = `/s/${slug}`

  return (
    <div>
      <h1 className="sr-only">Thread{thread ? `: ${thread.post.author.display_name}` : ''}</h1>

      <div className="flex items-center justify-between">
        <Link to={backTo} className="thread-back">
          <ArrowLeft size={14} />
          back to #{slug}
        </Link>
        {thread && (
          <div className="flex items-center gap-1">
            <span className="inline-flex items-center gap-1 text-[10px] text-faint">
              <MessageSquare size={11} />
              {pluralize(thread.post.comment_count, 'comment')}
            </span>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => void toggleWatch()}
              disabled={watchBusy}
              aria-pressed={thread.watching}
              title={thread.watching ? 'Stop notifications for this thread' : 'Get push notifications for replies'}
            >
              {thread.watching ? <Bell size={11} /> : <BellOff size={11} />}
              {thread.watching ? 'watching' : 'watch'}
            </button>
            {Boolean(user?.is_instance_admin || space?.role === 'admin') && (
              <button
                type="button"
                className="btn btn-sm"
                aria-pressed={showArchived}
                onClick={() => setShowArchived((value) => !value)}
              >
                <Archive size={11} />
                {showArchived ? 'hide archived' : 'archived'}
              </button>
            )}
            {canPin && (
              <button type="button" className="btn btn-sm" onClick={() => void togglePin()} disabled={pinBusy}>
                {thread.post.pinned_at ? <PinOff size={11} /> : <Pin size={11} />}
                {thread.post.pinned_at ? 'unpin' : 'pin'}
              </button>
            )}
          </div>
        )}
      </div>

      {thread?.post.archived_at && (
        <div className="banner banner-yellow mt-2">
          <Archive size={11} />
          <span>Archived post — hidden from the active stream.</span>
        </div>
      )}

      {query.isLoading ? (
        <div className="empty-state">loading thread…</div>
      ) : query.isError ? (
        <div className="banner banner-red mt-2">
          <span>{errorMessage(query.error)}</span>
          <Link to={backTo} className="ml-auto text-[11px]">
            back
          </Link>
        </div>
      ) : thread ? (
        <>
          <div className="pt-2">
            <PostRow
              post={thread.post}
              variant="thread"
              onReply={focusReply}
              canPin={canPin}
              canArchive={canArchive}
              canAddSecret={Boolean(user?.is_instance_admin || space?.role === 'admin' || space?.role === 'member')}
              canMove={canMove}
              onDeleted={() => navigate(backTo)}
            />
          </div>

          {comments.length === 0 ? (
            <div className="empty-state">No replies yet. Start the thread.</div>
          ) : (
            <ul className="comments" aria-label="Replies">
              {comments.map((comment) => (
                <CommentItem
                  key={comment.id}
                  comment={comment}
                  postId={postId}
                  spaceSlug={slug}
                />
              ))}
            </ul>
          )}

          {!thread.post.deleted_at && composerOpen && (
            <CommentComposer
              postId={postId}
              spaceSlug={slug}
              target={target}
              postAuthor={thread.post.author}
              postContent={thread.post.content}
              mentionAuthor={thread.post.author.user_type === 'agent' ? thread.post.author.username : undefined}
              bleed
              onClearTarget={() => {
                setTarget(null)
                setComposerOpen(false)
              }}
              focusSignal={focusSignal}
              onPosted={() => {
                setTarget(null)
                setComposerOpen(false)
                void queryClient.invalidateQueries({ queryKey: ['thread', postId] })
              }}
            />
          )}

          {!thread.post.deleted_at && !composerOpen && (
            <button type="button" className="btn btn-sm mt-2" onClick={focusReply}>
              <Reply size={12} />
              reply to thread
            </button>
          )}

          <div className="pb-8" />
        </>
      ) : (
        <div className="empty-state">Thread not found.</div>
      )}
    </div>
  )
}
