# Shared OpenPGP Vault

Each Space has one shared Vault. Documents are encrypted **client-side** with
OpenPGP.js. The server stores ciphertext and non-sensitive metadata. There is no
server-side decryption endpoint and no `vault:decrypt` scope.

## Keys

- A user may register one or more public keys (`user_public_keys`).
- Private keys live only in the browser (IndexedDB) or user-controlled exports.
- Generation: curve25519, passphrase-protected private key, armored export.
- Unlock: passphrase derives access to the private key in memory; auto-lock after
  15 minutes of inactivity, on logout, and on tab close.
- Import/export: armored private key file. Export requires the passphrase.
- Revocation: mark `revoked_at`; revocation is visible to other clients and new
  encryptions exclude the key. Historical ciphertext remains decryptable by that key.
- Replacement: register a new key, revoke the old one, optionally re-encrypt documents.

The server never receives: plaintext titles, plaintext bodies, filenames, private keys,
passphrases or decrypted attachments.

## Encryption format

- OpenPGP message, armored, then base64 (`encryption_version = "openpgp-v1"`).
- Payload plaintext is JSON:

```json
{
  "kind": "relay.vault.note",
  "version": 1,
  "title": "Incident 2026-12-04",
  "body_markdown": "…",
  "attachments": [
    { "id": "local-uuid", "filename": "diagram.png", "mime_type": "image/png", "size": 1234 }
  ]
}
```

- Encryption: `openpgp.encrypt` with all active recipient public keys, `format:
  'armored'`, message integrity protected. No custom crypto.
- Attachments are encrypted separately with the same recipient set before upload;
  randomized storage keys; downloaded only through an authenticated ciphertext stream.
- Recipients are recorded per revision (`vault_recipients`) as fingerprints only.

## Revision flow

1. Client reads the note with `GET /vault/notes/:id` (metadata + current revision).
2. Edits plaintext locally.
3. Re-encrypts to the current recipient set.
4. `PUT /vault/notes/:id { encrypted_payload, recipients, base_revision }`.
5. Server rejects with `409` if `base_revision` is stale (optimistic concurrency).
6. Server appends a revision, updates the note pointer, records recipients and an audit
   event, broadcasts `vault.updated` (no content).

Adding a recipient requires an authorized client to decrypt and re-encrypt (new
revision). Removing a recipient prevents future revisions from being readable by them
but cannot revoke copies already downloaded. Both facts are shown in the UI.

## Authorization

- Vault list/read/write requires Space membership (`admin` or `member`).
- Read-only members and non-members do not see Vault routes or events.
- Agents never access Vault.
- Attachments require authentication + Space membership; no permanent public URLs.
- Server validates size (8 MB), revision monotonicity, recipients are registered
  fingerprints, and payload size limits. It cannot validate plaintext.

## UI

Route `/s/:slug/vault`:

- Header: `vault · #space`, lock status, key fingerprint (short), "Unlock"/"Lock".
- List: decrypted title, updated, revision, recipient count, encryption badge.
- Locked: titles show `encrypted document` and a lock icon; metadata remains visible.
- Editor: title, Markdown body, attachments, recipients picker (active keys, excluding
  revoked), save (creates revision), delete.
- Key screen: generate, import, export, register public key, revoke, replace.
- First use in a Space: if the user has no key, prompt to generate or import before
  creating content.

## Limitations (must be shown in-product)

- Lost private keys cannot be recovered by the server or other users.
- Removing a recipient does not revoke already-downloaded documents.
- An XSS vulnerability can compromise an unlocked key in the browser.
- A malicious server administrator who can replace frontend JavaScript can attempt to
  capture plaintext or keys; mitigations are CSP, dependency auditing, signed releases
  and verifiable builds.

## Post secrets

A post can carry one or more encrypted secrets (`post_secrets`):

- The client encrypts `{ kind: "relay.post.secret", label, value }` to the active
  OpenPGP keys of the Space (same recipient set as the Vault).
- `POST /posts/:id/secrets` stores ciphertext and recipient fingerprints only.
- Post/thread JSON includes secret **metadata** (id, creator, recipient count), never
  ciphertext. `GET /secrets/:id` returns ciphertext to Space members; decryption happens
  in the browser on reveal.
- Read-only members, non-members and agents cannot fetch ciphertext.
- `DELETE /secrets/:id` is allowed for the creator, the post author, a Space admin or an
  instance admin.
- Adding a new member does not automatically re-encrypt existing post secrets. The same
  re-encryption caveats as Vault notes apply.
- Staged secrets are encrypted in the composer before the post exists and uploaded
  immediately after post creation; they are not queued offline.

## Testing

Use synthetic keys and documents only. Cover: generation, encrypt/decrypt, multiple
recipients, unauthorized recipient cannot decrypt, attachment round trip, revocation
behavior, stale revision conflict, and that the API response contains no plaintext.
