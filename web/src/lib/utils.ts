export function cn(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(' ')
}

/** RFC 9562 UUIDv7. Used for idempotency keys on offline posts. */
export function uuidv7(): string {
  const bytes = new Uint8Array(16)
  const ts = Date.now()
  for (let i = 0; i < 6; i++) {
    bytes[i] = Math.floor(ts / 2 ** (8 * (5 - i))) & 0xff
  }
  const rand = new Uint8Array(10)
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    crypto.getRandomValues(rand)
  } else {
    for (let i = 0; i < rand.length; i++) rand[i] = Math.floor(Math.random() * 256)
  }
  bytes.set(rand, 6)
  bytes[6] = (bytes[6] & 0x0f) | 0x70
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

export function relativeTime(iso: string, now = Date.now()): string {
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) return ''
  const diff = Math.max(0, now - then)
  const secs = Math.floor(diff / 1000)
  if (secs < 45) return 'now'
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h`
  const days = Math.floor(hours / 24)
  if (days < 7) return `${days}d`
  const d = new Date(then)
  const sameYear = d.getFullYear() === new Date(now).getFullYear()
  const month = d.toLocaleString(undefined, { month: 'short' })
  return sameYear ? `${month} ${d.getDate()}` : `${month} ${d.getDate()}, ${d.getFullYear()}`
}

export function absoluteTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export function formatCost(usd: number): string {
  if (!usd) return '$0'
  if (usd < 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(2)}`
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s`
  return `${Math.floor(ms / 60_000)}m ${Math.round((ms % 60_000) / 1000)}s`
}

export function initials(name: string): string {
  const trimmed = name.trim()
  if (!trimmed) return '?'
  const parts = trimmed.split(/[\s_-]+/).filter(Boolean)
  if (parts.length === 1) return parts[0].slice(0, 2).toLowerCase()
  return (parts[0][0] + parts[1][0]).toLowerCase()
}

export function isImage(mime: string): boolean {
  return mime.startsWith('image/')
}

export const REACTION_EMOJI: Record<string, string> = {
  heart: '♥',
  thumbsup: '👍',
  '+1': '👍',
  tada: '🎉',
  eyes: '👀',
  fire: '🔥',
  rocket: '🚀',
  check: '✅',
  white_check_mark: '✅',
  laugh: '😄',
  joy: '😂',
  thinking: '🤔',
  bug: '🐛',
  warning: '⚠️',
}

export const REACTION_CHOICES = [
  'heart',
  'thumbsup',
  'tada',
  'eyes',
  'fire',
  'rocket',
  'check',
  'laugh',
  'thinking',
  'bug',
]

export function reactionGlyph(emoji: string): string {
  return REACTION_EMOJI[emoji] ?? emoji
}

export function pluralize(n: number, singular: string, plural?: string): string {
  return `${n} ${n === 1 ? singular : (plural ?? singular + 's')}`
}

export function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === 'AbortError'
}
