import type { Element, ElementContent, Root, RootContent } from 'hast'
import type { CollectionRef } from './types'

export interface CollectionRefOptions {
  collections?: CollectionRef[]
  spaceSlug?: string
}

interface ResolvedChip {
  name: string
  slug: string
  spaceSlug: string
  id: string
  itemCount: number
}

const REF_PATTERN = /(^|[\s(])%([a-z][a-z0-9-]*)(?:\/([a-z][a-z0-9-]*))?\b/gi

/**
 * Replace explicit `%slug` / `%space/slug` tokens with compact collection
 * chips. Only collections present in the hydrated metadata are replaced;
 * unknown references stay literal. Code, links and preformatted blocks are
 * skipped.
 */
export function rehypeCollectionRefs(options: CollectionRefOptions = {}) {
  const byKey = new Map<string, ResolvedChip>()
  for (const collection of options.collections ?? []) {
    byKey.set(key(collection.space_slug, collection.slug), {
      name: collection.name,
      slug: collection.slug,
      spaceSlug: collection.space_slug,
      id: collection.id,
      itemCount: collection.item_count,
    })
  }
  if (byKey.size === 0) return () => undefined

  return (tree: Root) => {
    tree.children = tree.children.map(walk)
  }

  function walk(node: RootContent): RootContent {
    if (node.type === 'text') {
      const replaced = replaceText(node.value)
      if (replaced.length === 1 && replaced[0].type === 'text') return replaced[0]
      const wrapper: Element = {
        type: 'element',
        tagName: 'span',
        properties: { className: ['collection-refs'] },
        children: replaced,
      }
      return wrapper
    }
    if (node.type !== 'element') return node
    if (['code', 'pre', 'a'].includes(node.tagName)) return node
    const next: ElementContent[] = []
    for (const child of node.children) {
      if (child.type !== 'text') {
        next.push(walk(child) as ElementContent)
        continue
      }
      next.push(...replaceText(child.value))
    }
    node.children = next
    return node
  }

  function replaceText(text: string): ElementContent[] {
    const out: ElementContent[] = []
    let last = 0
    let match: RegExpExecArray | null
    REF_PATTERN.lastIndex = 0
    while ((match = REF_PATTERN.exec(text)) !== null) {
      const [full, prefix, first, second] = match
      const slug = (second || first).toLowerCase()
      const spaceSlug = second ? first.toLowerCase() : (options.spaceSlug ?? '').toLowerCase()
      const chip = byKey.get(key(spaceSlug, slug))
      if (!chip) continue
      const start = match.index + prefix.length
      if (start > last) out.push({ type: 'text', value: text.slice(last, start) })
      const el: Element = {
        type: 'element',
        tagName: 'a',
        properties: {
          href: `/s/${chip.spaceSlug}/collections/${chip.slug}`,
          className: ['collection-ref'],
          'data-collection-id': chip.id,
          title: `Collection: ${chip.name} (${chip.itemCount} items)`,
        },
        children: [{ type: 'text', value: `▦ ${chip.name}` }],
      }
      out.push(el)
      last = match.index + full.length
    }
    if (last === 0) return [{ type: 'text', value: text }]
    if (last < text.length) out.push({ type: 'text', value: text.slice(last) })
    return out
  }
}

function key(spaceSlug: string, slug: string): string {
  return `${spaceSlug}/${slug}`
}
