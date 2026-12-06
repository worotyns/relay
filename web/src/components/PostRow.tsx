import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { Archive, ArchiveRestore, Copy, FolderInput, LockKeyhole, MessageSquare, MoreHorizontal, Paperclip, Pencil, Pin, PinOff, Reply, Trash2, Activity } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Attachment, Post } from '../lib/types'
import { cn, formatCost, formatDuration } from '../lib/utils'
import { Attachments } from './Attachments'
import { Avatar } from './Avatar'
import { ConfirmDialog } from './Dialog'
import { Markdown } from './Markdown'
import { MovePostDialog } from './MovePostDialog'
import { Popover } from './Popover'
import { EmailCard } from './EmailCard'
import { PostSecrets } from './PostSecrets'
import { Reactions } from './Reactions'
import { RelativeTime } from './RelativeTime'
import { SecretDialog } from './SecretDialog'

interface PostRowProps {
  post: Post
  selected?: boolean
  showSpace?: boolean
  variant?: 'stream' | 'thread'
  onReply?: () => void
  onOpenThread?: () => void
  onDeleted?: () => void
  expanded?: boolean
  onToggleExpand?: () => void
  canPin?: boolean
  canArchive?: boolean
  canAddSecret?: boolean
  canMove?: boolean
}

export function PostRow({
  post,
  selected,
  showSpace,
  variant = 'stream',
  onReply,
  onOpenThread,
  onDeleted,
  expanded,
  onToggleExpand,
  canPin,
  canArchive,
  canAddSecret,
  canMove,
}: PostRowProps) {
  const { user } = useAuth()
  const { toast, openRun } = useUI()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [editing, setEditing] = useState(false)
  const [editContent, setEditContent] = useState(post.content)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [secretOpen, setSecretOpen] = useState(false)
  const [moveOpen, setMoveOpen] = useState(false)
  const [attachBusy, setAttachBusy] = useState(false)
  const [dragging, setDragging] = useState(false)
  const [removeAttachment, setRemoveAttachment] = useState<Attachment | null>(null)
  const editRef = useRef<HTMLTextAreaElement>(null)
  const attachRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!editing) setEditContent(post.content)
  }, [post.content, editing])

  useEffect(() => {
    if (editing) editRef.current?.focus()
  }, [editing])

  const isAgent = post.author.user_type === 'agent'
  const isGuest = post.author.user_type === 'guest'
  const deleted = Boolean(post.deleted_at)
  const canModify = Boolean(user && (post.author.id === user.id || user.is_instance_admin))
  const run = post.agent_run
  const failureReason = run?.status === 'failed' ? run.error_message : undefined

  const openThread = () => {
    if (deleted) return
    onOpenThread?.()
  }

  const saveEdit = async () => {
    const text = editContent.trim()
    if (!text || text === post.content.trim()) {
      setEditing(false)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await api.patch(`/posts/${post.id}`, { content: text })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      setEditing(false)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const deletePost = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.del(`/posts/${post.id}`)
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      setConfirmDelete(false)
      onDeleted?.()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const toggleArchive = async () => {
    const archived = !post.archived_at
    try {
      if (archived) await api.post(`/posts/${post.id}/archive`)
      else await api.del(`/posts/${post.id}/archive`)
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['pinned', post.space.slug] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      toast(archived ? 'Post archived.' : 'Post restored.', 'success')
    } catch (err) {
      toast(errorMessage(err), 'error')
    }
  }

  const togglePin = async () => {
    const pinned = !post.pinned_at
    try {
      if (pinned) await api.post(`/posts/${post.id}/pin`)
      else await api.del(`/posts/${post.id}/pin`)
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['pinned', post.space.slug] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      toast(pinned ? 'Pinned to the Space.' : 'Unpinned.', 'success')
    } catch (err) {
      toast(errorMessage(err), 'error')
    }
  }

  const canManageMedia = Boolean(canModify || canPin)

  const attachFiles = async (files: FileList | null) => {
    if (!files || files.length === 0) return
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
        await api.post(`/posts/${post.id}/attachments`, { attachment_ids: ids })
        await queryClient.invalidateQueries({ queryKey: ['posts'] })
        await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
        toast(`${ids.length} attachment${ids.length === 1 ? '' : 's'} added.`, 'success')
      }
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setAttachBusy(false)
      if (attachRef.current) attachRef.current.value = ''
    }
  }

  const removePostAttachment = async () => {
    if (!removeAttachment) return
    setBusy(true)
    setError(null)
    try {
      await api.del(`/posts/${post.id}/attachments/${removeAttachment.id}`)
      setRemoveAttachment(null)
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      toast('Attachment removed.')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const toggleTask = async (index: number) => {
    if (!canModify) return
    try {
      await api.post(`/posts/${post.id}/tasks/${index}/toggle`)
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
    } catch (err) {
      toast(errorMessage(err), 'error')
    }
  }

  const copyLink = async () => {
    const url = `${window.location.origin}/s/${post.space.slug}/p/${post.id}`
    try {
      await navigator.clipboard.writeText(url)
      toast('Link copied.')
    } catch {
      toast('Could not copy the link.', 'error')
    }
  }

  if (deleted) {
    return (
      <article className="post-row is-deleted" aria-label="Deleted post">
        <div className="post-head">
          <Avatar user={post.author} />
          <span className="post-author opacity-60">
            {post.author.display_name}
            {post.author.email && <span className="author-email"> ({post.author.email})</span>}
          </span>
          <RelativeTime iso={post.created_at} className="post-time" />
          {showSpace && (
            <span className="space-label opacity-50">{post.space.slug}</span>
          )}
        </div>
        <div className="post-body">[deleted]</div>
        {onOpenThread && (
          <div className="post-actions">
            <button
              type="button"
              className="action-btn"
              onClick={onOpenThread}
              aria-label={`${post.comment_count} comments on deleted post`}
            >
              <MessageSquare size={13} />
              <span>{post.comment_count}</span>
            </button>
          </div>
        )}
      </article>
    )
  }

  return (
    <article
      className={cn(
        'post-row',
        selected && 'is-selected',
        variant === 'thread' && 'is-focused',
        dragging && 'is-drop-target',
        post.archived_at && 'is-archived',
      )}
      data-agent={isAgent || undefined}
      onDragOver={(event) => {
        if (!canManageMedia) return
        event.preventDefault()
        setDragging(true)
      }}
      onDragLeave={(event) => {
        if (!canManageMedia) return
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) return
        setDragging(false)
      }}
      onDrop={(event) => {
        if (!canManageMedia) return
        event.preventDefault()
        setDragging(false)
        void attachFiles(event.dataTransfer.files)
      }}
      aria-label={`Post by ${post.author.display_name}`}
      onClick={(event) => {
        if (variant !== 'stream') return
        const target = event.target as HTMLElement
        if (target.closest('a, button, input, textarea, select, [role="menu"]')) return
        openThread()
      }}
    >
      <div className="post-head">
        <Avatar user={post.author} />
        <span className="post-author">
          {post.author.display_name}
          {post.author.email && <span className="author-email"> ({post.author.email})</span>}
        </span>
        {isAgent && <span className="agent-pill">AGENT</span>}
        {isGuest && <span className="guest-pill">EMAIL GUEST</span>}
        <RelativeTime iso={post.created_at} className="post-time" />
        {post.pinned_at && (
          <span className="pin-mark" title="Pinned in this Space">
            <Pin size={10} />
          </span>
        )}
        {post.archived_at && (
          <span className="archive-mark" title="Archived — hidden from the normal stream">
            <Archive size={10} />
            archived
          </span>
        )}
        {showSpace && (
          <Link to={`/s/${post.space.slug}`} className="space-label">
            {post.space.slug}
          </Link>
        )}
        <span className="flex-1" />
        <div className="flex items-center gap-0.5">
          <Popover
            label={`Actions for post by ${post.author.display_name}`}
            trigger={<MoreHorizontal size={14} />}
            triggerClassName="action-btn"
          >
            {() => (
              <>
                {onReply && (
                  <button type="button" role="menuitem" className="menu-item" onClick={onReply}>
                    <Reply size={13} />
                    Reply to thread
                  </button>
                )}
                {variant === 'stream' && onToggleExpand && (
                  <button type="button" role="menuitem" className="menu-item" onClick={onToggleExpand}>
                    <MessageSquare size={13} />
                    {expanded ? 'Collapse comments' : 'Expand comments'}
                  </button>
                )}
                {variant === 'stream' && onOpenThread && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => navigate(`/s/${post.space.slug}/p/${post.id}`)}>
                    <MessageSquare size={13} />
                    Open thread
                  </button>
                )}
                {canPin && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => void togglePin()}>
                    {post.pinned_at ? <PinOff size={13} /> : <Pin size={13} />}
                    {post.pinned_at ? 'Unpin from Space' : 'Pin to Space'}
                  </button>
                )}
                {canArchive && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => void toggleArchive()}>
                    {post.archived_at ? <ArchiveRestore size={13} /> : <Archive size={13} />}
                    {post.archived_at ? 'Restore from archive' : 'Archive post'}
                  </button>
                )}
                {canMove && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => setMoveOpen(true)}>
                    <FolderInput size={13} />
                    Move to Space…
                  </button>
                )}
                {canManageMedia && (
                  <button
                    type="button"
                    role="menuitem"
                    className="menu-item"
                    onClick={() => attachRef.current?.click()}
                    disabled={attachBusy}
                  >
                    <Paperclip size={13} />
                    {attachBusy ? 'uploading…' : 'Attach file'}
                  </button>
                )}
                {canAddSecret && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => setSecretOpen(true)}>
                    <LockKeyhole size={13} />
                    Add encrypted secret
                  </button>
                )}
                <button type="button" role="menuitem" className="menu-item" onClick={() => void copyLink()}>
                  <Copy size={13} />
                  Copy link
                </button>
                {canModify && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => setEditing(true)}>
                    <Pencil size={13} />
                    Edit
                  </button>
                )}
                {run && (
                  <button type="button" role="menuitem" className="menu-item" onClick={() => openRun(run.id)}>
                    <Activity size={13} />
                    View run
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
                      Delete
                    </button>
                  </>
                )}
              </>
            )}
          </Popover>
        </div>
      </div>

      {editing ? (
        <div className="post-body">
          <textarea
            ref={editRef}
            className="w-full resize-y rounded border border-border bg-bg p-2 text-[12.5px] outline-none focus:border-purple"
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
            <button type="button" className="btn btn-sm" onClick={() => setEditing(false)} disabled={busy}>
              Cancel
            </button>
            <button type="button" className="btn btn-sm btn-primary" onClick={() => void saveEdit()} disabled={busy}>
              {busy ? 'Saving…' : 'Save'}
            </button>
          </div>
          {error && <div className="banner banner-red mt-1">{error}</div>}
        </div>
      ) : post.email_card ? (
        <EmailCard card={post.email_card} spaceSlug={post.space.slug} postId={post.id} />
      ) : (
        post.content && (
          <div className={cn('post-body', isAgent && 'agent-text')}>
            <Markdown
              usernames={post.mentions?.map((m) => m.username)}
              artifacts={post.artifacts}
              collections={post.collections}
              spaceSlug={post.space.slug}
              onToggleTask={canModify ? (index) => void toggleTask(index) : undefined}
            >
              {post.content}
            </Markdown>
          </div>
        )
      )}

      {post.tags.length > 0 && (
        <div className="post-tags">
          {post.tags.map((tag) => (
            <Link key={tag.slug} to={`/s/${post.space.slug}?tag=${encodeURIComponent(tag.slug)}`} className="tag">
              #{tag.name}
            </Link>
          ))}
        </div>
      )}

      <Attachments
        attachments={post.attachments}
        onRemove={canManageMedia ? setRemoveAttachment : undefined}
      />
      <PostSecrets post={post} canManage={Boolean(canPin)} />

      {run && (
        <button type="button" className="post-run" onClick={() => openRun(run.id)}>
          <span className={cn('status-dot', `status-${run.status}`)} />
          <span>{run.status}</span>
          {failureReason && (
            <span className="post-run-reason" title={failureReason}>
              · {failureReason}
            </span>
          )}
          <span className="text-border">·</span>
          <span>view run</span>
          {run.duration_ms ? <span className="text-border">·</span> : null}
          {run.duration_ms ? <span>{formatDuration(run.duration_ms)}</span> : null}
          <span className="text-border">·</span>
          <span>{formatCost(run.cost_usd)}</span>
          <span className="text-border">·</span>
          <span>
            {run.input_tokens}/{run.output_tokens} tok
          </span>
        </button>
      )}

      <div className="post-footer">
        <Reactions reactions={post.reactions ?? []} postId={post.id} spaceSlug={post.space.slug} />
        <div className="post-actions">
        {onReply && (
          <button type="button" className="action-btn" onClick={onReply} aria-label="Reply to post">
            <Reply size={13} />
            <span>reply</span>
          </button>
        )}
        {variant === 'stream' && (onOpenThread || onToggleExpand) && (
          <button
            type="button"
            className={cn('action-btn', expanded && 'text-purple')}
            onClick={onToggleExpand ?? onOpenThread}
            aria-label={expanded ? 'Collapse comments' : `${post.comment_count} comments`}
            aria-expanded={onToggleExpand ? Boolean(expanded) : undefined}
          >
            <MessageSquare size={13} />
            <span>{post.comment_count}</span>
          </button>
        )}
        </div>
      </div>

      <input
        ref={attachRef}
        type="file"
        multiple
        hidden
        accept="image/png,image/jpeg,image/gif,image/webp,application/pdf,text/plain,text/markdown,application/zip"
        onChange={(e) => void attachFiles(e.target.files)}
      />

      {dragging && <div className="post-drop-hint">drop files to attach</div>}

      <SecretDialog
        open={secretOpen}
        space={post.space}
        postId={post.id}
        onClose={() => setSecretOpen(false)}
        onCreated={() => {
          void queryClient.invalidateQueries({ queryKey: ['posts'] })
          void queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
        }}
      />

      <MovePostDialog
        open={moveOpen}
        post={post}
        onClose={() => setMoveOpen(false)}
        onMoved={(moved, targetSlug) => {
          if (variant === 'thread') navigate(`/s/${targetSlug}/p/${moved.id}`)
        }}
      />

      {removeAttachment && (
        <ConfirmDialog
          open={Boolean(removeAttachment)}
          title="Remove attachment?"
          message={`${removeAttachment.filename} will be deleted from this post.`}
          confirmLabel="Remove"
          danger
          busy={busy}
          onConfirm={() => void removePostAttachment()}
          onCancel={() => setRemoveAttachment(null)}
        />
      )}

      {confirmDelete && (
        <ConfirmDialog
          open={confirmDelete}
          title="Delete post?"
          message="The post will be replaced by a [deleted] tombstone so replies and mentions keep their context."
          confirmLabel="Delete"
          danger
          busy={busy}
          onConfirm={() => void deletePost()}
          onCancel={() => setConfirmDelete(false)}
        />
      )}
    </article>
  )
}
