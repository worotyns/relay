import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { Markdown } from './Markdown'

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
