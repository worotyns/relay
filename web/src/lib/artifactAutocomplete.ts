import type { Artifact } from './types'

export interface ArtifactToken {
  query: string
  start: number
  end: number
}

/** Detect a `$` artifact token immediately before the caret. */
export function detectArtifactToken(text: string, caret: number): ArtifactToken | null {
  const before = text.slice(0, caret)
  const match = /(?:^|[\s(])\$([a-zA-Z][a-zA-Z0-9_/.-]*)?$/.exec(before)
  if (!match) return null
  const query = match[1] ?? ''
  return {
    query: query.toLowerCase(),
    start: caret - query.length - 1,
    end: caret,
  }
}

/** Filter artifacts in the current Space by slug or title. */
export function filterArtifacts(artifacts: Artifact[], query: string): Artifact[] {
  const q = query.replace(/\.md$/, '').split('/').pop() ?? ''
  return artifacts
    .filter((a) => !q || a.slug.toLowerCase().includes(q) || a.title.toLowerCase().includes(q))
    .slice(0, 6)
}

/** Insert the canonical reference token for an artifact. */
export function artifactReference(slug: string): string {
  return `$${slug}.md `
}
