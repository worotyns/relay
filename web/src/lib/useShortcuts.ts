import { useEffect, useRef, useState } from 'react'

export interface ShortcutHandlers {
  onPalette?: () => void
  onHelp?: () => void
  onSpaces?: () => void
  onAll?: () => void
  onVault?: () => void
  onNext?: () => void
  onPrev?: () => void
  onOpen?: () => void
  onReply?: () => void
  onCompose?: () => void
  onFilter?: () => void
  onEscape?: () => void
}

export function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false
  const el = target as HTMLElement
  const tag = el.tagName?.toLowerCase()
  if (tag === 'input' || tag === 'textarea' || tag === 'select') return true
  if (el.isContentEditable) return true
  return Boolean(el.closest('[contenteditable="true"]'))
}

const SEQUENCE_TIMEOUT_MS = 900

export function useShortcuts(handlers: ShortcutHandlers, enabled = true) {
  const handlersRef = useRef(handlers)
  handlersRef.current = handlers
  const [pendingG, setPendingG] = useState(false)

  useEffect(() => {
    if (!enabled) return
    let gTimer: ReturnType<typeof setTimeout> | null = null

    const clearG = () => {
      if (gTimer) clearTimeout(gTimer)
      gTimer = null
      setPendingG(false)
    }

    const onKeyDown = (event: KeyboardEvent) => {
      const h = handlersRef.current
      const mod = event.metaKey || event.ctrlKey
      const target = event.target

      // Always available, even while typing.
      if (mod && !event.altKey && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        clearG()
        h.onPalette?.()
        return
      }
      if (event.key === 'Escape') {
        clearG()
        h.onEscape?.()
        return
      }
      if (isEditableTarget(target)) return
      if (event.metaKey || event.ctrlKey || event.altKey) return

      const key = event.key

      if (gTimer && !event.shiftKey) {
        const lower = key.toLowerCase()
        if (lower === 's' || lower === 'a' || lower === 'v') {
          event.preventDefault()
          clearG()
          if (lower === 's') h.onSpaces?.()
          else if (lower === 'a') h.onAll?.()
          else h.onVault?.()
          return
        }
      }

      if (key === 'g' || key === 'G') {
        event.preventDefault()
        clearG()
        gTimer = setTimeout(() => {
          gTimer = null
          setPendingG(false)
        }, SEQUENCE_TIMEOUT_MS)
        setPendingG(true)
        return
      }

      switch (key) {
        case 'j':
          event.preventDefault()
          clearG()
          h.onNext?.()
          return
        case 'k':
          event.preventDefault()
          clearG()
          h.onPrev?.()
          return
        case 'Enter':
          event.preventDefault()
          clearG()
          h.onOpen?.()
          return
        case 'r':
        case 'R':
          event.preventDefault()
          clearG()
          h.onReply?.()
          return
        case 'n':
        case 'N':
          event.preventDefault()
          clearG()
          h.onCompose?.()
          return
        case '/':
          event.preventDefault()
          clearG()
          h.onFilter?.()
          return
        case '?':
          event.preventDefault()
          clearG()
          h.onHelp?.()
          return
        default:
          return
      }
    }

    window.addEventListener('keydown', onKeyDown)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      if (gTimer) clearTimeout(gTimer)
    }
  }, [enabled])

  return { pendingG }
}
