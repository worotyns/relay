import { describe, expect, it, vi } from 'vitest'
import { api, buildHeaders, getCsrfToken } from './api'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('API client CSRF handling', () => {
  it('reads the readable relay_csrf cookie', () => {
    document.cookie = 'relay_csrf=abc123; path=/'
    expect(getCsrfToken()).toBe('abc123')
  })

  it('mirrors the CSRF cookie on mutating requests and sends credentials', async () => {
    document.cookie = 'relay_csrf=csrf-token-1; path=/'
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ ok: true }))
    vi.stubGlobal('fetch', fetchMock)

    await api.post('/spaces/general/posts', { content: 'hello' }, { idempotencyKey: 'idem-1' })

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/spaces/general/posts')
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('include')
    const headers = init.headers as Headers
    expect(headers.get('X-CSRF-Token')).toBe('csrf-token-1')
    expect(headers.get('Idempotency-Key')).toBe('idem-1')
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(init.body).toBe(JSON.stringify({ content: 'hello' }))
  })

  it('does not send a CSRF token on GET', () => {
    document.cookie = 'relay_csrf=csrf-token-2; path=/'
    const headers = buildHeaders({ method: 'GET' })
    expect(headers.get('X-CSRF-Token')).toBeNull()
  })

  it('surfaces structured API errors', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        jsonResponse(
          { error: { code: 'forbidden', message: 'No write access.', request_id: 'req_1' } },
          403,
        ),
      ),
    )
    await expect(api.post('/spaces/general/posts', { content: 'x' })).rejects.toMatchObject({
      status: 403,
      code: 'forbidden',
      message: 'No write access.',
      requestId: 'req_1',
    })
  })
})
