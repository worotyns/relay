import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { MoreHorizontal, Reply, Trash2 } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Comment } from '../lib/types'
import { Avatar } from './Avatar'
import { ConfirmDialog } from './Dialog'
import { EmailCard } from './EmailCard'
import { Markdown } from './Markdown'
import { Reactions } from './Reactions'
import { RelativeTime } from './RelativeTime'
import { Popover } from './Popover'

interface CommentItemProps {
  comment: Comment
  postId: string
  parent: Comment
  depth?: number
  spaceSlug?: string
  onReply: (target: Comment) => void
}

export function CommentItem({ comment, postId, parent, depth = 0, spaceSlug, onReply }: CommentItemProps) {
  const { user, spaces } = useAuth()
  const queryClient = useQueryClient()
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isAgent = comment.author.user_type === 'agent'
  const isGuest = comment.author.user_type === 'guest'
  const deleted = Boolean(comment.deleted_at)
  const isSpaceAdmin = Boolean(spaces.find((s) => s.slug === spaceSlug)?.role === 'admin')
  const canModify = Boolean(user && (comment.author.id === user.id || user.is_instance_admin))
  const canToggleTask = Boolean(user && (canModify || isSpaceAdmin))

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
        <span className="post-author">{comment.author.display_name}</span>
        {isAgent && <span className="agent-pill">AGENT</span>}
        {isGuest && <span className="guest-pill">EMAIL GUEST</span>}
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
                <button type="button" role="menuitem" className="menu-item" onClick={() => onReply(comment)}>
                  <Reply size={13} />
                  Reply to @{comment.author.username}
                </button>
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
      ) : comment.email_card ? (
        <div className="comment-body">
          <EmailCard card={comment.email_card} />
        </div>
      ) : (
        <div className="comment-body">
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
            onClick={() => onReply(comment)}
            aria-label={`Reply to @${comment.author.username}`}
            title={`Reply to @${comment.author.username}`}
          >
            <Reply size={12} />
            <span>reply</span>
          </button>
        </div>
      )}
      {error && <div className="ml-[30px] text-[10px] text-red">{error}</div>}
      {comment.replies && comment.replies.length > 0 && depth === 0 && (
        <ul className="comment-replies">
          {comment.replies.map((reply) => (
            <CommentItem
              key={reply.id}
              comment={reply}
              postId={postId}
              parent={parent}
              depth={depth + 1}
              spaceSlug={spaceSlug}
              onReply={onReply}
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
