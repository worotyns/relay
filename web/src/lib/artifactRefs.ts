import type { Element, ElementContent, Root, RootContent } from 'hast'
import type { ArtifactRef } from './types'

export interface ArtifactRefOptions {
  artifacts?: ArtifactRef[]
  spaceSlug?: string
}

interface ResolvedChip {
  title: string
  slug: string
  spaceSlug: string
  id: string
}

const REF_PATTERN =
  /(^|[\s(])\$([a-zA-Z][a-zA-Z0-9_-]*)(?:\/([a-zA-Z][a-zA-Z0-9_-]*))?(?:\.md)?\b/g

/**
 * Replace explicit `$slug.md` / `$space/slug.md` tokens with compact artifact
 * chips. Only artifacts present in the hydrated metadata are replaced; unknown
 * references stay literal. Code, links and preformatted blocks are skipped.
 */
export function rehypeArtifactRefs(options: ArtifactRefOptions = {}) {
  const byKey = new Map<string, ResolvedChip>()
  for (const artifact of options.artifacts ?? []) {
    byKey.set(key(artifact.space_slug, artifact.slug), {
      title: artifact.title,
      slug: artifact.slug,
      spaceSlug: artifact.space_slug,
      id: artifact.id,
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
      // A text node may not be a valid RootContent when it contains elements;
      // wrap the mixed content in a span-like fragment using the parent flow.
      const wrapper: Element = {
        type: 'element',
        tagName: 'span',
        properties: { className: ['artifact-refs'] },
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
          href: `/s/${chip.spaceSlug}/artifacts/${chip.slug}`,
          className: ['artifact-ref'],
          'data-artifact-id': chip.id,
          title: `Artifact: ${chip.title}`,
        },
        children: [{ type: 'text', value: `▤ ${chip.title}` }],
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
