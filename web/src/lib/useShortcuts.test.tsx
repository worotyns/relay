import { describe, expect, it, vi } from 'vitest'
import { fireEvent, renderHook } from '@testing-library/react'
import { useShortcuts } from './useShortcuts'

function setup() {
  const handlers = {
    onPalette: vi.fn(),
    onHelp: vi.fn(),
    onSpaces: vi.fn(),
    onAll: vi.fn(),
    onVault: vi.fn(),
    onSettings: vi.fn(),
    onArtifacts: vi.fn(),
    onCollections: vi.fn(),
    onAgents: vi.fn(),
    onMembers: vi.fn(),
    onNext: vi.fn(),
    onPrev: vi.fn(),
    onOpen: vi.fn(),
    onReply: vi.fn(),
    onCompose: vi.fn(),
    onFilter: vi.fn(),
    onEscape: vi.fn(),
  }
  const view = renderHook(() => useShortcuts(handlers))
  return { handlers, ...view }
}

describe('keyboard shortcut state machine', () => {
  it('handles j/k/enter/r/n//? outside inputs', () => {
    const { handlers } = setup()
    fireEvent.keyDown(window, { key: 'j' })
    fireEvent.keyDown(window, { key: 'k' })
    fireEvent.keyDown(window, { key: 'Enter' })
    fireEvent.keyDown(window, { key: 'r' })
    fireEvent.keyDown(window, { key: 'n' })
    fireEvent.keyDown(window, { key: '/' })
    fireEvent.keyDown(window, { key: '?' })
    expect(handlers.onNext).toHaveBeenCalledTimes(1)
    expect(handlers.onPrev).toHaveBeenCalledTimes(1)
    expect(handlers.onOpen).toHaveBeenCalledTimes(1)
    expect(handlers.onReply).toHaveBeenCalledTimes(1)
    expect(handlers.onCompose).toHaveBeenCalledTimes(1)
    expect(handlers.onFilter).toHaveBeenCalledTimes(1)
    expect(handlers.onHelp).toHaveBeenCalledTimes(1)
  })

  it('ignores single-key shortcuts while focus is in inputs, textareas and contenteditable', () => {
    const { handlers } = setup()
    const input = document.createElement('input')
    const textarea = document.createElement('textarea')
    const editable = document.createElement('div')
    editable.setAttribute('contenteditable', 'true')
    const select = document.createElement('select')
    document.body.append(input, textarea, editable, select)

    fireEvent.keyDown(input, { key: 'j' })
    fireEvent.keyDown(textarea, { key: 'r' })
    fireEvent.keyDown(editable, { key: 'n' })
    fireEvent.keyDown(select, { key: 'k' })
    fireEvent.keyDown(input, { key: 'Enter' })

    expect(handlers.onNext).not.toHaveBeenCalled()
    expect(handlers.onReply).not.toHaveBeenCalled()
    expect(handlers.onCompose).not.toHaveBeenCalled()
    expect(handlers.onPrev).not.toHaveBeenCalled()
    expect(handlers.onOpen).not.toHaveBeenCalled()

    input.remove()
    textarea.remove()
    editable.remove()
    select.remove()
  })

  it('always allows Cmd/Ctrl+K, Cmd/Ctrl+P and Escape, even in inputs', () => {
    const { handlers } = setup()
    const input = document.createElement('input')
    document.body.append(input)

    fireEvent.keyDown(input, { key: 'k', metaKey: true })
    fireEvent.keyDown(input, { key: 'K', ctrlKey: true })
    fireEvent.keyDown(input, { key: 'p', metaKey: true })
    fireEvent.keyDown(input, { key: 'Escape' })

    expect(handlers.onPalette).toHaveBeenCalledTimes(3)
    expect(handlers.onEscape).toHaveBeenCalledTimes(1)
    input.remove()
  })

  it('resolves g sequences within the timeout window', () => {
    const { handlers } = setup()
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 's' })
    expect(handlers.onSpaces).toHaveBeenCalledTimes(1)

    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'a' })
    expect(handlers.onAll).toHaveBeenCalledTimes(1)

    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'v' })
    expect(handlers.onVault).toHaveBeenCalledTimes(1)
  })

  it('does not throw a g sequence when a modifier is held', () => {
    const { handlers } = setup()
    fireEvent.keyDown(window, { key: 'g', metaKey: true })
    fireEvent.keyDown(window, { key: 'a' })
    expect(handlers.onAll).not.toHaveBeenCalled()
  })
})

describe('navigation shortcuts', () => {
  it('accepts uppercase j/k', () => {
    const { handlers } = setup()
    fireEvent.keyDown(window, { key: 'J' })
    fireEvent.keyDown(window, { key: 'K' })
    expect(handlers.onNext).toHaveBeenCalledTimes(1)
    expect(handlers.onPrev).toHaveBeenCalledTimes(1)
  })

  it('opens settings, artifacts and collections with g sequences', () => {
    const { handlers } = setup()
    fireEvent.keyDown(window, { key: 'G' })
    fireEvent.keyDown(window, { key: 'E' })
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'f' })
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'c' })
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'o' })
    fireEvent.keyDown(window, { key: 'g' })
    fireEvent.keyDown(window, { key: 'm' })
    expect(handlers.onSettings).toHaveBeenCalledTimes(1)
    expect(handlers.onArtifacts).toHaveBeenCalledTimes(1)
    expect(handlers.onCollections).toHaveBeenCalledTimes(1)
    expect(handlers.onAgents).toHaveBeenCalledTimes(1)
    expect(handlers.onMembers).toHaveBeenCalledTimes(1)
  })
})
