import type { Element, ElementContent, Root, RootContent } from 'hast'

interface MentionOptions {
  usernames?: string[]
}

/**
 * Turn resolved @username tokens into pink spans. Unresolved mentions are left
 * as plain text. Skips code, links and preformatted content.
 */
export function rehypeMentions(options: MentionOptions = {}) {
  const resolved = new Set((options.usernames ?? []).map((u) => u.toLowerCase()))
  return (tree: Root) => {
    if (resolved.size === 0) return
    for (const child of tree.children) walk(child)
  }

  function walk(node: RootContent) {
    if (node.type === 'text') return
    if (node.type !== 'element') return
    if (['code', 'pre', 'a'].includes(node.tagName)) return
    const next: ElementContent[] = []
    for (const child of node.children) {
      if (child.type !== 'text') {
        walk(child)
        next.push(child)
        continue
      }
      const parts = splitMentions(child.value, resolved)
      if (parts.length === 1 && typeof parts[0] === 'string') {
        next.push(child)
        continue
      }
      for (const part of parts) {
        if (typeof part === 'string') {
          next.push({ type: 'text', value: part })
        } else {
          const el: Element = {
            type: 'element',
            tagName: 'span',
            properties: { className: ['mention'] },
            children: [{ type: 'text', value: part.mention }],
          }
          next.push(el)
        }
      }
    }
    node.children = next
  }
}

type Piece = string | { mention: string }

function splitMentions(text: string, resolved: Set<string>): Piece[] {
  const pattern = /@[a-zA-Z0-9_-]+/g
  const out: Piece[] = []
  let last = 0
  let match: RegExpExecArray | null
  while ((match = pattern.exec(text)) !== null) {
    const handle = match[0].slice(1).toLowerCase()
    if (!resolved.has(handle)) continue
    if (match.index > last) out.push(text.slice(last, match.index))
    out.push({ mention: match[0] })
    last = match.index + match[0].length
  }
  if (last === 0) return [text]
  if (last < text.length) out.push(text.slice(last))
  return out
}
