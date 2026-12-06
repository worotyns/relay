import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Copy, Download, RefreshCw } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { AgentRun, AgentRunEvent } from '../lib/types'
import { absoluteTime, cn, formatCost, formatDuration } from '../lib/utils'
import { Dialog } from './Dialog'

function eventDetail(event: AgentRunEvent): string | null {
  if (!event.payload || typeof event.payload !== 'object') return null
  const payload = event.payload as Record<string, unknown>
  if (typeof payload.message === 'string' && payload.message) return payload.message
  if (typeof payload.content === 'string' && payload.content) return payload.content
  if (typeof payload.note === 'string' && payload.note) return payload.note
  if (typeof payload.tool === 'string') {
    const outcome = payload.ok === true ? 'ok' : 'failed'
    const code = typeof payload.error_code === 'string' && payload.error_code ? ` · ${payload.error_code}` : ''
    return `${payload.tool} · ${outcome}${code}`
  }
  return null
}

interface AgentRunDialogProps {
  runId: string | null
  onClose: () => void
}

export function AgentRunDialog({ runId, onClose }: AgentRunDialogProps) {
  const queryClient = useQueryClient()
  const { user } = useAuth()
  const { toast } = useUI()
  const [log, setLog] = useState<string | null>(null)
  const [logBusy, setLogBusy] = useState(false)
  const query = useQuery({
    queryKey: ['agent-run', runId],
    enabled: Boolean(runId),
    refetchInterval: (q) => {
      const data = q.state.data as { run?: AgentRun } | undefined
      return data?.run?.status === 'running' || data?.run?.status === 'queued' ? 3000 : false
    },
    queryFn: () => api.get<{ run: AgentRun; events: AgentRunEvent[] }>(`/agent-runs/${runId}`),
  })

  const loadLog = async () => {
    if (!runId) return
    setLogBusy(true)
    try {
      const result = await api.get<{ log: string }>(`/agent-runs/${runId}/log`)
      setLog(result.log)
    } catch (err) {
      toast(errorMessage(err), 'error')
    } finally {
      setLogBusy(false)
    }
  }

  const copyLog = async () => {
    if (!log) return
    try {
      await navigator.clipboard.writeText(log)
      toast('Log copied.')
    } catch {
      toast('Could not copy the log.', 'error')
    }
  }

  const downloadLog = () => {
    if (!log || !run) return
    const blob = new Blob([log], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `agent-run-${run.id}.log`
    link.click()
    URL.revokeObjectURL(url)
  }

  const run = query.data?.run
  const events = query.data?.events ?? []
  const duration =
    run?.started_at && run?.finished_at
      ? new Date(run.finished_at).getTime() - new Date(run.started_at).getTime()
      : undefined

  return (
    <Dialog open={Boolean(runId)} onClose={onClose} title="Agent run" size="wide">
      {query.isLoading ? (
        <div className="py-6 text-center text-[11px] text-faint">loading run…</div>
      ) : query.isError ? (
        <div className="banner banner-red">{errorMessage(query.error)}</div>
      ) : run ? (
        <div className="stack-12">
          <div className="flex flex-wrap items-center gap-x-6 gap-y-1">
            <span className="inline-flex items-center gap-2 text-[12px]">
              <span className={cn('status-dot', `status-${run.status}`)} />
              {run.status}
            </span>
            <span className="text-[11px] text-faint">model: {run.model}</span>
            <span className="text-[11px] text-faint">
              tokens: {run.input_tokens} in / {run.output_tokens} out
            </span>
            <span className="text-[11px] text-faint">cost: {formatCost(run.cost_usd)}</span>
            {duration !== undefined && (
              <span className="text-[11px] text-faint">duration: {formatDuration(duration)}</span>
            )}
          </div>
          <div className="text-[10.5px] text-faint">
            started {run.created_at ? absoluteTime(run.created_at) : '—'}
            {run.depth > 0 && ` · depth ${run.depth}`}
          </div>
          {run.error_message && <div className="banner banner-red">{run.error_message}</div>}
          {(run.status === 'failed' || run.status === 'cancelled') && (
            <div>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  void api
                    .post(`/agent-runs/${run.id}/retry`)
                    .then(() => {
                      void queryClient.invalidateQueries({ queryKey: ['posts'] })
                      void queryClient.invalidateQueries({ queryKey: ['agent-runs'] })
                      toast('Retry queued.', 'success')
                      onClose()
                    })
                    .catch((err) => toast(errorMessage(err), 'error'))
                }}
              >
                <RefreshCw size={11} />
                retry run
              </button>
            </div>
          )}
          {run.prompt && (
            <div>
              <div className="section-title mb-1">Prompt</div>
              <div className="mono-block max-h-32 overflow-auto whitespace-pre-wrap">{run.prompt}</div>
            </div>
          )}
          {user?.is_instance_admin && (
            <div>
              <div className="flex items-center gap-2">
                <div className="section-title">Raw log</div>
                <button type="button" className="btn btn-sm" onClick={() => void loadLog()} disabled={logBusy}>
                  {logBusy ? 'loading…' : 'load log'}
                </button>
                {log !== null && (
                  <>
                    <button type="button" className="btn btn-sm" onClick={() => void copyLog()}>
                      <Copy size={11} /> copy
                    </button>
                    <button type="button" className="btn btn-sm" onClick={downloadLog}>
                      <Download size={11} /> download
                    </button>
                  </>
                )}
              </div>
              {log !== null && (
                <pre className="agent-run-log">{log || '(empty log)'}</pre>
              )}
            </div>
          )}
          <div>
            <div className="section-title mb-1">Steps ({events.length})</div>
            {events.length === 0 ? (
              <div className="text-[11px] text-faint">No recorded steps.</div>
            ) : (
              <div className="max-h-56 overflow-auto">
                {events.map((event) => {
                  const detail = eventDetail(event)
                  return (
                    <div key={event.id} className="border-t border-border/60 py-1.5 text-[11px]">
                      <div className="flex items-center justify-between gap-3">
                        <span className={cn('text-muted', event.type === 'error' && 'text-red')}>
                          {event.type}
                        </span>
                        <span className="text-faint">{absoluteTime(event.created_at)}</span>
                      </div>
                      {detail && (
                        <div
                          className={cn(
                            'mt-0.5 break-words text-[10.5px]',
                            event.type === 'error' ? 'text-red' : 'text-faint',
                          )}
                        >
                          {detail}
                        </div>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      ) : (
        <div className="text-[11px] text-faint">Run not found.</div>
      )}
    </Dialog>
  )
}
