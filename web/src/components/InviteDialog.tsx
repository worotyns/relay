import { useEffect, useState } from 'react'
import { Send } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import { Dialog } from './Dialog'

interface InviteDialogProps {
  open: boolean
  onClose: () => void
}

export function InviteDialog({ open, onClose }: InviteDialogProps) {
  const { spaces } = useAuth()
  const { toast } = useUI()
  const [email, setEmail] = useState('')
  const [selected, setSelected] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const available = spaces.filter((space) => !space.archived_at)

  useEffect(() => {
    if (!open) return
    setEmail('')
    setSelected([])
    setError(null)
  }, [open])

  const toggle = (slug: string) => {
    setSelected((current) =>
      current.includes(slug) ? current.filter((item) => item !== slug) : [...current, slug],
    )
  }

  const submit = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.post('/invites', { email: email.trim(), space_slugs: selected })
      toast('Invitation sent.', 'success')
      onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Invite to Relay"
      description="Sends a magic link. After sign-in the person joins the selected Spaces."
      size="narrow"
    >
      <div className="field">
        <label htmlFor="invite-email">Email</label>
        <input
          id="invite-email"
          type="email"
          value={email}
          onChange={(event) => setEmail(event.target.value)}
          placeholder="anna@example.com"
          required
        />
      </div>
      <div className="field">
        <label>Spaces</label>
        <div className="invite-spaces">
          {available.length === 0 && <span className="field-help">No active Spaces.</span>}
          {available.map((space) => (
            <label key={space.id} className="checkbox-row">
              <input
                type="checkbox"
                checked={selected.includes(space.slug)}
                onChange={() => toggle(space.slug)}
              />
              <span className="text-[11px]">
                #{space.slug} <span className="text-faint">{space.name}</span>
              </span>
            </label>
          ))}
        </div>
      </div>
      {error && <div className="banner banner-red">{error}</div>}
      <div className="flex justify-end gap-2">
        <button type="button" className="btn btn-sm" onClick={onClose} disabled={busy}>
          cancel
        </button>
        <button
          type="button"
          className="btn btn-sm btn-primary"
          onClick={() => void submit()}
          disabled={busy || !email.trim()}
        >
          <Send size={11} />
          {busy ? 'sending…' : 'send invite'}
        </button>
      </div>
    </Dialog>
  )
}
