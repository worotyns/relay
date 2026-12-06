import { useEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Shield } from 'lucide-react'
import { api } from '../lib/api'
import type { AgentToolsResponse } from '../lib/types'

interface AgentPermissionsPickerProps {
  selected: string[]
  onChange: (tools: string[]) => void
}

export function AgentPermissionsPicker({ selected, onChange }: AgentPermissionsPickerProps) {
  const initialized = useRef(false)
  const query = useQuery({
    queryKey: ['agent-tools'],
    queryFn: () => api.get<AgentToolsResponse>('/agent-tools'),
    staleTime: 60_000,
  })
  const tools = query.data?.items ?? []
  const defaults = query.data?.default ?? []

  useEffect(() => {
    if (!query.data || initialized.current) return
    initialized.current = true
    if (selected.length === 0) onChange(defaults)
  }, [query.data, selected.length, defaults, onChange])

  const toggle = (name: string) => {
    onChange(selected.includes(name) ? selected.filter((item) => item !== name) : [...selected, name])
  }

  return (
    <div className="field">
      <label className="flex items-center gap-1">
        <Shield size={11} /> Relay permissions
      </label>
      {query.isLoading ? (
        <span className="field-help">loading tools…</span>
      ) : query.isError ? (
        <span className="field-help text-red">Could not load tools.</span>
      ) : (
        <>
          <div className="agent-tools">
            {tools.map((tool) => (
              <label key={tool.name} className="agent-tool-row">
                <input
                  type="checkbox"
                  checked={selected.includes(tool.name)}
                  onChange={() => toggle(tool.name)}
                />
                <span className="agent-tool-name">{tool.name}</span>
                {tool.write && <span className="agent-tool-write">write</span>}
                <span className="agent-tool-desc">{tool.description}</span>
              </label>
            ))}
          </div>
          <span className="field-help">
            Space-level agent permissions can restrict this further. Empty/default is the
            built-in safe set.
          </span>
        </>
      )}
    </div>
  )
}
