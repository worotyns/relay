import { useQuery } from '@tanstack/react-query'
import { Plug } from 'lucide-react'
import { api } from '../lib/api'
import type { MCPServerInfo, Page } from '../lib/types'

interface MCPPickerProps {
  selected: string[]
  onChange: (ids: string[]) => void
}

/** Checkbox list of instance-configured outbound MCP servers. */
export function MCPPicker({ selected, onChange }: MCPPickerProps) {
  const query = useQuery({
    queryKey: ['mcp-servers'],
    queryFn: () => api.get<Page<MCPServerInfo>>('/mcp-servers'),
    staleTime: 60_000,
  })
  const servers = query.data?.items ?? []
  if (query.isError || servers.length === 0) {
    return (
      <div className="field">
        <label className="flex items-center gap-1">
          <Plug size={11} /> MCP tools
        </label>
        <span className="field-help">
          {query.isError
            ? 'Could not load MCP servers.'
            : 'No MCP servers configured. Add agents.mcp_servers in config.yaml.'}
        </span>
      </div>
    )
  }
  return (
    <div className="field">
      <label className="flex items-center gap-1">
        <Plug size={11} /> MCP tools
      </label>
      <div className="flex flex-wrap gap-x-3 gap-y-1">
        {servers.map((server) => (
          <label key={server.id} className="checkbox-row m-0">
            <input
              type="checkbox"
              checked={selected.includes(server.id)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...selected, server.id]
                    : selected.filter((id) => id !== server.id),
                )
              }
            />
            <span className="text-[11px]">{server.name || server.id}</span>
          </label>
        ))}
      </div>
      <span className="field-help">
        Selected MCP servers expose their tools to this agent at run time.
      </span>
    </div>
  )
}
