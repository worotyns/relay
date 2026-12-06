import { describe, expect, it } from 'vitest'
import { artifactReference, detectArtifactToken, filterArtifacts } from './artifactAutocomplete'
import type { Artifact } from './types'

const artifacts: Artifact[] = [
  {
    id: 'a1',
    space: { id: 's1', slug: 'general', name: 'General' },
    slug: 'content-creator',
    title: 'Content Creator',
    description: '',
    current_revision: 1,
    attachments: [],
    created_by: {
      id: 'u1',
      username: 'alice',
      display_name: 'Alice',
      user_type: 'human',
      avatar_url: null,
    },
    created_at: '2026-12-06T00:00:00.000Z',
    updated_at: '2026-12-06T00:00:00.000Z',
  },
]

describe('artifact autocomplete', () => {
  it('detects a $ token at the caret', () => {
    expect(detectArtifactToken('read $con', 9)).toEqual({ query: 'con', start: 5, end: 9 })
    expect(detectArtifactToken('price $5', 8)).toBeNull()
  })

  it('filters by slug and title and inserts a canonical reference', () => {
    expect(filterArtifacts(artifacts, 'content')).toHaveLength(1)
    expect(filterArtifacts(artifacts, 'creator')).toHaveLength(1)
    expect(filterArtifacts(artifacts, 'nope')).toHaveLength(0)
    expect(artifactReference('content-creator')).toBe('$content-creator.md ')
  })
})
