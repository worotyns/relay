import { Dialog } from './Dialog'

const SHORTCUTS: Array<[string, string]> = [
  ['⌘K / Ctrl K', 'Command palette'],
  ['⌘P / Ctrl P', 'Command palette (alias)'],
  ['G then S', 'Switch Space'],
  ['G then A', 'All Activity'],
  ['G then V', 'Vault'],
  ['G then E', 'Settings'],
  ['G then F', 'Artifacts'],
  ['G then C', 'Collections'],
  ['G then O', 'Agents'],
  ['G then M', 'Manage members (Space admin)'],
  ['j / k', 'Next / previous post'],
  ['Enter', 'Open selected post'],
  ['R', 'Reply to selected post'],
  ['N', 'Focus composer'],
  ['/', 'Filter current stream'],
  ['Esc', 'Close overlay / go back'],
  ['?', 'This help'],
]

interface ShortcutsDialogProps {
  open: boolean
  onClose: () => void
}

export function ShortcutsDialog({ open, onClose }: ShortcutsDialogProps) {
  return (
    <Dialog open={open} onClose={onClose} title="Keyboard shortcuts" size="narrow">
      <div className="stack-4">
        {SHORTCUTS.map(([keys, description]) => (
          <div key={keys} className="flex items-center justify-between gap-4 border-b border-border/60 py-1.5 last:border-0">
            <span className="text-[12px] text-muted">{description}</span>
            <span className="flex shrink-0 gap-1">
              {keys.split(' ').map((part, index) =>
                part === 'then' ? (
                  <span key={`sep-${index}`} className="text-[10px] text-faint">
                    then
                  </span>
                ) : part.includes('/') ? (
                  part.split(' / ').map((alt) => (
                    <kbd key={alt} className="kbd">
                      {alt}
                    </kbd>
                  ))
                ) : (
                  <kbd key={part} className="kbd">
                    {part}
                  </kbd>
                ),
              )}
            </span>
          </div>
        ))}
      </div>
      <p className="mt-3 text-[10.5px] text-faint">
        Shortcuts are ignored while typing, except ⌘K/⌘P, Esc and ⌘↵ to post. Every action also
        lives in the palette.
      </p>
    </Dialog>
  )
}
