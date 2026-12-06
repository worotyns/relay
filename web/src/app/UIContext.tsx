import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { X } from 'lucide-react'
import { AgentRunDialog } from '../components/AgentRunDialog'
import { CommandPalette, type PaletteMode } from '../components/CommandPalette'
import { CreateSpaceDialog } from '../components/CreateSpaceDialog'
import { InviteDialog } from '../components/InviteDialog'
import { MembersDialog } from '../components/MembersDialog'
import { ShortcutsDialog } from '../components/ShortcutsDialog'
import { cn } from '../lib/utils'

type ToastTone = 'default' | 'error' | 'success'

interface ToastItem {
  id: number
  message: string
  tone: ToastTone
}

interface UIContextValue {
  paletteOpen: boolean
  paletteMode: PaletteMode
  openPalette: (mode?: PaletteMode) => void
  closePalette: () => void
  setPaletteMode: (mode: PaletteMode) => void
  openHelp: () => void
  openCreateSpace: () => void
  openInvite: () => void
  openMembers: (slug: string) => void
  openRun: (runId: string) => void
  toast: (message: string, tone?: ToastTone) => void
}

const UIContext = createContext<UIContextValue | null>(null)

export function UIProvider({ children }: { children: ReactNode }) {
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [paletteMode, setPaletteMode] = useState<PaletteMode>('root')
  const [helpOpen, setHelpOpen] = useState(false)
  const [createSpaceOpen, setCreateSpaceOpen] = useState(false)
  const [inviteOpen, setInviteOpen] = useState(false)
  const [membersSlug, setMembersSlug] = useState<string | null>(null)
  const [runId, setRunId] = useState<string | null>(null)
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const nextToastId = useRef(1)

  const openPalette = useCallback((mode: PaletteMode = 'root') => {
    setPaletteMode(mode)
    setPaletteOpen(true)
  }, [])

  const toast = useCallback((message: string, tone: ToastTone = 'default') => {
    const id = nextToastId.current++
    setToasts((items) => [...items.slice(-3), { id, message, tone }])
  }, [])

  const dismiss = useCallback((id: number) => {
    setToasts((items) => items.filter((t) => t.id !== id))
  }, [])

  const value = useMemo<UIContextValue>(
    () => ({
      paletteOpen,
      paletteMode,
      openPalette,
      closePalette: () => setPaletteOpen(false),
      setPaletteMode,
      openHelp: () => setHelpOpen(true),
      openCreateSpace: () => setCreateSpaceOpen(true),
      openInvite: () => setInviteOpen(true),
      openMembers: (slug) => setMembersSlug(slug),
      openRun: (id) => setRunId(id),
      toast,
    }),
    [paletteOpen, paletteMode, openPalette, toast],
  )

  return (
    <UIContext.Provider value={value}>
      {children}
      <CommandPalette
        open={paletteOpen}
        mode={paletteMode}
        onOpenChange={setPaletteOpen}
        onModeChange={setPaletteMode}
        onCreateSpace={() => setCreateSpaceOpen(true)}
        onInvite={() => setInviteOpen(true)}
        onHelp={() => setHelpOpen(true)}
        onMembers={(slug) => setMembersSlug(slug)}
        onToast={toast}
      />
      <ShortcutsDialog open={helpOpen} onClose={() => setHelpOpen(false)} />
      <CreateSpaceDialog open={createSpaceOpen} onClose={() => setCreateSpaceOpen(false)} />
      <InviteDialog open={inviteOpen} onClose={() => setInviteOpen(false)} />
      <MembersDialog slug={membersSlug} onClose={() => setMembersSlug(null)} onToast={toast} />
      <AgentRunDialog runId={runId} onClose={() => setRunId(null)} />
      <div className="toast-stack" aria-live="polite">
        {toasts.map((item) => (
          <Toast key={item.id} item={item} dismiss={dismiss} />
        ))}
      </div>
    </UIContext.Provider>
  )
}

function Toast({ item, dismiss }: { item: ToastItem; dismiss: (id: number) => void }) {
  useEffect(() => {
    const timer = setTimeout(() => dismiss(item.id), 4500)
    return () => clearTimeout(timer)
  }, [dismiss, item.id])
  return (
    <div
      className={cn(
        'toast',
        item.tone === 'error' && 'toast-error',
        item.tone === 'success' && 'toast-success',
      )}
      role={item.tone === 'error' ? 'alert' : 'status'}
    >
      <span>{item.message}</span>
      <button type="button" onClick={() => dismiss(item.id)} aria-label="Dismiss notification">
        <X size={12} />
      </button>
    </div>
  )
}

export function useUI(): UIContextValue {
  const ctx = useContext(UIContext)
  if (!ctx) throw new Error('useUI must be used inside UIProvider')
  return ctx
}
