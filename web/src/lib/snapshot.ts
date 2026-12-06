import { getSnapshot, saveSnapshot, type SnapshotRecord } from './db'
import type { Post } from './types'

export function timelineScope(spaceSlug?: string): string {
  return spaceSlug ? `space:${spaceSlug}` : 'all'
}

export async function storeTimelineSnapshot(spaceSlug: string | undefined, posts: Post[]): Promise<void> {
  if (posts.length === 0) return
  await saveSnapshot(timelineScope(spaceSlug), posts)
}

export async function loadTimelineSnapshot(spaceSlug?: string): Promise<SnapshotRecord | undefined> {
  return getSnapshot(timelineScope(spaceSlug))
}
