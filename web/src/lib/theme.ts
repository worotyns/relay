import { useEffect, useState, useSyncExternalStore } from 'react'

export type ThemeMode = 'system' | 'light' | 'dark'
export type ResolvedTheme = 'light' | 'dark'

const STORAGE_KEY = 'relay.theme'
const listeners = new Set<() => void>()
let currentMode: ThemeMode = 'system'
let systemBound = false

function media(): MediaQueryList | null {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return null
  return window.matchMedia('(prefers-color-scheme: light)')
}

function isMode(value: unknown): value is ThemeMode {
  return value === 'system' || value === 'light' || value === 'dark'
}

/** Persisted preference, defaulting to the OS setting. */
export function storedThemeMode(): ThemeMode {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY)
    if (isMode(value)) return value
  } catch {
    // Storage can be unavailable in private mode.
  }
  return 'system'
}

export function resolveTheme(mode: ThemeMode): ResolvedTheme {
  if (mode !== 'system') return mode
  return media()?.matches ? 'light' : 'dark'
}

function notify() {
  for (const listener of listeners) listener()
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('relay:theme'))
  }
}

export function applyTheme(mode: ThemeMode) {
  currentMode = mode
  const resolved = resolveTheme(mode)
  if (typeof document !== 'undefined') {
    const root = document.documentElement
    root.dataset.theme = resolved
    root.dataset.themeMode = mode
    document
      .querySelector('meta[name="color-scheme"]')
      ?.setAttribute('content', resolved === 'light' ? 'light dark' : 'dark light')
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute('content', resolved === 'light' ? '#F5F5F8' : '#282A36')
  }
  notify()
}

export function initTheme() {
  applyTheme(storedThemeMode())
  if (systemBound) return
  systemBound = true
  const mq = media()
  mq?.addEventListener('change', () => {
    if (currentMode === 'system') applyTheme('system')
  })
}

export function setThemeMode(mode: ThemeMode) {
  try {
    window.localStorage.setItem(STORAGE_KEY, mode)
  } catch {
    // Persisting is best-effort; the in-memory mode still applies.
  }
  applyTheme(mode)
}

export function getThemeMode(): ThemeMode {
  return currentMode
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** Reactive preference (system | light | dark). */
export function useThemeMode(): ThemeMode {
  return useSyncExternalStore(subscribe, getThemeMode, () => 'system')
}

/** Resolved theme, including live OS changes while mode is `system`. */
export function useResolvedTheme(): ResolvedTheme {
  const mode = useThemeMode()
  const [system, setSystem] = useState<ResolvedTheme>(() => resolveTheme('system'))

  useEffect(() => {
    const mq = media()
    if (!mq) return
    const onChange = () => setSystem(mq.matches ? 'light' : 'dark')
    onChange()
    mq.addEventListener('change', onChange)
    return () => mq.removeEventListener('change', onChange)
  }, [])

  return mode === 'system' ? system : mode
}
