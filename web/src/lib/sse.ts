import type { InfiniteData, QueryClient } from '@tanstack/react-query'
import { apiUrl } from './api'
import type { Comment, Page, Post, SseEnvelope } from './types'

type PostPage = InfiniteData<Page<Post>, unknown>
const MAX_SEEN = 500
const MIN_BACKOFF = 1000
const MAX_BACKOFF = 30_000

interface StreamState {
  stopped: boolean
  attempt: number
  lastEventId: string | null
  controller: AbortController | null
  retryTimer: ReturnType<typeof setTimeout> | null
  seen: Set<number>
}

export function startEventStream(queryClient: QueryClient): () => void {
  const state: StreamState = {
    stopped: false,
    attempt: 0,
    lastEventId: null,
    controller: null,
    retryTimer: null,
    seen: new Set(),
  }

  const abort = () => {
    state.controller?.abort()
    state.controller = null
  }

  const scheduleReconnect = () => {
    if (state.stopped) return
    const delay = Math.min(MAX_BACKOFF, MIN_BACKOFF * 2 ** state.attempt) + Math.random() * 400
    state.attempt += 1
    state.retryTimer = setTimeout(() => {
      state.retryTimer = null
      void connect()
    }, delay)
  }

  const connect = async () => {
    if (state.stopped) return
    if (typeof document !== 'undefined' && document.hidden) return
    abort()
    const controller = new AbortController()
    state.controller = controller
    let opened = false
    try {
      const headers: Record<string, string> = { Accept: 'text/event-stream' }
      if (state.lastEventId) headers['Last-Event-ID'] = state.lastEventId
      const response = await fetch(apiUrl('/events/stream'), {
        headers,
        credentials: 'include',
        signal: controller.signal,
        cache: 'no-store',
      })
      if (response.status === 401) {
        window.dispatchEvent(new CustomEvent('relay:unauthorized'))
      }
      if (!response.ok || !response.body) {
        throw new Error(`SSE failed: ${response.status}`)
      }
      opened = true
      state.attempt = 0
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      queryClient.invalidateQueries({ queryKey: ['thread'] })
      await readStream(response.body, (block) => {
        const parsed = parseBlock(block)
        if (!parsed) return
        if (parsed.id) state.lastEventId = parsed.id
        if (!parsed.data) return
        let envelope: SseEnvelope
        try {
          envelope = JSON.parse(parsed.data) as SseEnvelope
        } catch {
          return
        }
        if (typeof envelope.event_id === 'number') {
          if (state.seen.has(envelope.event_id)) return
          state.seen.add(envelope.event_id)
          if (state.seen.size > MAX_SEEN) {
            const first = state.seen.values().next().value
            if (typeof first === 'number') state.seen.delete(first)
          }
        }
        applyEvent(queryClient, envelope)
      })
      if (!state.stopped) scheduleReconnect()
    } catch (err) {
      if ((err as Error)?.name === 'AbortError') return
      if (!opened) state.attempt = Math.min(state.attempt + 1, 6)
      scheduleReconnect()
    }
  }

  const onVisibility = () => {
    if (state.stopped) return
    if (document.hidden) {
      abort()
      if (state.retryTimer) clearTimeout(state.retryTimer)
      state.retryTimer = null
    } else {
      state.attempt = 0
      void connect()
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      queryClient.invalidateQueries({ queryKey: ['thread'] })
    }
  }

  document.addEventListener('visibilitychange', onVisibility)
  void connect()

  return () => {
    state.stopped = true
    document.removeEventListener('visibilitychange', onVisibility)
    if (state.retryTimer) clearTimeout(state.retryTimer)
    abort()
  }
}

async function readStream(body: ReadableStream<Uint8Array>, onBlock: (block: string) => void) {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    let idx = buffer.search(/\r?\n\r?\n/)
    while (idx !== -1) {
      const block = buffer.slice(0, idx)
      const matchLength = buffer.slice(idx).match(/^\r?\n\r?\n/)?.[0].length ?? 2
      buffer = buffer.slice(idx + matchLength)
      if (block.trim()) onBlock(block)
      idx = buffer.search(/\r?\n\r?\n/)
    }
  }
  if (buffer.trim()) onBlock(buffer)
}

function parseBlock(block: string): { id?: string; event?: string; data?: string } | null {
  let id: string | undefined
  let event: string | undefined
  const dataLines: string[] = []
  for (const rawLine of block.split(/\r?\n/)) {
    if (!rawLine || rawLine.startsWith(':')) continue
    const colon = rawLine.indexOf(':')
    const field = colon === -1 ? rawLine : rawLine.slice(0, colon)
    let value = colon === -1 ? '' : rawLine.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'id') id = value
    else if (field === 'event') event = value
    else if (field === 'data') dataLines.push(value)
  }
  if (!id && !event && dataLines.length === 0) return null
  return { id, event, data: dataLines.join('\n') }
}

function applyEvent(queryClient: QueryClient, envelope: SseEnvelope) {
  const payload = envelope.payload as Record<string, unknown>
  switch (envelope.type) {
    case 'post.created': {
      const post = envelope.payload as Post
      upsertPost(queryClient, post, 'create')
      break
    }
    case 'post.updated': {
      upsertPost(queryClient, envelope.payload as Post, 'update')
      break
    }
    case 'post.deleted': {
      const postId = String(payload.post_id ?? '')
      if (postId) markPostDeleted(queryClient, postId)
      break
    }
    case 'post.moved': {
      const postId = String(payload.post_id ?? '')
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      queryClient.invalidateQueries({ queryKey: ['pinned'] })
      if (postId) queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      break
    }
    case 'comment.created': {
      const postId = String(payload.post_id ?? '')
      if (postId) {
        queryClient.invalidateQueries({ queryKey: ['posts'] })
        queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      }
      break
    }
    case 'comment.updated': {
      const comment = envelope.payload as Comment
      if (comment?.post_id) queryClient.invalidateQueries({ queryKey: ['thread', comment.post_id] })
      break
    }
    case 'comment.deleted': {
      const postId = String(payload.post_id ?? '')
      if (postId) {
        queryClient.invalidateQueries({ queryKey: ['posts'] })
        queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      }
      break
    }
    case 'reaction.updated': {
      const postId = payload.post_id ? String(payload.post_id) : null
      const commentId = payload.comment_id ? String(payload.comment_id) : null
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      if (postId) queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      else if (commentId) queryClient.invalidateQueries({ queryKey: ['thread'] })
      break
    }
    case 'agent.started':
    case 'agent.completed':
    case 'agent.failed': {
      const runId = payload.run_id ? String(payload.run_id) : null
      if (runId) queryClient.invalidateQueries({ queryKey: ['agent-run', runId] })
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      break
    }
    case 'vault.updated': {
      queryClient.invalidateQueries({ queryKey: ['vault-notes'] })
      queryClient.invalidateQueries({ queryKey: ['vault-audit'] })
      break
    }
    case 'mail.updated': {
      queryClient.invalidateQueries({ queryKey: ['posts'] })
      queryClient.invalidateQueries({ queryKey: ['thread'] })
      break
    }
    case 'space.updated': {
      queryClient.invalidateQueries({ queryKey: ['me'] })
      break
    }
    default:
      break
  }
}

function upsertPost(queryClient: QueryClient, post: Post, mode: 'create' | 'update') {
  const entries = queryClient.getQueriesData<PostPage>({ queryKey: ['posts'] })
  for (const [key, data] of entries) {
    if (!data) continue
    const [, scope, slug, tag] = key as [string, string, string, string | undefined]
    if (scope === 'space' && slug !== post.space.slug) continue
    if (tag && !post.tags.some((t) => t.slug === tag)) continue
    let found = false
    const pages = data.pages.map((page) => {
      const idx = page.items.findIndex((p) => p.id === post.id)
      if (idx === -1) return page
      found = true
      const items = page.items.slice()
      items[idx] = post
      return { ...page, items }
    })
    if (!found && mode === 'create' && pages.length > 0) {
      pages[0] = { ...pages[0], items: [post, ...pages[0].items] }
    }
    queryClient.setQueryData<PostPage>(key, { ...data, pages })
  }

  const thread = queryClient.getQueryData<{ post: Post; comments: Comment[] }>(['thread', post.id])
  if (thread) {
    queryClient.setQueryData(['thread', post.id], { ...thread, post })
  }
}

function markPostDeleted(queryClient: QueryClient, postId: string) {
  const entries = queryClient.getQueriesData<PostPage>({ queryKey: ['posts'] })
  for (const [key, data] of entries) {
    if (!data) continue
    let changed = false
    const pages = data.pages.map((page) => {
      const idx = page.items.findIndex((p) => p.id === postId)
      if (idx === -1) return page
      changed = true
      const items = page.items.slice()
      items[idx] = {
        ...items[idx],
        content: '',
        deleted_at: new Date().toISOString(),
        attachments: [],
        reactions: [],
      }
      return { ...page, items }
    })
    if (changed) queryClient.setQueryData<PostPage>(key, { ...data, pages })
  }
  queryClient.invalidateQueries({ queryKey: ['thread', postId] })
}
