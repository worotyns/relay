import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Archive, ArchiveRestore, MoreHorizontal, Pencil, Reply, Sparkles, Trash2 } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import { cn } from '../lib/utils'
import type { Comment } from '../lib/types'
import { Avatar } from './Avatar'
import { ConfirmDialog } from './Dialog'
import { EmailCard } from './EmailCard'
import { Markdown } from './Markdown'
import { Reactions } from './Reactions'
import { RelativeTime } from './RelativeTime'
import { Popover } from './Popover'
import { CommentComposer } from './CommentComposer'

interface CommentItemProps {
  comment: Comment
  postId: string
  depth?: number
  spaceSlug?: string
}

export function CommentItem({ comment, postId, depth = 0, spaceSlug }: CommentItemProps) {
  const { user, spaces } = useAuth()
  const queryClient = useQueryClient()
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [archiving, setArchiving] = useState(false)
  const [editing, setEditing] = useState(false)
  const [replyOpen, setReplyOpen] = useState(false)
  const [agentOpen, setAgentOpen] = useState(false)
  const [editContent, setEditContent] = useState(comment.content)
  const [busy, setBusy] = useState(false)
  const [editBusy, setEditBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const editRef = useRef<HTMLTextAreaElement>(null)

  const isAgent = comment.author.user_type === 'agent'
  const isGuest = comment.author.user_type === 'guest'
  const deleted = Boolean(comment.deleted_at)
  const isSpaceAdmin = Boolean(spaces.find((s) => s.slug === spaceSlug)?.role === 'admin')
  const canModify = Boolean(user && (comment.author.id === user.id || user.is_instance_admin))
  const canToggleTask = Boolean(user && (canModify || isSpaceAdmin))
  const canEdit = canModify && !comment.email_card
  const canArchive = Boolean(user && (canModify || isSpaceAdmin))

  useEffect(() => {
    if (!editing) setEditContent(comment.content)
  }, [comment.content, editing])

  useEffect(() => {
    if (editing) editRef.current?.focus()
  }, [editing])

  const toggleArchive = async () => {
    setArchiving(true)
    setError(null)
    try {
      if (comment.archived_at) await api.del(`/comments/${comment.id}/archive`)
      else await api.post(`/comments/${comment.id}/archive`)
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setArchiving(false)
    }
  }

  const saveEdit = async () => {
    const text = editContent.trim()
    if (!text || text === comment.content.trim()) {
      setEditing(false)
      return
    }
    setEditBusy(true)
    setError(null)
    try {
      await api.patch(`/comments/${comment.id}`, { content: text })
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      setEditing(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setEditBusy(false)
    }
  }

  const toggleTask = async (index: number) => {
    if (!canToggleTask) return
    setError(null)
    try {
      await api.post(`/comments/${comment.id}/tasks/${index}/toggle`)
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const remove = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.del(`/comments/${comment.id}`)
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      setConfirmDelete(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <li className="comment" aria-label={`Comment by ${comment.author.display_name}`}>
      <div className="comment-head">
        <Avatar user={comment.author} size={22} />
        <span className="post-author">
          {comment.author.display_name}
          {comment.author.email && <span className="author-email"> ({comment.author.email})</span>}
        </span>
        {isAgent && <span className="agent-pill">AGENT</span>}
        {isGuest && <span className="guest-pill">EMAIL GUEST</span>}
        {comment.archived_at && <span className="archived-pill">ARCHIVED</span>}
        <RelativeTime iso={comment.created_at} className="post-time" />
        <span className="flex-1" />
        {!deleted && (
          <Popover
            label={`Actions for comment by ${comment.author.display_name}`}
            trigger={<MoreHorizontal size={13} />}
            triggerClassName="action-btn comment-menu-trigger"
          >
            {() => (
              <>
                <button type="button" role="menuitem" className="menu-item" onClick={() => setReplyOpen(true)}>
                  <Reply size={13} />
                  Reply to @{comment.author.username}
                </button>
                {canEdit && (
                  <button
                    type="button"
                    role="menuitem"
                    className="menu-item"
                    onClick={() => {
                      setEditContent(comment.content)
                      setEditing(true)
                    }}
                  >
                    <Pencil size={13} />
                    Edit comment
                  </button>
                )}
                {canArchive && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => void toggleArchive()} disabled={archiving}>
                    {comment.archived_at ? <ArchiveRestore size={13} /> : <Archive size={13} />}
                    {comment.archived_at ? 'Restore comment' : 'Archive comment'}
                  </button>
                )}
                {canModify && (
                  <>
                    <div className="menu-sep" />
                    <button
                      type="button"
                      role="menuitem"
                      className="menu-item danger"
                      onClick={() => setConfirmDelete(true)}
                    >
                      <Trash2 size={13} />
                      Delete comment
                    </button>
                  </>
                )}
              </>
            )}
          </Popover>
        )}
      </div>
      {deleted ? (
        <div className="comment-body text-faint italic">[deleted]</div>
      ) : editing ? (
        <div className="comment-body">
          <textarea
            ref={editRef}
            className="w-full resize-y rounded border border-border bg-bg p-2 text-[12px] outline-none focus:border-purple"
            rows={4}
            value={editContent}
            onChange={(e) => setEditContent(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.stopPropagation()
                setEditing(false)
              }
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault()
                void saveEdit()
              }
            }}
          />
          <div className="mt-1 flex justify-end gap-2">
            <button type="button" className="btn btn-sm" onClick={() => setEditing(false)} disabled={editBusy}>
              Cancel
            </button>
            <button
              type="button"
              className="btn btn-sm btn-primary"
              onClick={() => void saveEdit()}
              disabled={editBusy || !editContent.trim()}
            >
              {editBusy ? 'saving…' : 'save'}
            </button>
          </div>
        </div>
      ) : comment.email_card ? (
        <div className="comment-body">
          <EmailCard card={comment.email_card} spaceSlug={spaceSlug} postId={postId} />
        </div>
      ) : (
        <div className={cn('comment-body', isAgent && 'agent-text')}>
          <Markdown
            usernames={comment.mentions?.map((m) => m.username)}
            artifacts={comment.artifacts}
            collections={comment.collections}
            spaceSlug={spaceSlug}
            onToggleTask={canToggleTask ? (index) => void toggleTask(index) : undefined}
          >
            {comment.content}
          </Markdown>
        </div>
      )}
      {!deleted && (
        <div className="comment-foot">
          <Reactions
            reactions={comment.reactions}
            postId={postId}
            commentId={comment.id}
            spaceSlug={spaceSlug}
            className="reaction-bar comment-foot-reactions"
          />
          <button
            type="button"
            className="action-btn"
            onClick={() => {
              setAgentOpen(false)
              setReplyOpen((value) => !value)
            }}
            aria-label={`Reply to @${comment.author.username}`}
            title={`Reply to @${comment.author.username}`}
          >
            <Reply size={12} />
            <span>reply</span>
          </button>
          {isGuest && spaceSlug && (
            <button
              type="button"
              className="action-btn"
              onClick={() => {
                setReplyOpen(false)
                setAgentOpen((value) => !value)
              }}
              aria-label="Draft a reply with an agent"
              title="Ask an agent to prepare an email draft"
            >
              <Sparkles size={12} />
              <span>agent reply</span>
            </button>
          )}
        </div>
      )}
      {replyOpen && spaceSlug && (
        <CommentComposer
          postId={postId}
          spaceSlug={spaceSlug}
          target={comment}
          onClearTarget={() => setReplyOpen(false)}
          onPosted={() => setReplyOpen(false)}
        />
      )}
      {agentOpen && spaceSlug && (
        <CommentComposer
          postId={postId}
          spaceSlug={spaceSlug}
          target={comment}
          agentMode
          onClearTarget={() => setAgentOpen(false)}
          onPosted={() => setAgentOpen(false)}
        />
      )}
      {error && <div className="ml-[30px] text-[10px] text-red">{error}</div>}
      {comment.replies && comment.replies.length > 0 && (
        <ul className="comment-replies" data-depth={depth + 1}>
          {comment.replies.map((reply) => (
            <CommentItem
              key={reply.id}
              comment={reply}
              postId={postId}
              depth={depth + 1}
              spaceSlug={spaceSlug}
            />
          ))}
        </ul>
      )}
      {confirmDelete && (
        <ConfirmDialog
          open={confirmDelete}
          title="Delete comment?"
          message="The comment will be replaced by a [deleted] tombstone."
          confirmLabel="Delete"
          danger
          busy={busy}
          onConfirm={() => void remove()}
          onCancel={() => setConfirmDelete(false)}
        />
      )}
    </li>
  )
}
