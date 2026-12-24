import { describe, expect, test } from 'claude-code/testing'

import { approve } from './queue/decide'
import { fresh, one, settled, step, world } from './queue/testkit'

// Auto-approve (`/antler-auto-approve`): writes approved with nobody pressing,
// what that press may do that a person's may not, and what it never does.

const ORIGIN = { routine: 'pr-review', key: 'web#7', label: 'review #7 · 2' }
const HEAD = { argv: ['antler', 'pr', '7', '--json'], field: 'source.commit', expect: 'abc123' }

describe('an automatic press in the decide core', () => {
  test('marks what it took', async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    const f = await fresh(w)
    await approve(f.e, [1], 'auto')
    await settled(f)
    expect(f.real).toEqual(['1'])
    expect(f.submits.length + f.appends.length > 0).toBe(true)
  })

  test('on: a changed dry run goes back to waiting, marked, and nothing is sent', async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    const f = await fresh(w, { previewSeq: ['moved'] })
    await approve(f.e, [1], 'auto')
    await settled(f)
    expect(f.real).toEqual([])
    const i = w.store()[0]!
    expect(i.status).toBe('waiting')
    expect(i.rewaited).toBe(true)
    expect(i.auto).toBeUndefined()
    expect(i.preview).toBe('moved')
  })

  test("a person's changed write is marked the same", async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    const f = await fresh(w, { previewSeq: ['moved'] })
    await approve(f.e, [1], 'command')
    await settled(f)
    expect(w.store()[0]!.rewaited).toBe(true)
  })

  test('bypass: a changed dry run is sent once, as it now reads', async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    // The clock cannot take a timer, so nothing is told and the item stays to be read.
    const f = await fresh(w, { previewSeq: ['moved', 'moved again'], afterThrows: true })
    await approve(f.e, [1], 'bypass')
    await settled(f)
    expect(f.real).toEqual(['1'])
    const i = w.store()[0]!
    expect(i.status).toBe('sent')
    expect(i.auto).toBe('bypass')
    expect(i.changed).toBe(true)
    expect(i.preview).toBe('moved')
  })

  test('bypass: a dry run that now fails is not sent', async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    const f = await fresh(w, { previewSeq: ['409 closed'], previewExit: 1, afterThrows: true })
    await approve(f.e, [1], 'bypass')
    await settled(f)
    expect(f.real).toEqual([])
    const i = w.store()[0]!
    expect(i.status).toBe('failed')
    expect(i.outcome).toContain('NOT SENT — its dry run now fails')
    expect(i.outcome).toContain('409 closed')
  })

  test('bypass: a chain step that changed is sent and the next one runs', async (_$, on) => {
    const w = world(on, { queue: [one(4, { steps: [step(1), step(2)] })] })
    const f = await fresh(w, { previewSeq: ['moved', 'would comment'], afterThrows: true })
    await approve(f.e, [4], 'bypass')
    await settled(f)
    expect(f.real).toEqual(['s1', 's2'])
    const i = w.store()[0]!
    expect(i.status).toBe('sent')
    expect(i.steps!.map((s) => s.changed)).toEqual([true, undefined])
  })

  test('bypass: a chain step whose dry run now fails stops the chain', async (_$, on) => {
    const w = world(on, { queue: [one(4, { steps: [step(1), step(2)] })] })
    const f = await fresh(w, { previewSeq: ['409 closed'], previewExit: 1, afterThrows: true })
    await approve(f.e, [4], 'bypass')
    await settled(f)
    expect(f.real).toEqual([])
    expect(w.store()[0]!.steps!.map((s) => s.status)).toEqual(['failed', 'notrun'])
  })

  test('on: a chain step that changed fails the chain, as a person\'s does', async (_$, on) => {
    const w = world(on, { queue: [one(4, { steps: [step(1), step(2)] })] })
    const f = await fresh(w, { previewSeq: ['moved'], afterThrows: true })
    await approve(f.e, [4], 'auto')
    await settled(f)
    expect(f.real).toEqual([])
    expect(w.store()[0]!.status).toBe('failed')
  })

  test('bypass: a review chain whose dry run changed is still sent', async (_$, on) => {
    const w = world(on, { queue: [one(7, { origin: ORIGIN, preflight: HEAD, steps: [step(1), step(2)] })] })
    const f = await fresh(w, { previewSeq: ['moved'], afterThrows: true })
    await approve(f.e, [7], 'bypass')
    await settled(f)
    expect(f.real).toEqual(['s1', 's2'])
  })

  test('bypass: a moved head still sends nothing of a review chain', async (_$, on) => {
    const w = world(on, { queue: [one(7, { origin: ORIGIN, preflight: HEAD, steps: [step(1), step(2)] })] })
    const f = await fresh(w, { head: 'fff999', afterThrows: true })
    await approve(f.e, [7], 'bypass')
    await settled(f)
    expect(f.real).toEqual([])
    expect(w.store()[0]!.diffError).toBe(true)
  })
})
