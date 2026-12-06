import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Archive, Bell, BellOff, ChevronUp, MessageSquare } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Comment, Thread } from '../lib/types'
import { pluralize } from '../lib/utils'
import { CommentComposer } from './CommentComposer'
import { CommentItem } from './CommentItem'

interface InlineThreadProps {
  postId: string
  spaceSlug: string
  onCollapse: () => void
}

/** Inline comments under a stream row — no navigation required. */
export function InlineThread({ postId, spaceSlug, onCollapse }: InlineThreadProps) {
  const queryClient = useQueryClient()
  const { user, spaces } = useAuth()
  const [showArchived, setShowArchived] = useState(false)
  const [target, setTarget] = useState<Comment | null>(null)
  const [composerOpen, setComposerOpen] = useState(false)
  const [focusSignal, setFocusSignal] = useState(0)
  const [watchBusy, setWatchBusy] = useState(false)

  const query = useQuery({
    queryKey: ['thread', postId, showArchived],
    queryFn: () => api.get<Thread>(`/posts/${postId}${showArchived ? '?archived=1' : ''}`),
  })

  const thread = query.data
  const comments = thread?.comments ?? []

  const openComposer = (replyTarget: Comment | null) => {
    setTarget(replyTarget)
    setComposerOpen(true)
    setFocusSignal((n) => n + 1)
  }

  const toggleWatch = async () => {
    if (!thread) return
    setWatchBusy(true)
    try {
      if (thread.watching) await api.del(`/posts/${postId}/watch`)
      else await api.post(`/posts/${postId}/watch`)
      queryClient.setQueryData<Thread>(['thread', postId, showArchived], {
        ...thread,
        watching: !thread.watching,
      })
    } finally {
      setWatchBusy(false)
    }
  }

  return (
    <div className="inline-thread">
      <div className="inline-thread-head">
        <MessageSquare size={12} className="text-faint" />
        <span className="text-[10px] text-faint">
          {thread ? pluralize(thread.post.comment_count, 'reply', 'replies') : 'loading replies…'}
        </span>
        <span className="flex-1" />
        {thread && (user?.is_instance_admin || spaces.find((space) => space.slug === spaceSlug)?.role === 'admin') && (
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            aria-pressed={showArchived}
            onClick={() => setShowArchived((value) => !value)}
          >
            <Archive size={11} />
            {showArchived ? 'hide archived' : 'archived'}
          </button>
        )}
        {thread && (
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            onClick={() => void toggleWatch()}
            disabled={watchBusy}
            aria-pressed={thread.watching}
            title={thread.watching ? 'Stop notifications' : 'Watch for replies'}
          >
            {thread.watching ? <Bell size={11} /> : <BellOff size={11} />}
            {thread.watching ? 'watching' : 'watch'}
          </button>
        )}
        <button type="button" className="btn btn-ghost btn-sm" onClick={onCollapse}>
          <ChevronUp size={12} />
          collapse
        </button>
        <Link to={`/s/${spaceSlug}/p/${postId}`} className="btn btn-ghost btn-sm">
          open thread
        </Link>
      </div>

      {query.isError ? (
        <div className="banner banner-red">{errorMessage(query.error)}</div>
      ) : comments.length === 0 ? (
        <div className="text-[10.5px] text-faint">No replies yet.</div>
      ) : (
        <ul className="comments inline-comments" aria-label="Replies">
          {comments.map((comment) => (
            <CommentItem
              key={comment.id}
              comment={comment}
              postId={postId}
              spaceSlug={spaceSlug}
            />
          ))}
        </ul>
      )}

      {thread && !thread.post.deleted_at && composerOpen && (
        <CommentComposer
          postId={postId}
          spaceSlug={spaceSlug}
          target={target}
          postAuthor={thread.post.author}
          postContent={thread.post.content}
          mentionAuthor={thread.post.author.user_type === 'agent' ? thread.post.author.username : undefined}
          onClearTarget={() => {
            setTarget(null)
            setComposerOpen(false)
          }}
          focusSignal={focusSignal}
          onPosted={() => {
            setTarget(null)
            setComposerOpen(false)
            void queryClient.invalidateQueries({ queryKey: ['thread', postId] })
            void queryClient.invalidateQueries({ queryKey: ['posts'] })
          }}
        />
      )}

      {thread && !thread.post.deleted_at && !composerOpen && (
        <button type="button" className="action-btn mt-1" onClick={() => openComposer(null)}>
          reply to thread
        </button>
      )}
    </div>
  )
}
