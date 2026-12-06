import { api, ApiError } from './api'
import { addOutbox, listOutbox, removeOutbox, setOutboxError, type OutboxPost } from './db'
import type { Post } from './types'
import { uuidv7 } from './utils'

export async function queuePost(input: {
  spaceSlug: string
  content: string
  attachmentIds?: string[]
  idempotencyKey?: string
  space?: Post['space']
}): Promise<OutboxPost> {
  const now = Date.now()
  const post: OutboxPost = {
    id: uuidv7(),
    spaceSlug: input.spaceSlug,
    content: input.content,
    attachmentIds: input.attachmentIds ?? [],
    createdAt: now,
    idempotencyKey: input.idempotencyKey,
  }
  await addOutbox(post)
  return post
}

export function outboxToPost(item: OutboxPost, space: Post['space']): Post {
  return {
    id: `outbox:${item.id}`,
    space,
    author: { id: '', username: 'you', display_name: 'you', user_type: 'human', avatar_url: null },
    content: item.content,
    tags: [],
    attachments: [],
    reactions: [],
    comment_count: 0,
    mentions: [],
    artifacts: [],
    created_at: new Date(item.createdAt).toISOString(),
    updated_at: new Date(item.createdAt).toISOString(),
    deleted_at: null,
    _queued: true,
    _outboxId: item.id,
    _error: item.error,
  }
}

export interface FlushResult {
  posted: number
  failed: number
}

let activeFlush: Promise<FlushResult> | null = null

/**
 * Flush queued posts in order, one at a time. Network failures stop the flush
 * and leave the remaining posts queued. Validation failures stay in the outbox
 * with an error and a retry/discard affordance in the UI.
 *
 * Concurrent callers (online event + interval) share a single flush so posts
 * are never sent out of order.
 */
export function flushOutbox(): Promise<FlushResult> {
  if (!activeFlush) {
    activeFlush = doFlush().finally(() => {
      activeFlush = null
    })
  }
  return activeFlush
}

async function doFlush(): Promise<FlushResult> {
  if (typeof navigator !== 'undefined' && navigator.onLine === false) {
    return { posted: 0, failed: 0 }
  }
  const items = await listOutbox()
  let posted = 0
  let failed = 0
  for (const item of items) {
    try {
      await api.post(
        `/spaces/${encodeURIComponent(item.spaceSlug)}/posts`,
        { content: item.content, attachment_ids: item.attachmentIds },
        { idempotencyKey: item.idempotencyKey ?? item.id },
      )
      await removeOutbox(item.id)
      posted++
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 0 || err.status === 429 || err.status >= 500) {
          break
        }
        await setOutboxError(item.id, err.message)
        failed++
      } else {
        break
      }
    }
  }
  return { posted, failed }
}

export async function retryOutboxItem(id: string): Promise<void> {
  await setOutboxError(id, undefined)
}
