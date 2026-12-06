import { useEffect, useRef, useState } from 'react'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { Archive, Hash, Pin, RefreshCw, Trash2 } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import { listOutbox, removeOutbox, type OutboxPost } from '../lib/db'
import { flushOutbox, outboxToPost, retryOutboxItem } from '../lib/outbox'
import { loadTimelineSnapshot, storeTimelineSnapshot } from '../lib/snapshot'
import type { Page, Post, Space } from '../lib/types'
import { relativeTime } from '../lib/utils'
import { useOnline } from '../lib/useOnline'
import { Composer } from './Composer'
import { InlineThread } from './InlineThread'
import { PostRow } from './PostRow'

interface StreamProps {
  space?: Space
}

export function Stream({ space }: StreamProps) {
  const { spaces, user } = useAuth()
  const { toast } = useUI()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const online = useOnline()
  const [params, setParams] = useSearchParams()
  const tag = space ? (params.get('tag') ?? undefined) : undefined
  const archived = params.get('archived') === '1'
  const scope = space ? 'space' : 'all'
  const slug = space?.slug ?? ''

  const query = useInfiniteQuery({
    queryKey: ['posts', scope, slug, tag ?? '', archived ? 'archived' : 'active'],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) => {
      const search = new URLSearchParams({ limit: '30' })
      if (pageParam) search.set('cursor', pageParam)
      if (tag) search.set('tag', tag)
      if (archived) search.set('archived', '1')
      const path = space
        ? `/spaces/${encodeURIComponent(space.slug)}/posts?${search.toString()}`
        : `/all/posts?${search.toString()}`
      return api.get<Page<Post>>(path, signal)
    },
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 10_000,
  })

  const freshPosts = dedupe(query.data?.pages.flatMap((page) => page.items) ?? [])
  const [snapshot, setSnapshot] = useState<{ items: Post[]; savedAt: number } | null>(null)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [expanded, setExpanded] = useState<Set<string>>(new Set())
  const [filter, setFilter] = useState('')
  const [filterOpen, setFilterOpen] = useState(false)
  const [outbox, setOutbox] = useState<OutboxPost[]>([])
  const filterRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLUListElement>(null)
  const loadMoreRef = useRef<HTMLDivElement>(null)

  const cachedMode = Boolean(!online && freshPosts.length === 0 && snapshot?.items.length)
  const sourcePosts = cachedMode ? snapshot!.items : freshPosts

  const filtered = filter.trim()
    ? sourcePosts.filter((post) => {
        const needle = filter.trim().toLowerCase()
        return (
          post.content.toLowerCase().includes(needle) ||
          post.author.display_name.toLowerCase().includes(needle) ||
          post.author.username.toLowerCase().includes(needle) ||
          post.space.slug.toLowerCase().includes(needle) ||
          post.tags.some((t) => t.name.toLowerCase().includes(needle))
        )
      })
    : sourcePosts

  const pinnedQuery = useQuery({
    queryKey: ['pinned', slug],
    enabled: Boolean(space && !archived),
    queryFn: () => api.get<Page<Post>>(`/spaces/${encodeURIComponent(slug)}/pinned`),
    staleTime: 30_000,
  })

  const allExpanded = filtered.length > 0 && filtered.every((post) => expanded.has(post.id))
  const canPinFor = (post: Post) =>
    Boolean(user?.is_instance_admin || spaces.find((s) => s.slug === post.space.slug)?.role === 'admin')
  const canWriteFor = (post: Post) => {
    const role = spaces.find((s) => s.slug === post.space.slug)?.role
    return Boolean(user?.is_instance_admin || role === 'admin' || role === 'member')
  }

  const toggleExpanded = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const toggleAll = () => {
    setExpanded(allExpanded ? new Set() : new Set(filtered.map((post) => post.id)))
  }

  const postsById = useRef(filtered)
  postsById.current = filtered
  const selectedRef = useRef<string | null>(null)
  selectedRef.current = selectedId

  // Persist the latest timeline page for offline read-only display.
  useEffect(() => {
    if (!query.data || !online || tag) return
    const items = dedupe(query.data.pages.flatMap((p) => p.items))
    void storeTimelineSnapshot(space?.slug, items).catch(() => undefined)
  }, [query.data, online, space?.slug, tag])

  useEffect(() => {
    let alive = true
    setSelectedId(null)
    setExpanded(new Set())
    loadTimelineSnapshot(space?.slug)
      .then((record) => {
        if (!alive || !record) return
        setSnapshot({ items: record.items, savedAt: record.savedAt })
      })
      .catch(() => undefined)
    return () => {
      alive = false
    }
  }, [space?.slug])

  const refreshOutbox = () => {
    void listOutbox(space?.slug)
      .then(setOutbox)
      .catch(() => setOutbox([]))
  }

  useEffect(() => {
    refreshOutbox()
    window.addEventListener('relay:outbox-changed', refreshOutbox)
    const onOnline = () => {
      void flushOutbox().then((result) => {
        if (result.posted > 0) {
          void queryClient.invalidateQueries({ queryKey: ['posts'] })
        }
        refreshOutbox()
      })
    }
    window.addEventListener('online', onOnline)
    return () => {
      window.removeEventListener('relay:outbox-changed', refreshOutbox)
      window.removeEventListener('online', onOnline)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space?.slug])

  // Keyboard-driven stream navigation.
  useEffect(() => {
    const selectAt = (index: number) => {
      const list = postsById.current
      if (list.length === 0) return
      const clamped = Math.max(0, Math.min(index, list.length - 1))
      setSelectedId(list[clamped].id)
    }
    const currentIndex = () => {
      const list = postsById.current
      const id = selectedRef.current
      return id ? list.findIndex((p) => p.id === id) : -1
    }
    const onNext = () => {
      const idx = currentIndex()
      selectAt(idx < 0 ? 0 : idx + 1)
    }
    const onPrev = () => {
      const idx = currentIndex()
      selectAt(idx < 0 ? 0 : idx - 1)
    }
    const openSelected = () => {
      const list = postsById.current
      const post = list.find((p) => p.id === selectedRef.current)
      if (post) navigate(`/s/${post.space.slug}/p/${post.id}`)
    }
    const replySelected = () => {
      const list = postsById.current
      const post = list.find((p) => p.id === selectedRef.current)
      if (post) navigate(`/s/${post.space.slug}/p/${post.id}`, { state: { focusReply: true } })
    }
    const openFilter = () => {
      setFilterOpen(true)
      setTimeout(() => filterRef.current?.focus(), 0)
    }
    const clearFilter = () => {
      if (filter.trim()) setFilter('')
      else setFilterOpen(false)
    }
    window.addEventListener('relay:next', onNext)
    window.addEventListener('relay:prev', onPrev)
    window.addEventListener('relay:open', openSelected)
    window.addEventListener('relay:reply', replySelected)
    window.addEventListener('relay:filter', openFilter)
    window.addEventListener('relay:escape', clearFilter)
    return () => {
      window.removeEventListener('relay:next', onNext)
      window.removeEventListener('relay:prev', onPrev)
      window.removeEventListener('relay:open', openSelected)
      window.removeEventListener('relay:reply', replySelected)
      window.removeEventListener('relay:filter', openFilter)
      window.removeEventListener('relay:escape', clearFilter)
    }
  }, [navigate, filter])

  useEffect(() => {
    if (!selectedId) return
    const el = document.getElementById(`post-${selectedId}`)
    el?.scrollIntoView({ block: 'nearest' })
  }, [selectedId])

  // Cursor-paginated infinite scroll: only the next page is fetched when the
  // sentinel approaches the viewport. Relay never loads the whole timeline.
  useEffect(() => {
    const el = loadMoreRef.current
    if (!el || cachedMode || !query.hasNextPage) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting && query.hasNextPage && !query.isFetchingNextPage) {
          void query.fetchNextPage()
        }
      },
      { rootMargin: '700px 0px' },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [cachedMode, query.hasNextPage, query.isFetchingNextPage, query.fetchNextPage])

  const canPost = Boolean(space && !space.archived_at && (user?.is_instance_admin || space.role === 'admin' || space.role === 'member'))
  const canArchiveFor = (post: Post) => Boolean(user?.is_instance_admin || post.author.id === user?.id || spaces.find((s) => s.slug === post.space.slug)?.role === 'admin')
  const canMoveFor = (post: Post) => Boolean(user?.is_instance_admin || post.author.id === user?.id || spaces.find((s) => s.slug === post.space.slug)?.role === 'admin')
  const loadOlder = async () => {
    if (query.hasNextPage && !query.isFetchingNextPage) await query.fetchNextPage()
  }

  const queuedPosts: Post[] = outbox
    .map((item) => {
      const postSpace: { id: string; slug: string; name: string } | undefined = space
        ? { id: space.id, slug: space.slug, name: space.name }
        : spaces.find((s) => s.slug === item.spaceSlug)
      if (!postSpace) return null
      return outboxToPost(item, postSpace)
    })
    .filter((p): p is Post => Boolean(p))

  const retryQueued = async (id: string) => {
    await retryOutboxItem(id)
    const result = await flushOutbox()
    if (result.posted > 0) toast('Queued post sent.', 'success')
    await queryClient.invalidateQueries({ queryKey: ['posts'] })
    refreshOutbox()
  }

  const discardQueued = async (id: string) => {
    await removeOutbox(id)
    refreshOutbox()
  }

  return (
    <div>
      <h1 className="sr-only">
        {space ? `#${space.slug} stream` : 'All Activity'}
      </h1>

      {!online && (
        <div className="banner banner-yellow" role="status">
          <span>◌ cached</span>
          <span>Offline. Showing the last timeline snapshot{snapshot ? ` · ${relativeTime(new Date(snapshot.savedAt).toISOString())}` : ''}.</span>
        </div>
      )}

      {tag && (
        <div className="banner banner-purple">
          <TagIcon />
          <span>filtered by #{tag}</span>
          <Link to={space ? `/s/${space.slug}` : '/all'} className="ml-auto text-[10px]">
            clear
          </Link>
        </div>
      )}

      {space && !archived && (pinnedQuery.data?.items.length ?? 0) > 0 && (
        <div className="pinned-strip" aria-label="Pinned posts">
          <span className="pinned-strip-label">
            <Pin size={11} /> pinned
          </span>
          {(pinnedQuery.data?.items ?? []).slice(0, 4).map((post) => (
            <button
              key={post.id}
              type="button"
              className="pinned-item"
              onClick={() => navigate(`/s/${post.space.slug}/p/${post.id}`)}
              title={post.content.slice(0, 140)}
            >
              <span className="truncate">{post.content.replace(/\s+/g, ' ').slice(0, 90) || '[attachment]'}</span>
              <span className="text-faint">@{post.author.username}</span>
            </button>
          ))}
        </div>
      )}

      {filtered.length > 0 && (
        <div className="stream-tools">
          <button type="button" className="btn btn-ghost btn-sm" onClick={toggleAll}>
            {allExpanded ? 'collapse all' : 'expand all'}
          </button>
          <span className="text-[10px] text-faint">
            {allExpanded ? 'comments expanded' : 'comments collapsed'}
          </span>
          <span className="flex-1" />
          <button
            type="button"
            className={archived ? 'btn btn-sm btn-primary' : 'btn btn-sm'}
            onClick={() => {
              const next = new URLSearchParams(params)
              if (archived) next.delete('archived')
              else next.set('archived', '1')
              setParams(next, { replace: true })
              setExpanded(new Set())
            }}
            aria-pressed={archived}
            title={archived ? 'Back to active posts' : 'Show archived posts'}
          >
            <Archive size={11} />
            {archived ? 'archive' : 'archived'}
          </button>
          <span className="text-[10px] text-faint">{filtered.length} posts</span>
        </div>
      )}

      {archived && (
        <div className="banner banner-yellow">
          <Archive size={11} />
          <span>Archive — posts hidden from the active stream. Open one to read its thread.</span>
        </div>
      )}

      {space && !canPost && (
        <div className="banner">
          {space.archived_at
            ? 'This Space is archived and read-only.'
            : 'Read-only · ask a Space admin to add you as a member to post.'}
        </div>
      )}

      {space && canPost && !archived && <Composer space={space} />}

      {filterOpen && (
        <div className="filter-bar">
          <span className="text-faint text-[11px]">/</span>
          <input
            ref={filterRef}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filter this stream…"
            aria-label="Filter this stream"
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.stopPropagation()
                setFilter('')
                setFilterOpen(false)
              }
            }}
          />
          <span className="text-[10px] text-faint">{filtered.length} shown</span>
          <button
            type="button"
            className="text-faint hover:text-fg"
            aria-label="Close filter"
            onClick={() => {
              setFilter('')
              setFilterOpen(false)
            }}
          >
            ×
          </button>
        </div>
      )}

      {queuedPosts.length > 0 && (
        <div className="pt-2">
          {queuedPosts.map((post) => (
            <div key={post.id} className="queued-post">
              <div className="flex items-center gap-2">
                <span className="queued-badge">queued</span>
                <span className="text-[10px] text-faint">
                  {post.space.slug} · {relativeTime(post.created_at)}
                </span>
                <span className="flex-1" />
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => void retryQueued(post._outboxId ?? '')}
                >
                  <RefreshCw size={11} />
                  retry
                </button>
                <button
                  type="button"
                  className="btn btn-sm btn-danger"
                  onClick={() => void discardQueued(post._outboxId ?? '')}
                  aria-label="Discard queued post"
                >
                  <Trash2 size={11} />
                </button>
              </div>
              {post.content && <p className="mb-0 mt-1 whitespace-pre-wrap text-[12.5px]">{post.content}</p>}
              {post._error && <div className="mt-1 text-[10px] text-red">{post._error}</div>}
            </div>
          ))}
        </div>
      )}

      {query.isLoading && !cachedMode ? (
        <div className="empty-state">loading stream…</div>
      ) : query.isError && !cachedMode ? (
        <div className="banner banner-red">
          <span>{errorMessage(query.error)}</span>
          <button type="button" className="btn btn-sm ml-auto" onClick={() => void query.refetch()}>
            retry
          </button>
        </div>
      ) : filtered.length === 0 ? (
        <div className="empty-state">
          {cachedMode
            ? 'No cached posts for this Space yet.'
            : filter
              ? 'No posts match this filter.'
              : `No posts in ${space ? '#' + space.slug : 'any Space'} yet.`}
        </div>
      ) : (
        <ul
          ref={listRef}
          className="stream-list"
          role="listbox"
          aria-label={space ? `Posts in ${space.name}` : 'All Activity posts'}
          tabIndex={0}
          aria-activedescendant={selectedId ? `post-${selectedId}` : undefined}
        >
          {filtered.map((post) => (
            <li
              key={post.id}
              id={`post-${post.id}`}
              role="option"
              aria-selected={post.id === selectedId}
              className="outline-none"
            >
              <PostRow
                post={post}
                selected={post.id === selectedId}
                showSpace={!space}
                expanded={expanded.has(post.id)}
                onToggleExpand={() => toggleExpanded(post.id)}
                canPin={canPinFor(post)}
                canArchive={canArchiveFor(post)}
                canAddSecret={canWriteFor(post)}
                canMove={canMoveFor(post)}
                onOpenThread={() => navigate(`/s/${post.space.slug}/p/${post.id}`)}
                onReply={() =>
                  navigate(`/s/${post.space.slug}/p/${post.id}`, { state: { focusReply: true } })
                }
              />
              {expanded.has(post.id) && !post.deleted_at && (
                <InlineThread
                  postId={post.id}
                  spaceSlug={post.space.slug}
                  onCollapse={() => toggleExpanded(post.id)}
                />
              )}
            </li>
          ))}
        </ul>
      )}

      {!cachedMode && query.hasNextPage && (
        <div ref={loadMoreRef} className="load-sentinel">
          <button
            type="button"
            className="load-older"
            onClick={() => void loadOlder()}
            disabled={query.isFetchingNextPage}
          >
            {query.isFetchingNextPage ? 'loading…' : 'load older'}
          </button>
        </div>
      )}

      {cachedMode && (
        <div className="mt-4 text-center text-[10px] text-faint">
          Cached content is read-only. New posts will be queued and sent when you reconnect.
        </div>
      )}
    </div>
  )
}

function TagIcon() {
  return <Hash size={12} aria-hidden="true" />
}

function dedupe(posts: Post[]): Post[] {
  const seen = new Set<string>()
  const out: Post[] = []
  for (const post of posts) {
    if (seen.has(post.id)) continue
    seen.add(post.id)
    out.push(post)
  }
  return out
}
