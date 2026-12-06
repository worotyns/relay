import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Agent, AgentRun, Page } from '../lib/types'
import { absoluteTime, formatCost, formatDuration } from '../lib/utils'
import { Dialog } from './Dialog'

interface AgentRunsDialogProps {
  agent: Agent | null
  onClose: () => void
}

export function AgentRunsDialog({ agent, onClose }: AgentRunsDialogProps) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [retrying, setRetrying] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['agent-runs', agent?.id],
    enabled: Boolean(agent),
    queryFn: () => api.get<Page<AgentRun>>(`/agents/${agent?.id}/runs`),
  })

  return (
    <Dialog
      open={Boolean(agent)}
      onClose={onClose}
      title={`Runs${agent ? ` · @${agent.username}` : ''}`}
      description="Recent executions, including provider errors and token usage."
      size="wide"
    >
      {query.isLoading ? (
        <div className="py-6 text-center text-[11px] text-faint">loading runs…</div>
      ) : query.isError ? (
        <div className="banner banner-red">{errorMessage(query.error)}</div>
      ) : (query.data?.items.length ?? 0) === 0 ? (
        <div className="empty-state">No runs yet. Mention the agent in a Space or invoke it manually.</div>
      ) : (
        <div className="max-h-[58dvh] overflow-auto">
          {query.data!.items.map((run) => (
            <div key={run.id} className="settings-row">
              <span className={`status-dot status-${run.status}`} />
              <div className="settings-row-main">
                <div className="settings-row-title">
                  {run.status}
                  <span className="ml-2 text-[10px] text-faint">{run.model}</span>
                </div>
                <div className="settings-row-sub">
                  {absoluteTime(run.created_at)} · {run.input_tokens}/{run.output_tokens} tok ·{' '}
                  {formatCost(run.cost_usd)}
                  {run.finished_at && run.started_at
                    ? ` · ${formatDuration(Math.max(0, new Date(run.finished_at).getTime() - new Date(run.started_at).getTime()))}`
                    : ''}
                </div>
                {run.error_message && (
                  <div className="mt-1 break-words text-[10.5px] text-red">{run.error_message}</div>
                )}
              </div>
              {(run.status === 'failed' || run.status === 'cancelled') && (
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={retrying === run.id}
                  onClick={() => {
                    setRetrying(run.id)
                    void api
                      .post(`/agent-runs/${run.id}/retry`)
                      .then(() => {
                        void queryClient.invalidateQueries({ queryKey: ['agent-runs', agent?.id] })
                        void queryClient.invalidateQueries({ queryKey: ['posts'] })
                        toast('Retry queued.', 'success')
                      })
                      .catch((err) => toast(errorMessage(err), 'error'))
                      .finally(() => setRetrying(null))
                  }}
                >
                  <RefreshCw size={11} />
                  {retrying === run.id ? 'retrying…' : 'retry'}
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </Dialog>
  )
}
