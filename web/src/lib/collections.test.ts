import { describe, expect, it } from 'vitest'
import {
  displayValue,
  draftToItem,
  emptyItemDraft,
  fieldKind,
  itemToDraft,
  schemaProperties,
} from './collections'
import type { JsonSchema } from './types'

const schema: JsonSchema = {
  type: 'object',
  properties: {
    name: { type: 'string' },
    status: { type: 'string', enum: ['open', 'done'] },
    date: { type: 'string', format: 'date' },
    active: { type: 'boolean' },
    amount: { type: 'number' },
    count: { type: 'integer' },
    nested: { type: 'object', properties: { x: { type: 'string' } } },
    broken: 'not-a-schema',
  },
}

describe('schemaProperties', () => {
  it('returns simple property entries sorted by name', () => {
    const fields = schemaProperties(schema)
    expect(fields.map(([key]) => key)).toEqual([
      'active',
      'amount',
      'count',
      'date',
      'name',
      'nested',
      'status',
    ])
    expect(fields.find(([key]) => key === 'status')?.[1].enum).toEqual(['open', 'done'])
  })

  it('handles missing and malformed schemas', () => {
    expect(schemaProperties(undefined)).toEqual([])
    expect(schemaProperties({ properties: [] } as unknown as JsonSchema)).toEqual([])
  })
})

describe('fieldKind', () => {
  it('classifies generated field controls', () => {
    expect(fieldKind({ type: 'string', enum: ['a'] })).toBe('enum')
    expect(fieldKind({ type: 'string', format: 'date' })).toBe('date')
    expect(fieldKind({ type: 'boolean' })).toBe('boolean')
    expect(fieldKind({ type: 'number' })).toBe('number')
    expect(fieldKind({ type: 'integer' })).toBe('integer')
    expect(fieldKind({ type: 'string' })).toBe('string')
    expect(fieldKind({ type: 'object' })).toBe('other')
  })
})

describe('item drafts', () => {
  it('round-trips simple values and omits blanks', () => {
    const fields = schemaProperties(schema)
    const draft = emptyItemDraft(fields)
    draft.name = 'Anna'
    draft.status = 'open'
    draft.active = 'true'
    draft.amount = '1200.5'
    draft.count = '3'
    const result = draftToItem(fields, draft)
    expect(result.error).toBeUndefined()
    expect(result.item).toMatchObject({
      name: 'Anna',
      status: 'open',
      active: true,
      amount: 1200.5,
      count: 3,
    })
    expect(result.item).not.toHaveProperty('date')
    expect(itemToDraft(fields, result.item!).name).toBe('Anna')
  })

  it('reports invalid numbers and displays values safely', () => {
    const fields = schemaProperties(schema)
    const draft = emptyItemDraft(fields)
    draft.amount = 'nope'
    expect(draftToItem(fields, draft).error).toContain('amount')
    expect(displayValue(null)).toBe('')
    expect(displayValue(true)).toBe('true')
    expect(displayValue(['a'])).toBe('["a"]')
  })
})
