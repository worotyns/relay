import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Copy, Eye, EyeOff, LockKeyhole, ShieldCheck, Trash2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { useVault } from '../app/VaultContext'
import { api, errorMessage } from '../lib/api'
import type { Post, PostSecret } from '../lib/types'
import { decryptPostSecret, type SecretPayload } from '../lib/vaultCrypto'
import { ConfirmDialog } from './Dialog'

interface PostSecretsProps {
  post: Post
  canManage: boolean
}

export function PostSecrets({ post, canManage }: PostSecretsProps) {
  const { user } = useAuth()
  const { toast } = useUI()
  const { key, stored } = useVault()
  const queryClient = useQueryClient()
  const [revealed, setRevealed] = useState<Record<string, SecretPayload>>({})
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<PostSecret | null>(null)

  useEffect(() => {
    if (!key) setRevealed({})
  }, [key])

  const secrets = post.secrets ?? []
  if (secrets.length === 0) return null

  const reveal = async (secret: PostSecret) => {
    if (!key) {
      toast('Unlock a Vault key to reveal this secret.', 'error')
      return
    }
    setBusy(secret.id)
    setError(null)
    try {
      const full = await api.get<PostSecret>(`/secrets/${secret.id}`)
      if (!full.encrypted_payload) throw new Error('Missing ciphertext.')
      const payload = await decryptPostSecret(full.encrypted_payload, key)
      setRevealed((prev) => ({ ...prev, [secret.id]: payload }))
    } catch {
      setError('Could not decrypt this secret with the current Vault key.')
    } finally {
      setBusy(null)
    }
  }

  const remove = async (secret: PostSecret) => {
    try {
      await api.del(`/secrets/${secret.id}`)
      setConfirmDelete(null)
      setRevealed((prev) => {
        const next = { ...prev }
        delete next[secret.id]
        return next
      })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      await queryClient.invalidateQueries({ queryKey: ['thread', post.id] })
      toast('Secret deleted.')
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const canDelete = (secret: PostSecret) =>
    canManage || Boolean(user && (secret.created_by.id === user.id || post.author.id === user.id))

  return (
    <div className="post-secrets">
      {secrets.map((secret) => {
        const payload = revealed[secret.id]
        return (
          <div key={secret.id} className="secret-card" data-revealed={payload ? 'true' : 'false'}>
            <div className="secret-card-head">
              {payload ? <ShieldCheck size={13} className="text-green" /> : <LockKeyhole size={13} className="text-purple" />}
              <span className="text-[11px] text-fg">{payload ? payload.label : 'encrypted secret'}</span>
              <span className="text-[9.5px] text-faint">
                {secret.recipient_count} key{secret.recipient_count === 1 ? '' : 's'} · @{secret.created_by.username}
              </span>
              <span className="flex-1" />
              {payload ? (
                <>
                  <button
                    type="button"
                    className="btn btn-icon btn-sm"
                    onClick={() => void navigator.clipboard?.writeText(payload.value).then(() => toast('Secret copied.', 'success'))}
                    aria-label="Copy secret"
                  >
                    <Copy size={12} />
                  </button>
                  <button
                    type="button"
                    className="btn btn-icon btn-sm"
                    onClick={() =>
                      setRevealed((prev) => {
                        const next = { ...prev }
                        delete next[secret.id]
                        return next
                      })
                    }
                    aria-label="Hide secret"
                  >
                    <EyeOff size={12} />
                  </button>
                </>
              ) : key ? (
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => void reveal(secret)}
                  disabled={busy === secret.id}
                >
                  <Eye size={12} />
                  {busy === secret.id ? 'decrypting…' : 'reveal'}
                </button>
              ) : (
                <Link to={`/s/${post.space.slug}/vault`} className="btn btn-sm">
                  <LockKeyhole size={12} />
                  {stored ? 'unlock Vault' : 'set up Vault key'}
                </Link>
              )}
              {canDelete(secret) && (
                <button
                  type="button"
                  className="btn btn-icon btn-sm text-red"
                  onClick={() => setConfirmDelete(secret)}
                  aria-label="Delete secret"
                >
                  <Trash2 size={12} />
                </button>
              )}
            </div>
            {payload && <pre className="secret-value">{payload.value}</pre>}
          </div>
        )
      })}
      {error && <div className="mt-1 text-[10px] text-red">{error}</div>}
      <ConfirmDialog
        open={Boolean(confirmDelete)}
        title="Delete secret?"
        message="The ciphertext will be removed from Relay. Copies already revealed elsewhere cannot be recalled."
        confirmLabel="Delete"
        danger
        onConfirm={() => confirmDelete && void remove(confirmDelete)}
        onCancel={() => setConfirmDelete(null)}
      />
    </div>
  )
}
