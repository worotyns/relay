import { describe, expect, it } from 'vitest'
import { AGENT_PRESETS } from './agentPresets'

describe('agent presets', () => {
  it('ships writer, researcher and operator', () => {
    expect(AGENT_PRESETS.map((preset) => preset.id).sort()).toEqual(['operator', 'researcher', 'writer'])
  })

  it('has valid unique usernames and tool lists', () => {
    const usernames = new Set<string>()
    for (const preset of AGENT_PRESETS) {
      expect(preset.username).toMatch(/^[a-z0-9][a-z0-9_-]{1,31}$/)
      expect(usernames.has(preset.username)).toBe(false)
      usernames.add(preset.username)
      expect(new Set(preset.tools).size).toBe(preset.tools.length)
      expect(preset.tools).toContain('relay.post.create')
      expect(preset.tools).not.toContain('relay.comment.create')
    }
  })

  it('gives the operator schema tools and the researcher web search', () => {
    const operator = AGENT_PRESETS.find((preset) => preset.id === 'operator')!
    expect(operator.tools).toContain('relay.collections.create')
    expect(operator.tools).toContain('relay.collections.update')
    const researcher = AGENT_PRESETS.find((preset) => preset.id === 'researcher')!
    expect(researcher.mcpServers).toContain('exa_search')
  })
})
