import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Sparkles } from 'lucide-react'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Agent, Page, SpaceAgent } from '../lib/types'
import { Avatar } from './Avatar'
import { Dialog } from './Dialog'

interface SpaceAgentsDialogProps {
  slug: string | null
  onClose: () => void
}

export function SpaceAgentsDialog({ slug, onClose }: SpaceAgentsDialogProps) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const assignedQuery = useQuery({
    queryKey: ['space-agents', slug],
    enabled: Boolean(slug),
    queryFn: () => api.get<Page<SpaceAgent>>(`/spaces/${slug}/agents`),
  })
  const agentsQuery = useQuery({
    queryKey: ['agents'],
    queryFn: () => api.get<Page<Agent>>('/agents'),
  })

  const assigned = new Map((assignedQuery.data?.items ?? []).map((sa) => [sa.agent.id, sa]))
  const agents = agentsQuery.data?.items ?? []

  const setEnabled = async (agent: Agent, enabled: boolean) => {
    if (!slug) return
    try {
      await api.post(`/spaces/${slug}/agents`, { agent_id: agent.id, enabled })
      await queryClient.invalidateQueries({ queryKey: ['space-agents', slug] })
      toast(enabled ? `@${agent.username} enabled in #${slug}.` : `@${agent.username} disabled in #${slug}.`, 'success')
    } catch (err) {
      toast(errorMessage(err), 'error')
    }
  }

  return (
    <Dialog
      open={Boolean(slug)}
      onClose={onClose}
      title={`Agents${slug ? ` · #${slug}` : ''}`}
      description="Assigned agents can read this Space, create posts and reply when mentioned. Default tools: read + post.create + comment.create. Vault is never available."
      size="wide"
    >
      {agentsQuery.isLoading || assignedQuery.isLoading ? (
        <div className="py-6 text-center text-[11px] text-faint">loading agents…</div>
      ) : agentsQuery.isError || assignedQuery.isError ? (
        <div className="banner banner-red">{errorMessage(agentsQuery.error ?? assignedQuery.error)}</div>
      ) : agents.length === 0 ? (
        <div className="empty-state">
          No agents on this instance. An Instance Admin can create one in Settings → Agents.
        </div>
      ) : (
        <div className="max-h-[52dvh] overflow-auto">
          {agents.map((agent) => {
            const link = assigned.get(agent.id)
            return (
              <div key={agent.id} className="settings-row">
                <Avatar
                  user={{
                    id: agent.user_id,
                    username: agent.username,
                    display_name: agent.display_name,
                    user_type: 'agent',
                    avatar_url: agent.avatar_url,
                  }}
                  size={24}
                />
                <div className="settings-row-main">
                  <div className="settings-row-title">
                    {agent.display_name} <span className="agent-pill">AGENT</span>
                    {!agent.enabled && <span className="ml-2 text-[9px] uppercase text-red">disabled</span>}
                  </div>
                  <div className="settings-row-sub">
                    @{agent.username} · {agent.model}
                  </div>
                </div>
                <label className="checkbox-row m-0">
                  <input
                    type="checkbox"
                    checked={Boolean(link?.enabled)}
                    disabled={!agent.enabled && !link}
                    onChange={(e) => void setEnabled(agent, e.target.checked)}
                  />
                  <span className="text-[11px]">{link?.enabled ? 'enabled' : 'off'}</span>
                </label>
              </div>
            )
          })}
        </div>
      )}
      <p className="mt-3 text-[10px] text-faint">
        <Sparkles size={10} className="mr-1 inline" />
        Tool permissions can be restricted per Space through the API
        (<code>POST /spaces/{'{slug}'}/agents</code> with <code>tool_permissions</code>).
      </p>
    </Dialog>
  )
}
