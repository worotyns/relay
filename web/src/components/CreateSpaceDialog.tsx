import { useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Space } from '../lib/types'
import { Dialog } from './Dialog'

interface CreateSpaceDialogProps {
  open: boolean
  onClose: () => void
  onCreated?: (space: Space) => void
}

export function CreateSpaceDialog({ open, onClose, onCreated }: CreateSpaceDialogProps) {
  const { refresh } = useAuth()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [slugTouched, setSlugTouched] = useState(false)
  const [description, setDescription] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const reset = () => {
    setName('')
    setSlug('')
    setSlugTouched(false)
    setDescription('')
    setError(null)
    setBusy(false)
  }

  const close = () => {
    reset()
    onClose()
  }

  const onNameChange = (value: string) => {
    setName(value)
    if (!slugTouched) {
      setSlug(
        value
          .toLowerCase()
          .trim()
          .replace(/[^a-z0-9]+/g, '-')
          .replace(/^-+|-+$/g, '')
          .slice(0, 40),
      )
    }
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      const space = await api.post<Space>('/spaces', {
        slug: slug.trim().toLowerCase(),
        name: name.trim(),
        description: description.trim(),
      })
      await refresh()
      await queryClient.invalidateQueries({ queryKey: ['me'] })
      reset()
      onCreated?.(space)
      navigate(`/s/${space.slug}`)
      onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onClose={close} title="Create Space" description="Spaces are namespaces inside this instance.">
      <form onSubmit={submit}>
        <div className="field">
          <label htmlFor="space-name">Name</label>
          <input
            id="space-name"
            value={name}
            onChange={(e) => onNameChange(e.target.value)}
            maxLength={80}
            required
            placeholder="Research"
            autoFocus
          />
        </div>
        <div className="field">
          <label htmlFor="space-slug">Slug</label>
          <input
            id="space-slug"
            value={slug}
            onChange={(e) => {
              setSlugTouched(true)
              setSlug(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ''))
            }}
            maxLength={40}
            required
            pattern="[a-z0-9-]{2,40}"
            placeholder="research"
          />
          <span className="field-help">2–40 characters: a-z, 0-9 or -.</span>
        </div>
        <div className="field">
          <label htmlFor="space-description">Description</label>
          <textarea
            id="space-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxLength={500}
            rows={3}
            placeholder="What belongs here?"
          />
        </div>
        {error && <div className="banner banner-red">{error}</div>}
        <div className="mt-3 flex justify-end gap-2">
          <button type="button" className="btn" onClick={close} disabled={busy}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={busy || !name.trim() || !slug.trim()}>
            {busy ? 'Creating…' : 'Create Space'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
