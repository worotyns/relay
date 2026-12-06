import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { Markdown } from './Markdown'
import type { ArtifactRef } from '../lib/types'

describe('Markdown rendering', () => {
  it('highlights resolved mentions only and never renders raw HTML', () => {
    const { container } = render(
      <Markdown usernames={['admin']}>
        {'Hi @admin and @nobody <script>window.pwned = true</script>'}
      </Markdown>,
    )
    expect(screen.getByText('@admin')).toHaveClass('mention')
    expect(screen.getByText(/@nobody/)).not.toHaveClass('mention')
    expect(container.querySelector('script')).toBeNull()
  })

  it('renders links with safe rel attributes', () => {
    render(<Markdown>{'[site](https://example.com)'}</Markdown>)
    const link = screen.getByRole('link', { name: 'site' })
    expect(link).toHaveAttribute('rel', 'noreferrer noopener')
    expect(link).toHaveAttribute('target', '_blank')
  })
})

describe('artifact references', () => {
  const refs: ArtifactRef[] = [
    {
      id: 'a1',
      slug: 'content-creator',
      title: 'Content Creator',
      space_slug: 'general',
    },
  ]

  it('renders explicit resolved references as chips and leaves unknown refs literal', () => {
    render(
      <MemoryRouter>
        <Markdown artifacts={refs} spaceSlug="general">
          {'Read $content-creator.md but $missing.md stays literal.'}
        </Markdown>
      </MemoryRouter>,
    )
    const link = screen.getByRole('link', { name: /Content Creator/ })
    expect(link).toHaveAttribute('href', '/s/general/artifacts/content-creator')
    expect(link).toHaveClass('artifact-ref')
    expect(screen.getByText(/\$missing\.md/)).toBeTruthy()
  })

  it('does not rewrite refs inside code blocks', () => {
    const { container } = render(
      <MemoryRouter>
        <Markdown artifacts={refs} spaceSlug="general">{'```\n$content-creator.md\n```'}</Markdown>
      </MemoryRouter>,
    )
    expect(container.querySelector('.artifact-ref')).toBeNull()
  })

  it('renders resolved collection references as chips', () => {
    const collections = [
      { id: 'c1', slug: 'contacts', name: 'Contacts', space_slug: 'general', item_count: 12 },
    ]
    render(
      <MemoryRouter>
        <Markdown collections={collections} spaceSlug="general">
          {'Summarise %contacts but leave %missing literal.'}
        </Markdown>
      </MemoryRouter>,
    )
    const link = screen.getByRole('link', { name: /Contacts/ })
    expect(link).toHaveAttribute('href', '/s/general/collections/contacts')
    expect(link).toHaveClass('collection-ref')
    expect(screen.getByText(/%missing/)).toBeTruthy()
  })
})

describe('Markdown structure', () => {
  it('renders heading levels and blockquotes as semantic elements', () => {
    const { container } = render(
      <Markdown>{'# One\n\n## Two\n\n### Three\n\n> quoted'}</Markdown>,
    )
    expect(container.querySelector('h1')?.textContent).toBe('One')
    expect(container.querySelector('h2')?.textContent).toBe('Two')
    expect(container.querySelector('h3')?.textContent).toBe('Three')
    expect(container.querySelector('blockquote')?.textContent).toContain('quoted')
  })
})

describe('Markdown extras', () => {
  it('renders task checkboxes and calls the toggle callback with their index', async () => {
    const calls: number[] = []
    const { container } = render(
      <Markdown onToggleTask={(index) => calls.push(index)}>{'- [ ] one\n- [ ] two'}</Markdown>,
    )
    const boxes = container.querySelectorAll<HTMLInputElement>('input.task-checkbox')
    expect(boxes).toHaveLength(2)
    boxes[1].click()
    expect(calls).toEqual([1])
  })

  it('renders fenced code with a language label and copy control', () => {
    const { container } = render(<Markdown>{'```ts\nconst x = 1\n```'}</Markdown>)
    expect(container.querySelector('.code-block')).not.toBeNull()
    expect(container.querySelector('.code-head')).toHaveTextContent('ts')
    expect(container.querySelector('pre code')).toHaveTextContent('const x = 1')
  })
})
