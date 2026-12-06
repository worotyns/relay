import { useRef, useState, type ChangeEvent, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, KeyRound, Lock, Plus, ShieldCheck, Trash2, Upload } from 'lucide-react'
import { useAuth } from '../../app/AuthContext'
import { useUI } from '../../app/UIContext'
import { useVault } from '../../app/VaultContext'
import { api, ApiError, errorMessage } from '../../lib/api'
import type { Page, PublicKey } from '../../lib/types'
import {
  armoredPublicKey,
  generateVaultKey,
  importVaultKey,
  shortFingerprint,
  verifyPassphrase,
} from '../../lib/vaultCrypto'
import { absoluteTime } from '../../lib/utils'
import { ConfirmDialog, Dialog } from '../Dialog'

export function KeyPanel() {
  const { user } = useAuth()
  const { toast } = useUI()
  const { stored, storedLoaded, key, fingerprint, unlock, lock, adoptKey, clearLocalKey } = useVault()
  const queryClient = useQueryClient()
  const keysQuery = useQuery({
    queryKey: ['keys'],
    queryFn: () => api.get<Page<PublicKey>>('/keys'),
  })

  const [mode, setMode] = useState<'none' | 'generate' | 'import'>('none')
  const [passphrase, setPassphrase] = useState('')
  const [confirm, setConfirm] = useState('')
  const [unlockPass, setUnlockPass] = useState('')
  const [importArmored, setImportArmored] = useState('')
  const [importName, setImportName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [exportOpen, setExportOpen] = useState(false)
  const [exportPass, setExportPass] = useState('')
  const [exportBusy, setExportBusy] = useState(false)
  const [confirmWipe, setConfirmWipe] = useState(false)
  const [confirmRevoke, setConfirmRevoke] = useState<PublicKey | null>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const register = async (armoredPublic: string, fp: string, label: string) => {
    try {
      await api.post('/keys', { public_key_armored: armoredPublic, fingerprint: fp, label })
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 409)) throw err
    }
    await queryClient.invalidateQueries({ queryKey: ['keys'] })
    await queryClient.invalidateQueries({ queryKey: ['vault-recipients'] })
  }

  const generate = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    if (passphrase.length < 8) {
      setError('Passphrase must be at least 8 characters.')
      return
    }
    if (passphrase !== confirm) {
      setError('Passphrases do not match.')
      return
    }
    setBusy(true)
    try {
      const generated = await generateVaultKey(
        user?.display_name ?? 'Relay user',
        `${user?.username ?? 'relay'}@relay.local`,
        passphrase,
      )
      await adoptKey({
        armored: generated.armoredPrivate,
        fingerprint: generated.fingerprint,
        privateKey: generated.privateKey,
      })
      await register(
        generated.armoredPublic,
        generated.fingerprint,
        `Relay key · ${new Date().toISOString().slice(0, 10)}`,
      )
      setMode('none')
      setPassphrase('')
      setConfirm('')
      toast('Key generated and registered.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const importKey = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      if (!importArmored.includes('BEGIN PGP PRIVATE KEY BLOCK')) {
        throw new Error('Choose an armored OpenPGP private key (.asc).')
      }
      const imported = await importVaultKey(importArmored, passphrase)
      await adoptKey({
        armored: imported.armoredPrivate,
        fingerprint: imported.fingerprint,
        privateKey: imported.privateKey,
      })
      await register(imported.armoredPublic, imported.fingerprint, importName.trim() || 'Imported key')
      setMode('none')
      setImportArmored('')
      setImportName('')
      setPassphrase('')
      setConfirm('')
      toast('Key imported, protected and registered.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const onFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    if (!file) return
    try {
      setImportArmored(await file.text())
      setImportName(file.name.replace(/\.asc$/i, ''))
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const doUnlock = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      await unlock(unlockPass)
      setUnlockPass('')
      toast('Vault unlocked for 15 minutes of activity.', 'success')
    } catch {
      setError('Could not unlock. Check the passphrase and try again.')
    } finally {
      setBusy(false)
    }
  }

  const exportKey = async (event: FormEvent) => {
    event.preventDefault()
    if (!stored) return
    setExportBusy(true)
    setError(null)
    try {
      const ok = await verifyPassphrase(stored.armored, exportPass)
      if (!ok) {
        setError('Wrong passphrase.')
        return
      }
      const blob = new Blob([stored.armored], { type: 'application/pgp-keys' })
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = `relay-private-${stored.fingerprint.slice(0, 8)}.asc`
      anchor.click()
      URL.revokeObjectURL(url)
      setExportOpen(false)
      setExportPass('')
      toast('Encrypted private key exported.')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setExportBusy(false)
    }
  }

  const registerCurrent = async () => {
    if (!key) return
    setError(null)
    try {
      await register(armoredPublicKey(key), fingerprint ?? '', 'Current device key')
      toast('Public key registered.', 'success')
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const revoke = async () => {
    if (!confirmRevoke) return
    setError(null)
    try {
      await api.del(`/keys/${confirmRevoke.id}`)
      await queryClient.invalidateQueries({ queryKey: ['keys'] })
      await queryClient.invalidateQueries({ queryKey: ['vault-recipients'] })
      if (confirmRevoke.fingerprint === fingerprint) lock()
      setConfirmRevoke(null)
      toast('Public key revoked. New revisions exclude it.')
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const wipe = async () => {
    await clearLocalKey()
    setConfirmWipe(false)
    toast('Private key removed from this browser.')
  }

  if (!storedLoaded) {
    return <div className="text-[11px] text-faint">loading key…</div>
  }

  return (
    <div className="stack-12" id="vault-keys">
      {!stored && mode === 'none' && (
        <div className="notice">
          <div className="mb-2 text-yellow">No private key on this device.</div>
          <p className="mb-2 text-[11px]">
            Generate a curve25519 key or import an armored private key. The private key is stored in this
            browser, encrypted with your passphrase. The server only receives your public key.
          </p>
          <div className="flex gap-2">
            <button type="button" className="btn btn-primary" onClick={() => setMode('generate')}>
              <Plus size={13} />
              Generate key
            </button>
            <button type="button" className="btn" onClick={() => setMode('import')}>
              <Upload size={13} />
              Import key
            </button>
          </div>
        </div>
      )}

      {!stored && mode === 'generate' && (
        <form onSubmit={generate} className="notice">
          <div className="mb-2 text-yellow">Generate a Vault key</div>
          <div className="field">
            <label htmlFor="vault-pass">Passphrase</label>
            <input
              id="vault-pass"
              type="password"
              value={passphrase}
              onChange={(e) => setPassphrase(e.target.value)}
              minLength={8}
              required
              autoComplete="new-password"
            />
          </div>
          <div className="field">
            <label htmlFor="vault-pass-confirm">Confirm passphrase</label>
            <input
              id="vault-pass-confirm"
              type="password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
              minLength={8}
              required
              autoComplete="new-password"
            />
            <span className="field-help">At least 8 characters. There is no recovery if you lose it.</span>
          </div>
          <div className="flex gap-2">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'generating…' : 'Generate curve25519 key'}
            </button>
            <button type="button" className="btn" onClick={() => setMode('none')} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {!stored && mode === 'import' && (
        <form onSubmit={importKey} className="notice">
          <div className="mb-2 text-yellow">Import an armored private key</div>
          <div className="field">
            <label htmlFor="vault-import-file">Private key file</label>
            <input id="vault-import-file" ref={fileRef} type="file" accept=".asc,.pgp,text/plain" onChange={(e) => void onFile(e)} />
            {importArmored && <span className="field-help">Key loaded ({importArmored.length.toLocaleString()} chars).</span>}
          </div>
          <div className="field">
            <label htmlFor="vault-import-pass">Passphrase</label>
            <input
              id="vault-import-pass"
              type="password"
              value={passphrase}
              onChange={(e) => setPassphrase(e.target.value)}
              minLength={8}
              required
              placeholder="Unlocks the imported key and protects it here"
              autoComplete="current-password"
            />
          </div>
          <div className="flex gap-2">
            <button type="submit" className="btn btn-primary" disabled={busy || !importArmored}>
              {busy ? 'importing…' : 'Import key'}
            </button>
            <button type="button" className="btn" onClick={() => setMode('none')} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {stored && !key && (
        <form onSubmit={doUnlock} className="notice">
          <div className="mb-1 text-yellow">Vault locked</div>
          <p className="mb-2 text-[11px] text-muted">
            Private key {fingerprint ? shortFingerprint(fingerprint) : ''} is stored on this device.
          </p>
          <div className="flex gap-2">
            <input
              aria-label="Vault passphrase"
              type="password"
              value={unlockPass}
              onChange={(e) => setUnlockPass(e.target.value)}
              placeholder="passphrase"
              autoComplete="current-password"
              className="h-8 flex-1 rounded border border-border bg-bg px-2 text-[12px]"
            />
            <button type="submit" className="btn btn-primary" disabled={busy || !unlockPass}>
              {busy ? 'unlocking…' : 'Unlock'}
            </button>
          </div>
          <p className="mt-1 text-[10px] text-faint">Auto-locks after 15 minutes of inactivity.</p>
        </form>
      )}

      {stored && key && (
        <div className="flex flex-wrap items-center gap-2 rounded border border-border p-2">
          <ShieldCheck size={14} className="text-green" />
          <span className="text-[11px] text-green">unlocked</span>
          <span className="key-fingerprint">{fingerprint}</span>
          <span className="flex-1" />
          <button type="button" className="btn btn-sm" onClick={lock}>
            <Lock size={12} />
            Lock
          </button>
          <button type="button" className="btn btn-sm" onClick={() => setExportOpen(true)}>
            <Download size={12} />
            Export
          </button>
          <button type="button" className="btn btn-sm" onClick={() => void registerCurrent()}>
            register public key
          </button>
          <button type="button" className="btn btn-sm btn-danger" onClick={() => setConfirmWipe(true)}>
            <Trash2 size={12} />
            wipe device key
          </button>
        </div>
      )}

      {stored && !key && (
        <div className="flex flex-wrap items-center gap-2 text-[10px] text-faint">
          <span className="key-fingerprint">key {fingerprint ? shortFingerprint(fingerprint) : 'unknown'}</span>
          <button type="button" className="btn btn-sm" onClick={() => setExportOpen(true)}>
            <Download size={12} />
            Export encrypted key
          </button>
          <button type="button" className="btn btn-sm btn-danger" onClick={() => setConfirmWipe(true)}>
            wipe device key
          </button>
        </div>
      )}

      <div>
        <div className="section-title mb-1">Registered public keys</div>
        {keysQuery.isLoading ? (
          <div className="text-[10.5px] text-faint">loading keys…</div>
        ) : (keysQuery.data?.items.length ?? 0) === 0 ? (
          <div className="text-[10.5px] text-faint">No public key registered under @{user?.username} yet.</div>
        ) : (
          keysQuery.data?.items.map((k) => (
            <div key={k.id} className="settings-row">
              <KeyRound size={13} className={k.revoked_at ? 'text-faint' : 'text-purple'} />
              <div className="settings-row-main">
                <div className="settings-row-title">
                  {k.label || 'unlabelled key'}
                  {k.revoked_at && <span className="ml-2 text-[9px] uppercase text-red">revoked</span>}
                </div>
                <div className="key-fingerprint">{k.fingerprint}</div>
                <div className="settings-row-sub">registered {absoluteTime(k.created_at)}</div>
              </div>
              {!k.revoked_at && (
                <button type="button" className="btn btn-sm btn-danger" onClick={() => setConfirmRevoke(k)}>
                  Revoke
                </button>
              )}
            </div>
          ))
        )}
      </div>

      {error && <div className="banner banner-red">{error}</div>}

      <Dialog
        open={exportOpen}
        onClose={() => setExportOpen(false)}
        title="Export private key"
        description="The exported file stays passphrase-protected."
        size="narrow"
      >
        <form onSubmit={exportKey}>
          <div className="field">
            <label htmlFor="export-pass">Passphrase</label>
            <input
              id="export-pass"
              type="password"
              value={exportPass}
              onChange={(e) => setExportPass(e.target.value)}
              required
              autoComplete="current-password"
            />
          </div>
          <div className="flex justify-end gap-2">
            <button type="button" className="btn" onClick={() => setExportOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={exportBusy || !exportPass}>
              {exportBusy ? 'verifying…' : 'Export .asc'}
            </button>
          </div>
        </form>
      </Dialog>

      <ConfirmDialog
        open={confirmWipe}
        title="Remove private key from this browser?"
        message="The encrypted private key will be deleted from IndexedDB. Without an exported copy you will lose access to notes encrypted to this key. This cannot be undone."
        confirmLabel="Wipe key"
        danger
        onConfirm={() => void wipe()}
        onCancel={() => setConfirmWipe(false)}
      />

      <ConfirmDialog
        open={Boolean(confirmRevoke)}
        title="Revoke public key?"
        message="New revisions will stop encrypting to this key. Already-downloaded ciphertext remains readable by anyone who holds the key."
        confirmLabel="Revoke key"
        danger
        onConfirm={() => void revoke()}
        onCancel={() => setConfirmRevoke(null)}
      />
    </div>
  )
}
