import { useState } from 'react'
import { ChevronDown, ChevronUp, Mail } from 'lucide-react'
import type { EmailCard as EmailCardData } from '../lib/types'
import { cn, relativeTime } from '../lib/utils'
import { Markdown } from './Markdown'

export function EmailCard({ card }: { card: EmailCardData }) {
  const [open, setOpen] = useState(false)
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
        {card.bcc_count > 0 && (
          <span className="text-faint">bcc {card.bcc_count} hidden</span>
        )}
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
    </div>
  )
}
