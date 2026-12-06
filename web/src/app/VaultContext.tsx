import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import type { PrivateKey } from 'openpgp'
import { deleteVaultKey, getVaultKey, saveVaultKey, type VaultKeyRecord } from '../lib/db'

export const AUTO_LOCK_MS = 15 * 60 * 1000

interface VaultContextValue {
  stored: VaultKeyRecord | null
  storedLoaded: boolean
  key: PrivateKey | null
  fingerprint: string | null
  unlock: (passphrase: string) => Promise<void>
  lock: () => void
  adoptKey: (input: { armored: string; fingerprint: string; privateKey: PrivateKey }) => Promise<void>
  refreshStored: () => Promise<void>
  clearLocalKey: () => Promise<void>
}

const VaultContext = createContext<VaultContextValue | null>(null)

export function VaultProvider({ children }: { children: ReactNode }) {
  const [stored, setStored] = useState<VaultKeyRecord | null>(null)
  const [storedLoaded, setStoredLoaded] = useState(false)
  const [key, setKey] = useState<PrivateKey | null>(null)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const refreshStored = useCallback(async () => {
    try {
      const record = await getVaultKey()
      setStored(record ?? null)
    } catch {
      setStored(null)
    } finally {
      setStoredLoaded(true)
    }
  }, [])

  useEffect(() => {
    void refreshStored()
  }, [refreshStored])

  const lock = useCallback(() => {
    setKey(null)
    if (timerRef.current) clearTimeout(timerRef.current)
    timerRef.current = null
  }, [])

  useEffect(() => {
    const onLogout = () => {
      lock()
      void refreshStored()
    }
    window.addEventListener('relay:logout', onLogout)
    return () => window.removeEventListener('relay:logout', onLogout)
  }, [lock, refreshStored])

  // Auto-lock after 15 minutes of inactivity.
  useEffect(() => {
    if (!key) return
    const reset = () => {
      if (timerRef.current) clearTimeout(timerRef.current)
      timerRef.current = setTimeout(() => lock(), AUTO_LOCK_MS)
    }
    reset()
    const events: Array<keyof WindowEventMap> = ['pointerdown', 'keydown', 'touchstart', 'mousemove']
    events.forEach((event) => window.addEventListener(event, reset, { passive: true }))
    return () => {
      events.forEach((event) => window.removeEventListener(event, reset))
      if (timerRef.current) clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [key, lock])

  const unlock = useCallback(
    async (passphrase: string) => {
      if (!stored) throw new Error('No private key on this device. Generate or import one first.')
      const { unlockVaultKey } = await import('../lib/vaultCrypto')
      const unlocked = await unlockVaultKey(stored.armored, passphrase)
      setKey(unlocked)
    },
    [stored],
  )

  const adoptKey = useCallback(
    async (input: { armored: string; fingerprint: string; privateKey: PrivateKey }) => {
      await saveVaultKey({
        armored: input.armored,
        fingerprint: input.fingerprint,
        createdAt: Date.now(),
      })
      await refreshStored()
      setKey(input.privateKey)
    },
    [refreshStored],
  )

  const clearLocalKey = useCallback(async () => {
    lock()
    await deleteVaultKey().catch(() => undefined)
    await refreshStored()
  }, [lock, refreshStored])

  const value = useMemo<VaultContextValue>(
    () => ({
      stored,
      storedLoaded,
      key,
      fingerprint: stored?.fingerprint ?? null,
      unlock,
      lock,
      adoptKey,
      refreshStored,
      clearLocalKey,
    }),
    [stored, storedLoaded, key, unlock, lock, adoptKey, refreshStored, clearLocalKey],
  )

  return <VaultContext.Provider value={value}>{children}</VaultContext.Provider>
}

export function useVault(): VaultContextValue {
  const ctx = useContext(VaultContext)
  if (!ctx) throw new Error('useVault must be used inside VaultProvider')
  return ctx
}
