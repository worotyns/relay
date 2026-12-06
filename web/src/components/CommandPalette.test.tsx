import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { CommandPalette, type PaletteMode } from './CommandPalette'

vi.mock('../app/AuthContext', () => ({
  useAuth: () => ({
    spaces: [
      { id: '1', slug: 'general', name: 'General', description: '', member_count: 3, role: 'member', created_at: '', archived_at: null },
      { id: '2', slug: 'engineering', name: 'Engineering', description: '', member_count: 5, role: 'admin', created_at: '', archived_at: null },
    ],
    user: { id: 'u1', username: 'mira', display_name: 'Mira', user_type: 'human', is_instance_admin: false, created_at: '' },
    logout: vi.fn(),
  }),
}))

function renderPalette(open: boolean, mode: PaletteMode = 'root') {
  const props = {
    open,
    mode,
    onOpenChange: vi.fn(),
    onModeChange: vi.fn(),
    onCreateSpace: vi.fn(),
    onInvite: vi.fn(),
    onHelp: vi.fn(),
    onMembers: vi.fn(),
    onToast: vi.fn(),
  }
  const utils = render(
    <MemoryRouter initialEntries={['/s/general']}>
      <CommandPalette {...props} />
    </MemoryRouter>,
  )
  return { ...utils, props }
}

describe('command palette', () => {
  it('opens as a dialog and lists actions', async () => {
    const { rerender, props } = renderPalette(false)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    rerender(
      <MemoryRouter initialEntries={['/s/general']}>
        <CommandPalette {...props} open />
      </MemoryRouter>,
    )
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(screen.getByText('All Activity')).toBeInTheDocument()
    expect(screen.getByText('Settings')).toBeInTheDocument()
    expect(screen.getByText('Theme: System')).toBeInTheDocument()
  })

  it('filters commands as you type', async () => {
    const user = userEvent.setup()
    renderPalette(true)
    const input = screen.getByRole('combobox')
    await user.type(input, 'settings')
    expect(screen.getByText('Settings')).toBeVisible()
    expect(screen.queryByText('All Activity')).not.toBeInTheDocument()
  })

  it('filters Spaces in spaces mode', async () => {
    const user = userEvent.setup()
    renderPalette(true, 'spaces')
    expect(screen.getByText('Engineering')).toBeInTheDocument()
    const input = screen.getByPlaceholderText('Filter Spaces…')
    await user.type(input, 'engineering')
    expect(screen.getByText('Engineering')).toBeVisible()
    expect(screen.queryByText('General')).not.toBeInTheDocument()
  })
})
