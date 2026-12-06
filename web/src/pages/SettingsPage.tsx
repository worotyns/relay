import { useEffect, useState, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { Archive, ArchiveRestore, Bell, Download, Hash, Keyboard, LogOut, Mail, Plus, RefreshCw, Settings2, Smartphone, Sparkles, Trash2, Users } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import {
  canInstall,
  hasPushSubscription,
  isIOS,
  isStandalone,
  onInstallAvailable,
  promptInstall,
  pushSupported,
  subscribeToPush,
  unsubscribeFromPush,
} from '../lib/pwa'
import type { APIToken, APITokenCreated, Agent, MCPServerInfo, MailOutboxItem, MailQuarantineItem, MailStatus, NotificationPrefs, Page, Space } from '../lib/types'
import { cn } from '../lib/utils'
import { AGENT_PRESETS, type AgentPreset } from '../lib/agentPresets'
import { Avatar } from '../components/Avatar'
import { Dialog } from '../components/Dialog'
import { SpaceAgentsDialog } from '../components/SpaceAgentsDialog'
import { AgentEditorDialog } from '../components/AgentEditorDialog'
import { MCPPicker } from '../components/MCPPicker'
import { AgentPermissionsPicker } from '../components/AgentPermissionsPicker'
import { AgentRunsDialog } from '../components/AgentRunsDialog'
import { InviteDialog } from '../components/InviteDialog'

export function SettingsPage() {
  const { user, logout } = useAuth()
  const { openHelp } = useUI()

  const signOut = async () => {
    await logout()
    window.location.assign('/login')
  }

  return (
    <div>
      <h1 className="sr-only">Settings</h1>
      <div className="page-head">
        <div>
          <div className="text-[14px] font-semibold">settings</div>
          <div className="text-[10px] text-faint">account, Spaces, agents, notifications</div>
        </div>
        <button type="button" className="btn btn-sm" onClick={openHelp}>
          <Keyboard size={12} />
          shortcuts
        </button>
      </div>

      <section className="settings-section">
        <div className="settings-section-head">
          <h2>Profile</h2>
          {user?.is_instance_admin && (
            <span className="text-[9px] uppercase tracking-wider text-purple">instance admin</span>
          )}
        </div>
        <ProfileForm />
        <div className="mt-2 text-[10px] text-faint">
          Vault keys live on the Vault route of a Space you belong to.
        </div>
      </section>

      <SpacesSection />
      <AgentsSection />
      <NotificationsSection />
      {user?.is_instance_admin && <MailAdminSection />}
      <TokensSection />
      <InstallSection />

      <section className="settings-section">
        <div className="settings-section-head">
          <h2>Session</h2>
        </div>
        <div className="flex items-center justify-between gap-3">
          <span className="text-[11px] text-faint">Signed in as @{user?.username}</span>
          <button type="button" className="btn btn-sm btn-danger" onClick={() => void signOut()}>
            <LogOut size={12} />
            sign out
          </button>
        </div>
      </section>
    </div>
  )
}

function ProfileForm() {
  const { user, refresh } = useAuth()
  const { toast } = useUI()
  const [displayName, setDisplayName] = useState(user?.display_name ?? '')
  const [username, setUsername] = useState(user?.username ?? '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.patch('/me', { display_name: displayName.trim(), username: username.trim().toLowerCase() })
      await refresh()
      toast('Profile updated.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit}>
      <div className="field-row">
        <div className="field">
          <label htmlFor="profile-name">Display name</label>
          <input id="profile-name" value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={80} />
        </div>
        <div className="field">
          <label htmlFor="profile-username">Username</label>
          <input id="profile-username" value={username} onChange={(e) => setUsername(e.target.value)} maxLength={32} />
        </div>
      </div>
      {error && <div className="banner banner-red">{error}</div>}
      <button type="submit" className="btn btn-sm" disabled={busy}>
        {busy ? 'saving…' : 'save profile'}
      </button>
    </form>
  )
}

function SpacesSection() {
  const { spaces, user } = useAuth()
  const { openCreateSpace, openMembers } = useUI()
  const [showArchived, setShowArchived] = useState(false)
  const [inviteOpen, setInviteOpen] = useState(false)
  const archived = spaces.filter((space) => space.archived_at)
  const visible = showArchived ? spaces : spaces.filter((space) => !space.archived_at)
  return (
    <section className="settings-section">
      <div className="settings-section-head">
        <h2>Spaces</h2>
        <div className="flex items-center gap-1">
          {archived.length > 0 && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => setShowArchived((value) => !value)}>
              <Archive size={12} />
              {showArchived ? 'hide archived' : `show archived (${archived.length})`}
            </button>
          )}
          {user?.is_instance_admin && (
            <button type="button" className="btn btn-sm" onClick={() => setInviteOpen(true)}>
              <Mail size={12} />
              invite
            </button>
          )}
          <button type="button" className="btn btn-sm" onClick={openCreateSpace}>
            <Plus size={12} />
            create Space
          </button>
        </div>
      </div>
      {visible.length === 0 ? (
        <div className="text-[11px] text-faint">
          {archived.length > 0 ? 'No active Spaces. Use “show archived” to restore one.' : 'No Spaces.'}
        </div>
      ) : (
        visible.map((space) => (
          <SpaceRow key={space.id} space={space} onMembers={() => openMembers(space.slug)} />
        ))
      )}
      <InviteDialog open={inviteOpen} onClose={() => setInviteOpen(false)} />
    </section>
  )
}

function SpaceRow({ space, onMembers }: { space: Space; onMembers: () => void }) {
  const { refresh, user } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [agentsOpen, setAgentsOpen] = useState(false)
  const [archiving, setArchiving] = useState(false)
  const [name, setName] = useState(space.name)
  const [description, setDescription] = useState(space.description)
  const [reactions, setReactions] = useState((space.reaction_emojis ?? []).join(', '))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const isAdmin = Boolean(user?.is_instance_admin || space.role === 'admin')

  const toggleArchive = async () => {
    const next = !space.archived_at
    if (next && !window.confirm(`Archive #${space.slug}? It becomes read-only and disappears from Space switching.`)) {
      return
    }
    setArchiving(true)
    setError(null)
    try {
      await api.patch(`/spaces/${space.slug}`, { archived: next })
      await refresh()
      await queryClient.invalidateQueries({ queryKey: ['me'] })
      toast(next ? 'Space archived.' : 'Space restored.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setArchiving(false)
    }
  }

  const save = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.patch(`/spaces/${space.slug}`, {
        name: name.trim(),
        description: description.trim(),
        reaction_emojis: reactions.split(',').map((r) => r.trim()).filter(Boolean),
      })
      await refresh()
      await queryClient.invalidateQueries({ queryKey: ['me'] })
      setEditing(false)
      toast('Space updated.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="py-2">
      <div className="settings-row">
        <Hash size={13} className="shrink-0 text-cyan" />
        <div className="settings-row-main">
          <div className="settings-row-title">
            <Link to={`/s/${space.slug}`} className="text-fg hover:text-purple">
              {space.name}
            </Link>
            {space.archived_at && <span className="ml-2 text-[9px] uppercase text-yellow">archived</span>}
          </div>
          <div className="settings-row-sub">
            #{space.slug} · {space.member_count} members{space.role ? ` · ${space.role}` : ''}
          </div>
        </div>
        {isAdmin && (
          <>
            <button type="button" className="btn btn-sm" onClick={onMembers}>
              <Users size={12} />
              members
            </button>
            <button type="button" className="btn btn-sm" onClick={() => setAgentsOpen(true)}>
              <Sparkles size={12} />
              agents
            </button>
            <button type="button" className="btn btn-sm" onClick={() => setEditing((v) => !v)}>
              <Settings2 size={12} />
              edit
            </button>
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => void toggleArchive()}
              disabled={archiving}
              title={space.archived_at ? 'Make this Space writable again' : 'Hide from Space switching and make read-only'}
            >
              {space.archived_at ? <ArchiveRestore size={12} /> : <Archive size={12} />}
              {archiving ? 'working…' : space.archived_at ? 'unarchive' : 'archive'}
            </button>
          </>
        )}
      </div>
      <SpaceAgentsDialog slug={agentsOpen ? space.slug : null} onClose={() => setAgentsOpen(false)} />
      {editing && isAdmin && (
        <form onSubmit={save} className="mb-2 ml-[23px] mt-1 border-l border-border pl-3">
          <div className="field-row">
            <div className="field">
              <label htmlFor={`name-${space.id}`}>Name</label>
              <input id={`name-${space.id}`} value={name} onChange={(e) => setName(e.target.value)} maxLength={80} />
            </div>
            <div className="field">
              <label htmlFor={`desc-${space.id}`}>Description</label>
              <input
                id={`desc-${space.id}`}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                maxLength={500}
              />
            </div>
          </div>
          <div className="field">
            <label htmlFor={`reactions-${space.id}`}>Reactions</label>
            <input
              id={`reactions-${space.id}`}
              value={reactions}
              onChange={(e) => setReactions(e.target.value)}
              placeholder="heart, thumbsup, tada, fire, rocket"
            />
            <span className="field-help">
              Comma-separated names or emoji. Leave the defaults if unsure.
            </span>
          </div>
          {error && <div className="banner banner-red">{error}</div>}
          <div className="flex gap-2">
            <button type="submit" className="btn btn-sm btn-primary" disabled={busy || !name.trim()}>
              save
            </button>
            <button type="button" className="btn btn-sm" onClick={() => setEditing(false)}>
              cancel
            </button>
          </div>
        </form>
      )}
    </div>
  )
}

function AgentsSection() {
  const { user, me, spaces } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<Agent | null>(null)
  const [runsFor, setRunsFor] = useState<Agent | null>(null)
  const query = useQuery({
    queryKey: ['agents'],
    queryFn: () => api.get<Page<Agent>>('/agents'),
  })

  return (
    <section className="settings-section" id="agents">
      <div className="settings-section-head">
        <h2>Agents</h2>
        <span className="text-[10px] text-faint">{query.data?.items.length ?? 0} agents</span>
      </div>
      {!me?.agent_configured && (
        <div className="banner banner-yellow">
          No agent provider API key configured on this instance. Set <code>OPENROUTER_API_KEY</code> in
          the environment (or <code>.env</code>) and restart. Agents can be defined but runs will fail.
        </div>
      )}
      {query.isLoading ? (
        <div className="text-[11px] text-faint">loading agents…</div>
      ) : query.isError ? (
        <div className="banner banner-red">{errorMessage(query.error)}</div>
      ) : (query.data?.items.length ?? 0) === 0 ? (
        <div className="text-[11px] text-faint">No agents defined on this instance.</div>
      ) : (
        query.data?.items.map((agent) => (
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
                @{agent.username} · {agent.provider}/{agent.model}
              </div>
            </div>
            <button type="button" className="btn btn-sm" onClick={() => setRunsFor(agent)}>
              runs
            </button>
            {user?.is_instance_admin && (
              <button type="button" className="btn btn-sm" onClick={() => setEditing(agent)}>
                edit
              </button>
            )}
            {user?.is_instance_admin && (
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  void Promise.allSettled(
                    spaces.map((space) =>
                      api.post(`/spaces/${space.slug}/agents`, { agent_id: agent.id, enabled: true }),
                    ),
                  ).then(() => {
                    void queryClient.invalidateQueries({ queryKey: ['space-agents'] })
                    toast(`@${agent.username} enabled in ${spaces.length} Spaces.`, 'success')
                  })
                }}
                title="Enable this agent in every Space"
              >
                enable all
              </button>
            )}
          </div>
        ))
      )}
      <p className="mt-2 text-[10px] text-faint">
        Assign or disable agents for one Space in Settings → Spaces → agents.
      </p>
      {user?.is_instance_admin && <CreateAgentForm />}
      <AgentEditorDialog agent={editing} onClose={() => setEditing(null)} />
      <AgentRunsDialog agent={runsFor} onClose={() => setRunsFor(null)} />
    </section>
  )
}

function CreateAgentForm() {
  const { spaces } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [model, setModel] = useState('')
  const [systemPrompt, setSystemPrompt] = useState('')
  const [mcpServers, setMCPServers] = useState<string[]>([])
  const [toolPermissions, setToolPermissions] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const mcpQuery = useQuery({
    queryKey: ['mcp-servers'],
    queryFn: () => api.get<{ items: MCPServerInfo[] }>('/mcp-servers'),
    staleTime: 60_000,
  })

  const applyPreset = (preset: AgentPreset) => {
    setUsername(preset.username)
    setDisplayName(preset.displayName)
    setModel(preset.model)
    setSystemPrompt(preset.systemPrompt)
    setToolPermissions(preset.tools)
    const available = mcpQuery.data ? new Set(mcpQuery.data.items.map((server) => server.id)) : null
    const wanted = preset.mcpServers ?? []
    const selected = available ? wanted.filter((id) => available.has(id)) : wanted
    setMCPServers(selected)
    if (available && selected.length < wanted.length) {
      toast(`Preset applied. MCP not configured: ${wanted.filter((id) => !available.has(id)).join(', ')}`, 'error')
    } else {
      toast(`${preset.label} preset applied.`, 'success')
    }
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const created = await api.post<Agent>('/agents', {
        username: username.trim().toLowerCase(),
        display_name: displayName.trim() || username.trim(),
        provider: 'openrouter',
        model: model.trim(),
        system_prompt: systemPrompt,
        mcp_servers: mcpServers,
        tool_permissions: { allow: toolPermissions },
      })
      await Promise.allSettled(
        spaces.map((space) =>
          api.post(`/spaces/${space.slug}/agents`, { agent_id: created.id, enabled: true }),
        ),
      )
      await queryClient.invalidateQueries({ queryKey: ['agents'] })
      await queryClient.invalidateQueries({ queryKey: ['space-agents'] })
      setUsername('')
      setDisplayName('')
      setModel('')
      setSystemPrompt('')
      setMCPServers([])
      setToolPermissions([])
      setOpen(false)
      toast('Agent created.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="mt-2 border-t border-border pt-3">
      <div className="flex items-center justify-between gap-3">
        <span className="text-[11px] text-faint">Instance Admin only. Agents use the same post component as humans.</span>
        <button type="button" className="btn btn-sm" onClick={() => setOpen((v) => !v)}>
          <Sparkles size={12} />
          {open ? 'cancel' : 'new agent'}
        </button>
      </div>
      <Dialog open={open} onClose={() => setOpen(false)} title="Create agent" size="wide">
        <form onSubmit={submit}>
          <div className="agent-presets">
            <div className="field-help">Start from a preset — you can edit everything after.</div>
            <div className="agent-preset-row">
              {AGENT_PRESETS.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  className="agent-preset"
                  onClick={() => applyPreset(preset)}
                >
                  <strong>{preset.label}</strong>
                  <span>{preset.tagline}</span>
                </button>
              ))}
            </div>
          </div>
          <div className="field-row">
            <div className="field">
              <label htmlFor="agent-username">Username</label>
              <input
                id="agent-username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                required
                pattern="[a-z0-9_-]{2,32}"
                placeholder="research-agent"
              />
            </div>
            <div className="field">
              <label htmlFor="agent-display">Display name</label>
              <input id="agent-display" value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
            </div>
          </div>
          <div className="field">
            <label htmlFor="agent-model">Model</label>
            <input
              id="agent-model"
              value={model}
              onChange={(e) => setModel(e.target.value)}
              placeholder="deepseek/deepseek-v4.1-flash"
            />
            <span className="field-help">Leave blank for the instance default.</span>
          </div>
          <div className="field">
            <label htmlFor="agent-prompt">System prompt</label>
            <textarea
              id="agent-prompt"
              value={systemPrompt}
              onChange={(e) => setSystemPrompt(e.target.value)}
              rows={6}
              maxLength={20000}
            />
          </div>
          <AgentPermissionsPicker selected={toolPermissions} onChange={setToolPermissions} />
          <MCPPicker selected={mcpServers} onChange={setMCPServers} />
          {error && <div className="banner banner-red">{error}</div>}
          <button type="submit" className="btn btn-primary" disabled={busy || !username.trim()}>
            {busy ? 'creating…' : 'create agent'}
          </button>
        </form>
      </Dialog>
    </div>
  )
}

function TokensSection() {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const query = useQuery({
    queryKey: ['tokens'],
    queryFn: () => api.get<Page<APIToken>>('/tokens'),
  })
  const [name, setName] = useState('')
  const [scopes, setScopes] = useState<string[]>(['posts:read'])
  const [created, setCreated] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const toggleScope = (scope: string) => {
    setScopes((prev) => (prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope]))
  }

  const create = async (event: FormEvent) => {
    event.preventDefault()
    setBusy(true)
    setError(null)
    setCreated(null)
    try {
      const result = await api.post<APITokenCreated>('/tokens', {
        name: name.trim(),
        scopes,
        expires_days: 90,
      })
      setCreated(result.token)
      setName('')
      await queryClient.invalidateQueries({ queryKey: ['tokens'] })
      toast('API token created. Copy it now; it is shown once.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const revoke = async (id: string) => {
    try {
      await api.del(`/tokens/${id}`)
      await queryClient.invalidateQueries({ queryKey: ['tokens'] })
      toast('Token revoked.')
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  return (
    <section className="settings-section">
      <div className="settings-section-head">
        <h2>API tokens</h2>
        <span className="text-[10px] text-faint">for MCP and integrations</span>
      </div>
      {created && (
        <div className="notice">
          <div className="mb-1 text-yellow">Copy this token now. It is shown once.</div>
          <code className="block break-all rounded border border-border bg-bg p-2 text-[11px] text-green">
            {created}
          </code>
          <button
            type="button"
            className="btn btn-sm mt-2"
            onClick={() => {
              void navigator.clipboard?.writeText(created)
              toast('Token copied.', 'success')
            }}
          >
            copy
          </button>
        </div>
      )}
      {(query.data?.items.length ?? 0) > 0 ? (
        <div>
          {query.data!.items.map((token) => (
            <div key={token.id} className="settings-row">
              <div className="settings-row-main">
                <div className="settings-row-title">
                  {token.name} <span className="text-faint text-[10px]">{token.token_prefix}…</span>
                </div>
                <div className="settings-row-sub">
                  {token.scopes.join(' · ')}
                  {token.last_used_at ? ` · used ${new Date(token.last_used_at).toLocaleDateString()}` : ' · never used'}
                </div>
              </div>
              <button type="button" className="btn btn-sm btn-danger" onClick={() => void revoke(token.id)}>
                revoke
              </button>
            </div>
          ))}
        </div>
      ) : (
        <div className="text-[11px] text-faint">No tokens. Create one for an MCP client or script.</div>
      )}
      <form onSubmit={create} className="mt-3 border-t border-border pt-3">
        <div className="field-row">
          <div className="field">
            <label htmlFor="token-name">Token name</label>
            <input
              id="token-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="mcp-laptop"
              maxLength={60}
              required
            />
          </div>
          <div className="field">
            <label>Scopes</label>
            <div className="flex flex-wrap gap-x-3 gap-y-1 pt-1">
              {['posts:read', 'posts:write', 'comments:read', 'comments:write', 'spaces:read', 'agents:invoke', 'vault:metadata', 'media:write', 'artifacts:read', 'artifacts:write', 'collections:read', 'collections:write', 'mail:send'].map((scope) => (
                <label key={scope} className="checkbox-row m-0">
                  <input
                    type="checkbox"
                    checked={scopes.includes(scope)}
                    onChange={() => toggleScope(scope)}
                  />
                  <span className="text-[10px]">{scope}</span>
                </label>
              ))}
            </div>
          </div>
        </div>
        <button type="submit" className="btn btn-sm btn-primary" disabled={busy || !name.trim() || scopes.length === 0}>
          {busy ? 'creating…' : 'create token'}
        </button>
        <p className="mt-1 text-[10px] text-faint">
          There is no <code>vault:decrypt</code> scope. Tokens are hashed at rest and expire after 90 days.
        </p>
      </form>
      {error && <div className="banner banner-red mt-2">{error}</div>}
    </section>
  )
}

function MailAdminSection() {
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const statusQuery = useQuery({
    queryKey: ['mail-status'],
    queryFn: () => api.get<MailStatus>('/admin/mail'),
  })
  const quarantineQuery = useQuery({
    queryKey: ['mail-quarantine'],
    queryFn: () => api.get<Page<MailQuarantineItem>>('/admin/mail/quarantine'),
  })
  const outboxQuery = useQuery({
    queryKey: ['mail-outbox'],
    enabled: Boolean(statusQuery.data?.stats?.outbox_failed),
    queryFn: () => api.get<Page<MailOutboxItem>>('/admin/mail/outbox?status=failed&limit=20'),
  })
  const [testTo, setTestTo] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const status = statusQuery.data

  const runTest = async () => {
    setBusy('test')
    setError(null)
    try {
      const result = await api.post<{ inbound_ok: boolean; queued: boolean }>(
        '/admin/mail/test',
        testTo.trim() ? { to: testTo.trim() } : {},
      )
      toast(result.queued ? 'Inbound ok; test email queued.' : 'Inbound connection ok.', 'success')
      await queryClient.invalidateQueries({ queryKey: ['mail-status'] })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  const quarantineAction = async (id: string, action: 'retry' | 'discard') => {
    setBusy(id)
    setError(null)
    try {
      await api.post(`/admin/mail/quarantine/${id}/${action}`)
      toast(action === 'retry' ? 'Message retried.' : 'Message discarded.')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['mail-quarantine'] }),
        queryClient.invalidateQueries({ queryKey: ['mail-status'] }),
      ])
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(null)
    }
  }

  return (
    <section className="settings-section" id="email">
      <div className="settings-section-head">
        <h2>Email</h2>
        <Mail size={13} className="text-faint" />
      </div>
      {statusQuery.isLoading ? (
        <div className="text-[11px] text-faint">loading mail status…</div>
      ) : statusQuery.isError ? (
        <div className="banner banner-red">{errorMessage(statusQuery.error)}</div>
      ) : !status ? null : (
        <>
          <div className="settings-row">
            <div className="settings-row-main">
              <div className="settings-row-title">
                {status.enabled ? 'Inbound enabled' : 'Inbound disabled'}
                {status.account?.last_error && <span className="ml-2 text-[9px] uppercase text-red">inbound error</span>}
              </div>
              <div className="settings-row-sub">
                {status.address || 'no address'} · {status.inbound_driver}/{status.host}:{status.port} ·{' '}
                {status.mailbox} · policy {status.policy}
              </div>
              <div className="settings-row-sub">
                plus addressing:{' '}
                <code>{status.address ? `${status.address.split('@')[0]}+space@${status.address.split('@')[1] ?? ''}` : '—'}</code>
                {' '}· default #{status.default_space}
              </div>
              <div className="settings-row-sub">
                last poll {status.account?.last_poll_at ? new Date(status.account.last_poll_at).toLocaleString() : 'never'}
                {' '}· uid {status.account?.last_uid ?? 0}
                {' '}· quarantine {status.stats?.quarantined ?? 0}
              </div>
              <div className="settings-row-sub">
                outbound {status.outbound_enabled ? `enabled · ${status.outbound_from}` : 'disabled'}
                {' '}· outbox {status.stats?.outbox ?? 0} queued
                {' '}· failed {status.stats?.outbox_failed ?? 0}
              </div>
              {(status.stats?.outbox_failed ?? 0) > 0 && (
                <div className="text-[10px] text-red">
                  {status.stats?.outbox_failed} outbound message(s) failed; inbound errors above do
                  not affect delivery.
                </div>
              )}
              {status.account?.last_error && (
                <div className="text-[10px] text-red">{status.account.last_error}</div>
              )}
            </div>
            <button type="button" className="btn btn-sm" onClick={() => void runTest()} disabled={busy !== null || !status.enabled}>
              <RefreshCw size={12} />
              {busy === 'test' ? 'checking…' : 'test'}
            </button>
          </div>
          <div className="flex items-center gap-2 py-1">
            <input
              value={testTo}
              onChange={(e) => setTestTo(e.target.value)}
              placeholder="optional test recipient email"
              className="flex-1"
            />
            {testTo.trim() && (
              <span className="text-[10px] text-faint">a test email is queued on the next outbox run</span>
            )}
          </div>
          {(outboxQuery.data?.items.length ?? 0) > 0 && (
            <div className="mt-2 border-t border-border pt-2">
              <div className="section-title mb-1">Outbound failures</div>
              {outboxQuery.data!.items.map((item) => (
                <div key={item.id} className="settings-row">
                  <div className="settings-row-main">
                    <div className="settings-row-title">
                      {item.subject || '(no subject)'}
                      <span className="ml-2 text-[9px] uppercase text-red">{item.status}</span>
                    </div>
                    <div className="settings-row-sub">
                      {item.to_email} · attempts {item.attempts} · {new Date(item.created_at).toLocaleString()}
                    </div>
                    {item.last_error && <div className="text-[10px] text-red">{item.last_error}</div>}
                  </div>
                </div>
              ))}
            </div>
          )}
          <div className="mt-2 border-t border-border pt-2">
            <div className="section-title mb-1">Quarantine</div>
            {quarantineQuery.isLoading ? (
              <div className="text-[11px] text-faint">loading…</div>
            ) : (quarantineQuery.data?.items.length ?? 0) === 0 ? (
              <div className="text-[11px] text-faint">No quarantined messages.</div>
            ) : (
              quarantineQuery.data!.items.map((item) => (
                <div key={item.id} className="settings-row">
                  <div className="settings-row-main">
                    <div className="settings-row-title">
                      {item.subject || '(no subject)'}
                      <span className="ml-2 text-[9px] uppercase text-yellow">{item.reason}</span>
                    </div>
                    <div className="settings-row-sub">
                      {item.from_email || 'unknown sender'} · {new Date(item.created_at).toLocaleString()}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => void quarantineAction(item.id, 'retry')}
                    disabled={busy !== null}
                  >
                    retry
                  </button>
                  <button
                    type="button"
                    className="btn btn-sm btn-danger"
                    onClick={() => void quarantineAction(item.id, 'discard')}
                    disabled={busy !== null}
                  >
                    <Trash2 size={12} />
                  </button>
                </div>
              ))
            )}
          </div>
          <p className="mt-1 text-[10px] text-faint">
            Credentials come from config/environment. Guests created from accepted senders cannot sign in.
          </p>
          {error && <div className="banner banner-red">{error}</div>}
        </>
      )}
    </section>
  )
}

function NotificationsSection() {
  return (
    <section className="settings-section">
      <div className="settings-section-head">
        <h2>Notifications</h2>
        <Bell size={13} className="text-faint" />
      </div>
      <PushSection />
      <NotificationPrefsSection />
    </section>
  )
}

function PushSection() {
  const { toast } = useUI()
  const [supported] = useState(pushSupported())
  const [subscribed, setSubscribed] = useState<boolean | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!supported) return
    void hasPushSubscription().then(setSubscribed)
  }, [supported])

  const enable = async () => {
    setBusy(true)
    setError(null)
    try {
      await subscribeToPush()
      setSubscribed(true)
      toast('Push notifications enabled.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const disable = async () => {
    setBusy(true)
    setError(null)
    try {
      await unsubscribeFromPush()
      setSubscribed(false)
      toast('Push notifications disabled.')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <div className="settings-row">
        <div className="settings-row-main">
          <div className="settings-row-title">Web Push</div>
          <div className="settings-row-sub">
            {!supported
              ? isIOS()
                ? 'On iOS, install Relay to the home screen before enabling push.'
                : 'Push is not supported in this browser.'
              : subscribed
                ? 'This device receives mention, reply and agent-completion notifications.'
                : 'Enable notifications for mentions, replies and agent completions.'}
          </div>
        </div>
        {supported && (
          <button
            type="button"
            className={cn('btn btn-sm', subscribed ? '' : 'btn-primary')}
            onClick={() => void (subscribed ? disable() : enable())}
            disabled={busy || subscribed === null}
          >
            {busy ? 'working…' : subscribed ? 'disable' : 'enable'}
          </button>
        )}
      </div>
      {isIOS() && !isStandalone() && (
        <p className="mb-1 text-[10px] text-faint">
          iOS requires Relay to be added to the Home Screen (Share → Add to Home Screen) before push permission
          can be requested.
        </p>
      )}
      {error && <div className="banner banner-red">{error}</div>}
    </div>
  )
}

function NotificationPrefsSection() {
  const { spaces } = useAuth()
  const queryClient = useQueryClient()
  const query = useQuery({
    queryKey: ['notify-prefs'],
    queryFn: () => api.get<NotificationPrefs>('/notifications/preferences'),
  })
  const prefs = query.data
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const update = async (patch: Partial<NotificationPrefs>) => {
    if (!prefs) return
    setBusy(true)
    setError(null)
    const next: NotificationPrefs = {
      mentions: prefs.mentions,
      replies: prefs.replies,
      agent_responses: prefs.agent_responses,
      email: prefs.email ?? false,
      watch: prefs.watch ?? true,
      muted_spaces: prefs.muted_spaces ?? [],
      ...patch,
    }
    try {
      const saved = await api.patch<NotificationPrefs>('/notifications/preferences', next)
      queryClient.setQueryData(['notify-prefs'], saved)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  if (query.isLoading) return <div className="text-[11px] text-faint">loading preferences…</div>
  if (!prefs) return error ? <div className="banner banner-red">{error}</div> : null

  const muted = new Set(prefs.muted_spaces ?? [])

  return (
    <div className="mt-2">
      <div className="section-title mb-1">Delivery preferences</div>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={prefs.email ?? false}
          disabled={busy}
          onChange={(e) => void update({ email: e.target.checked })}
        />
        Email notifications
      </label>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={prefs.mentions}
          disabled={busy}
          onChange={(e) => void update({ mentions: e.target.checked })}
        />
        Mentions
      </label>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={prefs.replies}
          disabled={busy}
          onChange={(e) => void update({ replies: e.target.checked })}
        />
        Replies to my posts and comments
      </label>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={prefs.watch ?? true}
          disabled={busy}
          onChange={(e) => void update({ watch: e.target.checked })}
        />
        Threads I watch
      </label>
      <label className="checkbox-row">
        <input
          type="checkbox"
          checked={prefs.agent_responses}
          disabled={busy}
          onChange={(e) => void update({ agent_responses: e.target.checked })}
        />
        Agent completions on my posts
      </label>
      {spaces.length > 0 && (
        <>
          <div className="section-title mb-1 mt-2">Muted Spaces</div>
          {spaces.map((space) => (
            <label key={space.id} className="checkbox-row">
              <input
                type="checkbox"
                checked={muted.has(space.slug)}
                disabled={busy}
                onChange={(e) => {
                  const next = new Set(muted)
                  if (e.target.checked) next.add(space.slug)
                  else next.delete(space.slug)
                  void update({ muted_spaces: Array.from(next) })
                }}
              />
              #{space.slug}
            </label>
          ))}
        </>
      )}
      {error && <div className="banner banner-red">{error}</div>}
    </div>
  )
}

function InstallSection() {
  const { toast } = useUI()
  const [installable, setInstallable] = useState(canInstall())
  const [installBusy, setInstallBusy] = useState(false)

  useEffect(() => {
    setInstallable(canInstall())
    return onInstallAvailable(() => setInstallable(canInstall()))
  }, [])

  const install = async () => {
    setInstallBusy(true)
    try {
      const installed = await promptInstall()
      if (!installed) toast('Install prompt dismissed.')
    } finally {
      setInstallBusy(false)
    }
  }

  return (
    <section className="settings-section">
      <div className="settings-section-head">
        <h2>Install & offline</h2>
        <Smartphone size={13} className="text-faint" />
      </div>
      <div className="settings-row">
        <div className="settings-row-main">
          <div className="settings-row-title">Install Relay</div>
          <div className="settings-row-sub">
            {isStandalone()
              ? 'Running as an installed app.'
              : installable
                ? 'Add Relay to your home screen or dock.'
                : isIOS()
                  ? 'iOS: Share → Add to Home Screen.'
                  : 'Use your browser menu → Install app.'}
          </div>
        </div>
        {!isStandalone() && (
          <button type="button" className="btn btn-sm" onClick={() => void install()} disabled={!installable || installBusy}>
            <Download size={12} />
            install
          </button>
        )}
      </div>
      <div className="settings-row">
        <div className="settings-row-main">
          <div className="settings-row-title">Offline stream</div>
          <div className="settings-row-sub">
            The latest timeline per Space is cached locally. Posts written offline queue with an idempotency key
            and send when you reconnect.
          </div>
        </div>
      </div>
    </section>
  )
}
