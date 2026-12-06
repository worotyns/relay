import { openDB, type DBSchema, type IDBPDatabase } from 'idb'
import type { Post } from './types'

export interface DraftRecord {
  space: string
  content: string
  updatedAt: number
}

export interface OutboxPost {
  id: string
  spaceSlug: string
  content: string
  attachmentIds: string[]
  createdAt: number
  error?: string
  idempotencyKey?: string
}

export interface SnapshotRecord {
  scope: string
  items: Post[]
  savedAt: number
}

export interface VaultKeyRecord {
  id: 'private-key'
  armored: string
  fingerprint: string
  createdAt: number
}

interface RelayDB extends DBSchema {
  drafts: { key: string; value: DraftRecord }
  outbox: { key: string; value: OutboxPost; indexes: { 'by-space': string } }
  snapshots: { key: string; value: SnapshotRecord }
  vaultKeys: { key: string; value: VaultKeyRecord }
}

let dbPromise: Promise<IDBPDatabase<RelayDB>> | null = null

function getDB() {
  if (!dbPromise) {
    dbPromise = openDB<RelayDB>('relay', 1, {
      upgrade(db) {
        if (!db.objectStoreNames.contains('drafts')) db.createObjectStore('drafts', { keyPath: 'space' })
        if (!db.objectStoreNames.contains('outbox')) {
          const store = db.createObjectStore('outbox', { keyPath: 'id' })
          store.createIndex('by-space', 'spaceSlug')
        }
        if (!db.objectStoreNames.contains('snapshots')) db.createObjectStore('snapshots', { keyPath: 'scope' })
        if (!db.objectStoreNames.contains('vaultKeys')) db.createObjectStore('vaultKeys', { keyPath: 'id' })
      },
    })
  }
  return dbPromise
}

export async function getDraft(space: string): Promise<DraftRecord | undefined> {
  const db = await getDB()
  return db.get('drafts', space)
}

export async function saveDraft(space: string, content: string): Promise<void> {
  const db = await getDB()
  if (!content.trim()) {
    await db.delete('drafts', space)
    return
  }
  await db.put('drafts', { space, content, updatedAt: Date.now() })
}

export async function clearDraft(space: string): Promise<void> {
  const db = await getDB()
  await db.delete('drafts', space)
}

function announceOutbox() {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('relay:outbox-changed'))
  }
}

export async function addOutbox(post: OutboxPost): Promise<void> {
  const db = await getDB()
  await db.put('outbox', post)
  announceOutbox()
}

export async function listOutbox(spaceSlug?: string): Promise<OutboxPost[]> {
  const db = await getDB()
  const posts = spaceSlug
    ? await db.getAllFromIndex('outbox', 'by-space', spaceSlug)
    : await db.getAll('outbox')
  return posts.sort((a, b) => a.createdAt - b.createdAt)
}

export async function setOutboxError(id: string, error: string | undefined): Promise<void> {
  const db = await getDB()
  const existing = await db.get('outbox', id)
  if (!existing) return
  await db.put('outbox', { ...existing, error })
  announceOutbox()
}

export async function removeOutbox(id: string): Promise<void> {
  const db = await getDB()
  await db.delete('outbox', id)
  announceOutbox()
}

export async function clearOutbox(): Promise<void> {
  const db = await getDB()
  await db.clear('outbox')
  announceOutbox()
}

export async function saveSnapshot(scope: string, items: Post[]): Promise<void> {
  const db = await getDB()
  const trimmed = items.filter((p) => !p._queued).slice(0, 60)
  await db.put('snapshots', { scope, items: trimmed, savedAt: Date.now() })
}

export async function getSnapshot(scope: string): Promise<SnapshotRecord | undefined> {
  const db = await getDB()
  return db.get('snapshots', scope)
}

export async function clearSnapshots(): Promise<void> {
  const db = await getDB()
  await db.clear('snapshots')
}

export async function saveVaultKey(record: Omit<VaultKeyRecord, 'id'>): Promise<void> {
  const db = await getDB()
  await db.put('vaultKeys', { id: 'private-key', ...record })
}

export async function getVaultKey(): Promise<VaultKeyRecord | undefined> {
  const db = await getDB()
  return db.get('vaultKeys', 'private-key')
}

export async function deleteVaultKey(): Promise<void> {
  const db = await getDB()
  await db.delete('vaultKeys', 'private-key')
}
