import * as openpgp from 'openpgp'

export interface VaultAttachmentMeta {
  /** Opaque local identifier; also used as the server-side attachment filename. */
  id: string
  filename: string
  mime_type: string
  size: number
}

export interface VaultPayload {
  kind: 'relay.vault.note'
  version: 1
  title: string
  body_markdown: string
  attachments: VaultAttachmentMeta[]
}

export function emptyPayload(): VaultPayload {
  return { kind: 'relay.vault.note', version: 1, title: '', body_markdown: '', attachments: [] }
}

export function fingerprintOf(key: openpgp.PrivateKey | openpgp.PublicKey): string {
  return key.getFingerprint().toUpperCase()
}

export function shortFingerprint(fp: string): string {
  const clean = fp.toUpperCase()
  if (clean.length <= 16) return clean
  return `${clean.slice(0, 8)}…${clean.slice(-8)}`
}

export interface GeneratedKey {
  privateKey: openpgp.PrivateKey
  armoredPrivate: string
  armoredPublic: string
  fingerprint: string
}

export async function generateVaultKey(
  name: string,
  email: string,
  passphrase: string,
): Promise<GeneratedKey> {
  if (passphrase.length < 8) {
    throw new Error('Passphrase must be at least 8 characters.')
  }
  const { privateKey, publicKey } = await openpgp.generateKey({
    type: 'ecc',
    curve: 'curve25519Legacy',
    userIDs: [{ name: name || 'Relay user', email: email || 'relay@localhost' }],
    passphrase,
    format: 'armored',
  })
  const privateObj = await openpgp.readPrivateKey({ armoredKey: privateKey })
  return {
    privateKey: privateObj,
    armoredPrivate: privateKey,
    armoredPublic: publicKey,
    fingerprint: fingerprintOf(privateObj),
  }
}

export async function unlockVaultKey(
  armoredPrivate: string,
  passphrase: string,
): Promise<openpgp.PrivateKey> {
  const key = await openpgp.readPrivateKey({ armoredKey: armoredPrivate })
  if (!key.isDecrypted()) {
    if (!passphrase) throw new Error('Passphrase required.')
    return openpgp.decryptKey({ privateKey: key, passphrase })
  }
  return key
}

/**
 * Import an armored private key and protect it with the supplied passphrase
 * before it is stored in IndexedDB.
 */
export async function importVaultKey(
  armored: string,
  passphrase: string,
): Promise<{ privateKey: openpgp.PrivateKey; armoredPrivate: string; armoredPublic: string; fingerprint: string }> {
  if (passphrase.length < 8) {
    throw new Error('Choose a passphrase of at least 8 characters.')
  }
  const parsed = await openpgp.readPrivateKey({ armoredKey: armored })
  let unlocked = parsed
  if (!parsed.isDecrypted()) {
    unlocked = await openpgp.decryptKey({ privateKey: parsed, passphrase })
  }
  const protectedKey = await openpgp.encryptKey({ privateKey: unlocked, passphrase })
  return {
    privateKey: unlocked,
    armoredPrivate: protectedKey.armor(),
    armoredPublic: unlocked.toPublic().armor(),
    fingerprint: fingerprintOf(unlocked),
  }
}

export async function verifyPassphrase(armoredPrivate: string, passphrase: string): Promise<boolean> {
  try {
    await unlockVaultKey(armoredPrivate, passphrase)
    return true
  } catch {
    return false
  }
}

function toBase64(text: string): string {
  return btoa(text)
}

function fromBase64(encoded: string): string {
  return atob(encoded)
}

export async function encryptVaultPayload(
  payload: VaultPayload,
  recipientArmoredKeys: string[],
): Promise<string> {
  if (recipientArmoredKeys.length === 0) {
    throw new Error('At least one recipient key is required.')
  }
  const encryptionKeys = await Promise.all(
    recipientArmoredKeys.map(async (armored) => (await openpgp.readKey({ armoredKey: armored })) as openpgp.PublicKey),
  )
  const message = await openpgp.createMessage({ text: JSON.stringify(payload) })
  const armored = await openpgp.encrypt({
    message,
    encryptionKeys,
    format: 'armored',
  })
  return toBase64(armored)
}

export async function decryptVaultPayload(
  encryptedPayload: string,
  privateKey: openpgp.PrivateKey,
): Promise<VaultPayload> {
  let armored: string
  try {
    armored = fromBase64(encryptedPayload)
  } catch {
    // Tolerate a payload that was stored as armor without the base64 wrapper.
    armored = encryptedPayload
  }
  const message = await openpgp.readMessage({ armoredMessage: armored })
  const { data } = await openpgp.decrypt({
    message,
    decryptionKeys: privateKey,
    format: 'utf8',
  })
  const parsed = JSON.parse(String(data)) as VaultPayload
  if (parsed?.kind !== 'relay.vault.note' || parsed.version !== 1) {
    throw new Error('Unrecognised Vault document format.')
  }
  return {
    ...parsed,
    title: typeof parsed.title === 'string' ? parsed.title : '',
    body_markdown: typeof parsed.body_markdown === 'string' ? parsed.body_markdown : '',
    attachments: Array.isArray(parsed.attachments) ? parsed.attachments : [],
  }
}

export async function encryptVaultAttachment(
  bytes: Uint8Array,
  recipientArmoredKeys: string[],
): Promise<Blob> {
  if (recipientArmoredKeys.length === 0) {
    throw new Error('At least one recipient key is required.')
  }
  const encryptionKeys = await Promise.all(
    recipientArmoredKeys.map(async (armored) => (await openpgp.readKey({ armoredKey: armored })) as openpgp.PublicKey),
  )
  const message = await openpgp.createMessage({ binary: bytes })
  const armored = await openpgp.encrypt({ message, encryptionKeys, format: 'armored' })
  return new Blob([armored], { type: 'application/octet-stream' })
}

export async function decryptVaultAttachment(
  blob: Blob,
  privateKey: openpgp.PrivateKey,
): Promise<Uint8Array> {
  const armored = await blob.text()
  const message = await openpgp.readMessage({ armoredMessage: armored })
  const { data } = await openpgp.decrypt({
    message,
    decryptionKeys: privateKey,
    format: 'binary',
  })
  return data as Uint8Array
}

export function armoredPublicKey(privateKey: openpgp.PrivateKey): string {
  return privateKey.toPublic().armor()
}

export interface SecretPayload {
  kind: 'relay.post.secret'
  version: 1
  label: string
  value: string
}

/** Encrypt a post secret to every selected public key. Server stores ciphertext. */
export async function encryptPostSecret(
  payload: SecretPayload,
  recipientArmoredKeys: string[],
): Promise<string> {
  if (recipientArmoredKeys.length === 0) {
    throw new Error('At least one recipient key is required.')
  }
  const encryptionKeys = await Promise.all(
    recipientArmoredKeys.map(async (armored) => (await openpgp.readKey({ armoredKey: armored })) as openpgp.PublicKey),
  )
  const message = await openpgp.createMessage({ text: JSON.stringify(payload) })
  const armored = await openpgp.encrypt({ message, encryptionKeys, format: 'armored' })
  return toBase64(armored)
}

export async function decryptPostSecret(
  encryptedPayload: string,
  privateKey: openpgp.PrivateKey,
): Promise<SecretPayload> {
  let armored: string
  try {
    armored = fromBase64(encryptedPayload)
  } catch {
    armored = encryptedPayload
  }
  const message = await openpgp.readMessage({ armoredMessage: armored })
  const { data } = await openpgp.decrypt({
    message,
    decryptionKeys: privateKey,
    format: 'utf8',
  })
  const parsed = JSON.parse(String(data)) as SecretPayload
  if (parsed?.kind !== 'relay.post.secret' || parsed.version !== 1) {
    throw new Error('Unrecognised secret format.')
  }
  return {
    kind: 'relay.post.secret',
    version: 1,
    label: typeof parsed.label === 'string' ? parsed.label : '',
    value: typeof parsed.value === 'string' ? parsed.value : '',
  }
}
