import { useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Send } from 'lucide-react'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import { Dialog } from './Dialog'

interface MailComposerDialogProps {
  open: boolean
  spaceSlug: string
  postId?: string
  parentId?: string
  onClose: () => void
  onSent?: () => void
}

function addresses(raw: string): string[] {
  return raw
    .split(/[,;]/)
    .map((value) => value.trim())
    .filter(Boolean)
}

export function MailComposerDialog({ open, spaceSlug, postId, parentId, onClose, onSent }: MailComposerDialogProps) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [to, setTo] = useState('')
  const [cc, setCc] = useState('')
  const [bcc, setBcc] = useState('')
  const [subject, setSubject] = useState('')
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const reset = () => {
    setTo('')
    setCc('')
    setBcc('')
    setSubject('')
    setBody('')
    setError(null)
  }

  const send = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.post('/mail/send', {
        space_slug: spaceSlug,
        post_id: postId,
        parent_id: parentId,
        to: addresses(to),
        cc: addresses(cc),
        bcc: addresses(bcc),
        subject: subject.trim(),
        body,
      })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      reset()
      onSent?.()
      onClose()
      toast('Email queued and added to the stream.', 'success')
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
      title="Send email"
      description={`Sends from Relay with Reply-To contact+${spaceSlug}; the thread stays in this Space.`}
      size="wide"
    >
      <form onSubmit={send}>
        <div className="field-row">
          <div className="field">
            <label htmlFor="mail-to">To</label>
            <input
              id="mail-to"
              value={to}
              onChange={(e) => setTo(e.target.value)}
              placeholder="anna@example.com"
              required
            />
          </div>
          <div className="field">
            <label htmlFor="mail-cc">Cc</label>
            <input id="mail-cc" value={cc} onChange={(e) => setCc(e.target.value)} placeholder="optional" />
          </div>
        </div>
        <div className="field-row">
          <div className="field">
            <label htmlFor="mail-bcc">Bcc</label>
            <input id="mail-bcc" value={bcc} onChange={(e) => setBcc(e.target.value)} placeholder="optional, hidden" />
          </div>
          <div className="field">
            <label htmlFor="mail-subject">Subject</label>
            <input
              id="mail-subject"
              value={subject}
              onChange={(e) => setSubject(e.target.value)}
              maxLength={200}
              required
            />
          </div>
        </div>
        <div className="field">
          <label htmlFor="mail-body">Body</label>
          <textarea
            id="mail-body"
            value={body}
            onChange={(e) => setBody(e.target.value)}
            rows={9}
            maxLength={30000}
            placeholder="Write the email…"
            required
          />
        </div>
        {error && <div className="banner banner-red">{error}</div>}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={busy || !to.trim() || !subject.trim() || !body.trim()}>
            <Send size={12} />
            {busy ? 'queueing…' : 'send email'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
