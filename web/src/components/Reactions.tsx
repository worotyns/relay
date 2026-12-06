import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Reaction } from '../lib/types'
import { REACTION_CHOICES, reactionGlyph } from '../lib/utils'
import { Popover } from './Popover'

interface ReactionsProps {
  reactions: Reaction[]
  postId: string
  commentId?: string
  spaceSlug?: string
  className?: string
}

export function Reactions({ reactions, postId, commentId, spaceSlug, className }: ReactionsProps) {
  const { spaces } = useAuth()
  const queryClient = useQueryClient()
  const space = spaceSlug ? spaces.find((s) => s.slug === spaceSlug) : undefined
  const choices = space?.reaction_emojis?.length ? space.reaction_emojis : REACTION_CHOICES
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const base = commentId ? `/comments/${commentId}` : `/posts/${postId}`

  const toggle = async (reaction: Reaction) => {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      if (reaction.reacted && reaction.reaction_id) {
        await api.del(`${base}/reactions/${reaction.reaction_id}`)
      } else {
        await api.post(`${base}/reactions`, { emoji: reaction.emoji })
      }
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const add = async (emoji: string) => {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      await api.post(`${base}/reactions`, { emoji })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const visible = reactions.filter((r) => r.count > 0)

  return (
    <div className={className ?? 'reaction-bar'}>
      {visible.map((reaction) => (
        <button
          key={reaction.emoji}
          type="button"
          className="reaction-pill"
          data-reacted={reaction.reacted || undefined}
          onClick={() => void toggle(reaction)}
          aria-pressed={reaction.reacted}
          aria-label={`${reactionGlyph(reaction.emoji)} ${reaction.count}`}
          title={reaction.emoji}
          disabled={busy}
        >
          <span aria-hidden="true">{reactionGlyph(reaction.emoji)}</span>
          <span>{reaction.count}</span>
        </button>
      ))}
      <Popover
        label="Add reaction"
        trigger={<Plus size={12} />}
        triggerClassName="reaction-add"
        align="start"
        className="inline-flex"
      >
        {() => (
          <div className="emoji-picker" role="group" aria-label="Choose a reaction">
            {choices.map((emoji) => (
              <button
                key={emoji}
                type="button"
                role="menuitem"
                className="emoji-choice"
                title={emoji}
                aria-label={`React with ${emoji}`}
                onClick={() => void add(emoji)}
              >
                {reactionGlyph(emoji)}
              </button>
            ))}
          </div>
        )}
      </Popover>
      {error && <span className="text-[10px] text-red">{error}</span>}
    </div>
  )
}
