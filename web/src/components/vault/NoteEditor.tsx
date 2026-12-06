import { useMemo, useRef, useState, type ChangeEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Download, Eye, Pencil, Save, Trash2, Upload, X } from 'lucide-react'
import { useVault } from '../../app/VaultContext'
import { useUI } from '../../app/UIContext'
import { api, ApiError, errorMessage } from '../../lib/api'
import type { Attachment, PublicKey, Space, VaultNote } from '../../lib/types'
import {
  decryptVaultAttachment,
  encryptVaultAttachment,
  encryptVaultPayload,
  shortFingerprint,
  type VaultAttachmentMeta,
  type VaultPayload,
} from '../../lib/vaultCrypto'
import { absoluteTime, formatBytes, uuidv7 } from '../../lib/utils'
import { ConfirmDialog } from '../Dialog'
import { Markdown } from '../Markdown'

interface NoteEditorProps {
  space: Space
  noteId: string | null
  initialRevision: number
  initialPayload: VaultPayload
  initialRecipients: string[]
  initialAttachments: Attachment[]
  recipients: PublicKey[]
  onClose: () => void
  onSaved: () => void
}

export function NoteEditor({
  space,
  noteId,
  initialRevision,
  initialPayload,
  initialRecipients,
  initialAttachments,
  recipients,
  onClose,
  onSaved,
}: NoteEditorProps) {
  const { key, fingerprint } = useVault()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [currentId, setCurrentId] = useState<string | null>(noteId)
  const [revision, setRevision] = useState(initialRevision)
  const [title, setTitle] = useState(initialPayload.title)
  const [body, setBody] = useState(initialPayload.body_markdown)
  const initialAttachmentSets = Object.fromEntries(
    initialPayload.attachments.map((attachment) => [attachment.id, initialRecipients]),
  ) as Record<string, string[]>
  const [attachmentMeta, setAttachmentMeta] = useState<VaultAttachmentMeta[]>(initialPayload.attachments)
  const [attachmentSets, setAttachmentSets] = useState<Record<string, string[]>>(initialAttachmentSets)
  const [serverAttachments, setServerAttachments] = useState<Attachment[]>(initialAttachments)
  const [selected, setSelected] = useState<string[]>(initialRecipients)
  const [preview, setPreview] = useState(false)
  const [busy, setBusy] = useState(false)
  const [uploading, setUploading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [conflict, setConflict] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [confirmClose, setConfirmClose] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  const byFingerprint = useMemo(() => {
    const map = new Map<string, PublicKey>()
    recipients.forEach((recipient) => map.set(recipient.fingerprint.toUpperCase(), recipient))
    return map
  }, [recipients])

  const selectedArmored = selected
    .map((fp) => byFingerprint.get(fp.toUpperCase())?.public_key_armored)
    .filter((armored): armored is string => Boolean(armored))

  const toggleRecipient = (fp: string) => {
    setDirty(true)
    setSelected((prev) =>
      prev.includes(fp) ? prev.filter((item) => item !== fp) : [...prev, fp],
    )
  }

  const save = async () => {
    setError(null)
    setConflict(false)
    if (selectedArmored.length === 0) {
      setError('Select at least one recipient with an active public key.')
      return
    }
    if (!key) {
      setError('Unlock the Vault first.')
      return
    }
    const mismatched = attachmentMeta.some((meta) => {
      const encryptedTo = attachmentSets[meta.id]
      return !encryptedTo || !sameRecipients(encryptedTo, selected)
    })
    if (attachmentMeta.length > 0 && mismatched) {
      setError(
        'Recipients changed since these attachments were encrypted. Remove and re-add the attachments for the new recipient set, or restore the previous recipients.',
      )
      return
    }
    setBusy(true)
    try {
      const payload: VaultPayload = {
        kind: 'relay.vault.note',
        version: 1,
        title: title.trim() || 'Untitled',
        body_markdown: body,
        attachments: attachmentMeta,
      }
      const encrypted_payload = await encryptVaultPayload(payload, selectedArmored)
      const bodyJson = {
        encrypted_payload,
        recipients: selected.map((fp) => fp.toUpperCase()),
        metadata: { version: 1 },
      }
      if (currentId) {
        const updated = await api.put<VaultNote>(`/vault/notes/${currentId}`, {
          ...bodyJson,
          base_revision: revision,
        })
        setRevision(updated.current_revision)
      } else {
        const created = await api.post<VaultNote>(`/spaces/${space.slug}/vault/notes`, bodyJson)
        setCurrentId(created.id)
        setRevision(created.current_revision)
      }
      setDirty(false)
      await queryClient.invalidateQueries({ queryKey: ['vault-notes', space.slug] })
      await queryClient.invalidateQueries({ queryKey: ['vault-audit', space.slug] })
      onSaved()
      toast('Encrypted revision saved.', 'success')
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setConflict(true)
        setError('This note changed elsewhere. Reload the latest revision before saving.')
      } else {
        setError(errorMessage(err))
      }
    } finally {
      setBusy(false)
    }
  }

  const addAttachment = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    if (!file) return
    setError(null)
    if (!currentId) {
      setError('Save the note once before adding encrypted attachments.')
      if (fileRef.current) fileRef.current.value = ''
      return
    }
    if (!key) {
      setError('Unlock the Vault first.')
      return
    }
    if (selectedArmored.length === 0) {
      setError('Select recipients before encrypting an attachment.')
      return
    }
    if (file.size > 6 * 1024 * 1024) {
      setError('Attachment is too large for encrypted upload (6 MB limit before encryption).')
      if (fileRef.current) fileRef.current.value = ''
      return
    }
    setUploading(true)
    try {
      const bytes = new Uint8Array(await file.arrayBuffer())
      const encrypted = await encryptVaultAttachment(bytes, selectedArmored)
      const opaqueName = `att-${uuidv7()}.enc`
      const form = new FormData()
      form.append('file', encrypted, opaqueName)
      form.append('filename', opaqueName)
      const uploaded = await api.upload<Attachment>(`/vault/notes/${currentId}/attachments`, form)
      setServerAttachments((prev) => [...prev, uploaded])
      setAttachmentSets((prev) => ({ ...prev, [uploaded.id]: [...selected] }))
      setAttachmentMeta((prev) => [
        ...prev,
        {
          id: uploaded.id,
          filename: file.name,
          mime_type: file.type || 'application/octet-stream',
          size: file.size,
        },
      ])
      setDirty(true)
      toast('Attachment encrypted and uploaded. Save the revision to include it.', 'success')
      await queryClient.invalidateQueries({ queryKey: ['vault-audit', space.slug] })
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setUploading(false)
      if (fileRef.current) fileRef.current.value = ''
    }
  }

  const downloadAttachment = async (meta: VaultAttachmentMeta) => {
    if (!key) return
    setError(null)
    try {
      const response = await api.raw(`/vault/attachments/${meta.id}`)
      const blob = await response.blob()
      const bytes = await decryptVaultAttachment(blob, key)
      const fileBlob = new Blob([bytes as BlobPart], { type: meta.mime_type || 'application/octet-stream' })
      const url = URL.createObjectURL(fileBlob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = meta.filename || 'attachment'
      anchor.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch {
      setError('Could not decrypt this attachment with the current key.')
    }
  }

  const removeAttachment = (id: string) => {
    setAttachmentMeta((prev) => prev.filter((item) => item.id !== id))
    setAttachmentSets((prev) => {
      const next = { ...prev }
      delete next[id]
      return next
    })
    setDirty(true)
    toast('Attachment removed from the note. Save the revision to persist it.')
  }

  const deleteNote = async () => {
    if (!currentId) {
      onClose()
      return
    }
    setBusy(true)
    setError(null)
    try {
      await api.del(`/vault/notes/${currentId}`)
      await queryClient.invalidateQueries({ queryKey: ['vault-notes', space.slug] })
      await queryClient.invalidateQueries({ queryKey: ['vault-audit', space.slug] })
      setConfirmDelete(false)
      onClose()
      toast('Note deleted.')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const requestClose = () => {
    if (dirty || !currentId) setConfirmClose(true)
    else onClose()
  }

  return (
    <div className="pt-2">
      <div className="flex items-center justify-between gap-2">
        <button type="button" className="thread-back" onClick={requestClose}>
          ← documents
        </button>
        <div className="flex items-center gap-1.5">
          {currentId ? (
            <span className="text-[10px] text-faint">
              rev {revision} · {selected.length} recipients
            </span>
          ) : (
            <span className="text-[10px] text-yellow">new note · not yet saved</span>
          )}
          <button type="button" className="btn btn-sm" onClick={() => setPreview((p) => !p)}>
            {preview ? <Pencil size={12} /> : <Eye size={12} />}
            {preview ? 'edit' : 'preview'}
          </button>
          <button type="button" className="btn btn-sm btn-primary" onClick={() => void save()} disabled={busy}>
            <Save size={12} />
            {busy ? 'encrypting…' : 'save revision'}
          </button>
        </div>
      </div>

      {conflict && (
        <div className="banner banner-red mt-2">
          <span>{error}</span>
          <button type="button" className="btn btn-sm ml-auto" onClick={onClose}>
            reload latest
          </button>
        </div>
      )}

      <div className="field mt-3">
        <label htmlFor="vault-title">Title</label>
        <input
          id="vault-title"
          value={title}
          onChange={(e) => {
            setTitle(e.target.value)
            setDirty(true)
          }}
          maxLength={300}
          placeholder="Untitled"
        />
      </div>

      {preview ? (
        <div className="min-h-40 rounded border border-border bg-bg p-3">
          <h2 className="mb-2 mt-0 text-[14px] font-semibold">{title || 'Untitled'}</h2>
          {body.trim() ? <Markdown>{body}</Markdown> : <span className="text-[11px] text-faint">No body.</span>}
        </div>
      ) : (
        <div className="field">
          <label htmlFor="vault-body">Body (Markdown)</label>
          <textarea
            id="vault-body"
            value={body}
            onChange={(e) => {
              setBody(e.target.value)
              setDirty(true)
            }}
            rows={14}
            placeholder="Encrypted before it leaves this browser…"
            className="font-mono"
          />
        </div>
      )}

      <div className="settings-section">
        <div className="settings-section-head">
          <h2>Recipients</h2>
          <div className="flex items-center gap-2">
            <span className="text-[10px] text-faint">{selected.length} selected</span>
            {recipients.length > 0 && (
              <>
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => {
                    setSelected(recipients.map((r) => r.fingerprint.toUpperCase()))
                    setDirty(true)
                  }}
                >
                  all keys
                </button>
                {fingerprint && recipients.some((r) => r.fingerprint.toUpperCase() === fingerprint) && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => {
                      setSelected([fingerprint])
                      setDirty(true)
                    }}
                  >
                    only me
                  </button>
                )}
              </>
            )}
          </div>
        </div>
        {recipients.length === 0 ? (
          <div className="text-[11px] text-faint">
            No active member keys in this Space yet. Members must register a Vault key first.
          </div>
        ) : (
          <div className="max-h-40 overflow-auto">
            {recipients.map((recipient) => {
              const fp = recipient.fingerprint.toUpperCase()
              return (
                <label key={recipient.id} className="checkbox-row border-t border-border/40">
                  <input
                    type="checkbox"
                    checked={selected.includes(fp)}
                    onChange={() => toggleRecipient(fp)}
                  />
                  <span className="flex-1">
                    <span className="text-fg">@{recipient.username}</span>
                    <span className="ml-2 text-[10px] text-faint">
                      {recipient.label || 'key'} · {shortFingerprint(fp)}
                    </span>
                  </span>
                </label>
              )
            })}
          </div>
        )}
        <p className="mt-1 text-[10px] text-faint">
          Recipient changes apply to the next revision.
        </p>
        {fingerprint && !selected.includes(fingerprint) && (
          <div className="banner banner-yellow">
            Your current key is not selected. You will not be able to decrypt this revision later.
          </div>
        )}
      </div>

      <div className="settings-section">
        <div className="settings-section-head">
          <h2>Encrypted attachments</h2>
          <div className="flex items-center gap-2">
            <input ref={fileRef} type="file" hidden onChange={(e) => void addAttachment(e)} />
            <button
              type="button"
              className="btn btn-sm"
              onClick={() => fileRef.current?.click()}
              disabled={uploading || !currentId}
              title={!currentId ? 'Save the note once first' : undefined}
            >
              <Upload size={12} />
              {uploading ? 'encrypting…' : 'add file'}
            </button>
          </div>
        </div>
        {attachmentMeta.length === 0 ? (
          <div className="text-[11px] text-faint">
            {currentId ? 'No attachments.' : 'Save the note once to enable encrypted attachments.'}
          </div>
        ) : (
          <div className="stack-4">
            {attachmentMeta.map((meta) => (
              <div key={meta.id} className="vault-attachment">
                <span className="truncate">{meta.filename}</span>
                <span className="text-[10px] text-faint">{formatBytes(meta.size)}</span>
                <span className="flex-1" />
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => void downloadAttachment(meta)}
                  aria-label={`Decrypt and download ${meta.filename}`}
                >
                  <Download size={12} />
                </button>
                <button
                  type="button"
                  className="btn btn-sm btn-danger"
                  onClick={() => removeAttachment(meta.id)}
                  aria-label={`Remove ${meta.filename}`}
                >
                  <X size={12} />
                </button>
              </div>
            ))}
          </div>
        )}
        {serverAttachments.some((att) => !attachmentMeta.some((meta) => meta.id === att.id)) && (
          <div className="mt-1 text-[10px] text-faint">
            {serverAttachments.filter((att) => !attachmentMeta.some((meta) => meta.id === att.id)).length}{' '}
            uploaded ciphertext blob(s) are no longer referenced by this revision.
          </div>
        )}
      </div>

      {error && !conflict && <div className="banner banner-red">{error}</div>}

      <div className="mb-8 flex items-center justify-between gap-2 border-t border-border pt-3">
        <span className="text-[10px] text-faint">
          {currentId ? `updated ${absoluteTime(new Date().toISOString())}` : 'server stores ciphertext only'}
        </span>
        <button type="button" className="btn btn-sm btn-danger" onClick={() => setConfirmDelete(true)}>
          <Trash2 size={12} />
          delete note
        </button>
      </div>

      <ConfirmDialog
        open={confirmClose}
        title="Discard unsaved changes?"
        message="Your edits are only in this browser until you save a revision."
        confirmLabel="Discard"
        danger
        onConfirm={() => {
          setConfirmClose(false)
          onClose()
        }}
        onCancel={() => setConfirmClose(false)}
      />

      <ConfirmDialog
        open={confirmDelete}
        title="Delete this note?"
        message="The note is soft-deleted for the Space. Existing local copies and downloaded attachments are not revoked."
        confirmLabel="Delete note"
        danger
        busy={busy}
        onConfirm={() => void deleteNote()}
        onCancel={() => setConfirmDelete(false)}
      />
    </div>
  )
}

function sameRecipients(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const set = new Set(a.map((fp) => fp.toUpperCase()))
  return b.every((fp) => set.has(fp.toUpperCase()))
}
