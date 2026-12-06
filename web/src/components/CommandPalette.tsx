import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Command } from 'cmdk'
import { useLocation, useNavigate } from 'react-router-dom'
import {
  Check,
  CornerDownLeft,
  FileText,
  Database,
  Hash,
  Keyboard,
  LogOut,
  Monitor,
  Moon,
  Plus,
  Search,
  Settings,
  Shield,
  Smartphone,
  Sparkles,
  Sun,
  UserCog,
  UserPlus,
  Users,
} from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { canInstall, isStandalone, onInstallAvailable, promptInstall } from '../lib/pwa'
import { getLastSpace } from '../lib/preferences'
import { setThemeMode, useThemeMode, type ThemeMode } from '../lib/theme'
import type { Space } from '../lib/types'
import { Dialog } from './Dialog'

export type PaletteMode = 'root' | 'spaces'

const THEMES: Array<{ mode: ThemeMode; label: string; keywords: string; icon: typeof Sun }> = [
  { mode: 'system', label: 'Theme: System', keywords: 'auto os default', icon: Monitor },
  { mode: 'light', label: 'Theme: Light', keywords: 'bright day', icon: Sun },
  { mode: 'dark', label: 'Theme: Dark', keywords: 'dracula night', icon: Moon },
]

interface CommandPaletteProps {
  open: boolean
  mode: PaletteMode
  onOpenChange: (open: boolean) => void
  onModeChange: (mode: PaletteMode) => void
  onCreateSpace: () => void
  onInvite: () => void
  onHelp: () => void
  onMembers: (slug: string) => void
  onToast: (message: string) => void
}

export function CommandPalette({
  open,
  mode,
  onOpenChange,
  onModeChange,
  onCreateSpace,
  onInvite,
  onHelp,
  onMembers,
  onToast,
}: CommandPaletteProps) {
  const { spaces, user, logout } = useAuth()
  const currentTheme = useThemeMode()
  const navigate = useNavigate()
  const location = useLocation()
  const [installable, setInstallable] = useState(canInstall())
  const [search, setSearch] = useState('')

  const currentSlug = useMemo(() => {
    const match = location.pathname.match(/^\/s\/([^/]+)/)
    return match?.[1] ?? null
  }, [location.pathname])

  const currentSpace = spaces.find((s) => s.slug === currentSlug) ?? null
  const fallbackSpace = spaces.find((s) => s.slug === getLastSpace()) ?? spaces[0] ?? null
  const targetSpace = currentSpace ?? fallbackSpace
  const isAdmin = Boolean(user?.is_instance_admin || currentSpace?.role === 'admin')

  useEffect(() => {
    setInstallable(canInstall())
    return onInstallAvailable(() => setInstallable(canInstall()))
  }, [])

  useEffect(() => {
    if (open) setSearch('')
  }, [open, mode])

  const close = () => onOpenChange(false)

  const run = (action: () => void) => {
    close()
    action()
  }

  const goToSpace = (space: Space) =>
    run(() => {
      navigate(`/s/${space.slug}`)
    })

  const focusComposer = () => {
    const space = targetSpace
    close()
    if (!currentSlug && space) {
      navigate(`/s/${space.slug}`)
      setTimeout(() => window.dispatchEvent(new CustomEvent('relay:compose')), 80)
    } else {
      window.dispatchEvent(new CustomEvent('relay:compose'))
    }
  }

  const filterStream = () => {
    close()
    if (!currentSlug) {
      const space = targetSpace
      if (space) navigate(`/s/${space.slug}`)
      setTimeout(() => window.dispatchEvent(new CustomEvent('relay:filter')), 80)
    } else {
      window.dispatchEvent(new CustomEvent('relay:filter'))
    }
  }

  const openVault = () => {
    const space = targetSpace
    if (!space) {
      onToast('Create or join a Space first.')
      return
    }
    run(() => navigate(`/s/${space.slug}/vault`))
  }

  const openCollections = () => {
    const space = targetSpace
    if (!space) {
      onToast('Create or join a Space first.')
      return
    }
    run(() => navigate(`/s/${space.slug}/collections`))
  }

  const install = () => {
    close()
    void promptInstall().then((installed) => {
      if (!installed) onToast('Install prompt dismissed. Use your browser menu to install Relay.')
    })
  }

  const signOut = () => {
    close()
    void logout()
    navigate('/login', { replace: true })
  }

  const spaceItems = spaces.filter((space) => !space.archived_at)

  return (
    <Dialog
      open={open}
      onClose={close}
      title={mode === 'spaces' ? 'Switch Space' : 'Command palette'}
      hideHeader
      panelClassName="palette"
      bodyClassName="p-0"
    >
      <Command label={mode === 'spaces' ? 'Spaces' : 'Command palette'} shouldFilter>
        <div className="flex items-center border-b border-border">
          <Command.Input
            autoFocus
            value={search}
            onValueChange={setSearch}
            placeholder={mode === 'spaces' ? 'Filter Spaces…' : 'Type a command or Space…'}
            aria-label="Search commands"
          />
          <span className="mr-3 flex shrink-0 items-center gap-1">
            <Kbd>esc</Kbd>
          </span>
        </div>
        <Command.List>
          {mode === 'spaces' && (
            <Command.Group heading="Spaces">
              <Command.Item value="all activity every space" onSelect={() => run(() => navigate('/all'))}>
                <span className="text-faint">◉</span>
                <span>All Activity</span>
                <Shortcut keys="G A" />
              </Command.Item>
              {spaces.map((space) => (
                <Command.Item
                  key={space.id}
                  value={`${space.slug} ${space.name}`}
                  onSelect={() => goToSpace(space)}
                >
                  <Hash size={13} className="text-cyan" />
                  <span className="truncate">{space.name}</span>
                  <span className="text-faint text-[10px]">#{space.slug}</span>
                  {space.role === 'admin' && <span className="text-[9px] text-purple">admin</span>}
                  {space.slug === currentSlug && <span className="text-[10px] text-green">current</span>}
                </Command.Item>
              ))}
              <Command.Item
                value="create new space"
                onSelect={() => run(onCreateSpace)}
              >
                <Plus size={13} />
                <span>Create Space</span>
              </Command.Item>
            </Command.Group>
          )}

          {mode === 'root' && (
            <>
              <Command.Group heading="Navigate">
                <Command.Item value="switch space goto spaces" onSelect={() => onModeChange('spaces')}>
                  <Hash size={13} className="text-cyan" />
                  <span>Switch Space</span>
                  <Shortcut keys="G S" />
                </Command.Item>
                <Command.Item value="all activity" onSelect={() => run(() => navigate('/all'))}>
                  <span className="text-green">●</span>
                  <span>All Activity</span>
                  <Shortcut keys="G A" />
                </Command.Item>
                <Command.Item value="collections datasets schema table" onSelect={openCollections}>
                  <Database size={13} className="text-cyan" />
                  <span>Collections</span>
                  <span className="text-faint text-[10px]">{targetSpace ? `#${targetSpace.slug}` : ''}</span>
                  <Shortcut keys="G C" />
                </Command.Item>
                <Command.Item value="vault encrypted documents" onSelect={openVault}>
                  <Shield size={13} className="text-purple" />
                  <span>Vault</span>
                  <span className="text-faint text-[10px]">{targetSpace ? `#${targetSpace.slug}` : ''}</span>
                  <Shortcut keys="G V" />
                </Command.Item>
                <Command.Item
                  value="artifacts markdown documents"
                  onSelect={() => {
                    if (!targetSpace) {
                      onToast('Create or join a Space first.')
                      return
                    }
                    run(() => navigate(`/s/${targetSpace.slug}/artifacts`))
                  }}
                >
                  <FileText size={13} className="text-cyan" />
                  <span>Artifacts</span>
                  <span className="text-faint text-[10px]">{targetSpace ? `#${targetSpace.slug}` : ''}</span>
                  <Shortcut keys="G F" />
                </Command.Item>
                {isAdmin && currentSpace && (
                  <Command.Item value="manage members space admin" onSelect={() => run(() => onMembers(currentSpace.slug))}>
                    <Users size={13} />
                    <span>Manage members</span>
                    <span className="text-faint text-[10px]">#{currentSpace.slug}</span>
                    <Shortcut keys="G M" />
                  </Command.Item>
                )}
              </Command.Group>

              <Command.Group heading="Actions">
                <Command.Item value="new post compose write" onSelect={focusComposer}>
                  <Plus size={13} className="text-purple" />
                  <span>New post</span>
                  <Shortcut keys="N" />
                </Command.Item>
                <Command.Item value="search filter stream" onSelect={filterStream}>
                  <Search size={13} />
                  <span>Search / filter stream</span>
                  <Shortcut keys="/" />
                </Command.Item>
                <Command.Item value="create new space" onSelect={() => run(onCreateSpace)}>
                  <Plus size={13} />
                  <span>Create Space</span>
                </Command.Item>
                {user?.is_instance_admin && (
                  <Command.Item value="invite people email magic link" onSelect={() => run(onInvite)}>
                    <UserPlus size={13} className="text-green" />
                    <span>Invite people</span>
                    <span className="text-[9px] text-purple">admin</span>
                  </Command.Item>
                )}
                <Command.Item value="settings preferences account" onSelect={() => run(() => navigate('/settings'))}>
                  <Settings size={13} />
                  <span>Settings</span>
                  <Shortcut keys="G E" />
                </Command.Item>
                <Command.Item value="agents agent list create" onSelect={() => run(() => navigate('/settings#agents'))}>
                  <Sparkles size={13} className="text-purple" />
                  <span>Agents</span>
                  {user?.is_instance_admin && <span className="text-[9px] text-purple">admin</span>}
                  <Shortcut keys="G O" />
                </Command.Item>
                <Command.Item value="keyboard shortcuts help keys" onSelect={() => run(onHelp)}>
                  <Keyboard size={13} />
                  <span>Keyboard shortcuts</span>
                  <Shortcut keys="?" />
                </Command.Item>
                {installable && !isStandalone() && (
                  <Command.Item value="install relay app pwa" onSelect={install}>
                    <Smartphone size={13} className="text-green" />
                    <span>Install Relay</span>
                  </Command.Item>
                )}
              </Command.Group>

              <Command.Group heading="Spaces">
                <Command.Item value="all activity every space" onSelect={() => run(() => navigate('/all'))}>
                <span className="text-green">●</span>
                <span>All Activity</span>
                <Shortcut keys="G A" />
              </Command.Item>
              {spaceItems.map((space) => (
                  <Command.Item
                    key={space.id}
                    value={`space ${space.slug} ${space.name}`}
                    onSelect={() => goToSpace(space)}
                  >
                    <Hash size={13} className="text-cyan" />
                    <span className="truncate">{space.name}</span>
                    {space.role === 'admin' && <span className="text-[9px] text-purple">admin</span>}
                  </Command.Item>
                ))}
              </Command.Group>

              <Command.Group heading="Appearance">
                {THEMES.map((theme) => {
                  const Icon = theme.icon
                  return (
                    <Command.Item
                      key={theme.mode}
                      value={`theme appearance ${theme.mode} ${theme.keywords}`}
                      onSelect={() =>
                        run(() => {
                          setThemeMode(theme.mode)
                          onToast(`Theme: ${theme.mode}`)
                        })
                      }
                    >
                      <Icon size={13} className="text-muted" />
                      <span>{theme.label}</span>
                      {currentTheme === theme.mode && <Check size={12} className="ml-auto text-green" />}
                    </Command.Item>
                  )
                })}
              </Command.Group>

              <Command.Group heading="Account">
                {user && (
                  <Command.Item value="account profile profile settings" onSelect={() => run(() => navigate('/settings'))}>
                    <UserCog size={13} />
                    <span>@{user.username}</span>
                    {user.is_instance_admin && <span className="text-[9px] text-purple">instance admin</span>}
                  </Command.Item>
                )}
                <Command.Item value="sign out logout" onSelect={signOut}>
                  <LogOut size={13} />
                  <span>Sign out</span>
                </Command.Item>
              </Command.Group>
            </>
          )}

          <Command.Empty>
            {mode === 'spaces' ? 'No Space matches.' : 'No command matches.'}
          </Command.Empty>
        </Command.List>
        <div className="palette-footer">
          <span className="inline-flex items-center gap-1">
            <Kbd>↑</Kbd>
            <Kbd>↓</Kbd> move
          </span>
          <span className="inline-flex items-center gap-1">
            <CornerDownLeft size={10} /> select
          </span>
          <span className="inline-flex items-center gap-1">
            <Kbd>esc</Kbd> close
          </span>
          <span className="ml-auto inline-flex items-center gap-1">
            <Kbd>⌘</Kbd>
            <Kbd>K</Kbd>
          </span>
        </div>
      </Command>
    </Dialog>
  )
}

function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="kbd">{children}</kbd>
}

function Shortcut({ keys }: { keys: string }) {
  return (
    <span className="palette-shortcut">
      {keys.split(' ').map((key) => (
        <Kbd key={key}>{key}</Kbd>
      ))}
    </span>
  )
}
