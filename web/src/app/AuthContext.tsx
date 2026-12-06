import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '../lib/api'
import { clearOutbox, clearSnapshots } from '../lib/db'
import { setCachedDevMode } from '../lib/preferences'
import type { MeResponse, Space } from '../lib/types'

interface AuthContextValue {
  me: MeResponse | null
  user: MeResponse['user'] | null
  spaces: Space[]
  loading: boolean
  unauthorized: boolean
  refresh: () => Promise<void>
  logout: () => Promise<void>
  currentSpace: (slug: string | undefined) => Space | undefined
}

const AuthContext = createContext<AuthContextValue | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<MeResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [unauthorized, setUnauthorized] = useState(false)
  const queryClient = useQueryClient()

  const load = useCallback(async () => {
    try {
      const data = await api.get<MeResponse>('/auth/me')
      setMe(data)
      setUnauthorized(false)
      setCachedDevMode(Boolean(data.dev_mode))
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.code === 'unauthorized')) {
        setMe(null)
        setUnauthorized(true)
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    const onUnauthorized = () => {
      setMe(null)
      setUnauthorized(true)
    }
    window.addEventListener('relay:unauthorized', onUnauthorized)
    return () => window.removeEventListener('relay:unauthorized', onUnauthorized)
  }, [])

  const logout = useCallback(async () => {
    try {
      await api.post('/auth/logout')
    } catch {
      // A failed logout still drops local state.
    }
    setMe(null)
    setUnauthorized(true)
    queryClient.clear()
    await clearOutbox().catch(() => undefined)
    await clearSnapshots().catch(() => undefined)
    if (typeof caches !== 'undefined') {
      await caches.delete('relay-media').catch(() => undefined)
    }
    window.dispatchEvent(new CustomEvent('relay:logout'))
  }, [queryClient])

  const value = useMemo<AuthContextValue>(
    () => ({
      me,
      user: me?.user ?? null,
      spaces: me?.spaces ?? [],
      loading,
      unauthorized,
      refresh: load,
      logout,
      currentSpace: (slug) => me?.spaces.find((s) => s.slug === slug),
    }),
    [me, loading, unauthorized, load, logout],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider')
  return ctx
}
