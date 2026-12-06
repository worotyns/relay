import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { LockKeyhole, ShieldCheck } from 'lucide-react'
import { useUI } from '../app/UIContext'
import { api, errorMessage } from '../lib/api'
import type { Page, PublicKey } from '../lib/types'
import { encryptPostSecret, shortFingerprint } from '../lib/vaultCrypto'
import { Dialog } from './Dialog'

export interface StagedSecret {
  encrypted_payload: string
  recipients: string[]
  label: string
  recipientCount: number
}

interface SecretDialogProps {
  open: boolean
  space: { id: string; slug: string; name: string }
  /** When set, the secret is uploaded immediately to this post. */
  postId?: string
  onClose: () => void
  onStaged?: (secret: StagedSecret) => void
  onCreated?: () => void
}

export function SecretDialog({ open, space, postId, onClose, onStaged, onCreated }: SecretDialogProps) {
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const [label, setLabel] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const recipientsQuery = useQuery({
    queryKey: ['vault-recipients', space.slug],
    enabled: open,
    queryFn: () => api.get<Page<PublicKey>>(`/spaces/${space.slug}/vault/recipients`),
  })

  const recipients = recipientsQuery.data?.items ?? []
  const armored = recipients
    .map((key) => key.public_key_armored)
    .filter((key): key is string => Boolean(key))

  useEffect(() => {
    if (!open) return
    setError(null)
    setValue('')
    setLabel('')
  }, [open])

  const save = async () => {
    if (!value.trim()) {
      setError('Enter the secret value.')
      return
    }
    if (armored.length === 0) {
      setError('No active Vault keys in this Space. Add a key in Vault first.')
      return
    }
    setBusy(true)
    setError(null)
    try {
      const encrypted = await encryptPostSecret(
        {
          kind: 'relay.post.secret',
          version: 1,
          label: label.trim() || 'secret',
          value,
        },
        armored,
      )
      const fingerprints = recipients.map((key) => key.fingerprint.toUpperCase())
      if (postId) {
        await api.post(`/posts/${postId}/secrets`, {
          encrypted_payload: encrypted,
          recipients: fingerprints,
        })
        await queryClient.invalidateQueries({ queryKey: ['posts'] })
        await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
        toast('Encrypted secret attached.', 'success')
        onCreated?.()
      } else {
        onStaged?.({
          encrypted_payload: encrypted,
          recipients: fingerprints,
          label: label.trim() || 'secret',
          recipientCount: recipients.length,
        })
        toast('Secret encrypted. It will be attached when you post.', 'success')
      }
      setValue('')
      onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Add encrypted secret"
      description="Encrypted in this browser to the Space's active Vault keys. The server stores ciphertext only."
      size="wide"
    >
      <div className="notice mb-3">
        <div className="flex items-center gap-2 text-[11px]">
          <ShieldCheck size={13} className="text-green" />
          <span>
            {recipients.length > 0
              ? `${recipients.length} active public key${recipients.length === 1 ? '' : 's'} selected`
              : 'No active Vault keys in this Space'}
          </span>
        </div>
        {recipients.length > 0 && (
          <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5">
            {recipients.map((key) => (
              <span key={key.id} className="key-fingerprint">
                @{key.username} · {shortFingerprint(key.fingerprint)}
              </span>
            ))}
          </div>
        )}
      </div>

      <div className="field">
        <label htmlFor="secret-label">Label (encrypted)</label>
        <input
          id="secret-label"
          value={label}
          onChange={(e) => setLabel(e.target.value)}
          placeholder="production token"
          maxLength={120}
        />
      </div>
      <div className="field">
        <label htmlFor="secret-value">Secret value</label>
        <textarea
          id="secret-value"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          rows={8}
          placeholder="Paste the secret. It never leaves this browser in plaintext."
          className="font-mono"
          autoComplete="off"
          spellCheck={false}
        />
      </div>
      {error && <div className="banner banner-red">{error}</div>}
      <div className="flex justify-end gap-2">
        <button type="button" className="btn" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        <button type="button" className="btn btn-primary" onClick={() => void save()} disabled={busy}>
          <LockKeyhole size={12} />
          {busy ? 'encrypting…' : 'encrypt & attach'}
        </button>
      </div>
    </Dialog>
  )
}
