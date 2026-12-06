import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Sparkles } from 'lucide-react'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Page, SpaceAgent } from '../lib/types'
import { Dialog } from './Dialog'

interface ReplyWithAgentDialogProps {
  open: boolean
  spaceSlug: string
  postId: string
  commentId: string
  onClose: () => void
}

const DEFAULT_PROMPT =
  'Draft a reply to this message as an email using relay.mail.prepare. Keep it in this thread; do not send it.'

export function ReplyWithAgentDialog({ open, spaceSlug, postId, commentId, onClose }: ReplyWithAgentDialogProps) {
  const { toast } = useUI()
  const [agentId, setAgentId] = useState('')
  const [prompt, setPrompt] = useState(DEFAULT_PROMPT)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['space-agents', spaceSlug],
    enabled: open && Boolean(spaceSlug),
    queryFn: () => api.get<Page<SpaceAgent>>(`/spaces/${spaceSlug}/agents`),
    staleTime: 60_000,
  })
  const agents = (query.data?.items ?? []).filter((item) => item.enabled)

  useEffect(() => {
    if (!open) return
    const first = query.data?.items.find((item) => item.enabled)?.agent.id ?? ''
    setAgentId((current) => current || first)
    setPrompt(DEFAULT_PROMPT)
    setError(null)
  }, [open, query.data])

  const submit = async () => {
    if (!agentId) return
    setBusy(true)
    setError(null)
    try {
      await api.post(`/agents/${agentId}/invoke`, {
        space_slug: spaceSlug,
        post_id: postId,
        comment_id: commentId,
        prompt,
      })
      toast('Agent reply queued. It will prepare a draft for approval.', 'success')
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
      title="Reply with agent"
      description="The agent sees this comment in context and prepares an email draft. Nothing is sent."
      size="narrow"
    >
      <div className="field">
        <label htmlFor={`reply-agent-${commentId}`}>Agent</label>
        <select
          id={`reply-agent-${commentId}`}
          value={agentId}
          onChange={(event) => setAgentId(event.target.value)}
        >
          {agents.length === 0 && <option value="">No enabled agents in this Space</option>}
          {agents.map((item) => (
            <option key={item.agent.id} value={item.agent.id}>
              @{item.agent.username} — {item.agent.display_name}
            </option>
          ))}
        </select>
      </div>
      <div className="field">
        <label htmlFor={`reply-prompt-${commentId}`}>Instruction</label>
        <textarea
          id={`reply-prompt-${commentId}`}
          value={prompt}
          onChange={(event) => setPrompt(event.target.value)}
          rows={4}
          maxLength={8000}
        />
        <span className="field-help">The agent must use relay.mail.prepare; a human still approves the send.</span>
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
          disabled={busy || !agentId || !prompt.trim()}
        >
          <Sparkles size={11} />
          {busy ? 'queuing…' : 'ask agent'}
        </button>
      </div>
    </Dialog>
  )
}
