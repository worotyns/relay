const LAST_SPACE_KEY = 'relay:last-space'
const DEV_MODE_KEY = 'relay:dev-mode'

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch {
    // Storage may be unavailable (private mode); navigation still works.
  }
}

export function getLastSpace(): string | null {
  return read(LAST_SPACE_KEY)
}

export function setLastSpace(slug: string): void {
  write(LAST_SPACE_KEY, slug)
}

export function getCachedDevMode(): boolean {
  return read(DEV_MODE_KEY) === '1'
}

export function setCachedDevMode(value: boolean): void {
  write(DEV_MODE_KEY, value ? '1' : null)
}
