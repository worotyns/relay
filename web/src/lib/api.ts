import type {
  ApiErrorBody,
  Collection,
  CollectionItem,
  CollectionItemsPage,
  CollectionQueryRequest,
  CollectionQueryResult,
  JsonSchema,
} from './types'

const BASE = '/api/v1'

export class ApiError extends Error {
  readonly code: string
  readonly status: number
  readonly requestId?: string
  readonly fields?: Array<{ field: string; message: string }>
  readonly retryAfter?: number

  constructor(
    status: number,
    code: string,
    message: string,
    opts: { requestId?: string; fields?: ApiErrorBody['error']['fields']; retryAfter?: number } = {},
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = opts.requestId
    this.fields = opts.fields
    this.retryAfter = opts.retryAfter
  }
}

export function getCookie(name: string): string | null {
  if (typeof document === 'undefined') return null
  const prefix = `${name}=`
  for (const part of document.cookie.split(';')) {
    const trimmed = part.trim()
    if (trimmed.startsWith(prefix)) {
      return decodeURIComponent(trimmed.slice(prefix.length))
    }
  }
  return null
}

export function getCsrfToken(): string | null {
  return getCookie('relay_csrf')
}

export function apiUrl(path: string): string {
  return path.startsWith('http') || path.startsWith('/api/') ? path : `${BASE}${path}`
}

type Method = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'

export interface RequestOptions {
  method?: Method
  body?: unknown
  formData?: FormData
  idempotencyKey?: string
  signal?: AbortSignal
  headers?: Record<string, string>
}

const MUTATING = new Set<Method>(['POST', 'PATCH', 'PUT', 'DELETE'])

export function buildHeaders(options: RequestOptions): Headers {
  const method = options.method ?? 'GET'
  const headers = new Headers(options.headers)
  if (MUTATING.has(method)) {
    const csrf = getCsrfToken()
    if (csrf) headers.set('X-CSRF-Token', csrf)
  }
  if (options.body !== undefined && !options.formData) {
    headers.set('Content-Type', 'application/json')
  }
  if (options.idempotencyKey) {
    headers.set('Idempotency-Key', options.idempotencyKey)
  }
  return headers
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET'
  let response: Response
  try {
    response = await fetch(apiUrl(path), {
      method,
      credentials: 'include',
      headers: buildHeaders(options),
      body: options.formData ?? (options.body !== undefined ? JSON.stringify(options.body) : undefined),
      signal: options.signal,
    })
  } catch (err) {
    if ((err as Error)?.name === 'AbortError') throw err
    throw new ApiError(0, 'network', 'Network unavailable. Check your connection.')
  }

  if (response.status === 204) {
    return undefined as T
  }

  const contentType = response.headers.get('content-type') ?? ''
  let payload: unknown = null
  if (contentType.includes('application/json')) {
    payload = await response.json().catch(() => null)
  } else {
    payload = await response.text().catch(() => '')
  }

  if (!response.ok) {
    const body = payload as ApiErrorBody | null
    const err = body && typeof body === 'object' && 'error' in body ? body.error : null
    const retryAfter = Number(response.headers.get('retry-after') ?? '') || undefined
    if (response.status === 401) {
      warnUnauthorized(path)
    }
    throw new ApiError(response.status, err?.code ?? 'internal', err?.message ?? (response.statusText || 'Request failed'), {
      requestId: err?.request_id,
      fields: err?.fields,
      retryAfter,
    })
  }

  return payload as T
}

function warnUnauthorized(path: string) {
  if (typeof window === 'undefined') return
  if (path.startsWith('/auth/')) return
  window.dispatchEvent(new CustomEvent('relay:unauthorized'))
}

export const api = {
  get<T>(path: string, signal?: AbortSignal) {
    return request<T>(path, { method: 'GET', signal })
  },
  post<T>(path: string, body?: unknown, opts: Omit<RequestOptions, 'method' | 'body'> = {}) {
    return request<T>(path, { ...opts, method: 'POST', body })
  },
  patch<T>(path: string, body?: unknown) {
    return request<T>(path, { method: 'PATCH', body })
  },
  put<T>(path: string, body?: unknown) {
    return request<T>(path, { method: 'PUT', body })
  },
  del<T = void>(path: string, body?: unknown) {
    return request<T>(path, { method: 'DELETE', body })
  },
  upload<T>(path: string, formData: FormData) {
    return request<T>(path, { method: 'POST', formData })
  },
  async raw(path: string, init: RequestInit = {}): Promise<Response> {
    const res = await fetch(apiUrl(path), {
      ...init,
      credentials: 'include',
      headers: { ...(init.headers as Record<string, string> | undefined) },
    })
    if (!res.ok) {
      throw new ApiError(res.status, 'request_failed', `Request failed (${res.status})`)
    }
    return res
  },
}

export interface CollectionInput {
  slug?: string
  name?: string
  description?: string
  schema?: JsonSchema
}

export const collectionsApi = {
  list(spaceSlug: string, signal?: AbortSignal) {
    return api.get<{ items: Collection[] }>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections`,
      signal,
    )
  },
  create(spaceSlug: string, input: CollectionInput & { slug: string; name: string; schema: JsonSchema }) {
    return api.post<Collection>(`/spaces/${encodeURIComponent(spaceSlug)}/collections`, input)
  },
  get(spaceSlug: string, collection: string, signal?: AbortSignal) {
    return api.get<Collection>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}`,
      signal,
    )
  },
  update(spaceSlug: string, collection: string, input: CollectionInput) {
    return api.patch<Collection>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}`,
      input,
    )
  },
  remove(spaceSlug: string, collection: string) {
    return api.del(`/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}`)
  },
  items(spaceSlug: string, collection: string, limit = 50, offset = 0, signal?: AbortSignal) {
    const search = new URLSearchParams({ limit: String(limit), offset: String(offset) })
    return api.get<CollectionItemsPage>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}/items?${search.toString()}`,
      signal,
    )
  },
  addItem(
    spaceSlug: string,
    collection: string,
    item: Record<string, unknown>,
    postId?: string,
  ) {
    return api.post<CollectionItem>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}/items`,
      { item, post_id: postId },
    )
  },
  updateItem(id: string, item: Record<string, unknown>) {
    return api.patch<CollectionItem>(`/collections/items/${encodeURIComponent(id)}`, { item })
  },
  deleteItem(id: string) {
    return api.del(`/collections/items/${encodeURIComponent(id)}`)
  },
  query(spaceSlug: string, collection: string, body: CollectionQueryRequest, signal?: AbortSignal) {
    return request<CollectionQueryResult>(
      `/spaces/${encodeURIComponent(spaceSlug)}/collections/${encodeURIComponent(collection)}/query`,
      { method: 'POST', body, signal },
    )
  },
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return 'Something went wrong.'
}
