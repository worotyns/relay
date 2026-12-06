import type { JsonSchema } from './types'

export type SchemaField = [string, Record<string, unknown>]

export function schemaProperties(schema: JsonSchema | undefined): SchemaField[] {
  const props = schema?.properties
  if (!props || typeof props !== 'object' || Array.isArray(props)) return []
  return Object.entries(props as Record<string, unknown>)
    .filter(
      (entry): entry is SchemaField =>
        Boolean(entry[1]) && typeof entry[1] === 'object' && !Array.isArray(entry[1]),
    )
    .sort(([a], [b]) => a.localeCompare(b))
}

export type FieldKind = 'enum' | 'date' | 'boolean' | 'number' | 'integer' | 'string' | 'other'

export function fieldKind(field: Record<string, unknown>): FieldKind {
  const values = field.enum
  if (Array.isArray(values) && values.length > 0 && values.every((v) => typeof v === 'string')) {
    return 'enum'
  }
  const type = field.type
  if (type === 'boolean') return 'boolean'
  if (type === 'number') return 'number'
  if (type === 'integer') return 'integer'
  if (type === 'string') return field.format === 'date' ? 'date' : 'string'
  return 'other'
}

export function displayValue(value: unknown): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'boolean') return value ? 'true' : 'false'
  if (typeof value === 'string') return value
  if (typeof value === 'number') return String(value)
  return JSON.stringify(value)
}

export function emptyItemDraft(fields: SchemaField[]): Record<string, string> {
  const draft: Record<string, string> = {}
  for (const [key, field] of fields) {
    draft[key] = fieldKind(field) === 'boolean' ? 'false' : ''
  }
  return draft
}

export function itemToDraft(fields: SchemaField[], item: Record<string, unknown>): Record<string, string> {
  const draft = emptyItemDraft(fields)
  for (const [key] of fields) {
    if (key in item) draft[key] = displayValue(item[key])
  }
  return draft
}

export function draftToItem(
  fields: SchemaField[],
  draft: Record<string, string>,
): { item?: Record<string, unknown>; error?: string } {
  const item: Record<string, unknown> = {}
  for (const [key, field] of fields) {
    const kind = fieldKind(field)
    const raw = draft[key] ?? ''
    if (kind === 'boolean') {
      item[key] = raw === 'true'
      continue
    }
    if (!raw.trim()) continue
    if (kind === 'number' || kind === 'integer') {
      const num = Number(raw)
      if (!Number.isFinite(num)) return { error: `${key} must be a number.` }
      item[key] = kind === 'integer' ? Math.trunc(num) : num
    } else {
      item[key] = raw
    }
  }
  return { item }
}
