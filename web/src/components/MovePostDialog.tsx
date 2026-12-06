import { useEffect, useMemo, useState } from 'react'
import { ArrowRightLeft } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Post } from '../lib/types'
import { Dialog } from './Dialog'

interface MovePostDialogProps {
  open: boolean
  post: Post
  onClose: () => void
  onMoved?: (post: Post, targetSlug: string) => void
}

export function MovePostDialog({ open, post, onClose, onMoved }: MovePostDialogProps) {
  const { user, spaces } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [targetSlug, setTargetSlug] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const options = useMemo(
    () =>
      spaces.filter((space) => {
        if (space.archived_at || space.slug === post.space.slug) return false
        if (user?.is_instance_admin) return true
        return space.role === 'admin' || space.role === 'member'
      }),
    [post.space.slug, spaces, user?.is_instance_admin],
  )

  useEffect(() => {
    if (!open) return
    setTargetSlug(options[0]?.slug ?? '')
    setError(null)
    setBusy(false)
    // Only reset when the dialog opens or the post changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, post.id])

  const close = () => {
    if (busy) return
    setError(null)
    onClose()
  }

  const move = async () => {
    if (!targetSlug) return
    setBusy(true)
    setError(null)
    const target = options.find((space) => space.slug === targetSlug)
    try {
      const moved = await api.post<Post>(`/posts/${post.id}/move`, { space_slug: targetSlug })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      await queryClient.invalidateQueries({ queryKey: ['pinned', post.space.slug] })
      await queryClient.invalidateQueries({ queryKey: ['pinned', targetSlug] })
      toast(`Post moved to #${target?.slug ?? targetSlug}.`, 'success')
      onMoved?.(moved, targetSlug)
      onClose()
    } catch (err) {
      const message = errorMessage(err)
      setError(message)
      toast(message, 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={close}
      title="Move to Space"
      description={`The thread, comments, tags and attachments move with the post.`}
      size="narrow"
    >
      {options.length === 0 ? (
        <p className="m-0 text-[12px] text-muted">
          You can write in no other Space. Ask a Space admin to add you as a member, then try again.
        </p>
      ) : (
        <>
          <div className="field">
            <label htmlFor="move-target-space">Target Space</label>
            <select
              id="move-target-space"
              value={targetSlug}
              onChange={(event) => setTargetSlug(event.target.value)}
              disabled={busy}
            >
              {options.map((space) => (
                <option key={space.id} value={space.slug}>
                  #{space.slug} · {space.name}
                </option>
              ))}
            </select>
            <span className="field-help">
              Currently in #{post.space.slug}. Archived Spaces are hidden.
            </span>
          </div>
          {error && <div className="banner banner-red">{error}</div>}
          <div className="mt-3 flex justify-end gap-2">
            <button type="button" className="btn" onClick={close} disabled={busy}>
              Cancel
            </button>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => void move()}
              disabled={busy || !targetSlug}
            >
              {busy ? 'Moving…' : (
                <>
                  <ArrowRightLeft size={12} />
                  Move post
                </>
              )}
            </button>
          </div>
        </>
      )}
    </Dialog>
  )
}
