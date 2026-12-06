import { Link, useLocation } from 'react-router-dom'
import { ChevronDown } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { cn } from '../lib/utils'

function paletteKey(): string {
  if (typeof navigator === 'undefined') return '⌘K'
  return /Mac|iPhone|iPad/.test(navigator.platform ?? '') ? '⌘K' : 'Ctrl K'
}

export function Header() {
  const { spaces } = useAuth()
  const { openPalette, openHelp } = useUI()
  const location = useLocation()

  const spaceMatch = location.pathname.match(/^\/s\/([^/]+)/)
  const current = spaceMatch ? spaces.find((s) => s.slug === spaceMatch[1]) : undefined
  const isAll = location.pathname === '/all'
  const chipLabel = isAll ? 'all activity' : current ? current.slug : 'spaces'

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

      </div>
    </header>
  )
}
