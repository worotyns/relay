import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ChevronDown, LogOut, Settings, Shield, Users } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { Avatar } from './Avatar'
import { Popover } from './Popover'
import { cn } from '../lib/utils'

function paletteKey(): string {
  if (typeof navigator === 'undefined') return '⌘K'
  return /Mac|iPhone|iPad/.test(navigator.platform ?? '') ? '⌘K' : 'Ctrl K'
}

export function Header() {
  const { user, spaces, logout } = useAuth()
  const { openPalette, openHelp, openMembers } = useUI()
  const location = useLocation()
  const navigate = useNavigate()

  const spaceMatch = location.pathname.match(/^\/s\/([^/]+)/)
  const current = spaceMatch ? spaces.find((s) => s.slug === spaceMatch[1]) : undefined
  const isAll = location.pathname === '/all'
  const chipLabel = isAll ? 'all activity' : current ? current.slug : 'spaces'
  const canVault = Boolean(current && (user?.is_instance_admin || current.role === 'admin' || current.role === 'member'))

  const signOut = async () => {
    await logout()
    navigate('/login', { replace: true })
  }

  return (
    <header className="app-header">
      <div className="app-header-inner">
        <Link to="/" className="wordmark" aria-label="Relay home">
          relay<span className="wordmark-dot">.</span>
        </Link>

        <button
          type="button"
          className="header-chip"
          onClick={() => openPalette('spaces')}
          aria-label={`Current Space ${chipLabel}. Switch Space`}
          aria-haspopup="dialog"
        >
          <span className={cn(isAll ? 'text-green' : 'chip-space')}>{isAll ? '◉' : '#'}</span>
          <span className="truncate">{chipLabel}</span>
          <ChevronDown size={11} aria-hidden="true" />
        </button>

        <Link
          to="/all"
          className="header-link header-desktop-only"
          aria-current={isAll ? 'page' : undefined}
        >
          <span className={cn('text-[7px]', isAll ? 'text-green' : 'text-faint')}>●</span>
          all activity
        </Link>

        <div className="flex-1" />

        <button
          type="button"
          className="header-hint"
          onClick={() => openPalette('root')}
          aria-label="Open command palette"
          title="Command palette"
        >
          {paletteKey()}
        </button>
        <button
          type="button"
          className="header-hint"
          onClick={openHelp}
          aria-label="Keyboard shortcuts"
          title="Keyboard shortcuts"
        >
          ?
        </button>

        {user && (
          <Popover
            label="Account menu"
            trigger={<Avatar user={user} size={26} />}
            className="ml-0.5"
            triggerClassName="header-avatar"
          >
            {() => (
              <>
                <div className="menu-label">
                  @{user.username}
                  {user.is_instance_admin && <span className="ml-1 text-purple">instance admin</span>}
                </div>
                <button
                  type="button"
                  role="menuitem"
                  className="menu-item"
                  onClick={() => navigate('/settings')}
                >
                  <Settings size={13} />
                  Settings
                </button>
                {canVault && current && (
                  <button
                    type="button"
                    role="menuitem"
                    className="menu-item"
                    onClick={() => navigate(`/s/${current.slug}/vault`)}
                  >
                    <Shield size={13} />
                    Vault · #{current.slug}
                  </button>
                )}
                {(user?.is_instance_admin || current?.role === 'admin') && current && (
                  <button
                    type="button"
                    role="menuitem"
                    className="menu-item"
                    onClick={() => openMembers(current.slug)}
                  >
                    <Users size={13} />
                    Manage members
                  </button>
                )}
                <div className="menu-sep" />
                <button type="button" role="menuitem" className="menu-item danger" onClick={() => void signOut()}>
                  <LogOut size={13} />
                  Sign out
                </button>
              </>
            )}
          </Popover>
        )}
      </div>
    </header>
  )
}
