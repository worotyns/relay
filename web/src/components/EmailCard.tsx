import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Check, ChevronDown, ChevronUp, Mail, Pencil, X } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { EmailCard as EmailCardData } from '../lib/types'
import { cn, relativeTime } from '../lib/utils'
import { Markdown } from './Markdown'
import { Dialog } from './Dialog'

export function EmailCard({ card, spaceSlug, postId }: { card: EmailCardData; spaceSlug?: string; postId: string }) {
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState(false)
  const [to, setTo] = useState('')
  const [cc, setCc] = useState('')
  const [subject, setSubject] = useState('')
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const { user, spaces } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const role = spaceSlug ? spaces.find((space) => space.slug === spaceSlug)?.role : undefined
  const canApprove = Boolean(
    card.draft &&
      user &&
      user.user_type === 'human' &&
      (user.is_instance_admin || role === 'admin' || role === 'member'),
  )

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['posts'] })
    void queryClient.invalidateQueries({ queryKey: ['thread', postId] })
  }

  const addresses = (raw: string) =>
    raw
      .split(/[,;]/)
      .map((value) => value.trim())
      .filter(Boolean)

  const startEdit = () => {
    setTo(card.to.join(', '))
    setCc(card.cc.join(', '))
    setSubject(card.subject)
    setBody(card.body_md)
    setError(null)
    setEditing(true)
  }

  const saveEdit = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.patch(`/mail/drafts/${card.id}`, {
        to: addresses(to),
        cc: addresses(cc),
        subject: subject.trim(),
        body,
      })
      refresh()
      setEditing(false)
      toast('Draft updated.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const approve = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.post(`/mail/drafts/${card.id}/approve`)
      refresh()
      toast('Email approved and queued.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const discard = async () => {
    if (!window.confirm('Discard this email draft?')) return
    setBusy(true)
    setError(null)
    try {
      await api.del(`/mail/drafts/${card.id}`)
      refresh()
      toast('Draft discarded.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="email-card">
      <div className="email-card-head">
        <Mail size={13} className="text-cyan" />
        <span className="email-card-kicker">email</span>
        <span className="email-card-subject">{card.subject}</span>
        <span className={cn('email-status', `email-status-${card.status}`)}>{card.status}</span>
        <span className="text-[10px] text-faint">{relativeTime(card.updated_at)}</span>
      </div>
      <div className="email-card-meta">
        <span>
          <span className="text-faint">to </span>
          {card.to.join(', ')}
        </span>
        {card.cc.length > 0 && (
          <span>
            <span className="text-faint">cc </span>
            {card.cc.join(', ')}
          </span>
        )}
        {card.bcc_count > 0 && <span className="text-faint">bcc {card.bcc_count} hidden</span>}
        <span className="text-faint">by @{card.created_by.username}</span>
      </div>
      <button type="button" className="email-card-toggle" onClick={() => setOpen((v) => !v)}>
        {open ? <ChevronUp size={11} /> : <ChevronDown size={11} />}
        {open ? 'hide body' : 'show body'}
      </button>
      {open && (
        <div className="email-card-body">
          <Markdown>{card.body_md}</Markdown>
        </div>
      )}
      {canApprove && (
        <div className="email-card-actions">
          <span className="text-[10px] text-faint">Agent draft — nothing has been sent.</span>
          <button type="button" className="btn btn-sm" onClick={startEdit} disabled={busy}>
            <Pencil size={11} /> edit
          </button>
          <button type="button" className="btn btn-sm" onClick={() => void discard()} disabled={busy}>
            <X size={11} /> discard
          </button>
          <button type="button" className="btn btn-sm btn-primary" onClick={() => void approve()} disabled={busy}>
            <Check size={11} /> {busy ? 'working…' : 'approve & send'}
          </button>
        </div>
      )}
      {error && !editing && <div className="banner banner-red mt-1">{error}</div>}
      <Dialog
        open={editing}
        onClose={() => setEditing(false)}
        title="Edit email draft"
        description="Nothing is sent until you approve it. Bcc stays hidden and is preserved."
        size="wide"
      >
        <div className="field-row">
          <div className="field">
            <label htmlFor={`draft-to-${card.id}`}>To</label>
            <input id={`draft-to-${card.id}`} value={to} onChange={(e) => setTo(e.target.value)} required />
          </div>
          <div className="field">
            <label htmlFor={`draft-cc-${card.id}`}>Cc</label>
            <input id={`draft-cc-${card.id}`} value={cc} onChange={(e) => setCc(e.target.value)} />
          </div>
        </div>
        <div className="field">
          <label htmlFor={`draft-subject-${card.id}`}>Subject</label>
          <input
            id={`draft-subject-${card.id}`}
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
            maxLength={200}
          />
        </div>
        <div className="field">
          <label htmlFor={`draft-body-${card.id}`}>Body</label>
          <textarea
            id={`draft-body-${card.id}`}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            rows={10}
            maxLength={30000}
          />
        </div>
        {error && <div className="banner banner-red">{error}</div>}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn btn-sm" onClick={() => setEditing(false)} disabled={busy}>
            cancel
          </button>
          <button
            type="button"
            className="btn btn-sm btn-primary"
            onClick={() => void saveEdit()}
            disabled={busy || !to.trim() || !subject.trim() || !body.trim()}
          >
            {busy ? 'saving…' : 'save draft'}
          </button>
        </div>
      </Dialog>
    </div>
  )
}
