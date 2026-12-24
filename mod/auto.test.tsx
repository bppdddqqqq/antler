import { describe, expect, test } from 'claude-code/testing'

import { approve } from './queue/decide'
import { toldRows } from './queue/model'
import { kindOf, outcomeMessage } from './queue/outcome'
import { decidedText } from './queue/summary'
import { fresh, one, settled, step, world } from './queue/testkit'
import type { Item, Told } from './types'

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

describe('what an automatic round tells', () => {
  const sent = (id: number, o: Partial<Item> = {}) => one(id, { status: 'sent', outcome: 'done', ...o })

  test('it is never quiet', () => {
    expect(kindOf([sent(1)])).toBe('quiet')
    expect(kindOf([sent(1, { auto: 'auto' })])).toBe('continue')
    expect(kindOf([sent(1, { auto: 'bypass' }), one(2, { status: 'failed', auto: 'bypass' })])).toBe('act')
  })

  test('the message says it was approved automatically, and at which level', () => {
    expect(outcomeMessage([sent(1, { auto: 'auto' })]).split('\n')[2])
      .toBe('Approved automatically (/antler-auto-approve on), not one by one by the person: #1.')
    expect(outcomeMessage([sent(1, { auto: 'bypass' }), sent(2, { auto: 'bypass' }), sent(3)]).split('\n')[2])
      .toBe('Approved automatically (/antler-auto-approve bypass), not one by one by the person: #1 #2.')
    expect(outcomeMessage([sent(1)])).not.toContain('automatically')
  })

  test('a write sent on a changed dry run is said to have changed', () => {
    expect(outcomeMessage([sent(1, { auto: 'bypass', changed: true })])).toContain('#1 sent: antler pr comment 1 (its dry run had changed; sent as it then read)')
    const chain = sent(4, { auto: 'bypass', steps: [step(1, { status: 'sent', outcome: 'done', changed: true }), step(2, { status: 'sent', outcome: 'done' })] })
    const lines = outcomeMessage([chain]).split('\n')
    expect(lines.find((l) => l.includes('#4.1'))).toContain('its dry run had changed')
    expect(lines.find((l) => l.includes('#4.2'))).not.toContain('its dry run had changed')
  })

  test('the card head says it', () => {
    const row = (id: number, o: Partial<Told> = {}): Told => ({ id, status: 'sent', title: `Pr comment ${id}`, line: 'done', timedOut: false, ...o })
    const head = (rows: Told[]) => decidedText(rows).split('\n')[0]
    expect(head([row(1, { auto: 'auto' }), row(2, { auto: 'auto' })])).toBe('antler · 2 auto-approved')
    expect(head([row(1, { auto: 'bypass' }), row(2, { auto: 'bypass' })])).toBe('antler · 2 bypassed')
    expect(head([row(1, { auto: 'auto' }), row(2)])).toBe('antler · 2 decisions')
    expect(head([row(1)])).toBe('antler · 1 decision')
    expect(decidedText([row(1, { auto: 'bypass', changed: true })])).toContain('(changed before it was sent)')
  })

  test('the record a card is drawn from carries it', async (_$, on) => {
    const w = world(on)
    const rows = await toldRows(w.engine, [sent(1, { auto: 'bypass', changed: true }), sent(2)])
    expect(rows[0]).toMatchObject({ id: 1, auto: 'bypass', changed: true })
    expect('auto' in rows[1]!).toBe(false)
  })

  test('it is submitted, which wakes the agent, not appended', async (_$, on) => {
    const w = world(on, { queue: [one(1)] })
    const f = await fresh(w)
    await approve(f.e, [1], 'auto')
    await settled(f)
    expect(f.submits.length).toBe(1)
    expect(f.appends.length).toBe(0)
  })
})
