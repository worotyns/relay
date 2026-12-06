import { beforeEach, describe, expect, it, vi } from 'vitest'
import { applyTheme, resolveTheme, setThemeMode, storedThemeMode } from './theme'

function mockSystem(light: boolean) {
  vi.stubGlobal(
    'matchMedia',
    vi.fn().mockImplementation((query: string) => ({
      matches: query.includes('light') ? light : !light,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  )
}

beforeEach(() => {
  localStorage.clear()
  document.documentElement.removeAttribute('data-theme')
  document.documentElement.removeAttribute('data-theme-mode')
  mockSystem(false)
})

describe('theme preference', () => {
  it('defaults to system', () => {
    expect(storedThemeMode()).toBe('system')
  })

  it('resolves system against prefers-color-scheme', () => {
    mockSystem(false)
    expect(resolveTheme('system')).toBe('dark')
    mockSystem(true)
    expect(resolveTheme('system')).toBe('light')
    expect(resolveTheme('dark')).toBe('dark')
  })

  it('applies and persists an explicit mode', () => {
    setThemeMode('light')
    expect(localStorage.getItem('relay.theme')).toBe('light')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(document.documentElement.dataset.themeMode).toBe('light')

    setThemeMode('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')
  })

  it('applies the system mode without persisting a concrete theme', () => {
    mockSystem(true)
    setThemeMode('system')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(document.documentElement.dataset.themeMode).toBe('system')
  })

  it('ignores invalid stored values', () => {
    localStorage.setItem('relay.theme', 'neon')
    expect(storedThemeMode()).toBe('system')
  })

  it('applyTheme updates the html dataset', () => {
    applyTheme('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')
  })
})
