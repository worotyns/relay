import type { Collection } from './types'

export interface CollectionToken {
  query: string
  start: number
  end: number
}

/** Detect a `%` collection token immediately before the caret. */
export function detectCollectionToken(text: string, caret: number): CollectionToken | null {
  const before = text.slice(0, caret)
  const match = /(?:^|[\s(])%([a-zA-Z][a-zA-Z0-9-]*)?$/.exec(before)
  if (!match) return null
  const query = match[1] ?? ''
  return {
    query: query.toLowerCase(),
    start: caret - query.length - 1,
    end: caret,
  }
}

/** Filter collections in the current Space by slug or name. */
export function filterCollections(collections: Collection[], query: string): Collection[] {
  const q = query.toLowerCase()
  return collections
    .filter((c) => !q || c.slug.toLowerCase().includes(q) || c.name.toLowerCase().includes(q))
    .slice(0, 6)
}

/** Insert the canonical reference token for a collection. */
export function collectionReference(slug: string): string {
  return `%${slug} `
}
