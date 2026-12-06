import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { ArrowLeft, FileLock2, KeyRound, Lock, LockOpen, Plus } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { useVault } from '../app/VaultContext'
import { api, errorMessage } from '../lib/api'
import type { Attachment, Page, PublicKey, VaultAuditEvent, VaultNote, VaultNoteDetail } from '../lib/types'
import { shortFingerprint, decryptVaultPayload, emptyPayload, type VaultPayload } from '../lib/vaultCrypto'
import { absoluteTime, relativeTime } from '../lib/utils'
import { KeyPanel } from '../components/vault/KeyPanel'
import { NoteEditor } from '../components/vault/NoteEditor'

interface NotesResponse {
  items: VaultNote[]
  encryption: string
}

interface ActiveEditor {
  noteId: string | null
  revision: number
  payload: VaultPayload
  recipients: string[]
  attachments: Attachment[]
}

export function VaultPage() {
  const { slug = '' } = useParams<{ slug: string }>()
  const { spaces, user } = useAuth()
  const { key, stored, fingerprint, lock } = useVault()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const space = spaces.find((s) => s.slug === slug)
  const canAccess = Boolean(user?.is_instance_admin || space?.role === 'admin' || space?.role === 'member')

  const [showKeys, setShowKeys] = useState(false)
  const [titles, setTitles] = useState<Record<string, { title: string; failed?: boolean }>>({})
  const [active, setActive] = useState<ActiveEditor | null>(null)
  const [opening, setOpening] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [showAllAudit, setShowAllAudit] = useState(false)

  const notesQuery = useQuery({
    queryKey: ['vault-notes', slug],
    enabled: canAccess && Boolean(slug),
    queryFn: () => api.get<NotesResponse>(`/spaces/${slug}/vault/notes`),
  })

  const recipientsQuery = useQuery({
    queryKey: ['vault-recipients', slug],
    enabled: canAccess && Boolean(slug),
    queryFn: () => api.get<Page<PublicKey>>(`/spaces/${slug}/vault/recipients`),
  })

  const auditQuery = useQuery({
    queryKey: ['vault-audit', slug],
    enabled: canAccess && Boolean(slug),
    queryFn: () => api.get<Page<VaultAuditEvent>>(`/spaces/${slug}/vault/audit`),
  })

  const notes = notesQuery.data?.items ?? []
  const recipients = recipientsQuery.data?.items ?? []
  const audit = auditQuery.data?.items ?? []

  useEffect(() => {
    if (!space) setShowKeys(false)
  }, [space])

  // Reset per-Space view state when switching Vault routes.
  useEffect(() => {
    setActive(null)
    setTitles({})
    setShowKeys(false)
    setError(null)
    setShowAllAudit(false)
    setOpening(null)
  }, [slug])

  // Close any decrypted editor when the key locks.
  useEffect(() => {
    if (!key) {
      setActive(null)
      setTitles({})
    }
  }, [key])

  // Decrypt document titles locally; ciphertext never leaves the browser.
  useEffect(() => {
    if (!key || notes.length === 0) {
      if (!key) setTitles({})
      return
    }
    let alive = true
    void Promise.all(
      notes.map(async (note) => {
        try {
          const payload = await decryptVaultPayload(note.encrypted_payload, key)
          return [note.id, { title: payload.title || 'Untitled' }] as const
        } catch {
          return [note.id, { title: 'cannot decrypt (not a recipient)', failed: true }] as const
        }
      }),
    ).then((entries) => {
      if (alive) setTitles(Object.fromEntries(entries))
    })
    return () => {
      alive = false
    }
  }, [key, notes])

  const activeRecipientFps = useMemo(
    () => recipients.map((r) => r.fingerprint.toUpperCase()),
    [recipients],
  )

  if (!space) {
    return (
      <div>
        <h1 className="sr-only">Vault</h1>
        <div className="banner banner-red mt-6">
          Space #{slug} does not exist.
          <Link to="/all" className="ml-auto text-[11px]">
            all activity
          </Link>
        </div>
      </div>
    )
  }

  if (!canAccess) {
    return (
      <div>
        <h1 className="sr-only">Vault</h1>
        <Link to={`/s/${slug}`} className="thread-back">
          <ArrowLeft size={14} /> back to #{slug}
        </Link>
        <div className="banner banner-yellow mt-2">
          Vault is available to members of #{slug}. Ask a Space admin to add you.
        </div>
      </div>
    )
  }

  const focusUnlock = () => {
    setShowKeys(true)
    setTimeout(() => {
      document.querySelector<HTMLInputElement>('[aria-label="Vault passphrase"]')?.focus()
    }, 0)
  }

  const openNote = async (note: VaultNote) => {
    if (!key) {
      focusUnlock()
      toast('Unlock the Vault to read this document.')
      return
    }
    setOpening(note.id)
    setError(null)
    try {
      const detail = await api.get<VaultNoteDetail>(`/vault/notes/${note.id}`)
      const payload = await decryptVaultPayload(detail.note.encrypted_payload, key)
      const activeSet = new Set(activeRecipientFps)
      const noteRecipients = detail.note.recipients.map((fp) => fp.toUpperCase()).filter((fp) => activeSet.has(fp))
      setActive({
        noteId: note.id,
        revision: detail.note.current_revision,
        payload,
        recipients: noteRecipients.length > 0 ? noteRecipients : activeRecipientFps,
        attachments: detail.attachments ?? [],
      })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setOpening(null)
    }
  }

  const newNote = () => {
    if (!key) {
      focusUnlock()
      toast('Unlock the Vault to write a document.')
      return
    }
    setActive({
      noteId: null,
      revision: 0,
      payload: emptyPayload(),
      recipients: activeRecipientFps,
      attachments: [],
    })
  }

  const closeEditor = () => {
    setActive(null)
    setError(null)
    void queryClient.invalidateQueries({ queryKey: ['vault-notes', slug] })
  }

  return (
    <div>
      <h1 className="sr-only">Vault · #{slug}</h1>

      <div className="flex items-center justify-between">
        <Link to={`/s/${slug}`} className="thread-back">
          <ArrowLeft size={14} />
          back to #{slug}
        </Link>
        <span className="text-[10px] text-faint">openpgp-v1 · client-side</span>
      </div>

      <div className="vault-head">
        <div>
          <div className="flex items-center gap-2">
            <FileLock2 size={15} className="text-purple" />
            <span className="text-[14px] font-semibold">vault</span>
            <span className="text-[13px] text-cyan">#{slug}</span>
          </div>
          <p className="stream-description">
            Shared OpenPGP documents for {space.name}. Encrypted in this browser before upload.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <span className="vault-lock" data-locked={key ? 'false' : 'true'}>
            {key ? <LockOpen size={11} /> : <Lock size={11} />}
            {key ? 'unlocked' : stored ? 'locked' : 'no key'}
            {fingerprint && <span className="key-fingerprint">{shortFingerprint(fingerprint)}</span>}
          </span>
          {key ? (
            <button type="button" className="btn btn-sm" onClick={lock}>
              Lock
            </button>
          ) : (
            <button type="button" className="btn btn-sm" onClick={focusUnlock}>
              <LockOpen size={12} />
              {stored ? 'Unlock' : 'Set up key'}
            </button>
          )}
          <button type="button" className="btn btn-sm" onClick={() => setShowKeys((v) => !v)}>
            <KeyRound size={12} />
            Keys
          </button>
        </div>
      </div>

      {(showKeys || !stored || !key) && (
        <section className="border-y border-border py-3" aria-label="Vault keys">
          <KeyPanel />
        </section>
      )}

      {error && <div className="banner banner-red">{error}</div>}

      {active ? (
        <NoteEditor
          key={active.noteId ?? 'new'}
          space={space}
          noteId={active.noteId}
          initialRevision={active.revision}
          initialPayload={active.payload}
          initialRecipients={active.recipients}
          initialAttachments={active.attachments}
          recipients={recipients}
          onClose={closeEditor}
          onSaved={() => {
            void queryClient.invalidateQueries({ queryKey: ['vault-notes', slug] })
          }}
        />
      ) : (
        <>
          <div className="mt-2 flex items-center justify-between border-b border-border pb-2">
            <div>
              <div className="section-title">Documents</div>
              <div className="text-[10px] text-faint">
                {notes.length} document{notes.length === 1 ? '' : 's'} · titles decrypt locally
              </div>
            </div>
            <button type="button" className="btn btn-primary btn-sm" onClick={newNote}>
              <Plus size={12} />
              new note
            </button>
          </div>

          {notesQuery.isLoading ? (
            <div className="empty-state">loading documents…</div>
          ) : notesQuery.isError ? (
            <div className="banner banner-red mt-2">{errorMessage(notesQuery.error)}</div>
          ) : notes.length === 0 ? (
            <div className="empty-state">No Vault documents yet.</div>
          ) : (
            <div>
              {notes.map((note) => {
                const title = titles[note.id]
                return (
                  <button
                    key={note.id}
                    type="button"
                    className="vault-note"
                    onClick={() => void openNote(note)}
                    disabled={opening === note.id}
                  >
                    <span className="mt-0.5 shrink-0">
                      {key ? (
                        <FileLock2 size={14} className="text-purple" />
                      ) : (
                        <Lock size={14} className="text-faint" />
                      )}
                    </span>
                    <span className="vault-note-main">
                      <span className={key && !title?.failed ? 'vault-note-title' : 'vault-note-title locked'}>
                        {opening === note.id
                          ? 'decrypting…'
                          : key
                            ? (title?.title ?? 'decrypting…')
                            : 'encrypted document'}
                      </span>
                      <span className="vault-note-meta">
                        <span>rev {note.current_revision}</span>
                        <span>{note.recipients.length} recipients</span>
                        <span>{relativeTime(note.updated_at)}</span>
                        <span>by {note.created_by.display_name}</span>
                      </span>
                    </span>
                    <span className="mt-0.5 shrink-0 text-[9px] uppercase tracking-wider text-faint">
                      {key ? 'local' : 'locked'}
                    </span>
                  </button>
                )
              })}
            </div>
          )}

          <div className="settings-section">
            <div className="settings-section-head">
              <h2>Audit</h2>
              <span className="text-[10px] text-faint">{audit.length} events</span>
            </div>
            {auditQuery.isLoading ? (
              <div className="text-[11px] text-faint">loading audit…</div>
            ) : audit.length === 0 ? (
              <div className="text-[11px] text-faint">No audit events yet.</div>
            ) : (
              <div>
                {(showAllAudit ? audit : audit.slice(0, 12)).map((event) => (
                  <div key={event.id} className="flex items-center justify-between gap-3 border-t border-border/50 py-1.5">
                    <span className="text-[11px] text-muted">{event.event_type}</span>
                    <span className="flex items-center gap-3 text-[10px] text-faint">
                      {event.note_id && <span className="key-fingerprint">note {event.note_id.slice(0, 8)}</span>}
                      <span className="key-fingerprint">actor {event.actor_id.slice(0, 8)}</span>
                      <span title={absoluteTime(event.created_at)}>{relativeTime(event.created_at)}</span>
                    </span>
                  </div>
                ))}
                {audit.length > 12 && (
                  <button type="button" className="btn btn-sm mt-2" onClick={() => setShowAllAudit((v) => !v)}>
                    {showAllAudit ? 'show recent' : `show all ${audit.length}`}
                  </button>
                )}
              </div>
            )}
          </div>
        </>
      )}
    </div>
  )
}
