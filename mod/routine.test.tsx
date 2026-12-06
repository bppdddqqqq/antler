import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface } from 'claude-code'

import { forgetBinary, readField } from './queue/cli'
import { approve, deny, dismiss, offerDelivery, resetForTests, setRoutineSink, strike } from './queue/decide'
import { setInteractive } from './queue/gate'
import { failPreflight, recordTold, strikeSteps, stripText, withdrawRoutine, type Item } from './queue/model'
import { outcomeMessage } from './queue/outcome'
import { queueRoutineChain } from './queue/routine'
import { cardLines } from './queue/sheet'
import { CWD, flush, fresh, one, pickIn, settled, start, step, world } from './queue/testkit'
import type { Card, Origin, Preflight, Step } from './types'

// Items a routine queued from code, not an agent: their outcomes go to the
// routine's sink, never into an `[antler-queue]` message, and no agent can
// take them back.

const ORIGIN: Origin = { routine: 'r', key: 'k', label: 'L' }

type R = { result?: string; deny?: string }
const remove = ($: unknown, ids: unknown) =>
  ($ as unknown as { tool: { call: (x: unknown) => Promise<R> } }).tool.call({ tool: 'mcp__antler__queue_remove', ids })

// A sink that records the ids of each hand-over; `fails` throws on the first n.
const recorder = (fails = 0) => {
  const got: number[][] = []
  const sink = async (items: Item[]) => {
    if (fails > 0) {
      fails -= 1
      throw new Error('history not written')
    }
    got.push(items.map((i) => i.id))
  }
  return { got, sink }
}

// The decide core as this file loads it. The plugin's hooks run an instance of
// the module of their own, which a sink set here never reaches, and a test's
// `$` reaches only the nouns its own module hooks, so these tests offer
// delivery themselves on an engine faked here: the world's store, a clock
// whose `after` and `every` fire as `advance` passes them, and a prompt that
// records what is submitted. Where the engine cannot say which pane has the
// keyboard, the gate takes it that none has.
const core = (w: { engine: EngineInterface }) => {
  const prompts: string[] = []
  let now = 0
  const timers: { at: number; every?: number; fn: () => void; live: boolean }[] = []
  const arm = (ms: number, fn: () => void, every?: number) => {
    const t = { at: now + ms, every, fn, live: true }
    timers.push(t)
    return { cancel: () => { t.live = false } }
  }
  const e = {
    state: w.engine.state,
    clock: {
      now: async () => now,
      after: (ms: number, fn: () => void) => arm(ms, fn),
      every: (ms: number, fn: () => void) => arm(ms, fn, ms),
    },
    prompt: {
      submit: async ({ text }: { text: string }) => {
        prompts.push(text)
        return { text }
      },
    },
    ui: { toast: () => undefined },
  } as unknown as EngineInterface
  // Runs every timer due within `ms`, in time order, letting each one's work settle.
  const advance = async (ms: number) => {
    const end = now + ms
    for (;;) {
      await flush()
      const due = timers.filter((t) => t.live && t.at <= end).sort((a, b) => a.at - b.at)[0]
      if (due === undefined) break
      now = due.at
      if (due.every !== undefined) due.at += due.every
      else due.live = false
      due.fn()
    }
    now = end
    await flush()
  }
  return { e, prompts, advance }
}

describe('routine items', () => {
  test('a ready routine item goes to the sink and never to the agent', async (_$, on) => {
    await resetForTests()
    const r = recorder()
    setRoutineSink(r.sink)
    const w = world(on, { queue: [one(7, { status: 'sent', outcome: 'ok', origin: ORIGIN })] })
    const c = core(w)
    offerDelivery(c.e)
    await c.advance(1500)
    expect(r.got).toEqual([[7]])
    expect(c.prompts).toEqual([])
    expect(w.store()).toEqual([])
    setRoutineSink(undefined)
  })

  test('an agent item still reaches the agent beside a routine one, which stays out of the message', async (_$, on) => {
    await resetForTests()
    const r = recorder()
    setRoutineSink(r.sink)
    const w = world(on, { queue: [one(7, { status: 'sent', outcome: 'ok', origin: ORIGIN }), one(8, { status: 'sent', outcome: 'posted' })] })
    const c = core(w)
    offerDelivery(c.e)
    await c.advance(1500)
    expect(r.got).toEqual([[7]])
    expect(c.prompts.length).toBe(1)
    expect(c.prompts[0]).toContain('#8 sent')
    expect(c.prompts[0]).not.toContain('#7')
    expect(w.store()).toEqual([])
    setRoutineSink(undefined)
  })

  test('with no sink a ready routine item stays ready', async (_$, on) => {
    await resetForTests()
    setRoutineSink(undefined)
    const w = world(on, { queue: [one(7, { status: 'sent', outcome: 'ok', origin: ORIGIN })] })
    const c = core(w)
    offerDelivery(c.e)
    await c.advance(1500)
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[7, 'sent']])
    expect(c.prompts).toEqual([])
  })

  test('a sink that throws leaves the item ready, and the safety net hands it over again', async (_$, on) => {
    await resetForTests()
    const r = recorder(1)
    setRoutineSink(r.sink)
    const w = world(on, { queue: [one(7, { status: 'failed', outcome: 'boom', origin: ORIGIN })] })
    const c = core(w)
    offerDelivery(c.e)
    await c.advance(1500)
    expect(r.got).toEqual([])
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[7, 'failed']])
    expect(c.prompts).toEqual([])
    await c.advance(15_000)
    expect(r.got).toEqual([[7]])
    expect(w.store()).toEqual([])
    expect(c.prompts).toEqual([])
    setRoutineSink(undefined)
  })

  test('queue_remove from the main conversation cannot remove a routine item', async ($, on) => {
    await resetForTests()
    const w = world(on, { queue: [one(7, { origin: ORIGIN })] })
    await start($)
    const r = await remove($, [7])
    expect(r.result).toBeUndefined()
    expect(r.deny).toContain("#7: the person's own write, queued by their routine")
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[7, 'waiting']])
    expect(w.toasts.some((t) => t.includes('removed'))).toBe(false)
  })

  test('a decided routine item is still named as the person\'s, never as an outcome the agent will be told', async ($, on) => {
    await resetForTests()
    const w = world(on, { queue: [one(7, { status: 'denied', reason: 'no', origin: ORIGIN })] })
    await start($)
    const r = await remove($, [7])
    expect(r.deny).toContain("#7: the person's own write")
    expect(r.deny).not.toContain('[antler-queue]')
  })

  test('withdrawRoutine removes only waiting routine items', async (_$, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [
        one(1, { origin: ORIGIN, snapshot: 'sess-1' }),
        one(2, { origin: ORIGIN, status: 'approved' }),
        one(3),
      ],
    })
    // The world's store, with a process that records what it runs.
    const runs: (readonly string[])[] = []
    const e = {
      ...(w.engine as object),
      process: { run: async (argv: readonly string[]) => {
        runs.push(argv)
        return { exitCode: 0, stdout: '', stderr: '' }
      } },
    } as unknown as EngineInterface
    const removed = await withdrawRoutine(e, [1, 2, 3])
    expect(removed.map((i) => i.id)).toEqual([1])
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[2, 'approved'], [3, 'waiting']])
    // Its copies go with it.
    expect(runs).toEqual([['/opt/antler', '__snapshot', '--remove', 'sess-1']])
  })

  test('the strip shows a routine item by its label', () => {
    const chain = one(7, {
      origin: { routine: 'pr-review', key: 'k', label: 'review #1210 · 5' },
      steps: [step(1), step(2), step(3)],
    })
    const text = stripText([chain, one(8)], 200)
    expect(text).toContain('#7 review #1210 · 5')
    expect(text).not.toContain('chain of 3')
    expect(text).toContain('#8 pr comment 8')
    // Nothing in a label can drive the terminal.
    expect(stripText([one(9, { origin: { ...ORIGIN, label: 'review \u001b[2J#1' } })], 200)).toContain('#9 review [2J#1')
  })
})

// The routine queues from code, on the engine of the hook that runs it. Here
// that engine is built over the world: its store and its process answers, a
// clock, the session's id, and a toast that records. The module state the
// routine reads (the binary found, whether anyone can answer) is this file's
// own instance's, so each test sets it.
const routineEngine = (w: ReturnType<typeof world>, interactive = true) => {
  forgetBinary()
  setInteractive(interactive)
  const toasts: string[] = []
  const e = {
    ...(w.engine as object),
    process: w.process,
    env: { get: async () => undefined },
    plugin: { root: '/plugins/antler' },
    clock: { now: async () => 5 },
    session: { id: async () => 'sess' },
    fs: { exists: async () => true },
    ui: { toast: (t: string) => { toasts.push(t) } },
    command: { register: async ({ name }: { name: string }) => ({ command: name }) },
  } as unknown as EngineInterface
  return { e, toasts }
}

const PREFLIGHT: Preflight = { argv: ['antler', 'pr', 'show', '7', '--json'], field: 'head', expect: 'abc123' }
const comment = (id: string, message: string) => ({ tool: 'mcp__antler__pr_comment', args: { id, message } })

describe('a routine chain queued from code', () => {
  test('a routine chain is queued from tool entries with its origin and no agent', async (_$, on) => {
    const w = world(on)
    const { e, toasts } = routineEngine(w)
    const r = await queueRoutineChain(e, ORIGIN, [
      { ...comment('7', 'the summary'), heldOnStrike: true },
      { ...comment('7', 'a reply'), group: 3 },
    ], { why: 'review\n#7 \u001b[2J', cwd: CWD, preflight: PREFLIGHT })
    expect(r.refused).toEqual([])
    expect(w.queue().length).toBe(1)
    const item = w.queue()[0]!
    expect(r.item).toEqual(item)
    expect(item.status).toBe('waiting')
    expect(item.steps?.length).toBe(2)
    expect(item.origin).toEqual(ORIGIN)
    expect(item.agent).toBeUndefined()
    expect(item.preflight).toEqual(PREFLIGHT)
    expect(item.why).toBe('review #7 [2J')
    expect(item.steps?.map((s) => [s.n, s.entry, s.stdin, s.previewOk])).toEqual([[1, 0, 'the summary', true], [2, 1, 'a reply', true]])
    expect(item.steps?.[0]?.heldOnStrike).toBe(true)
    expect(item.steps?.[0]?.group).toBeUndefined()
    expect(item.steps?.[1]?.group).toBe(3)
    expect(item.steps?.[1]?.heldOnStrike).toBeUndefined()
    // Queued as any write is: the queue latched, the person told, nothing sent.
    expect(w.latched()).toBe(true)
    expect(toasts).toEqual([`antler write #${item.id} queued`])
    expect(w.real).toEqual([])
    expect(w.dry.map((d) => d.stdin)).toEqual(['the summary', 'a reply'])
  })

  test('one entry is still a chain', async (_$, on) => {
    const w = world(on)
    const { e } = routineEngine(w)
    const r = await queueRoutineChain(e, ORIGIN, [comment('7', 'only')], { why: 'review #7', cwd: CWD })
    expect(r.item?.steps?.map((s) => [s.n, s.entry])).toEqual([[1, 0]])
    expect(r.item?.preflight).toBeUndefined()
  })

  test('an entry whose dry run fails is refused with its preview and the rest are queued', async (_$, on) => {
    const w = world(on, { previewFor: (argv) => (argv[3] === '8' ? { out: 'anchor not in diff', exit: 1 } : undefined) })
    const { e } = routineEngine(w)
    const r = await queueRoutineChain(e, ORIGIN, [comment('7', 'kept'), comment('8', 'misplaced')], { why: 'review #7', cwd: CWD })
    expect(r.refused).toEqual([{ index: 1, why: expect.stringContaining('dry run'), preview: expect.stringMatching(/anchor not in diff/) }])
    expect(w.queue().length).toBe(1)
    expect(r.item?.steps?.map((s) => [s.n, s.entry, s.stdin])).toEqual([[1, 0, 'kept']])
    expect(w.real).toEqual([])
  })

  test('a step names the entry it came from when an earlier one was refused', async (_$, on) => {
    const w = world(on, { previewFor: (argv) => (argv[3] === '8' ? { out: 'anchor not in diff', exit: 1 } : undefined) })
    const { e } = routineEngine(w)
    const r = await queueRoutineChain(e, ORIGIN, [comment('8', 'misplaced'), { ...comment('7', 'kept'), group: 2 }], { why: 'review #7', cwd: CWD })
    expect(r.refused.map((x) => x.index)).toEqual([0])
    expect(r.item?.steps?.map((s) => [s.n, s.entry, s.group])).toEqual([[1, 1, 2]])
  })

  test('when every entry is refused nothing is queued', async (_$, on) => {
    const w = world(on, { previewFor: () => ({ out: 'anchor not in diff', exit: 1 }) })
    const { e, toasts } = routineEngine(w)
    const r = await queueRoutineChain(e, ORIGIN, [
      // One whose file was copied for the queue: the copy goes with it.
      { tool: 'issue_attach', args: { key: 'K-1', file: ['a.txt'] } },
      comment('8', 'misplaced'),
      { tool: 'pr_frobnicate', args: {} },
    ], { why: 'review #7', cwd: CWD })
    expect(r.item).toBeNull()
    expect(r.refused.map((x) => [x.index, x.preview !== undefined])).toEqual([[0, true], [1, true], [2, false]])
    expect(r.refused[2]?.why).toContain('no write tool by that name')
    expect(w.store()).toEqual([])
    expect(w.snapshots.length).toBe(1)
    expect(w.removed).toEqual([w.snapshots[0]!.argv[2]])
    expect(w.latched()).toBe(false)
    expect(toasts).toEqual([])
    expect(w.real).toEqual([])
  })

  test('no entries queue nothing and run nothing', async (_$, on) => {
    const w = world(on)
    const { e } = routineEngine(w)
    expect(await queueRoutineChain(e, ORIGIN, [], { why: 'review #7', cwd: CWD })).toEqual({ item: null, refused: [] })
    expect(w.store()).toEqual([])
    expect(w.classified).toEqual([])
  })

  test('in a session nobody can answer nothing is queued or previewed', async (_$, on) => {
    const w = world(on)
    const { e } = routineEngine(w, false)
    await expect(queueRoutineChain(e, ORIGIN, [comment('7', 'x')], { why: 'review #7', cwd: CWD })).rejects.toThrow('No one can answer')
    expect(w.store()).toEqual([])
    expect(w.dry).toEqual([])
  })
})

// A sink that keeps every item it is handed.
const keeper = () => {
  const got: Item[][] = []
  setRoutineSink(async (items) => {
    got.push(items)
  })
  return got
}

// The person strikes single steps of a routine chain (the rest is sent on
// approval) or dismisses it (nothing sent, nothing reworked). An agent's
// chain is still decided whole.
describe('striking and dismissing a routine chain', () => {
  test('striking a step leaves the others to be sent and records the reason', async (_$, on) => {
    const w = world(on, { queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2), step(3)] })] })
    const f = await fresh(w)
    const got = keeper()
    expect(await strike(f.e, 7, 2, 'wrong premise')).toEqual({ id: 7, ok: true })
    expect(w.store()[0]?.status).toBe('waiting')
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual(['s1', 's3'])
    expect(got.length).toBe(1)
    const done = got[0]![0]!
    expect(done.status).toBe('sent')
    expect(done.steps?.map((s) => s.status)).toEqual(['sent', 'struck', 'sent'])
    expect(done.steps?.[1]?.struck).toEqual({ reason: 'wrong premise' })
    expect(f.told).toEqual([])
    expect(w.store()).toEqual([])
    setRoutineSink(undefined)
  })

  test('a failure leaves struck steps struck and the later waiting ones not run', async (_$, on) => {
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2), step(3), step(4)] })],
    })
    const f = await fresh(w, { rejectRealAt: 2 })
    const got = keeper()
    await strike(f.e, 7, 3, 'not needed')
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual(['s1', 's2'])
    const done = got.flat()[0]!
    expect(done.status).toBe('failed')
    expect(done.steps?.map((s) => s.status)).toEqual(['sent', 'failed', 'struck', 'notrun'])
    expect(done.steps?.[2]?.struck).toEqual({ reason: 'not needed' })
    setRoutineSink(undefined)
  })

  test('striking a reply strikes its group', async (_$, on) => {
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2, { group: 5 }), step(3, { group: 5 }), step(4, { group: 6 })] })],
    })
    expect(await strikeSteps(w.engine, 7, 3, 'already fixed')).toBe('struck')
    const steps = w.store()[0]!.steps!
    expect(steps.map((s) => s.status)).toEqual(['waiting', 'struck', 'struck', 'waiting'])
    expect(steps[1]?.struck).toEqual({ reason: 'already fixed' })
    expect(steps[2]?.struck).toEqual({ reason: 'already fixed' })
    expect(w.store()[0]?.status).toBe('waiting')
  })

  test('striking any comment holds the summary', async (_$, on) => {
    const w = world(on, {
      queue: [
        one(7, { origin: ORIGIN, steps: [step(1, { heldOnStrike: true }), step(2), step(3)] }),
        one(8, { origin: ORIGIN, steps: [step(1, { heldOnStrike: true }), step(2)] }),
      ],
    })
    expect(await strikeSteps(w.engine, 7, 3, 'nit')).toBe('struck')
    const steps = w.store()[0]!.steps!
    expect(steps.map((s) => s.status)).toEqual(['struck', 'waiting', 'struck'])
    expect(steps[0]?.struck).toEqual({ reason: 'held for rework', held: true })
    expect(steps[2]?.struck).toEqual({ reason: 'nit' })
    // The summary struck itself is the person's verdict, and holds nothing.
    expect(await strikeSteps(w.engine, 8, 1, 'too long')).toBe('struck')
    expect(w.store()[1]!.steps!.map((s) => [s.status, s.struck])).toEqual([['struck', { reason: 'too long' }], ['waiting', undefined]])
  })

  test('striking every step denies the chain', async (_$, on) => {
    await resetForTests()
    const got = keeper()
    const w = world(on, { queue: [one(7, { origin: ORIGIN, steps: [step(1, { snapshot: 'sess-7-1' }), step(2)] })] })
    const c = core(w)
    const e = { ...(c.e as object), process: w.process } as unknown as EngineInterface
    expect(await strikeSteps(e, 7, 1, 'wrong premise')).toBe('struck')
    expect(w.removed).toEqual([])
    expect(await strike(e, 7, 2, 'not this either')).toEqual({ id: 7, ok: true })
    const item = w.store()[0]!
    expect(item.status).toBe('denied')
    expect(item.reason).toBe('not this either')
    expect(item.steps?.map((s) => [s.status, s.struck?.reason])).toEqual([['struck', 'wrong premise'], ['struck', 'not this either']])
    // Its copies go, as a deny's do; the routine is handed it; nothing was sent.
    expect(w.removed).toEqual(['sess-7-1'])
    await c.advance(1500)
    expect(got.flat().map((i) => [i.id, i.status])).toEqual([[7, 'denied']])
    expect(w.store()).toEqual([])
    expect(w.real).toEqual([])
    setRoutineSink(undefined)
  })

  test('a strike on an agent chain is refused', async (_$, on) => {
    const w = world(on, {
      queue: [
        one(8, { steps: [step(1), step(2)] }),
        one(7, { origin: ORIGIN, status: 'approved', steps: [step(1), step(2)] }),
        one(9, { origin: ORIGIN, steps: [step(1, { status: 'struck', struck: { reason: 'no' } }), step(2)] }),
      ],
    })
    const before = w.store()
    expect(await strikeSteps(w.engine, 8, 1, 'no')).toBe('not-waiting')
    // Nor a routine chain already approved, a step already struck, a step or a chain that is not there.
    expect(await strikeSteps(w.engine, 7, 1, 'no')).toBe('not-waiting')
    expect(await strikeSteps(w.engine, 9, 1, 'again')).toBe('not-waiting')
    expect(await strikeSteps(w.engine, 9, 5, 'no')).toBe('not-waiting')
    expect(await strikeSteps(w.engine, 99, 1, 'no')).toBe('not-waiting')
    expect(w.store()).toEqual(before)
    expect(await strike(w.engine, 8, 1, 'no')).toEqual({ id: 8, ok: false, why: "#8 is not a routine chain: only a routine chain's steps can be struck" })
    expect((await strike(w.engine, 7, 1, 'no')).why).toBe('#7 is already approved')
    expect((await strike(w.engine, 9, 1, 'no')).why).toBe('#9.1 is already struck')
    expect((await strike(w.engine, 9, 5, 'no')).why).toBe('#9 has no step 5')
    expect((await strike(w.engine, 99, 1, 'no')).why).toBe('#99 is not in the queue')
    expect(w.store()).toEqual(before)
  })

  test('dismiss ends a routine chain with no rework flag set wrongly', async (_$, on) => {
    await resetForTests()
    const got = keeper()
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2)] }), one(8), one(9, { origin: ORIGIN, steps: [step(1)] })],
    })
    const c = core(w)
    expect(await dismiss(c.e, [7, 8])).toEqual([{ id: 7, ok: true }, { id: 8, ok: false, why: 'only a routine item can be dismissed' }])
    // A deny sends the review to rework: it is no dismissal.
    await deny(c.e, [9], 'wrong file')
    await c.advance(1500)
    expect(got.flat().map((i) => [i.id, i.status, i.dismissed, i.reason])).toEqual([
      [7, 'denied', true, undefined],
      [9, 'denied', undefined, 'wrong file'],
    ])
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[8, 'waiting']])
    expect(c.prompts).toEqual([])
    // Once decided, it is not dismissed again.
    expect(await dismiss(c.e, [7])).toEqual([{ id: 7, ok: false, why: '#7 is not in the queue' }])
    setRoutineSink(undefined)
  })

  test('/antler-strike 7.2 reason strikes; /antler-dismiss 7 dismisses', async ($, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [
        one(7, { origin: ORIGIN, steps: [step(1), step(2), step(3)] }),
        one(8, { steps: [step(1), step(2)] }),
        one(9, { origin: ORIGIN, steps: [step(1)] }),
      ],
    })
    await start($)
    const run = async (command: string, args: string) =>
      (await ($ as unknown as { command: { run: (x: unknown) => Promise<{ text?: string }> } }).command.run({ command, args, origin: { kind: 'composer' } })).text
    expect(await run('antler-strike', '7.2 wrong premise')).toBe('#7.2 struck')
    expect(w.store()[0]?.steps?.map((s) => s.status)).toEqual(['waiting', 'struck', 'waiting'])
    expect(w.store()[0]?.steps?.[1]?.struck).toEqual({ reason: 'wrong premise' })
    // An agent's chain is decided whole; a strike names a step and gives a reason.
    expect(await run('antler-strike', '8.1 no')).toBe("#8 is not a routine chain: only a routine chain's steps can be struck")
    expect(await run('antler-strike', '7 no')).toContain('Usage: /antler-strike')
    expect(await run('antler-strike', '7.3')).toContain('Usage: /antler-strike')
    expect(w.store()[0]?.steps?.map((s) => s.status)).toEqual(['waiting', 'struck', 'waiting'])
    // Striking the last step left is a deny, and the answer says so.
    expect(await run('antler-strike', '#9.1 not wanted')).toBe('#9.1 struck: every step of #9 is struck now, so #9 is denied')
    expect(w.store().find((i) => i.id === 9)).toMatchObject({ status: 'denied', reason: 'not wanted' })
    expect(await run('antler-dismiss', '7 8')).toBe('#7 dismissed\n#8: only a routine item can be dismissed')
    expect(w.store().find((i) => i.id === 7)).toMatchObject({ status: 'denied', dismissed: true })
    expect(w.store().find((i) => i.id === 8)?.status).toBe('waiting')
    expect(w.real).toEqual([])
  })
})

// The queue pane offers striking and dismissing on a routine chain, and draws
// what was struck. Mounted as the queue's own pane tests mount it.
describe('striking and dismissing in the queue pane', () => {
  const PANE = {
    plugin: 'antler',
    component: 'Pane',
    requestId: 'antler-queue',
    props: { title: 'antler queue', isFocused: false, bodyColumns: 100, placement: 'dock', scroll: { offset: 0, bodyRows: 30 }, view: {} },
  } as const
  type Found = { text?: string; props?: Record<string, unknown> }
  type Ui = {
    find: (q: unknown) => Promise<Found | undefined>
    findAll: (q: unknown) => Promise<Found[]>
    select: (t: { key: string; value: string }) => Promise<unknown>
    unmount: () => Promise<void>
  }
  const mount = ($: unknown) => ($ as { ui: { mount: (x: unknown) => Promise<Ui> } }).ui.mount({ ...PANE, surface: 'terminal' })
  // The menu's options as drawn now.
  const menu = async (ui: Ui) => (await ui.find({ type: 'Select' }))?.props?.options as { value: string; label?: string }[]
  const REASONS = ['No reason', 'Not needed', 'Wrong target or content']

  test('a routine chain offers Strike; an agent chain does not', async ($, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2)] }), one(8, { steps: [step(1), step(2)] })],
      ask: ['dismiss', 'dismiss'],
    })
    await start($)
    const ui = await mount($)
    await pickIn(ui, 7)
    expect(w.asks[0]?.options).toEqual(['Approve #7', 'Strike from #7', 'Deny #7', 'Show details #7'])
    await pickIn(ui, 8)
    expect(w.asks[1]?.options).toEqual(['Approve #8', 'Deny #8', 'Show details #8'])
    expect(w.asks[1]?.options).not.toContain('Strike from #8')
    await ui.unmount()
  })

  test('Strike lists the waiting steps, asks a reason, strikes', async ($, on) => {
    await resetForTests()
    const w = world(on, { queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2), step(3)] }), one(8)] })
    await start($)
    const ui = await mount($)
    w.opts.ask = ['Strike from #7']
    await pickIn(ui, 7)
    expect(await menu(ui)).toEqual([
      { value: '7.1', label: '#7.1  antler pr comment 7 -m s1' },
      { value: '7.2', label: '#7.2  antler pr comment 7 -m s2' },
      { value: '7.3', label: '#7.3  antler pr comment 7 -m s3' },
      { value: 'back', label: 'Back' },
    ])
    w.opts.ask = ['wrong premise']
    await ui.select({ key: 'queue', value: '7.2' })
    const asked = w.asks.at(-1)!
    expect(asked.header).toBe('Strike')
    expect(asked.question).toContain('#7.2')
    expect(asked.options).toEqual(REASONS)
    const chain = w.store().find((i) => i.id === 7)!
    expect(chain.status).toBe('waiting')
    expect(chain.steps?.map((s) => s.status)).toEqual(['waiting', 'struck', 'waiting'])
    expect(chain.steps?.[1]?.struck).toEqual({ reason: 'wrong premise' })
    // Drawn crossed out, with why, under the picker.
    const row = await ui.find({ type: 'Text', text: '#7.2  antler pr comment 7 -m s2' })
    expect(row?.props?.strikethrough).toBe(true)
    expect(await ui.find({ type: 'Text', text: 'struck — wrong premise' })).toBeDefined()
    expect((await ui.find({ type: 'Text', text: '#7.1  antler pr comment 7 -m s1' }))?.props?.strikethrough).toBeUndefined()
    // Back on the step list, which no longer offers the struck step, until Back.
    expect((await menu(ui)).map((o) => o.value)).toEqual(['7.1', '7.3', 'back'])
    // Picking No reason strikes with none.
    w.opts.ask = ['No reason']
    await ui.select({ key: 'queue', value: '7.3' })
    expect(w.store().find((i) => i.id === 7)?.steps?.[2]?.struck).toEqual({ reason: '' })
    expect(await ui.find({ type: 'Text', text: /^struck$/ })).toBeDefined()
    await ui.select({ key: 'queue', value: 'back' })
    expect((await menu(ui)).map((o) => o.value)).toEqual(['7', '8', 'all'])
    // Its cursor on the chain whose steps it was striking.
    expect((await ui.find({ type: 'Select' }))?.props?.value).toBe('7')
    expect(await ui.find({ type: 'Text', text: 'Strike from #7: pick a step, or Back.' })).toBeUndefined()
    expect(w.real).toEqual([])
    await ui.unmount()
  })

  test('a held step is drawn held for rework, and striking the last step leaves the picker', async ($, on) => {
    await resetForTests()
    const w = world(on, { queue: [one(7, { origin: ORIGIN, steps: [step(1, { heldOnStrike: true }), step(2)] })] })
    await start($)
    const ui = await mount($)
    w.opts.ask = ['Strike from #7', 'not this']
    await pickIn(ui, 7)
    await ui.select({ key: 'queue', value: '7.2' })
    expect((await ui.find({ type: 'Text', text: '#7.1  antler pr comment 7 -m s1' }))?.props?.strikethrough).toBe(true)
    expect(await ui.find({ type: 'Text', text: 'held for rework' })).toBeDefined()
    // Every step is struck, so the chain is denied: the menu is the list again.
    expect(w.store()[0]).toMatchObject({ status: 'denied', reason: 'not this' })
    expect((await menu(ui)).map((o) => o.value)).toEqual(['7', 'all'])
    await ui.unmount()
  })

  test('Deny on a routine chain offers Dismiss first; picking it dismisses', async ($, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2)] }), one(9, { origin: ORIGIN, steps: [step(1)] }), one(8, { steps: [step(1), step(2)] })],
    })
    await start($)
    const ui = await mount($)
    w.opts.ask = ['Deny #7', 'Dismiss — do not rework']
    await pickIn(ui, 7)
    expect(w.asks[1]?.options).toEqual(['Dismiss — do not rework', ...REASONS])
    expect(w.store().find((i) => i.id === 7)).toMatchObject({ status: 'denied', dismissed: true })
    // Any other reason is a deny, which sends it to rework.
    w.opts.ask = ['Deny #9', 'Not needed']
    await pickIn(ui, 9)
    const denied = w.store().find((i) => i.id === 9)!
    expect(denied).toMatchObject({ status: 'denied', reason: 'Not needed' })
    expect(denied.dismissed).toBeUndefined()
    // An agent's chain is denied, never dismissed.
    w.opts.ask = ['Deny #8', 'dismiss']
    await pickIn(ui, 8)
    expect(w.asks.at(-1)?.options).toEqual(REASONS)
    expect(w.real).toEqual([])
    await ui.unmount()
  })

  test('a step title with an escape sequence is drawn cleaned in the picker', async ($, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [one(7, { origin: ORIGIN, steps: [step(1, { command: 'antler pr comment 7 \u001b[31mred\nline' }), step(2)] })],
    })
    await start($)
    const ui = await mount($)
    w.opts.ask = ['Strike from #7']
    await pickIn(ui, 7)
    const labels = (await menu(ui)).map((o) => o.label ?? '')
    expect(labels[0]).toBe('#7.1  antler pr comment 7 [31mred line')
    w.opts.ask = ['wrong \u001b[2J premise']
    await ui.select({ key: 'queue', value: '7.1' })
    const texts = (await ui.findAll({ type: 'Text' })).map((t) => t.text ?? '')
    expect(texts.length).toBeGreaterThan(0)
    expect(texts.some((t) => t.includes('\u001b'))).toBe(false)
    expect(texts).toContain('struck — wrong [2J premise')
    expect((await menu(ui)).some((o) => (o.label ?? '').includes('\u001b'))).toBe(false)
    expect(w.asks.some((a) => a.question.includes('\u001b'))).toBe(false)
    await ui.unmount()
  })

  test('a struck step whose preview failed does not make the dialog warn', async ($, on) => {
    await resetForTests()
    const w = world(on, {
      queue: [
        one(7, { origin: ORIGIN, previewOk: false, steps: [step(1, { previewOk: false, status: 'struck', struck: { reason: 'no' } }), step(2)] }),
        one(8, { origin: ORIGIN, steps: [step(1), step(2, { previewOk: false })] }),
      ],
      ask: ['Show details #7', 'dismiss'],
    })
    await start($)
    const ui = await mount($)
    await pickIn(ui, 7)
    expect(w.asks[0]?.question).not.toContain('will likely fail')
    expect(await ui.find({ type: 'Text', text: 'will fail' })).toBeUndefined()
    await pickIn(ui, 8)
    expect(w.asks[1]?.question).toContain('will likely fail')
    await ui.unmount()
  })
})

// A struck step, and one held for rework, as the card, the outcome message and
// its short card name them. A routine's items reach none of these today; an
// item that reaches them is drawn as it ended all the same.
describe('struck steps named outside the pane', () => {
  const struckChain = (o: Partial<Item> = {}) =>
    one(7, {
      status: 'sent',
      steps: [
        step(1, { status: 'struck', struck: { reason: 'held for rework', held: true } }),
        step(2, { status: 'struck', struck: { reason: 'wrong\npremise \u001b[31m' } }),
        step(3, { status: 'sent', outcome: 'Comment 9' }),
      ],
      ...o,
    })

  test('the card names a struck step and a held one', () => {
    const card: Card = {
      id: 7,
      title: 'review',
      fields: [],
      steps: [{ n: 1, title: 'summary', fields: [] }, { n: 2, title: 'comment', fields: [] }, { n: 3, title: 'reply', fields: [] }],
    }
    expect(cardLines(card, struckChain(), false).body).toEqual([
      '#1. summary',
      '    ⏸ held for rework',
      '#2. comment',
      '    ⊘ struck — wrong',
      '#3. reply',
      '    ✅ sent → Comment 9',
    ])
  })

  test('the outcome message says a step was struck, never that it did not run', () => {
    const m = outcomeMessage([struckChain()])
    expect(m).toContain('  - #7.1 struck: antler pr comment 7 — held for rework')
    expect(m).toContain('  - #7.2 struck: antler pr comment 7 — wrong premise [31m')
    expect(m).not.toContain('#7.2 not run')
    expect(m).not.toContain('\u001b')
  })

  test('the short card names a struck step and a held one', async ($, on) => {
    const w = world(on)
    on('ui.render', { component: 'UserMessage' }, async ($$, e) => {
      const { Text } = $$.ui.resolve(e)
      return <Text>engine row</Text>
    })
    await start($)
    const items = [struckChain()]
    const text = outcomeMessage(items)
    await recordTold(w.engine, text, items)
    const ui = await ($ as { ui: { mount: (x: unknown) => Promise<{ findAll: (q: unknown) => Promise<{ text?: string }[]>; unmount: () => Promise<void> }> } }).ui.mount({
      plugin: 'antler',
      component: 'UserMessage',
      requestId: 'um',
      props: { text, origin: { kind: 'plugin', name: 'antler' }, isExpanded: false },
      surface: 'terminal',
    })
    expect((await ui.findAll({ type: 'Text' })).map((t) => t.text)).toEqual([
      'antler · 1 decision',
      '✅ #7 a chain of 3 writes',
      '  #7.1 ⏸ held for rework',
      '  #7.2 ⊘ struck — wrong',
      '  #7.3 ✅ sent → Comment 9',
    ])
    await ui.unmount()
  })
})

// A routine chain is checked whole before any step of it is sent: the pull
// request's head it was written against, then every waiting step's dry run.
// A `pr comment` dry run names no commit, so after a push that leaves its
// lines anchorable the step-by-step re-check alone would read the same.
describe('the preflight before a routine chain is sent', () => {
  const HEAD: Preflight = { argv: ['antler', 'pr', '7', '--repo', 'web', '--for', 'org', '--json'], field: 'source.commit', expect: 'abc123' }
  const READ = ['/opt/antler', 'pr', '7', '--repo', 'web', '--for', 'org', '--json']
  const chain = (steps: Step[]) => one(7, { origin: ORIGIN, preflight: HEAD, steps })
  const NO: Partial<Step> = { status: 'struck', struck: { reason: 'no' } }

  test('a moved head sends nothing and marks a diff error', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2), step(3)])] })
    const f = await fresh(w, { head: 'def456' })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.reads).toEqual([READ])
    // Nothing was sent, nor even previewed again.
    expect(f.real).toEqual([])
    expect(f.log).toEqual(['read'])
    const done = got.flat()[0]!
    expect(done).toMatchObject({ id: 7, status: 'failed', diffError: true, outcome: 'NOT SENT — the pull request moved since this review was queued' })
    expect(done.steps?.map((s) => s.status)).toEqual(['notrun', 'notrun', 'notrun'])
    expect(f.told).toEqual([])
    expect(w.store()).toEqual([])
    setRoutineSink(undefined)
  })

  test('a changed preview of a later step sends nothing', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2, NO), step(3)])] })
    // Step 1's dry run reads as it was queued; step 3's no longer does.
    const f = await fresh(w, { previewSeq: ['would comment', 'line 12 is not in the diff'] })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual([])
    // A struck step is not previewed: it was never to be sent.
    expect(f.log).toEqual(['read', 'dry s1', 'dry s3'])
    const done = got.flat()[0]!
    expect(done).toMatchObject({ status: 'failed', diffError: true })
    expect(done.outcome).toStartWith("NOT SENT — step 3's preview changed")
    expect(done.outcome).toContain('line 12 is not in the diff')
    expect(done.steps?.map((s) => s.status)).toEqual(['notrun', 'struck', 'notrun'])
    setRoutineSink(undefined)
  })

  test('a step whose dry run still fails sends nothing, though it reads the same', async (_$, on) => {
    // Its dry run failed when it was queued, and fails the same way now.
    const w = world(on, { queue: [chain([step(1, { previewOk: false })])] })
    const f = await fresh(w, { previewExit: 1 })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual([])
    const done = got.flat()[0]!
    expect(done).toMatchObject({ status: 'failed', diffError: true })
    expect(done.outcome).toStartWith("NOT SENT — step 1's preview changed")
    setRoutineSink(undefined)
  })

  test('a passing preflight sends the steps in order, skipping struck ones', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2, NO), step(3)])] })
    const f = await fresh(w)
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    // The head, then every waiting step's dry run, all before the first send;
    // then each step previewed again and sent, as any chain's is.
    expect(f.log).toEqual(['read', 'dry s1', 'dry s3', 'dry s1', 'send s1', 'dry s3', 'send s3'])
    expect(f.real).toEqual(['s1', 's3'])
    const done = got.flat()[0]!
    expect(done.status).toBe('sent')
    expect(done.diffError).toBeUndefined()
    expect(done.steps?.map((s) => s.status)).toEqual(['sent', 'struck', 'sent'])
    setRoutineSink(undefined)
  })

  test('a chain whose held summary is struck passes the preflight and sends the rest', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1, { heldOnStrike: true }), step(2), step(3), step(4)])] })
    const f = await fresh(w)
    const got = keeper()
    await strike(f.e, 7, 3, 'nit')
    expect(w.store()[0]?.steps?.map((s) => s.status)).toEqual(['struck', 'waiting', 'struck', 'waiting'])
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.log).toEqual(['read', 'dry s2', 'dry s4', 'dry s2', 'send s2', 'dry s4', 'send s4'])
    const done = got.flat()[0]!
    expect(done.status).toBe('sent')
    expect(done.steps?.map((s) => s.status)).toEqual(['struck', 'sent', 'struck', 'sent'])
    setRoutineSink(undefined)
  })

  // Not being able to check is not a diff error: nothing says the review was
  // written for another version, so it is not discarded.
  test('an unreadable head sends nothing and is no diff error', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2)])] })
    const f = await fresh(w, { readFails: 'antler: GET /pull-requests/7: \u001b[31m404 Not Found\n  see: antler pr --help' })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual([])
    expect(f.log).toEqual(['read'])
    const done = got.flat()[0]!
    expect(done.status).toBe('failed')
    expect(done.diffError).toBeUndefined()
    expect(done.outcome).toBe('NOT SENT — the pull request could not be checked before sending: GET /pull-requests/7: [31m404 Not Found')
    expect(done.outcome).not.toContain('\u001b')
    expect(done.steps?.map((s) => s.status)).toEqual(['notrun', 'notrun'])
    setRoutineSink(undefined)
  })

  test('a step whose dry run cannot be made again sends nothing and is no diff error', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1, NO), step(2), step(3)])] })
    // antler no longer reads `<argv> --dry-run` as a dry run, so none runs.
    const f = await fresh(w, { notDry: true })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual([])
    expect(f.log).toEqual(['read'])
    const done = got.flat()[0]!
    expect(done.status).toBe('failed')
    expect(done.diffError).toBeUndefined()
    expect(done.outcome).toBe('NOT SENT — the pull request could not be checked before sending: step 2: antler could not preview it again before the send, so it was not sent on a preview nobody saw.')
    expect(done.steps?.map((s) => s.status)).toEqual(['struck', 'notrun', 'notrun'])
    setRoutineSink(undefined)
  })

  test('a step with no dry run has nothing to compare in the preflight', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2, { previewKind: 'none', preview: 'pin an entity in antler log' })])] })
    const f = await fresh(w)
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.log).toEqual(['read', 'dry s1', 'dry s1', 'send s1', 'send s2'])
    expect(got.flat().map((i) => [i.id, i.status])).toEqual([[7, 'sent']])
    setRoutineSink(undefined)
  })

  test('failPreflight leaves a chain alone unless it is approved with no step out', async (_$, on) => {
    const routine = { origin: ORIGIN, preflight: HEAD }
    const w = world(on, {
      queue: [
        // In flight (a step went out), and waiting (nobody approved it).
        one(7, { ...routine, status: 'inflight', steps: [step(1, { status: 'sent', outcome: 'posted' }), step(2, { status: 'inflight' })] }),
        one(8, { ...routine, steps: [step(1), step(2)] }),
        one(9, { ...routine, status: 'approved', steps: [step(1), step(2, NO)] }),
        one(10, { ...routine, status: 'approved', steps: [step(1)] }),
      ],
    })
    const before = w.store().slice(0, 2)
    await failPreflight(w.engine, 7, 'no', 'diff')
    await failPreflight(w.engine, 8, 'no', 'diff')
    await failPreflight(w.engine, 99, 'no', 'diff')
    expect(w.store().slice(0, 2)).toEqual(before)
    await failPreflight(w.engine, 9, 'moved', 'diff')
    expect(w.store()[2]).toMatchObject({ status: 'failed', diffError: true, outcome: 'moved' })
    expect(w.store()[2]?.steps?.map((s) => s.status)).toEqual(['notrun', 'struck'])
    // A chain that could not be checked is failed the same way, but no diff error.
    await failPreflight(w.engine, 10, 'offline', 'unchecked')
    expect(w.store()[3]).toMatchObject({ status: 'failed', outcome: 'offline' })
    expect(w.store()[3]?.diffError).toBeUndefined()
    expect(w.store()[3]?.steps?.map((s) => s.status)).toEqual(['notrun'])
  })

  test('a chain with no preflight reads nothing before its steps', async (_$, on) => {
    const w = world(on, { queue: [one(7, { origin: ORIGIN, steps: [step(1), step(2)] })] })
    const f = await fresh(w)
    keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.log).toEqual(['dry s1', 'send s1', 'dry s2', 'send s2'])
    setRoutineSink(undefined)
  })

  // Routine items are always chains, so a single write with a preflight is
  // never made; one that were would be sent with no head check at all.
  test('a single write that asks for a preflight is never sent', async (_$, on) => {
    const w = world(on, { queue: [one(7, { origin: ORIGIN, preflight: HEAD })] })
    const f = await fresh(w)
    const got = keeper()
    await approve(f.e, [7], 'command')
    await settled(f)
    expect(f.real).toEqual([])
    expect(f.log).toEqual([])
    const done = got.flat()[0]!
    expect(done).toMatchObject({ id: 7, status: 'failed' })
    expect(done.outcome).toStartWith('NOT SENT — ')
    expect(done.outcome).toContain('preflight')
    setRoutineSink(undefined)
  })

  test('an approved chain cannot be withdrawn while its preflight runs', async (_$, on) => {
    const w = world(on, { queue: [chain([step(1), step(2)])] })
    const f = await fresh(w, { holdRead: true })
    const got = keeper()
    await approve(f.e, [7], 'command')
    await flush()
    // The head is being read, so the chain is approved, not waiting.
    expect(f.reads).toEqual([READ])
    expect(await withdrawRoutine(f.e, [7])).toEqual([])
    expect(w.store().map((i) => [i.id, i.status])).toEqual([[7, 'approved']])
    await f.release()
    await settled(f)
    expect(f.real).toEqual(['s1', 's2'])
    expect(got.flat().map((i) => [i.id, i.status])).toEqual([[7, 'sent']])
    setRoutineSink(undefined)
  })
})

// The read a preflight makes. It runs nothing antler does not itself read as
// a clean read: the classifier is asked first, and a refusal runs nothing else.
describe('readField', () => {
  // A `$` whose processes `answer` answers, each recorded with its directory.
  const reader = (answer: (argv: readonly string[]) => { exitCode?: number; stdout?: string; stderr?: string } | Error) => {
    const runs: { argv: readonly string[]; cwd?: string }[] = []
    const e = {
      process: {
        run: async (argv: readonly string[], init?: { cwd?: string }) => {
          runs.push({ argv, cwd: init?.cwd })
          const a = answer(argv)
          if (a instanceof Error) throw a
          return { exitCode: 0, stdout: '', stderr: '', ...a }
        },
      },
    } as unknown as EngineInterface
    return { e, runs }
  }
  // What `__classify` prints, as the real one does for `pr 7 --json`, over `o`.
  const says = (o: Record<string, unknown> = {}) => ({
    stdout: JSON.stringify({
      version: 1, path: ['pr'], scope: '', dryRun: false, help: false, for: true, parseError: '', effectiveScope: '',
      mutatingFlag: false, hasDryRun: false, hasYes: false, unknownFlag: false, inputFiles: [], short: 'fetch a pull request', ...o,
    }),
  })
  const READ = ['antler', 'pr', '7', '--for', 'org', '--json']
  const HEAD = JSON.stringify({ id: 7, source: { display: 'feature', commit: 'abc123' } })

  test('readField refuses a write', async () => {
    const cases: [string[], { exitCode?: number; stdout?: string } | null][] = [
      // A write, as antler classifies it.
      [['antler', 'pr', 'comment', '7', '-m', 'x', '--json'], says({ path: ['pr', 'comment'], scope: 'shared', effectiveScope: 'shared', hasDryRun: true, hasYes: true })],
      // A read command with a flag that writes.
      [['antler', 'log', '--seen', '--json'], says({ path: ['log'], effectiveScope: 'local', mutatingFlag: true })],
      // Help, a flag missing its value, a flag the command does not define.
      [[...READ, '--help'], says({ help: true })],
      [[...READ, '-m'], says({ parseError: "flag needs an argument: 'm' in -m" })],
      [[...READ, '--nope'], says({ unknownFlag: true })],
      // The terminal browser reads as a read, and waits for keystrokes and can write.
      [['antler', 'tui'], says({ path: ['tui'] })],
      // Nothing resolved, a classifier too old to say, one that failed.
      [['antler', 'frobnicate', '--json'], says({ path: null })],
      [READ, says({ effectiveScope: undefined })],
      [READ, { exitCode: 1 }],
      [READ, null],
    ]
    for (const [argv, classified] of cases) {
      const { e, runs } = reader((a) => (a[1] !== '__classify' ? { stdout: HEAD } : classified ?? new Error('spawn failed')))
      const r = await readField(e, '/opt/antler', argv, CWD, 'source.commit')
      expect(r).toEqual({ error: expect.any(String) })
      // Nothing ran but the classifier.
      expect(runs.map((x) => x.argv)).toEqual([['/opt/antler', '__classify', '--', ...argv.slice(1)]])
    }
  })

  test('readField reads a dotted field of a read, in the directory given', async () => {
    const { e, runs } = reader((a) => (a[1] === '__classify' ? says() : { stdout: HEAD }))
    expect(await readField(e, '/opt/antler', READ, '/clones/web', 'source.commit')).toEqual({ value: 'abc123' })
    expect(runs).toEqual([
      { argv: ['/opt/antler', '__classify', '--', 'pr', '7', '--for', 'org', '--json'], cwd: '/clones/web' },
      { argv: ['/opt/antler', 'pr', '7', '--for', 'org', '--json'], cwd: '/clones/web' },
    ])
  })

  test('readField says why it has no value', async () => {
    const read = async (out: { exitCode?: number; stdout?: string; stderr?: string } | Error, field = 'source.commit') => {
      const { e } = reader((a) => (a[1] === '__classify' ? says() : out))
      return readField(e, '/opt/antler', READ, CWD, field)
    }
    // Absent (a source with no commit), not text, a field path into nothing.
    expect(await read({ stdout: JSON.stringify({ source: { display: 'feature' } }) })).toEqual({ error: expect.stringContaining('source.commit') })
    expect(await read({ stdout: JSON.stringify({ source: { commit: 7 } }) })).toEqual({ error: expect.stringContaining('source.commit') })
    expect(await read({ stdout: HEAD }, 'source.commit.x')).toEqual({ error: expect.stringContaining('source.commit.x') })
    // An inherited key is no field of the answer: told as absent.
    expect(await read({ stdout: HEAD }, 'constructor')).toEqual({ error: 'its answer has no constructor' })
    // Not JSON; a run that failed says antler's own first line.
    expect(await read({ stdout: 'Pull request 7' })).toEqual({ error: expect.stringContaining('JSON') })
    expect(await read({ exitCode: 1, stderr: 'antler: no project or organisation named "org".\n  see: antler context --list\n' })).toEqual({
      error: 'no project or organisation named "org".',
    })
    // A run the engine killed at its time limit may be a dropped connection.
    expect(await read(new Error('process timed out after 60000 ms'))).toEqual({ error: expect.stringContaining('timed out'), offline: true })
    const gone = await read(new Error('spawn ENOENT'))
    expect(gone).toEqual({ error: 'spawn ENOENT' })
    expect('offline' in gone).toBe(false)
  })
})
