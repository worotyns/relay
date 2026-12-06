import 'fake-indexeddb/auto'
import { describe, expect, it } from 'vitest'
import { clearDraft, getDraft, saveDraft } from './db'

describe('IndexedDB draft persistence', () => {
  it('stores one draft per Space and restores it', async () => {
    await saveDraft('general', 'half-written post')
    const draft = await getDraft('general')
    expect(draft?.content).toBe('half-written post')
    expect(draft?.space).toBe('general')
  })

  it('keeps drafts separate per Space', async () => {
    await saveDraft('alpha', 'alpha draft')
    await saveDraft('beta', 'beta draft')
    expect((await getDraft('alpha'))?.content).toBe('alpha draft')
    expect((await getDraft('beta'))?.content).toBe('beta draft')
  })

  it('clears a draft when content is empty or explicitly cleared', async () => {
    await saveDraft('gamma', 'temporary')
    await saveDraft('gamma', '')
    expect(await getDraft('gamma')).toBeUndefined()

    await saveDraft('delta', 'another')
    await clearDraft('delta')
    expect(await getDraft('delta')).toBeUndefined()
  })
})
