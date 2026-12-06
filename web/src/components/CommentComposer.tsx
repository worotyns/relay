import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Send, X } from 'lucide-react'
import { api, errorMessage } from '../lib/api'
import type { Comment } from '../lib/types'

const MAX_COMMENT = 10_000

interface CommentComposerProps {
  postId: string
  target: Comment | null
  onClearTarget: () => void
  onPosted?: () => void
  autoFocus?: boolean
  focusSignal?: number
}

export function CommentComposer({ postId, target, onClearTarget, onPosted, autoFocus, focusSignal }: CommentComposerProps) {
  const queryClient = useQueryClient()
  const [content, setContent] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const textareaRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    if (target || autoFocus || focusSignal) textareaRef.current?.focus()
  }, [target, autoFocus, focusSignal])

  useLayoutEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`
  }, [content])

  const submit = async () => {
    const text = content.trim()
    if (!text || busy) return
    if (content.length > MAX_COMMENT) return
    setBusy(true)
    setError(null)
    try {
      await api.post(`/posts/${postId}/comments`, {
        content: text,
        parent_id: target?.id ?? null,
      })
      setContent('')
      onClearTarget()
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      onPosted?.()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'Escape') {
      event.stopPropagation()
      if (target) onClearTarget()
      else textareaRef.current?.blur()
    }
    if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
      event.preventDefault()
      void submit()
    }
  }

  return (
    <div className="composer mt-3">
      {target && (
        <div className="reply-target">
          <span>
            replying to <span className="text-pink">@{target.author.username}</span>
          </span>
          <button type="button" onClick={onClearTarget} aria-label="Cancel reply target">
            <X size={11} />
          </button>
        </div>
      )}
      <label htmlFor={`thread-composer-${postId}`} className="sr-only">
        Reply
      </label>
      <textarea
        id={`thread-composer-${postId}`}
        ref={textareaRef}
        rows={1}
        value={content}
        onChange={(e) => setContent(e.target.value)}
        onKeyDown={onKeyDown}
        placeholder={target ? `Reply to @${target.author.username}…` : 'Reply to this thread…'}
      />
      {error && <div className="mt-1 text-[10.5px] text-red">{error}</div>}
      <div className="composer-bar">
        <span className="composer-hint">⌘↵ reply</span>
        <span className="spacer" />
        {content.length > MAX_COMMENT - 1000 && (
          <span className={content.length > MAX_COMMENT ? 'composer-status over' : 'composer-status'}>
            {content.length} / {MAX_COMMENT}
          </span>
        )}
        <button
          type="button"
          className="btn btn-primary btn-sm"
          onClick={() => void submit()}
          disabled={busy || !content.trim() || content.length > MAX_COMMENT}
        >
          <Send size={12} />
          {busy ? 'replying…' : 'reply'}
        </button>
      </div>
    </div>
  )
}
