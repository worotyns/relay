import { useEffect, useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Agent } from '../lib/types'
import { Dialog } from './Dialog'
import { MCPPicker } from './MCPPicker'
import { AgentPermissionsPicker } from './AgentPermissionsPicker'

interface AgentEditorDialogProps {
  agent: Agent | null
  onClose: () => void
}

/** Edit an existing agent definition. Agent usernames are immutable. */
export function AgentEditorDialog({ agent, onClose }: AgentEditorDialogProps) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [displayName, setDisplayName] = useState('')
  const [model, setModel] = useState('')
  const [systemPrompt, setSystemPrompt] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [mcpServers, setMCPServers] = useState<string[]>([])
  const [toolPermissions, setToolPermissions] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!agent) return
    setDisplayName(agent.display_name)
    setModel(agent.model)
    setSystemPrompt(agent.system_prompt ?? '')
    setEnabled(agent.enabled)
    setMCPServers(agent.mcp_servers ?? [])
    setToolPermissions(agent.tool_permissions?.allow ?? [])
    setError(null)
  }, [agent])

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!agent) return
    setBusy(true)
    setError(null)
    try {
      await api.patch(`/agents/${agent.id}`, {
        display_name: displayName.trim(),
        model: model.trim(),
        system_prompt: systemPrompt,
        enabled,
        mcp_servers: mcpServers,
        tool_permissions: { allow: toolPermissions },
      })
      await queryClient.invalidateQueries({ queryKey: ['agents'] })
      toast('Agent updated.', 'success')
      onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={Boolean(agent)} onClose={onClose} title="Edit agent" size="wide">
      {agent && (
        <form onSubmit={save}>
          <div className="field-row">
            <div className="field">
              <label htmlFor="edit-agent-username">Username</label>
              <input id="edit-agent-username" value={`@${agent.username}`} disabled />
            </div>
            <div className="field">
              <label htmlFor="edit-agent-display">Display name</label>
              <input
                id="edit-agent-display"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                maxLength={80}
                required
              />
            </div>
          </div>
          <div className="field">
            <label htmlFor="edit-agent-model">Model</label>
            <input
              id="edit-agent-model"
              value={model}
              onChange={(e) => setModel(e.target.value)}
              placeholder="provider/model"
              required
            />
            <span className="field-help">
              OpenRouter model id, for example <code>anthropic/claude-sonnet-4</code>. Fix typos here if a
              run fails with an unknown model.
            </span>
          </div>
          <div className="field">
            <label htmlFor="edit-agent-prompt">System prompt</label>
            <textarea
              id="edit-agent-prompt"
              value={systemPrompt}
              onChange={(e) => setSystemPrompt(e.target.value)}
              rows={7}
              maxLength={20000}
            />
          </div>
          <label className="checkbox-row">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
            <span className="text-[11px]">enabled</span>
          </label>
          <MCPPicker selected={mcpServers} onChange={setMCPServers} />
          <AgentPermissionsPicker selected={toolPermissions} onChange={setToolPermissions} />
          {error && <div className="banner banner-red">{error}</div>}
          <div className="flex justify-end gap-2">
            <button type="button" className="btn" onClick={onClose} disabled={busy}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={busy || !displayName.trim() || !model.trim()}>
              {busy ? 'saving…' : 'save agent'}
            </button>
          </div>
        </form>
      )}
    </Dialog>
  )
}
