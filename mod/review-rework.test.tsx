import { describe, expect, test } from 'claude-code/testing'

import { forgetBinary } from './queue/cli'
import { approve, deny, dismiss, idle, maybeDeliver, resetForTests, setRoutineSink, strike } from './queue/decide'
import { dropPending } from './queue/model'
import type { Item } from './queue/model'
import { CWD, one, start, step, world } from './queue/testkit'
import { reviewSink } from './review/outcome'
import { historyPath, logPath, markerPath, notesPath, retryPath, reworkPath, statePath } from './review/paths'
import { prReviewRoutine } from './review/routine'
import { STALE_MS } from './review/store'
import type { HistoryRow, ReviewState } from './review/store'
import {
  BATCH, CHAIN_ITEM, H1, H2, HOME, KEY, LATEST, NOW, ORG, ROOT, S, THREADS,
  entryOf, rig, round,
} from './review/testkit'
import { tick } from './review/tick'

// What happens to a review chain once the person has decided it: every
// comment's outcome recorded in the PR's history, and what the person struck,
// denied or the server refused sent back to the reviewer, verified and queued
// again; what failed to send queued again as it was.
//
// The decisions are made in this file's own copy of the queue's decide core,
// on the rig's engine (`review/testkit`), and the outcome handed to the sink
// as the queue's delivery hands it: the plugin's hooks run a copy of the
// module of their own, which a sink set here never reaches. The last test
// drives the plugin's own copy instead, through its session.start.

const rework = (n: number) => reworkPath(ROOT, ORG, 'web', '7', n)
const retry = (n: number) => retryPath(ROOT, ORG, 'web', '7', n)
const NOTES = notesPath(ROOT, ORG, 'web', '7')

// The reviewer's rework: one replacement, and the summary rewritten.
const REWORK = {
  summary: 'Rewritten summary.',
  mergeOrder: null,
  findings: [{ tag: 'important', side: false, file: 'src/a.ts', line: 4, lineType: 'ADDED', replyTo: null, text: '⚠️[important] z', evidence: 'src/a.ts:4' }],
  dropped: [{ text: '🚫[blocker] x', reason: 'the check is upstream' }],
}

type Rig = Awaited<ReturnType<typeof rig>>

// The person decides in the pane; the outcome then reaches the routine's sink
// as delivery would hand it over once the runner is idle. What the sink was
// handed is kept, to hand it over a second time.
async function decided(r: Rig, act: () => Promise<unknown>, handed: Item[][] = []): Promise<void> {
  setRoutineSink(async (items) => {
    handed.push(items)
    await reviewSink(r.e, items)
  })
  await act()
  await idle()
  await maybeDeliver(r.e)
}

const history = (r: Rig): HistoryRow[] =>
  (r.disk[historyPath(ROOT, ORG, 'web', '7')] ?? '').split('\n').filter((l) => l !== '').map((l) => JSON.parse(l) as HistoryRow)

describe('rework', () => {
  test('struck comments go back to the same reviewer with the reasons; the replacements are verified and queued', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}), wake: () => ({ batch: REWORK }) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    const reviewer = r.spawns[0]!.agentId
    // The inline comment (step 3) struck, which holds the summary; the reply approved.
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'the null check is upstream, in parse()')
      await approve(r.e, [first.id], 'command')
    })
    expect(r.w.real.map((x) => x.stdin)).toEqual(['❕[nit] y'])
    expect(r.file(rework(1))).toEqual({
      head: H1, round: 1,
      items: [
        { finding: 'summary', reason: 'held for rework', why: 'held' },
        { finding: 0, reason: 'the null check is upstream, in parse()', why: 'struck' },
      ],
    })
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: first.id, status: 'decided' } })

    await tick(r.e, S, ORG)
    // The same reviewer, woken, told what was struck and why, and where to write.
    expect(r.sends.map((s) => s.agentId)).toEqual([reviewer])
    const text = r.sends[0]!.text
    expect(text).toStartWith('Rework needed:')
    expect(text).toContain('the null check is upstream, in parse()')
    expect(text).toContain('the summary')
    expect(text).toContain(`${round(2)}/batch.json`)
    // While it reworks, the gate lets it write the new round's batch and its notes, nothing else.
    expect(r.sends[0]!.ctx).toMatchObject({ writeFiles: [`${round(2)}/batch.json`, NOTES], writeDir: '' })
    // No second reviewer: a fresh verifier checks the rework, in its own round.
    expect(r.spawns.map((s) => [s.role, s.vars.round])).toEqual([['reviewer', '1'], ['verifier', '1'], ['verifier', '2']])
    expect(r.file(`${round(2)}/range.json`)).toMatchObject({ head: H1, rework: { of: 1 } })
    // The replacement and the rewritten summary, queued as a chain of their own.
    const queued = r.w.queue()
    expect(queued.map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(queued[0]!.steps?.map((s) => s.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.entry()).toMatchObject({
      round: 2, decidedHead: H1, reworks: 1, reworkHead: H1, agentId: reviewer,
      chain: { itemId: queued[0]!.id, status: 'waiting', head: H1, round: 2 },
    })
    expect(r.entry()?.inflight).toBeUndefined()
    // Said where the person is, as it starts and as it ends.
    expect(r.transcript.slice(-3)).toEqual([
      'PR review: reworking web #7: what round 1 sent back',
      'PR review: web #7 (rework) queued with 2 comments → /antler-queue',
      'PR review: pass done: 1 queued → /antler-queue.',
    ])
    // Handled: round 1's rework reads as none.
    expect(r.disk[rework(1)]).toBe('null\n')
    // The verifier is let go; the reviewer stays gated, for another rework.
    expect(Object.keys(await r.agents())).toEqual([reviewer])
    setRoutineSink(undefined)
  })

  test('a rework that meets the server down says so where the person is, and the tick stops', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { wake: () => ({ batch: REWORK, then: () => { r.server.offline = true } }) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'the null check is upstream, in parse()')
      await approve(r.e, [first.id], 'command')
    })
    r.transcript.length = 0
    await tick(r.e, S, ORG)
    // No place in a pass: a rework is owed work, not one of discovery's.
    expect(r.transcript).toEqual([
      'PR review: reworking web #7: what round 1 sent back',
      'PR review: web #7 (rework): offline, so nothing was queued and the pass stopped',
      'PR review: pass stopped offline.',
    ])
    setRoutineSink(undefined)
  })

  test('a deny reworks the whole review', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}), wake: () => ({ batch: REWORK }) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, () => deny(r.e, [first.id], 'wrong approach: this belongs in the service layer'))
    expect(r.w.real).toEqual([])
    const why = 'wrong approach: this belongs in the service layer'
    expect(r.file(rework(1))).toEqual({
      head: H1, round: 1,
      items: [{ finding: 'summary', reason: why, why: 'denied' }, { finding: 1, reason: why, why: 'denied' }, { finding: 0, reason: why, why: 'denied' }],
    })
    expect(history(r).map((h) => [h.finding, h.outcome, h.reason])).toEqual([['summary', 'denied', why], [1, 'denied', why], [0, 'denied', why]])
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { status: 'decided' } })

    await tick(r.e, S, ORG)
    const text = r.sends[0]!.text
    expect(text).toStartWith('Rework needed:')
    expect(text).toContain(why)
    // Every item of it goes back: the summary and both comments.
    expect(text).toContain('the summary')
    expect(text).toContain('🚫[blocker] x')
    expect(text).toContain('❕[nit] y')
    expect(r.w.queue()[0]!.steps?.map((s) => s.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.entry()).toMatchObject({ round: 2, reworks: 1, chain: { round: 2, status: 'waiting' } })
    setRoutineSink(undefined)
  })

  test('a dismissed review is not reworked and the PR waits for a push or a reply', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, () => dismiss(r.e, [first.id]))
    expect(r.entry()).toMatchObject({ decidedHead: H1, dismissedHead: H1, chain: { status: 'decided' } })
    expect(r.disk[rework(1)]).toBeUndefined()
    expect(history(r).map((h) => h.outcome)).toEqual(['dismissed', 'dismissed', 'dismissed'])

    // Nothing more on that head while nothing changes.
    await tick(r.e, S, ORG)
    expect(r.sends).toEqual([])
    expect(r.spawns.length).toBe(2)
    expect(r.w.queue()).toEqual([])

    // A reply in a thread the person started, after the cursor, brings it back.
    const reply = { id: 43, text: 'done?', author: { name: 'author' }, created: '2026-11-26T09:30:00Z' }
    r.server.comments = [{ ...THREADS[0]!, replies: [...THREADS[0]!.replies, reply] }]
    await tick(r.e, S, ORG)
    expect(r.spawns.slice(2).map((s) => [s.role, s.vars.mode, s.vars.round])).toEqual([['reviewer', 'replies', '2'], ['verifier', 'replies', '2']])
    expect(r.sends).toEqual([])

    // So does a push.
    const p = await rig(on, { ancestors: [[H1, H2]] })
    await tick(p.e, S, ORG)
    await decided(p, () => dismiss(p.e, [p.w.queue()[0]!.id]))
    await tick(p.e, S, ORG)
    expect(p.spawns.length).toBe(2)
    p.server.heads['7'] = H2
    await tick(p.e, S, ORG)
    expect(p.spawns.slice(2).map((s) => [s.role, s.vars.mode, s.vars.head])).toEqual([['reviewer', 'delta', H2], ['verifier', 'delta', H2]])
    setRoutineSink(undefined)
  })

  test('a diff error discards the round and the next tick reviews afresh with a new agent', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    const old = r.spawns[0]!.agentId
    // Pushed after the review was queued, before the person approved it.
    r.server.heads['7'] = H2
    await decided(r, () => approve(r.e, [first.id], 'command'))
    expect(r.w.real).toEqual([])
    expect(r.entry()).toMatchObject({ chain: { itemId: first.id, status: 'decided' } })
    expect(r.entry()?.decidedHead).toBeUndefined()
    expect(r.entry()?.agentId).toBeUndefined()
    expect(r.disk[rework(1)]).toBeUndefined()
    expect(history(r).map((h) => [h.outcome, h.reason])).toEqual([
      ['notrun', 'NOT SENT — the pull request moved since this review was queued'],
      ['notrun', 'NOT SENT — the pull request moved since this review was queued'],
      ['notrun', 'NOT SENT — the pull request moved since this review was queued'],
    ])
    // The old reviewer's context was of the wrong version: the gate lets it write nothing more.
    expect(await r.agents()).toEqual({})

    await tick(r.e, S, ORG)
    // A fresh reviewer at the new head, in a round of its own; nobody woken.
    expect(r.sends).toEqual([])
    expect(r.spawns.slice(2).map((s) => [s.role, s.vars.head, s.vars.round, s.vars.mode])).toEqual([['reviewer', H2, '2', 'full'], ['verifier', H2, '2', 'full']])
    expect(r.spawns[2]!.agentId).not.toBe(old)
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(r.entry()).toMatchObject({ round: 2, agentId: r.spawns[2]!.agentId, chain: { head: H2, status: 'waiting' } })
    setRoutineSink(undefined)
  })

  test('a failed send re-queues only the unsent steps, without a second summary', async (_$, on) => {
    await resetForTests()
    // The second send (the reply) fails; the summary was posted before it.
    const r = await rig(on, { world: { rejectRealAt: 2 } })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, () => approve(r.e, [first.id], 'command'))
    expect(r.w.real.map((x) => x.stdin)).toEqual(['Looks mostly fine.', '❕[nit] y'])
    expect(r.file(retry(1))).toEqual({ head: H1, round: 1, steps: [{ finding: 1, role: 'reply' }, { finding: 0, role: 'inline' }] })
    expect(r.entry()).toMatchObject({ decidedHead: H1, retries: 1, chain: { status: 'decided' } })
    // Not the reviewer's to fix.
    expect(r.disk[rework(1)]).toBeUndefined()

    await tick(r.e, S, ORG)
    // Queued again as it was verified, from round 1: no agent, no second summary.
    expect(r.sends).toEqual([])
    expect(r.spawns.length).toBe(2)
    const again = r.w.queue()
    expect(again.map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@1`])
    expect(again[0]!.steps?.map((s) => s.stdin)).toEqual(['❕[nit] y', '🚫[blocker] x'])
    // Kept until that chain is decided, so one withdrawn unsent is made again from it.
    expect(r.file(retry(1))).toMatchObject({ steps: [{ finding: 1 }, { finding: 0 }] })
    expect(r.entry()).toMatchObject({ round: 1, retries: 1, chain: { itemId: again[0]!.id, status: 'waiting', round: 1, retry: true } })

    // Sent this time: the retry is over.
    await decided(r, () => approve(r.e, [again[0]!.id], 'command'))
    expect(r.w.real.map((x) => x.stdin)).toEqual(['Looks mostly fine.', '❕[nit] y', '❕[nit] y', '🚫[blocker] x'])
    expect(r.disk[retry(1)]).toBe('null\n')
    await tick(r.e, S, ORG)
    expect(r.w.queue()).toEqual([])
    setRoutineSink(undefined)
  })

  // An approved chain that fails is the person's to know of: they approved it
  // and moved on, and no agent is told of a routine's chain.
  test('a chain that fails to send tells the person which comments did not go', async (_$, on) => {
    await resetForTests()
    // The second send (the reply) fails; the summary was posted before it.
    const r = await rig(on, { world: { rejectRealAt: 2 } })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    r.notices.length = 0
    await decided(r, () => approve(r.e, [first.id], 'command'))
    const told = r.notices.map((n) => n.text)
    expect(told.length).toBe(1)
    expect(told[0]).toContain(`PR #7: 2 comments of review #${first.id} not sent`)
    expect(told[0]).toContain('a reply to comment 41')
    expect(told[0]).toContain('src/a.ts:3')
    expect(told[0]).not.toContain('summary')

    // A push before the next tick: what did not send is dropped, and said so.
    r.server.heads['7'] = H2
    r.notices.length = 0
    await tick(r.e, S, ORG)
    expect(r.disk[retry(1)]).toBe('null\n')
    const dropped = r.notices.map((n) => n.text).filter((t) => t.includes('not sent again'))
    expect(dropped.length).toBe(1)
    expect(dropped[0]).toContain('PR #7: 2 comments of round 1')
    expect(dropped[0]).toContain('src/a.ts:3')
    setRoutineSink(undefined)
  })

  test('a chain refused by its preflight tells the person it was not sent, and why', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    r.server.heads['7'] = H2
    r.notices.length = 0
    await decided(r, () => approve(r.e, [first.id], 'command'))
    expect(r.notices.map((n) => n.text)).toEqual([expect.stringMatching(new RegExp(`^PR #7: review #${first.id} was not sent: the pull request changed`))])
    setRoutineSink(undefined)
  })

  // Delivery waits on the sink: a notification that does not come back must
  // not hold every later outcome.
  test('the sink does not wait on a notification', async (_$, on) => {
    await resetForTests()
    // One failure on the head (a refused anchor), then a diff error: the
    // second, which the sink tells.
    let refusing = true
    const r = await rig(on, { previewFor: (argv) => (refusing && argv.includes('--file') ? { out: "\nline 3 of 'src/a.ts' is not in this diff.\nantler: nothing was posted.\n", exit: 1 } : undefined) })
    await tick(r.e, S, ORG)
    refusing = false
    const first = r.w.queue()[0]!
    expect(r.entry()?.failures).toBe(1)
    r.server.heads['7'] = H2
    ;(r.e.ui as unknown as { notify: () => Promise<unknown> }).notify = () => new Promise(() => undefined)
    let done = false
    setRoutineSink(async (items) => {
      await reviewSink(r.e, items)
      done = true
    })
    await approve(r.e, [first.id], 'command')
    await idle()
    await maybeDeliver(r.e)
    await r.settle()
    expect(done).toBe(true)
    expect(r.entry()).toMatchObject({ failures: 2, chain: { status: 'decided' } })
    setRoutineSink(undefined)
  })

  test('a send that still fails after two retries is not queued again, and the person is told', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { world: { sendExit: 1, sendOut: 'antler: error: 503 Service Unavailable' } })
    await tick(r.e, S, ORG)
    for (let k = 1; k <= 3; k++) {
      const chain = r.w.queue()[0]!
      await decided(r, () => approve(r.e, [chain.id], 'command'))
      expect(r.entry()?.retries).toBe(k)
      await tick(r.e, S, ORG)
    }
    // Queued again twice, then no more.
    expect(r.w.queue()).toEqual([])
    expect(r.w.real.length).toBe(3)
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.notices.map((n) => n.text)).toContain('PR #7: 3 comments could not be sent after 2 retries')
    expect(r.log()).toContain('could not be sent')
    // The line's source keeps the count past the limit.
    expect(r.entry()?.retries).toBe(3)
    setRoutineSink(undefined)
  })

  test('a refused anchor goes back to the reviewer with the refusal text and counts toward the head’s failures', async (_$, on) => {
    await resetForTests()
    const refusal = (line: string) => `antler: error: line ${line} of src/a.ts is not in the diff`
    // The server refuses an inline comment on a line named here.
    const refused = new Set(['3'])
    const r = await rig(on, {
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
      wake: () => ({ batch: REWORK }),
      previewFor: (argv) => {
        const line = argv.includes('--file') ? argv[argv.indexOf('--line') + 1]! : ''
        return refused.has(line) ? { out: refusal(line), exit: 1 } : undefined
      },
    })
    await tick(r.e, S, ORG)
    // One failure on the head, counted when the server refused it.
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    const first = r.w.queue()[0]!
    await decided(r, () => approve(r.e, [first.id], 'command'))
    expect(r.w.real.map((x) => x.stdin)).toEqual(['Looks mostly fine.', '❕[nit] y'])
    // The person decided the round: the head's failures start again.
    expect(r.entry()?.failures).toBe(0)
    expect(r.entry()?.failedHead).toBeUndefined()

    await tick(r.e, S, ORG)
    // Back to the same reviewer with the server's words.
    expect(r.sends.length).toBe(1)
    expect(r.sends[0]!.text).toStartWith('Rework needed:')
    expect(r.sends[0]!.text).toContain(refusal('3'))
    // Its replacement queued alone: the summary posted, and was not held, so
    // the one the reviewer wrote again is left out.
    expect(r.w.queue().map((i) => i.steps?.map((s) => s.stdin))).toEqual([['⚠️[important] z']])
    expect(r.entry()).toMatchObject({ round: 2, reworks: 1, failures: 0 })
    setRoutineSink(undefined)
  })

  test('a refused anchor past the head’s two failures is dropped, with the refusal logged', async (_$, on) => {
    await resetForTests()
    const refusal = (line: string) => `antler: error: line ${line} of src/a.ts is not in the diff`
    // Every dry run is refused, the rework's too, so no chain reaches the person between the two.
    const r = await rig(on, {
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
      wake: () => ({ batch: REWORK }),
      previewFor: (argv) => ({ out: argv.includes('--file') ? refusal(argv[argv.indexOf('--line') + 1]!) : 'antler: error: the pull request is locked', exit: 1 }),
    })
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(1)
    // The replacement refused as well: the second failure on that head, told once.
    expect(r.w.queue()).toEqual([])
    expect(r.entry()).toMatchObject({ round: 2, reworks: 1, failures: 2, failedHead: H1 })
    expect(r.file(rework(2))).toMatchObject({ items: [{ finding: 'summary', why: 'refused' }, { finding: 0, why: 'refused', reason: expect.stringContaining(refusal('4')) }] })
    expect(r.notices.map((n) => n.text).filter((t) => t.includes('failed twice'))).toEqual(['PR #7: review failed twice, skipped until a new push'])

    // Past two failures it is dropped, said to the person by name, and the refusal logged and kept in the history.
    const spawned = r.spawns.length
    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(1)
    expect(r.spawns.length).toBe(spawned)
    expect(r.disk[rework(2)]).toBe('null\n')
    expect(r.notices.map((n) => n.text)).toContain('PR #7: not reworked, as its review failed twice on this head: the summary; finding 0 (important, src/a.ts:4)')
    expect(r.log()).toContain(refusal('4'))
    expect(history(r).filter((h) => h.round === 2 && h.finding === 0)).toEqual([
      expect.objectContaining({ finding: 0, tag: 'important', outcome: 'failed', reason: expect.stringContaining(refusal('4')) }),
    ])
    setRoutineSink(undefined)
  })

  test('a first review whose every comment was refused is reworked before any head is decided, and that rework counts on the head', async (_$, on) => {
    await resetForTests()
    // The server refuses every dry run of the first chain, and none after.
    let refusing = true
    const r = await rig(on, {
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
      wake: () => {
        refusing = false
        return { batch: REWORK }
      },
      previewFor: () => (refusing ? { out: 'antler: error: the pull request is being rebased', exit: 1 } : undefined),
    })
    await tick(r.e, S, ORG)
    expect(r.w.queue()).toEqual([])
    expect(r.entry()?.decidedHead).toBeUndefined()
    expect(r.file(rework(1))).toMatchObject({ items: [{ finding: 'summary' }, { finding: 1 }, { finding: 0 }] })

    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(1)
    const chain = r.w.queue()[0]!
    // The summary came back too, so the rework's own summary is queued.
    expect(chain.steps?.map((s) => s.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.entry()).toMatchObject({ round: 2, reworks: 1, reworkHead: H1 })
    expect(r.entry()?.decidedHead).toBeUndefined()

    // The person's first decision on that head keeps the rework it already took.
    await decided(r, () => approve(r.e, [chain.id], 'command'))
    expect(r.entry()).toMatchObject({ decidedHead: H1, reworks: 1, reworkHead: H1 })
    setRoutineSink(undefined)
  })

  test('rework stops after two rounds on a head', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { agent: (role, n) => (role === 'verifier' && n >= 2 ? { batch: REWORK } : {}), wake: () => ({ batch: REWORK }) })
    await tick(r.e, S, ORG)
    for (let k = 1; k <= 3; k++) {
      const chain = r.w.queue()[0]!
      await decided(r, () => deny(r.e, [chain.id], `still not right (${k})`))
      await tick(r.e, S, ORG)
    }
    // Two reworks, by the one reviewer; the third deny is not sent back.
    expect(r.sends.length).toBe(2)
    expect(r.spawns.filter((s) => s.role === 'reviewer').length).toBe(1)
    expect(r.w.queue()).toEqual([])
    expect(r.entry()).toMatchObject({ round: 3, reworks: 2, reworkHead: H1, decidedHead: H1 })
    expect(r.disk[rework(3)]).toBe('null\n')
    expect(r.log()).toContain('reworked twice')
    // What it would have reworked, named, as the failure-limit drop names it.
    expect(r.notices.filter((n) => n.text.includes('rework'))).toEqual([{ text: 'PR #7: reworked twice, skipped until a new push: the summary; finding 0 (important, src/a.ts:4)', title: 'PR review' }])
    // And it stays so on that head.
    const spawned = r.spawns.length
    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(2)
    expect(r.spawns.length).toBe(spawned)
    setRoutineSink(undefined)
  })

  // A rework writes replacements for what came back, and only those.
  test('a rework batch holds no more findings than were sent back', async (_$, on) => {
    await resetForTests()
    const more = { ...REWORK, findings: [REWORK.findings[0]!, { ...REWORK.findings[0]!, line: 5, text: '⚠️[important] extra one' }, { ...REWORK.findings[0]!, line: 6, text: '⚠️[important] extra two' }] }
    const r = await rig(on, { agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: more } : {}), wake: () => ({ batch: more }) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'wrong line')
      await approve(r.e, [first.id], 'command')
    })
    await tick(r.e, S, ORG)
    expect(r.w.queue()[0]!.steps?.map((s) => s.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.log()).toContain('2 findings past the 1 sent back were left out')
    setRoutineSink(undefined)
  })

  test('a rework for a pull request merged meanwhile is dropped, not made', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { wake: () => ({ batch: REWORK }) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'wrong line')
      await approve(r.e, [first.id], 'command')
    })
    r.server.states['7'] = 'merged'
    await tick(r.e, S, ORG)
    expect(r.sends).toEqual([])
    expect(r.spawns.length).toBe(2)
    expect(r.w.queue()).toEqual([])
    expect(r.disk[rework(1)]).toBe('null\n')
    expect(r.log()).toContain('is merged')
    setRoutineSink(undefined)
  })

  test('a retry for a pull request declined meanwhile is dropped, and the person told', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { world: { rejectRealAt: 2 } })
    await tick(r.e, S, ORG)
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'))
    expect(r.file(retry(1))).toMatchObject({ steps: [{ finding: 1 }, { finding: 0 }] })
    r.server.states['7'] = 'declined'
    r.notices.length = 0
    await tick(r.e, S, ORG)
    expect(r.w.queue()).toEqual([])
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.log()).toContain('is declined')
    expect(r.notices.map((n) => n.text)).toEqual([expect.stringMatching(/^PR #7: 2 comments of round 1 not sent again: the pull request is declined/)])
    setRoutineSink(undefined)
  })

  test('every finding’s outcome is in history.jsonl with its tag', async (_$, on) => {
    await resetForTests()
    const four = {
      summary: 'Four things.',
      mergeOrder: null,
      findings: [
        { tag: 'blocker', side: false, file: 'src/a.ts', line: 3, lineType: 'ADDED', replyTo: null, text: '🚫[blocker] a', evidence: 'e' },
        { tag: 'nit', side: false, file: null, line: null, lineType: null, replyTo: '41', text: '❕[nit] b', evidence: 'e' },
        { tag: 'important', side: true, file: 'src/a.ts', line: 5, lineType: 'ADDED', replyTo: null, text: '↪️⚠️[important] c', evidence: 'e' },
        { tag: 'question', side: false, file: 'src/a.ts', line: 7, lineType: 'ADDED', replyTo: null, text: '❔[question] d', evidence: 'e' },
      ],
      dropped: [],
    }
    // The second send fails: after the struck reply, that is the third finding.
    const r = await rig(on, { agent: () => ({ batch: four }), world: { rejectRealAt: 2 } })
    await tick(r.e, S, ORG)
    const chain = r.w.queue()[0]!
    expect(chain.steps?.map((s) => s.stdin)).toEqual(['Four things.', '❕[nit] b', '🚫[blocker] a', '↪️⚠️[important] c', '❔[question] d'])
    const handed: Item[][] = []
    await decided(r, async () => {
      await strike(r.e, chain.id, 2, 'already answered in the thread')
      await approve(r.e, [chain.id], 'command')
    }, handed)
    const at = { at: NOW, round: 1, head: H1, chain: `sess:${chain.id}` }
    // The send's own error, as the queue tells it.
    const failed = 'connection reset'
    expect(history(r)).toEqual([
      { ...at, finding: 'summary', outcome: 'held', reason: 'held for rework' },
      { ...at, finding: 1, tag: 'nit', side: false, outcome: 'struck', reason: 'already answered in the thread' },
      { ...at, finding: 0, tag: 'blocker', side: false, outcome: 'sent', output: 'done' },
      { ...at, finding: 2, tag: 'important', side: true, outcome: 'failed', output: failed },
      { ...at, finding: 3, tag: 'question', side: false, outcome: 'notrun', reason: failed },
    ])
    // Handed over a second time (a removal that failed): recorded once.
    const before = { history: history(r), state: r.disk[statePath(ROOT, ORG)] }
    await reviewSink(r.e, handed.flat())
    expect(history(r)).toEqual(before.history)
    expect(r.disk[statePath(ROOT, ORG)]).toBe(before.state)
    setRoutineSink(undefined)
  })

  test('a reviewer this session no longer has is replaced by a fresh one, seeded from the bucket', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { agent: (_role, n) => (n === 2 ? { batch: REWORK } : {}) })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'the null check is upstream, in parse()')
      await approve(r.e, [first.id], 'command')
    })
    // The engine dropped the old reviewer's task.
    r.drop(r.spawns[0]!.agentId)
    await tick(r.e, S, ORG)
    expect(r.sends).toEqual([])
    const fresh = r.spawns[2]!
    expect([fresh.role, fresh.vars.round, fresh.vars.roundDir]).toEqual(['reviewer', '2', round(2)])
    expect(fresh.prompt).toContain('Rework needed:')
    expect(fresh.prompt).toContain('the null check is upstream, in parse()')
    expect(fresh.prompt).toContain(`${round(1)}/verified.json`)
    expect(fresh.ctx).toMatchObject({ writeFiles: [`${round(2)}/batch.json`, NOTES] })
    expect(r.w.queue()[0]!.steps?.map((s) => s.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.entry()).toMatchObject({ agentId: fresh.agentId, reworks: 1, round: 2 })
    setRoutineSink(undefined)
  })

  test('a push before the rework drops it, and the new head is reviewed from the decided one', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { ancestors: [[H1, H2]] })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'wrong line')
      await approve(r.e, [first.id], 'command')
    })
    r.server.heads['7'] = H2
    await tick(r.e, S, ORG)
    expect(r.sends).toEqual([])
    expect(r.disk[rework(1)]).toBe('null\n')
    expect(r.spawns.slice(2).map((s) => [s.role, s.vars.mode, s.vars.head])).toEqual([['reviewer', 'delta', H2], ['verifier', 'delta', H2]])
    expect(r.entry()).toMatchObject({ decidedHead: H1, reworks: 0, chain: { head: H2, status: 'waiting' } })
    setRoutineSink(undefined)
  })

  test('a step whose send may have gone out is not sent again', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const queued = r.w.queue()[0]!
    // Approved and sent: the summary posted, the reply's send timed out, the inline never ran.
    const [summary, reply, inline] = queued.steps!
    const done: Item = {
      ...queued, status: 'failed', outcome: 'timed out',
      steps: [
        { ...summary!, status: 'sent', outcome: 'Commented: 101' },
        { ...reply!, status: 'failed', outcome: 'timed out', timedOut: true },
        { ...inline!, status: 'notrun' },
      ],
    }
    await reviewSink(r.e, [done])
    expect(r.file(retry(1))).toEqual({ head: H1, round: 1, steps: [{ finding: 0, role: 'inline' }] })
    expect(history(r).find((h) => h.finding === 1)).toMatchObject({ outcome: 'failed', reason: 'it may have been posted: check the pull request' })
  })

  test('a record that fails part-way is made once when the chain is handed over again', async (_$, on) => {
    await resetForTests()
    let refuse = false
    const r = await rig(on, { failWrite: (path, text) => refuse && path === statePath(ROOT, ORG) && text.includes('"decided"') })
    await tick(r.e, S, ORG)
    const handed: Item[][] = []
    refuse = true
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'), handed)
    // The state could not take it: kept in the queue, ready, for the next hand-over.
    expect(r.w.store().map((i) => i.status)).toEqual(['sent'])
    expect(r.entry()?.chain?.status).toBe('waiting')
    expect(history(r).length).toBe(3)
    expect(r.log()).toContain('could not be recorded')
    refuse = false
    await maybeDeliver(r.e)
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { status: 'decided' } })
    expect(history(r).length).toBe(3)
    setRoutineSink(undefined)
  })

  test('a chain the person took in a session that lost the role is never queued again by the next', async (_$, on) => {
    await resetForTests()
    const verified = { [`${round(1)}/verified.json`]: JSON.stringify(BATCH), [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }) }
    const waiting = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', chain: { itemId: 5, session: 'sess', status: 'waiting', head: H1, round: 1 } }) } }
    // Approved here, still sending, when the role leaves this session.
    const a = await rig(on, { queue: [CHAIN_ITEM(5, 1, { status: 'approved' })], state: waiting, disk: verified })
    await prReviewRoutine(a.e, S).stop()
    expect(a.w.store().map((i) => [i.id, i.status])).toEqual([[5, 'approved']])
    expect(a.entry()?.chain).toEqual({ itemId: 5, session: 'sess', status: 'waiting', head: H1, round: 1, taken: true, takenAt: NOW })

    // The next orchestrator leaves it to the session that holds it.
    const b = await rig(on, { session: 'other', disk: { ...verified, [statePath(ROOT, ORG)]: a.disk[statePath(ROOT, ORG)]! } })
    await tick(b.e, S, ORG)
    expect(b.w.store()).toEqual([])
    expect(b.spawns).toEqual([])
    expect(b.entry()?.chain).toEqual(a.entry()?.chain)
    setRoutineSink(undefined)
  })
})

// R22: what the person asked for is never lost to a chain that could not be
// sent as written, and a chain that may have been sent is never sent again.
describe('what a discarded round leaves', () => {
  test('a rework whose chain hits a diff error at the same head is made again', async (_$, on) => {
    await resetForTests()
    // After the rework is queued, the line its replacement anchors to changes.
    let changed = false
    const r = await rig(on, {
      agent: (role, n) => (role === 'verifier' && n >= 2 ? { batch: REWORK } : {}),
      wake: () => ({ batch: REWORK }),
      previewFor: (argv) => (changed && argv.includes('--file') && argv[argv.indexOf('--line') + 1] === '4' ? 'would comment on src/a.ts:4, now a blank line' : undefined),
    })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'wrong premise')
      await approve(r.e, [first.id], 'command')
    })
    await tick(r.e, S, ORG)
    const reworked = r.w.queue()[0]!
    expect(reworked.origin?.key).toBe(`${ORG}/web#7@2`)
    changed = true
    await decided(r, () => approve(r.e, [reworked.id], 'command'))
    // Nothing of it was sent, and what the person asked for is still owed.
    expect(r.w.real.map((x) => x.stdin)).toEqual(['❕[nit] y'])
    expect(r.entry()).toMatchObject({ round: 2, reworks: 0, chain: { itemId: reworked.id, status: 'decided' } })
    expect(r.entry()?.agentId).toBeUndefined()
    expect(r.file(rework(2))).toEqual({
      head: H1, round: 1,
      items: [{ finding: 'summary', reason: 'held for rework', why: 'held' }, { finding: 0, reason: 'wrong premise', why: 'struck' }],
    })

    // The next tick makes the rework again, by a fresh reviewer, from round 1's items.
    await tick(r.e, S, ORG)
    const fresh = r.spawns.find((x) => x.role === 'reviewer' && x.vars.round === '3')
    expect(fresh?.prompt).toContain('Rework needed:')
    expect(fresh?.prompt).toContain('wrong premise')
    expect(fresh?.prompt).toContain(`${round(1)}/verified.json`)
    const again = r.w.queue()
    expect(again.map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@3`])
    expect(again[0]!.steps?.map((x) => x.stdin)).toEqual(['Rewritten summary.', '⚠️[important] z'])
    expect(r.entry()).toMatchObject({ round: 3, reworks: 1, reworkHead: H1 })
    expect(r.disk[rework(2)]).toBe('null\n')
    setRoutineSink(undefined)
  })

  test('a replies round whose reply is refused before the send, at the same head, is made again', async (_$, on) => {
    await resetForTests()
    const REPLY = {
      summary: null, mergeOrder: null, dropped: [],
      findings: [{ tag: 'nit', side: false, file: null, line: null, lineType: null, replyTo: '41', text: '❕[nit] still open', evidence: 'e' }],
    }
    // Once set, the server refuses a reply into thread 41: someone resolved it.
    let resolved = false
    const r = await rig(on, {
      agent: (_role, n) => (n >= 2 ? { batch: REPLY } : {}),
      previewFor: (argv) => (resolved && argv.includes('--reply') ? { out: 'antler: error: comment 41 is resolved', exit: 1 } : undefined),
    })
    await tick(r.e, S, ORG)
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'))
    expect(r.entry()).toMatchObject({ decidedHead: H1, cursor: LATEST })
    // The author answers in the person's thread, which the activity feed shows.
    const at = '2026-11-26T09:30:00Z'
    r.server.comments = [{ ...THREADS[0]!, replies: [...THREADS[0]!.replies, { id: 43, text: 'done?', author: { name: 'author' }, created: at }] }]
    r.server.events = [...r.server.events, { when: at, kind: 'comment' }]
    await tick(r.e, S, ORG)
    const replies = r.w.queue()[0]!
    expect(r.spawns.slice(2).map((x) => [x.role, x.vars.mode, x.vars.round])).toEqual([['reviewer', 'replies', '2'], ['verifier', 'replies', '2']])
    // It is told the replies it owes begin at the cursor before it; the entry
    // keeps the round's own, for the next decision.
    expect(r.file(`${round(2)}/range.json`)).toMatchObject({ mode: 'replies', cursor: LATEST })
    expect(r.entry()?.cursor).toBe(at)
    resolved = true
    await decided(r, () => approve(r.e, [replies.id], 'command'))
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: replies.id, status: 'decided' } })

    // Its cursor took the author's reply in, yet it never got its answer:
    // reviewed again, from the cursor before the round it replaces.
    await tick(r.e, S, ORG)
    expect(r.spawns.slice(4).map((x) => [x.role, x.vars.mode, x.vars.round])).toEqual([['reviewer', 'replies', '3'], ['verifier', 'replies', '3']])
    expect(r.file(`${round(3)}/range.json`)).toMatchObject({ mode: 'replies', cursor: LATEST })
    setRoutineSink(undefined)
  })

  test('a chain left waiting by a session that crashed is not queued again; the pull request is reviewed afresh', async (_$, on) => {
    await resetForTests()
    const files = {
      [`${round(1)}/verified.json`]: JSON.stringify(BATCH),
      [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }),
      [rework(1)]: JSON.stringify({ head: H1, round: 1, items: [{ finding: 0, reason: 'refused', why: 'refused' }] }),
    }
    // Recorded waiting by a session that never ended: it may have been approved and partly sent.
    const crashed = { itemId: 3, session: 'crashed', status: 'waiting' as const, head: H1, round: 1 }
    const r = await rig(on, { disk: files, state: { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', agentId: 'agent-old', chain: crashed }) } } })
    await tick(r.e, S, ORG)
    // A fresh review of the pull request as it is now, not round 1 again.
    expect(r.spawns.map((x) => [x.role, x.vars.round, x.vars.mode])).toEqual([['reviewer', '2', 'full'], ['verifier', '2', 'full']])
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(r.disk[rework(1)]).toBe('null\n')
    expect(r.entry()?.decidedHead).toBeUndefined()
    expect(r.log()).toContain('crash')

    // At a head already decided, in its own mode.
    const d = await rig(on, {
      state: { prs: { [KEY]: entryOf({ round: 2, decidedHead: H1, cursor: LATEST, mode: 'replies', agentId: 'agent-old', chain: { ...crashed, round: 2 } }) } },
      disk: { [`${round(2)}/range.json`]: JSON.stringify({ head: H1, mode: 'replies' }) },
    })
    await tick(d.e, S, ORG)
    expect(d.spawns.map((x) => [x.role, x.vars.round, x.vars.mode])).toEqual([['reviewer', '3', 'replies'], ['verifier', '3', 'replies']])
    setRoutineSink(undefined)
  })

  // The sink writes a chain's rows before its state; a state write that raced
  // it may still have lost its "decided" (the lock now prevents that within a
  // process). The rows are the proof it was decided: never queued again.
  test('a chain whose outcome history already holds is not queued again, and is decided at its head', async (_$, on) => {
    await resetForTests()
    const verified = { [`${round(1)}/verified.json`]: JSON.stringify(BATCH), [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }) }
    const waiting = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', chain: { itemId: 5, session: 'sess', status: 'waiting', head: H1, round: 1 } }) } }
    const rows: HistoryRow[] = [
      { at: NOW, round: 1, head: H1, finding: 'summary', outcome: 'sent', chain: 'sess:5' },
      { at: NOW, round: 1, head: H1, finding: 1, tag: 'nit', side: false, outcome: 'sent', chain: 'sess:5' },
      { at: NOW, round: 1, head: H1, finding: 0, tag: 'blocker', side: false, outcome: 'sent', chain: 'sess:5' },
    ]
    const r = await rig(on, { state: waiting, disk: { ...verified, [historyPath(ROOT, ORG, 'web', '7')]: rows.map((x) => JSON.stringify(x)).join('\n') + '\n' } })
    await tick(r.e, S, ORG)
    expect(r.w.store()).toEqual([])
    expect(r.spawns).toEqual([])
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: 5, status: 'decided' } })
    expect(r.log()).toContain('history')
    setRoutineSink(undefined)
  })

  // A retry sends again in the round of the chain it retries, whose rows are
  // that chain's, not its own: it is made again as before.
  test('a released retry chain is not mistaken for decided by its round’s earlier rows', async (_$, on) => {
    await resetForTests()
    const verified = { [`${round(1)}/verified.json`]: JSON.stringify(BATCH), [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }) }
    const waiting = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', decidedHead: H1, retries: 1, chain: { itemId: 9, session: 'sess', status: 'waiting', head: H1, round: 1, retry: true, released: true } }) } }
    const rows: HistoryRow[] = [{ at: NOW, round: 1, head: H1, finding: 0, tag: 'blocker', side: false, outcome: 'failed', chain: 'sess:5' }]
    const r = await rig(on, {
      state: waiting,
      disk: { ...verified, [historyPath(ROOT, ORG, 'web', '7')]: rows.map((x) => JSON.stringify(x)).join('\n') + '\n', [retry(1)]: JSON.stringify({ head: H1, round: 1, steps: [{ finding: 0, role: 'inline' }] }) },
    })
    await tick(r.e, S, ORG)
    expect(r.w.queue().map((i) => i.steps?.map((s) => s.stdin))).toEqual([['🚫[blocker] x']])
    setRoutineSink(undefined)
  })

  test('a chain left by a session that ended cleanly is queued again', async (_$, on) => {
    await resetForTests()
    const a = await rig(on)
    await tick(a.e, S, ORG)
    const left = a.w.queue()[0]!
    // The session ends: the queue drops what waits, then the routine stops.
    await dropPending(a.e)
    await prReviewRoutine(a.e, S).stop()
    expect(a.entry()?.chain).toEqual({ itemId: left.id, session: 'sess', status: 'waiting', head: H1, round: 1, released: true })

    const b = await rig(on, { session: 'other', disk: { ...a.disk } })
    await tick(b.e, S, ORG)
    // Queued again from round 1's verified.json, with no agent.
    expect(b.spawns).toEqual([])
    expect(b.w.queue().map((i) => [i.origin?.key, i.steps?.length])).toEqual([[`${ORG}/web#7@1`, 3]])
    expect(b.entry()?.chain).toMatchObject({ session: 'other', status: 'waiting', round: 1 })
    setRoutineSink(undefined)
  })

  test('a rework left for a tick by a passing failure is not overtaken by a fresh review in the same tick', async (_$, on) => {
    await resetForTests()
    let refusing = true
    const r = await rig(on, {
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
      wake: () => ({ batch: REWORK }),
      previewFor: () => (refusing ? { out: 'antler: error: the pull request is being rebased', exit: 1 } : undefined),
    })
    // Every comment refused: rework owed, and no head decided yet.
    await tick(r.e, S, ORG)
    expect(r.entry()?.decidedHead).toBeUndefined()
    refusing = false
    // The pull request cannot be read once, as the rework starts.
    r.server.prFails = 1
    await tick(r.e, S, ORG)
    expect(r.spawns.length).toBe(2)
    expect(r.sends).toEqual([])
    expect(r.file(rework(1))).toMatchObject({ items: [{ finding: 'summary' }, { finding: 1 }, { finding: 0 }] })
    expect(r.entry()).toMatchObject({ round: 1, failures: 1 })
    // The next tick makes the rework.
    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(1)
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    setRoutineSink(undefined)
  })

  test('a gate that cannot let go of a discarded round’s agents is logged', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { failAgentDrop: true })
    await tick(r.e, S, ORG)
    r.server.heads['7'] = H2
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'))
    expect(r.log()).toContain("could not let go of round 1's agents")
    setRoutineSink(undefined)
  })

  test('a retry whose verified batch cannot be read is kept; one that is not a batch is dropped, and the person told', async (_$, on) => {
    await resetForTests()
    let failing = false
    const r = await rig(on, { world: { rejectRealAt: 2 }, failRead: (p) => failing && p === `${round(1)}/verified.json` })
    await tick(r.e, S, ORG)
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'))
    const owed = r.disk[retry(1)]
    expect(JSON.parse(owed!)).toMatchObject({ steps: [{ finding: 1 }, { finding: 0 }] })
    // The disk fails: the tick stops, and the retry stays owed.
    failing = true
    await expect(tick(r.e, S, ORG)).rejects.toThrow('EIO')
    expect(r.disk[retry(1)]).toBe(owed)
    expect(r.w.queue()).toEqual([])
    // A verified.json that is no batch: given up, said in the log and to the person.
    failing = false
    r.disk[`${round(1)}/verified.json`] = '{"summary": '
    await tick(r.e, S, ORG)
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.w.queue()).toEqual([])
    expect(r.log()).toContain('not a review batch')
    expect(r.notices.map((n) => n.text)).toContain('PR #7: 2 comments of round 1 could not be sent again: its verified.json is not a review batch')
    setRoutineSink(undefined)
  })

  test('an item the sink cannot place is logged, not dropped unseen', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await reviewSink(r.e, [
      one(90, { status: 'sent', origin: { routine: 'another', key: 'k', label: 'x' } }),
      one(91, { status: 'sent', origin: { routine: 'pr-review', key: 'not a key', label: 'x' } }),
    ])
    expect(r.log()).toContain('#90')
    expect(r.log()).toContain('another')
    expect(r.log()).toContain('#91')
    expect(r.log()).toContain('not a key')
  })
})

// R23: a retry or a rework is made again as exactly what it owed, never as
// its round whole; a loop of diff errors ends; a session that just lost the
// role is given its heartbeat to say what it holds.
describe('what a retry or a rework owes', () => {
  // A chain whose inline comment is struck (holding the summary) and whose
  // reply then fails to send: round 1 owes a rework and a retry at once.
  async function strikeThenFail(r: Rig) {
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'not this one')
      await approve(r.e, [first.id], 'command')
    })
    expect(r.file(rework(1))).toMatchObject({ items: [{ finding: 'summary', why: 'held' }, { finding: 0, why: 'struck' }] })
    expect(r.file(retry(1))).toMatchObject({ steps: [{ finding: 1, role: 'reply' }] })
  }

  test('a retry chain that cannot be sent as written sends its comments back for rework, beside the struck ones', async (_$, on) => {
    await resetForTests()
    let moved = false
    const r = await rig(on, {
      wake: () => ({ batch: REWORK }),
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
      world: { rejectRealAt: 1 },
      previewFor: (argv) => (moved && argv.includes('--reply') ? 'would reply into a thread that moved on' : undefined),
    })
    await strikeThenFail(r)
    await tick(r.e, S, ORG)
    const again = r.w.queue()[0]!
    expect(again.steps?.map((x) => x.stdin)).toEqual(['❕[nit] y'])
    moved = true
    await decided(r, () => approve(r.e, [again.id], 'command'))
    // The retry is void. What it would have sent goes back to the reviewer,
    // beside what the person struck; the round is not reviewed again whole,
    // which would reopen comments that posted and findings the person struck.
    const CHANGED = 'the pull request changed before they were sent'
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.file(rework(1))).toEqual({
      head: H1, round: 1,
      items: [
        { finding: 'summary', reason: 'held for rework', why: 'held' },
        { finding: 0, reason: 'not this one', why: 'struck' },
        { finding: 1, reason: CHANGED, why: 'unsent' },
      ],
    })
    expect(r.entry()?.redo).toBeUndefined()
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    // Made by a fresh reviewer: the diff error let the round's go.
    await tick(r.e, S, ORG)
    const reviewer = r.spawns.find((x) => x.role === 'reviewer' && x.vars.round === '2')
    expect(reviewer?.prompt).toContain('Rework needed:')
    expect(reviewer?.prompt).toContain('not this one')
    expect(reviewer?.prompt).toContain(CHANGED)
    expect(r.spawns.filter((x) => x.role === 'reviewer').length).toBe(2)
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    setRoutineSink(undefined)
  })

  test('a dismissed retry chain leaves no rework of any kind', async (_$, on) => {
    await resetForTests()
    const r = await rig(on, { world: { rejectRealAt: 1 } })
    await strikeThenFail(r)
    await tick(r.e, S, ORG)
    const again = r.w.queue()[0]!
    await decided(r, () => dismiss(r.e, [again.id]))
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.disk[rework(1)]).toBe('null\n')
    const spawned = r.spawns.length
    await tick(r.e, S, ORG)
    expect(r.sends).toEqual([])
    expect(r.spawns.length).toBe(spawned)
    expect(r.w.queue()).toEqual([])
    setRoutineSink(undefined)
  })

  test('two replies redone for diff errors on one head end as failed twice, told once', async (_$, on) => {
    await resetForTests()
    const REPLY = {
      summary: null, mergeOrder: null, dropped: [],
      findings: [{ tag: 'nit', side: false, file: null, line: null, lineType: null, replyTo: '41', text: '❕[nit] still open', evidence: 'e' }],
    }
    // Once set, every dry run of a reply reads differently from the last.
    let changing = false
    let n = 0
    const r = await rig(on, {
      agent: (_role, k) => (k >= 2 ? { batch: REPLY } : {}),
      previewFor: (argv) => (changing && argv.includes('--reply') ? `would reply (${++n})` : undefined),
    })
    await tick(r.e, S, ORG)
    await decided(r, () => approve(r.e, [r.w.queue()[0]!.id], 'command'))
    const at = '2026-11-26T09:30:00Z'
    r.server.comments = [{ ...THREADS[0]!, replies: [...THREADS[0]!.replies, { id: 43, text: 'done?', author: { name: 'author' }, created: at }] }]
    r.server.events = [...r.server.events, { when: at, kind: 'comment' }]
    changing = true
    for (let k = 1; k <= 2; k++) {
      await tick(r.e, S, ORG)
      const replies = r.w.queue()[0]!
      expect(r.spawns.slice(2 * k).map((x) => [x.role, x.vars.mode])).toEqual([['reviewer', 'replies'], ['verifier', 'replies']])
      await decided(r, () => approve(r.e, [replies.id], 'command'))
      // The redo queued in between did not start the count again.
      expect(r.entry()).toMatchObject({ failures: k, failedHead: H1 })
    }
    // Said in the notice of the chain that was not sent, once.
    expect(r.notices.map((x) => x.text).filter((t) => t.includes('failed twice'))).toEqual([expect.stringMatching(/^PR #7: review #\d+ was not sent: .*failed twice on this head, and is skipped until a new push$/)])
    const spawned = r.spawns.length
    await tick(r.e, S, ORG)
    expect(r.spawns.length).toBe(spawned)
    expect(r.w.queue()).toEqual([])
    setRoutineSink(undefined)
  })

  test('a retry chain left by a crashed session leaves the struck comments owed', async (_$, on) => {
    await resetForTests()
    const files = {
      [`${round(1)}/verified.json`]: JSON.stringify(BATCH),
      [`${round(1)}/range.json`]: JSON.stringify({ head: H1, mode: 'full', base: '0000aaaa', cursor: LATEST }),
      [rework(1)]: JSON.stringify({ head: H1, round: 1, items: [{ finding: 0, reason: 'not this one', why: 'struck' }] }),
      [retry(1)]: JSON.stringify({ head: H1, round: 1, steps: [{ finding: 1, role: 'reply' }] }),
    }
    const crashed = { itemId: 3, session: 'crashed', status: 'waiting' as const, head: H1, round: 1, retry: true as const }
    const r = await rig(on, {
      disk: files,
      state: { prs: { [KEY]: entryOf({ round: 1, decidedHead: H1, cursor: LATEST, mode: 'full', agentId: 'agent-old', chain: crashed }) } },
      agent: (role) => (role === 'reviewer' ? { batch: REWORK } : { batch: REWORK }),
    })
    await tick(r.e, S, ORG)
    // The retry may have gone out: not made again. The rework still is, by a fresh reviewer.
    expect(r.disk[retry(1)]).toBe('null\n')
    const reviewer = r.spawns.find((x) => x.role === 'reviewer')
    expect(reviewer?.prompt).toContain('Rework needed:')
    expect(reviewer?.prompt).toContain('not this one')
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    setRoutineSink(undefined)
  })

  test('a released retry chain is made again as only what it owed', async (_$, on) => {
    await resetForTests()
    const a = await rig(on, { world: { rejectRealAt: 1 } })
    await strikeThenFail(a)
    await tick(a.e, S, ORG)
    expect(a.entry()?.chain).toMatchObject({ round: 1, status: 'waiting', retry: true })
    // The session ends with the retry waiting: dropped, then released.
    await dropPending(a.e)
    await prReviewRoutine(a.e, S).stop()
    expect(a.entry()?.chain).toMatchObject({ released: true })

    const b = await rig(on, { session: 'other', disk: { ...a.disk } })
    await tick(b.e, S, ORG)
    // The reply alone, as the retry had it: the summary and the struck comment are not queued again.
    expect(b.spawns).toEqual([])
    expect(b.w.queue().map((i) => [i.origin?.key, i.steps?.map((x) => x.stdin)])).toEqual([[`${ORG}/web#7@1`, ['❕[nit] y']]])
    expect(b.entry()?.chain).toMatchObject({ session: 'other', status: 'waiting', retry: true })
    setRoutineSink(undefined)
  })

  test('a released rework chain is made again from its items, not queued from its verified batch', async (_$, on) => {
    await resetForTests()
    const a = await rig(on, {
      wake: () => ({ batch: REWORK }),
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: REWORK } : {}),
    })
    await tick(a.e, S, ORG)
    const first = a.w.queue()[0]!
    await decided(a, async () => {
      await strike(a.e, first.id, 2, 'already answered')
      await approve(a.e, [first.id], 'command')
    })
    await tick(a.e, S, ORG)
    expect(a.w.queue()[0]!.origin?.key).toBe(`${ORG}/web#7@2`)
    // The session ends with the rework waiting. Queued again from round 2's
    // verified.json it would carry whatever that batch holds; it is owed only
    // the rework of round 1's items.
    await dropPending(a.e)
    await prReviewRoutine(a.e, S).stop()

    const b = await rig(on, { session: 'other', disk: { ...a.disk }, agent: (role) => (role === 'reviewer' ? { batch: REWORK } : { batch: REWORK }) })
    await tick(b.e, S, ORG)
    // A rework round of its own again, by a fresh reviewer, from round 1's items.
    const reviewer = b.spawns.find((x) => x.role === 'reviewer')
    expect(reviewer?.vars.round).toBe('3')
    expect(reviewer?.prompt).toContain('already answered')
    expect(b.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@3`])
    expect(b.entry()).toMatchObject({ round: 3, reworks: 1 })
    setRoutineSink(undefined)
  })

  test('two diff errors on one head end its redo until a push', async (_$, on) => {
    await resetForTests()
    // Every dry run of the replacement's line reads differently from the last.
    let n = 0
    const r = await rig(on, {
      ancestors: [[H1, H2]],
      wake: () => ({ batch: REWORK }),
      agent: (_role, k) => (k >= 2 ? { batch: REWORK } : {}),
      previewFor: (argv) => (argv.includes('--file') && argv[argv.indexOf('--line') + 1] === '4' ? `would comment (${++n})` : undefined),
    })
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await decided(r, async () => {
      await strike(r.e, first.id, 3, 'wrong premise')
      await approve(r.e, [first.id], 'command')
    })
    for (let k = 1; k <= 2; k++) {
      await tick(r.e, S, ORG)
      const reworked = r.w.queue()[0]!
      await decided(r, () => approve(r.e, [reworked.id], 'command'))
      expect(r.entry()).toMatchObject({ failures: k, failedHead: H1 })
    }
    // Two on that head, told once; no third rework, and what it would have
    // reworked named as it is dropped; nothing else on that head.
    // Said in the notice of the chain that was not sent, once.
    expect(r.notices.map((x) => x.text).filter((t) => t.includes('failed twice'))).toEqual([expect.stringMatching(/^PR #7: review #\d+ was not sent: .*failed twice on this head, and is skipped until a new push$/)])
    const spawned = r.spawns.length
    await tick(r.e, S, ORG)
    await tick(r.e, S, ORG)
    expect(r.spawns.length).toBe(spawned)
    expect(r.w.queue()).toEqual([])
    expect(r.notices.map((x) => x.text)).toContain('PR #7: not reworked, as its review failed twice on this head: the summary; finding 0 (blocker, src/a.ts:3)')
    // A push starts it again.
    r.server.heads['7'] = H2
    await tick(r.e, S, ORG)
    expect(r.spawns.slice(spawned).map((x) => [x.role, x.vars.head])).toEqual([['reviewer', H2], ['verifier', H2]])
    setRoutineSink(undefined)
  })

  test('a review asked for just after a take-over leaves the old session’s live chain alone', async (_$, on) => {
    await resetForTests()
    const live = { itemId: 3, session: 'sess-a', status: 'waiting' as const, head: H1, round: 1 }
    const state = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', chain: live }) } }
    const r = await rig(on, { session: 'sess-b', state, disk: { [`${round(1)}/verified.json`]: JSON.stringify(BATCH) } })
    // This session took the role a moment ago: the old one marks its chains at its next heartbeat.
    r.disk[markerPath(ROOT)] = JSON.stringify({ session: 'sess-b', name: 'b', org: ORG, startedAt: NOW, heartbeatAt: NOW })
    await tick(r.e, S, ORG, { repo: 'web', id: '7' })
    expect(r.spawns).toEqual([])
    expect(r.w.queue()).toEqual([])
    expect(r.entry()?.chain).toEqual(live)
    // Past the grace, the old session never said: it crashed.
    r.disk[markerPath(ROOT)] = JSON.stringify({ session: 'sess-b', name: 'b', org: ORG, startedAt: NOW - STALE_MS - 1, heartbeatAt: NOW })
    await tick(r.e, S, ORG, { repo: 'web', id: '7' })
    expect(r.spawns.map((x) => [x.role, x.vars.round])).toEqual([['reviewer', '2'], ['verifier', '2']])
    expect(r.entry()?.chain).toMatchObject({ session: 'sess-b', round: 2, status: 'waiting' })
    setRoutineSink(undefined)
  })

  test('a rework that fails part-way is not overtaken by a fresh review in the same tick', async (_$, on) => {
    await resetForTests()
    let refusing = true
    const r = await rig(on, {
      // The pull request cannot be read once, as the reviewer finishes its rework.
      wake: () => ({ batch: REWORK, then: () => { r.server.prFails = 1 } }),
      previewFor: () => (refusing ? { out: 'antler: error: the pull request is being rebased', exit: 1 } : undefined),
    })
    await tick(r.e, S, ORG)
    refusing = false
    await tick(r.e, S, ORG)
    expect(r.sends.length).toBe(1)
    // Its round dropped; no fresh review over it, and the rework still owed.
    expect(r.spawns.length).toBe(2)
    expect(r.w.queue()).toEqual([])
    expect(r.entry()?.round).toBe(1)
    expect(r.file(rework(1))).toMatchObject({ items: [{ finding: 'summary' }, { finding: 1 }, { finding: 0 }] })
    setRoutineSink(undefined)
  })
})

// A chain the person took (approved) in a session the role then left is that
// session's to record. Its sink may run under another session id (a /clear
// gives the session a new one), or never (the session closed mid-send): the
// pull request must not wait on it for good.
describe('a chain taken elsewhere', () => {
  const verified = { [`${round(1)}/verified.json`]: JSON.stringify(BATCH), [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }) }
  const STEPS = JSON.stringify([{ entry: 0, finding: 'summary', role: 'summary' }, { entry: 1, finding: 1, role: 'reply' }, { entry: 2, finding: 0, role: 'inline' }])
  const sentChain = (id: number) =>
    CHAIN_ITEM(id, 1, {
      status: 'sent',
      preflight: { argv: ['antler', 'pr', '7', '--repo', 'web', '--for', ORG, '--json'], field: 'source.commit', expect: H1 },
      steps: [step(1, { entry: 0, status: 'sent' }), step(2, { entry: 1, status: 'struck', struck: { reason: 'not this one' } }), step(3, { entry: 2, status: 'sent' })],
    })

  test('a /clear gives the session a new id, and its sink still records the chain it queued', async (_$, on) => {
    await resetForTests()
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const item = r.w.queue()[0]!
    // The conversation is cleared: the same process, the same queue, a new session id.
    ;(r.e.session as unknown as { id: () => Promise<string> }).id = async () => 'sess-after-clear'
    await decided(r, () => approve(r.e, [item.id], 'command'))
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: item.id, status: 'decided' } })
    expect(history(r).length).toBe(3)
    setRoutineSink(undefined)
  })

  test('one never recorded is decided at its head once taken for longer than STALE_MS, and the person told once', async (_$, on) => {
    await resetForTests()
    const taken = (at: number) => ({ prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', chain: { itemId: 5, session: 'old', status: 'waiting' as const, head: H1, round: 1, taken: true as const, takenAt: at } }) } })
    // Taken a moment ago: still the session's that took it.
    const fresh = await rig(on, { state: taken(NOW - 60_000), disk: verified })
    await tick(fresh.e, S, ORG)
    expect(fresh.entry()?.chain).toMatchObject({ status: 'waiting', taken: true })
    expect(fresh.notices).toEqual([])

    const r = await rig(on, { state: taken(NOW - STALE_MS - 1), disk: verified })
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: 5, session: 'old', status: 'decided', resolved: true } })
    expect(r.entry()?.chain?.taken).toBeUndefined()
    expect(r.w.store()).toEqual([])
    expect(r.spawns).toEqual([])
    expect(r.notices.filter((n) => n.text.includes('never recorded')).length).toBe(1)
    expect(r.log()).toContain('never recorded')
    await tick(r.e, S, ORG)
    expect(r.notices.filter((n) => n.text.includes('never recorded')).length).toBe(1)
    setRoutineSink(undefined)
  })

  // The session that took it may have sent some or all of what it retried:
  // its retry.json made again would queue those comments a second time.
  test('a retry chain never recorded is not made again from its retry.json', async (_$, on) => {
    await resetForTests()
    const chain = { itemId: 5, session: 'old', status: 'waiting' as const, head: H1, round: 1, retry: true as const, taken: true as const, takenAt: NOW - STALE_MS - 1 }
    const r = await rig(on, {
      state: { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', decidedHead: H1, retries: 1, agentId: 'agent-old', chain }) } },
      disk: {
        ...verified,
        [`${round(1)}/range.json`]: JSON.stringify({ head: H1, mode: 'full', base: '0000aaaa', cursor: LATEST }),
        [retry(1)]: JSON.stringify({ head: H1, round: 1, steps: [{ finding: 1, role: 'reply' }] }),
        // What the round's first chain struck is still owed, retry or not.
        [rework(1)]: JSON.stringify({ head: H1, round: 1, items: [{ finding: 0, reason: 'not this one', why: 'struck' }] }),
      },
      agent: () => ({ batch: REWORK }),
    })
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ decidedHead: H1, chain: { itemId: 5, status: 'decided', resolved: true } })
    expect(r.disk[retry(1)]).toBe('null\n')
    expect(r.w.store()).toEqual([])
    // That session's sink may still be writing: the pull request sits out this tick.
    expect(r.spawns).toEqual([])
    expect(r.file(rework(1))).toMatchObject({ items: [{ finding: 0 }] })
    // The next tick makes the rework, and the retry is not made again.
    await tick(r.e, S, ORG)
    expect(r.spawns.find((x) => x.role === 'reviewer')?.prompt).toContain('not this one')
    expect(r.w.queue().map((i) => [i.origin?.key, i.steps?.map((x) => x.stdin)])).toEqual([[`${ORG}/web#7@2`, ['⚠️[important] z']]])
    setRoutineSink(undefined)
  })

  // That session's sink did run: it wrote what failed again to retry.json and
  // the chain's rows to its history, and only its state write was lost under
  // another session's. What the person approved and failed is still owed.
  test('a taken retry chain its history holds keeps what it still owes', async (_$, on) => {
    await resetForTests()
    const chain = { itemId: 5, session: 'old', status: 'waiting' as const, head: H1, round: 1, retry: true as const, taken: true as const, takenAt: NOW - STALE_MS - 1 }
    const rows: HistoryRow[] = [{ at: NOW, round: 1, head: H1, finding: 1, tag: 'nit', side: false, outcome: 'failed', chain: 'old:5' }]
    const r = await rig(on, {
      state: { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', decidedHead: H1, retries: 1, chain }) } },
      disk: {
        ...verified,
        [historyPath(ROOT, ORG, 'web', '7')]: rows.map((x) => JSON.stringify(x)).join('\n') + '\n',
        [retry(1)]: JSON.stringify({ head: H1, round: 1, steps: [{ finding: 1, role: 'reply' }] }),
      },
    })
    await tick(r.e, S, ORG)
    expect(r.w.queue().map((i) => [i.origin?.key, i.steps?.map((x) => x.stdin)])).toEqual([[`${ORG}/web#7@1`, ['❕[nit] y']]])
    expect(r.notices.filter((n) => n.text.includes('never recorded'))).toEqual([])
    setRoutineSink(undefined)
  })

  test('one decided so is still recorded whole if its sink runs after all', async (_$, on) => {
    await resetForTests()
    const resolved = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', decidedHead: H1, chain: { itemId: 5, session: 'old', status: 'decided' as const, head: H1, round: 1, resolved: true as const } }) } }
    const r = await rig(on, { session: 'old', state: resolved, disk: { ...verified, [`${round(1)}/steps.json`]: STEPS } })
    await reviewSink(r.e, [sentChain(5)])
    expect(history(r).map((h) => [h.finding, h.outcome])).toEqual([['summary', 'sent'], [1, 'struck'], [0, 'sent']])
    expect(r.file(rework(1))).toMatchObject({ head: H1, items: [{ finding: 1, why: 'struck', reason: 'not this one' }] })
    expect(r.entry()?.chain).toEqual({ itemId: 5, session: 'old', status: 'decided', head: H1, round: 1 })
    // Handed over again, it is recorded once.
    await reviewSink(r.e, [sentChain(5)])
    expect(history(r).length).toBe(3)
    setRoutineSink(undefined)
  })
})

// The real plugin under the queue kit: its own session.start sets its own
// sink, in a session that is not the orchestrator.
describe('the plugin', () => {
  test('a session that is not the orchestrator records outcomes but does not rework', async ($, on) => {
    forgetBinary()
    const dir = round(1)
    const state: ReviewState = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', agentId: 'agent-x', chain: { itemId: 7, session: 'sess', status: 'waiting', head: H1, round: 1 } }) } }
    // The world says every path exists: each file the sink reads is there.
    const files: Record<string, string> = {
      [statePath(ROOT, ORG)]: JSON.stringify(state),
      [`${dir}/steps.json`]: JSON.stringify([{ entry: 0, finding: 'summary', role: 'summary' }, { entry: 1, finding: 1, role: 'reply' }, { entry: 2, finding: 0, role: 'inline' }]),
      [`${dir}/verified.json`]: JSON.stringify(BATCH),
      [rework(1)]: 'null\n',
      [retry(1)]: 'null\n',
      [historyPath(ROOT, ORG, 'web', '7')]: '',
      [logPath(ROOT, ORG)]: '',
      // Another session is the orchestrator.
      [`${ROOT}/orchestrator.json`]: JSON.stringify({ session: 'other', name: 'there (other)', org: ORG, startedAt: 0, heartbeatAt: 1_000_000 }),
    }
    const origin = { routine: 'pr-review', key: `${ORG}/web#7@1`, label: 'review #7 · 3' }
    const preflight = { argv: ['antler', 'pr', '7', '--repo', 'web', '--for', ORG, '--json'], field: 'source.commit', expect: H1 }
    // Approved here before the role moved: the reply sent, the inline struck, the summary held.
    const item = one(7, {
      status: 'sent', origin, preflight, cwd: CWD,
      steps: [
        step(1, { entry: 0, heldOnStrike: true, status: 'struck', struck: { reason: 'held for rework', held: true } }),
        step(2, { entry: 1, group: 1, status: 'sent', outcome: 'Replied: comment 44' }),
        step(3, { entry: 2, status: 'struck', struck: { reason: 'not this one' } }),
      ],
    })
    const w = world(on, { queue: [item], files })
    on('fs.write', async (_$, e) => {
      files[e.path] = e.text
      return { value: undefined } as never
    })
    on('env.get', async (_$, e) => ({ value: e.name === 'HOME' ? HOME : undefined }) as never)
    const spawned: string[] = []
    on('agent.spawn', async (_$, e) => {
      spawned.push(String(e.subagentType))
      return { deny: 'no agents here' } as never
    })
    await start($)
    await w.clock.advance(1500)

    // Recorded, by this session's own sink.
    expect(w.store()).toEqual([])
    const rows = files[historyPath(ROOT, ORG, 'web', '7')]!.split('\n').filter((l) => l !== '').map((l) => JSON.parse(l) as HistoryRow)
    expect(rows.map((h) => [h.finding, h.outcome])).toEqual([['summary', 'held'], [1, 'sent'], [0, 'struck']])
    expect(rows[1]).toMatchObject({ tag: 'nit', output: 'Replied: comment 44', chain: 'sess:7' })
    expect(JSON.parse(files[rework(1)]!)).toEqual({
      head: H1, round: 1,
      items: [{ finding: 'summary', reason: 'held for rework', why: 'held' }, { finding: 0, reason: 'not this one', why: 'struck' }],
    })
    const after = (JSON.parse(files[statePath(ROOT, ORG)]!) as ReviewState).prs[KEY]
    expect(after).toMatchObject({ decidedHead: H1, chain: { itemId: 7, status: 'decided' } })

    // But not reworked here: nothing is spawned or queued, however long it waits.
    await w.clock.advance(20 * 60_000)
    expect(spawned).toEqual([])
    expect(w.store()).toEqual([])
    expect(JSON.parse(files[rework(1)]!)).toMatchObject({ items: [{ finding: 'summary' }, { finding: 0 }] })
  })
})
