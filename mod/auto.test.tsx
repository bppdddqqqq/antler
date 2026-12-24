import { describe, expect, test } from 'claude-code/testing'

import { approve } from './queue/decide'
import { autoCommand, setAutoDefaults } from './queue/auto'
import { stripText, toldRows } from './queue/model'
import { kindOf, outcomeMessage } from './queue/outcome'
import { decidedText } from './queue/summary'
import { bash, fresh, one, settled, start, step, typed, world, type World } from './queue/testkit'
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

type Raise = { turn: { complete: (x: unknown) => Promise<unknown>; start: (x: unknown) => Promise<unknown> }; session: { end: (x: unknown) => Promise<unknown> } }
const turnEnds = ($: unknown, reason = 'answer', agentId?: string) =>
  ($ as Raise).turn.complete({ reason, answer: 'x', durationMs: 1, isAborted: reason === 'aborted', ...(agentId ? { agentId } : {}) })
const turnStarts = ($: unknown, agentId?: string) => ($ as Raise).turn.start({ turnId: 't1', ...(agentId ? { agentId } : {}) })
const tool = ($: unknown, x: Record<string, unknown>) =>
  ($ as { tool: { call: (x: unknown) => Promise<{ deny?: string; result?: unknown }> } }).tool.call(x)

describe('/antler-auto-approve', () => {
  const BAND = {
    plugin: 'antler',
    component: 'AbovePrompt',
    props: { hasSurvey: false, isWorking: false, maxRows: 6, bodyColumns: 100, scroll: { offset: 0, bodyRows: 6 }, view: {} },
  }
  const mount = ($: unknown, spec: object) =>
    ($ as { ui: { mount: (x: unknown) => Promise<{ find: (t: unknown) => Promise<unknown>; unmount: () => Promise<void> }> } }).ui.mount({ ...spec, surface: 'terminal' })
  // A session in a turn of the agent's, as every write an agent queues is.
  const session = async ($: unknown, on: never, o: World = {}, level?: string) => {
    o.engine = $
    const w = world(on, o)
    await start($)
    await w.clock.settle()
    if (level !== undefined) await typed($, 'antler-auto-approve', level)
    await turnStarts($)
    w.toasts.length = 0
    return w
  }
  type W = Awaited<ReturnType<typeof session>>
  const pass = async (w: W, ms: number) => {
    await w.clock.advance(ms)
    await w.clock.settle()
  }
  const sentIds = (w: W) => w.real.map((r) => r.argv[3])

  test('answers what each level does, and changes nothing on a bad word', async ($, on) => {
    const w = await session($, on as never)
    const run = async (a: string) => (await typed($, 'antler-auto-approve', a)).text
    expect(await run('')).toBe('Auto-approve is off: every write waits for you.')
    expect(await run('on')).toBe("Auto-approve is on: 5s after the agent's turn ends, what auto mode's classifier allows is sent, and the rest waits for you.")
    expect(await run('sideways')).toBe('Usage: /antler-auto-approve [on|off|bypass]')
    expect(await run('')).toContain('Auto-approve is on')
    expect(await run(' BYPASS ')).toBe('Auto-approve is bypass: everything the agent queues is sent when its turn ends, without asking, until you turn it off or the session ends.')
    expect(await run('off')).toBe('Auto-approve is off: every write waits for you.')
    w.setMode('bypassPermissions')
    expect(await run('on')).toContain('This session is in bypassPermissions mode, where nothing can judge a write, so all of them wait.')
  })

  test('only the person turns it on', async ($, on) => {
    const w = await session($, on as never)
    const r = await typed($, 'antler-auto-approve', 'bypass', { kind: 'scheduled-trigger' })
    expect(r.text).toContain('Not run: /antler-auto-approve')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
  })

  test('off: nothing is sent by itself', async ($, on) => {
    const w = await session($, on as never)
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    expect(w.judged).toEqual([])
  })

  test('on: sends what is allowed, in order, once the countdown is over, says so and wakes the agent', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await bash($, 'antler pr comment 8 -m x')
    expect(w.judged).toEqual([])
    await turnEnds($)
    await pass(w, 4_999)
    expect(w.real).toEqual([])
    await pass(w, 1)
    expect(sentIds(w)).toEqual(['7', '8'])
    expect(w.toasts).toContain('antler auto-approve: sending #1 #2')
    expect(w.toasts.some((t) => t.includes('still waiting'))).toBe(false)
    await pass(w, 2_000)
    expect(w.prompts.length).toBe(1)
    expect(w.prompts[0]).toContain('Approved automatically (/antler-auto-approve on)')
  })

  test('on: what the classifier denies waits for the person, with its reason', async ($, on) => {
    const w = await session($, on as never, { judge: (c) => (c.includes('comment 8') ? { decision: 'deny', reason: '[Merge Without Review]' } : { decision: 'allow' }) }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await bash($, 'antler pr comment 8 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    expect(sentIds(w)).toEqual(['7'])
    expect(w.queue().map((i) => [i.id, i.status, i.held])).toEqual([[2, 'waiting', 'Merge Without Review']])
    expect(w.toasts).toContain('antler auto-approve: #2 is left to you (Merge Without Review)')
  })

  test('on: a held write is judged again after the next turn, and said again only for a new reason', async ($, on) => {
    const o: World = { judge: () => ({ decision: 'deny', reason: '[No]' }) }
    const w = await session($, on as never, o, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    await turnStarts($)
    w.toasts.length = 0
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.judged.length).toBe(2)
    expect(w.toasts.filter((t) => t.includes('left to you'))).toEqual([])
    o.judge = () => ({ decision: 'allow' })
    await turnStarts($)
    await turnEnds($)
    await pass(w, 5_000)
    expect(sentIds(w)).toEqual(['7'])
  })

  for (const [name, judge] of [
    ['gives no verdict', () => ({ decision: 'ask' })],
    ['fails', () => 'throws'],
    ['never answers', () => 'hangs'],
  ] as [string, NonNullable<World['judge']>][]) {
    test(`on: a classifier that ${name} sends nothing`, async ($, on) => {
      const w = await session($, on as never, { judge }, 'on')
      await bash($, 'antler pr comment 7 -m x')
      await turnEnds($)
      await pass(w, 5_000)
      await pass(w, 60_000)
      expect(w.real).toEqual([])
      expect(w.queue()[0]!.held).toContain('no verdict')
    })
  }

  for (const mode of ['bypassPermissions', 'default', 'plan']) {
  test(`on: in ${mode} mode nothing is judged, everything waits, and it says why`, async ($, on) => {
    const w = await session($, on as never, { mode }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    expect(w.judged).toEqual([])
    expect(w.toasts).toContain(`antler auto-approve needs auto mode to judge writes; this session is in ${mode === 'default' ? 'manual' : mode} mode, so 1 antler write is left to you`)
  })
  }

  test('on: the judge call runs nothing even when no classifier stops it', async ($, on) => {
    const w = await session($, on as never, { noClassifier: true }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.real).toEqual([])
    expect(w.queue()[0]!.held).toContain('no verdict')
  })

  test('the model calling the judge tool is refused, and queues nothing', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    const r = await tool($, { tool: 'mcp__antler__judge_write', command: 'antler pr merge 7' })
    expect(r.deny).toContain('not a tool for you to call')
    expect(w.queue()).toEqual([])
    expect(w.real).toEqual([])
  })

  test('on: the classifier is shown the whole body', async ($, on) => {
    const seen: Record<string, unknown>[] = []
    const w = await session($, on as never, { judge: (_c, input) => { seen.push(input); return { decision: 'allow' } } }, 'on')
    await bash($, "antler pr comment 7 -m - <<'EOF'\nline1\nline2\nEOF")
    await turnEnds($)
    await pass(w, 5_000)
    expect(seen[0]!.body).toBe('line1\nline2\n')
    expect(seen[0]!.preview).toBe('would comment')
    expect(sentIds(w)).toEqual(['7'])
  })

  test('on: a body too long to show whole waits', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, `antler pr comment 7 -m - <<'EOF'\n${'x'.repeat(40_000)}\nEOF`)
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.judged).toEqual([])
    expect(w.real).toEqual([])
    expect(w.queue()[0]!.held).toContain('too long')
  })

  for (const decision of ['ask', 'deny']) {
  test(`on: a written ${decision} rule still holds a write, and it is not judged`, async ($, on) => {
    const merge = one(1, { command: 'antler --for x pr merge 7', argv: ['antler', '--for', 'x', 'pr', 'merge', '7'], path: ['pr', 'merge'] })
    const w = await session($, on as never, { queue: [merge], rules: (t, c) => (t === 'Bash' && c.startsWith('antler pr merge') ? { decision, rule: 'Bash(antler pr merge *)' } : { decision: 'allow' }) }, 'on')
    // The rule does not match the line as written: only with the command first.
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.real).toEqual([])
    expect(w.judged).toEqual([])
    expect(w.queue()[0]!.held).toBe('Bash(antler pr merge *)')
  })
  }

  test('on: a rule on the write tool holds it, and a tool the session has not is no matter', async ($, on) => {
    const w = await session($, on as never, { rules: (t) => (t === 'mcp__antler__pr_comment' ? { decision: 'ask', rule: 'mcp__antler__pr_comment' } : { decision: 'ask' }) }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.queue()[0]!.held).toBe('mcp__antler__pr_comment')
  })

  test('on: a rule check that answers nothing usable holds the write', async ($, on) => {
    const w = await session($, on as never, { rules: () => 'throws' }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.real).toEqual([])
    expect(w.queue()[0]!.held).toContain('permission rules could not be read')
  })

  test('on: a chain waits whole when any step is denied', async ($, on) => {
    const w = await session($, on as never, { queue: [one(4, { steps: [step(1), step(2)], path: ['pr', 'comment'] })].map((i) => ({ ...i, steps: i.steps!.map((s) => ({ ...s, path: ['pr', 'comment'] })) })), judge: (c) => ({ decision: c.includes('s2') ? 'deny' : 'allow', reason: 'No' }) }, 'on')
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.real).toEqual([])
    expect(w.queue()[0]!.held).toBe('step 2: No')
  })

  const LEFT = [
    one(1, { path: ['pr', 'comment'], previewOk: false }),
    one(2, { path: ['pr', 'comment'], rewaited: true }),
    one(3, { path: ['pr', 'comment'], origin: { routine: 'pr-review', key: 'k', label: 'review' }, steps: [step(1)] }),
  ]
  test('on: a failed dry run, a write that changed once and a review chain are left', async ($, on) => {
    const w = await session($, on as never, { queue: LEFT }, 'on')
    await turnEnds($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    expect(w.judged).toEqual([])
    expect(w.queue().map((i) => i.status)).toEqual(['waiting', 'waiting', 'waiting'])
  })

  test('on: a write that reads differently every time does not go round', async ($, on) => {
    let n = 0
    const w = await session($, on as never, { previewFor: () => `v${n++}` }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    for (let k = 0; k < 3; k++) {
      await turnStarts($)
      await turnEnds($)
      await pass(w, 10_000)
    }
    expect(w.real).toEqual([])
    expect(w.judged.length).toBe(1)
  })

  test('bypass: sends everything at once and asks neither rules nor classifier', async ($, on) => {
    const w = await session($, on as never, { mode: 'bypassPermissions', rules: () => ({ decision: 'deny', rule: 'x' }), queue: LEFT.slice(1) }, 'bypass')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 0)
    expect(w.real.length).toBe(3)
    expect(w.checked).toEqual([])
    expect(w.judged).toEqual([])
    await pass(w, 2_000)
    expect(w.prompts.join()).toContain('/antler-auto-approve bypass')
  })

  test('a turn that starts stops the countdown, and its end starts it afresh', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 4_000)
    await turnStarts($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    await turnEnds($)
    await pass(w, 4_999)
    expect(w.real).toEqual([])
    await pass(w, 1)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('a turn that starts while the classifier is out sends nothing on its late verdict', async ($, on) => {
    let answer: (v: { decision: string }) => void = () => undefined
    const w = await session($, on as never, { judge: () => new Promise((r) => { answer = r }) as never }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 6_000)
    await turnStarts($)
    answer({ decision: 'allow' })
    await pass(w, 10_000)
    expect(w.real).toEqual([])
  })

  for (const [reason, level] of [['aborted', 'on'], ['refusal', 'on'], ['error', 'on'], ['aborted', 'bypass'], ['error', 'bypass']] as const) {
    test(`${level}: a turn that ends with ${reason} sends nothing, nor does a background write after it`, async ($, on) => {
      {
        const w = await session($, on as never, {}, level)
        await bash($, 'antler pr comment 7 -m x')
        await turnEnds($, reason)
        await bash($, 'antler pr comment 8 -m x', 'agent-1')
        await pass(w, 60_000)
        expect(w.real).toEqual([])
        await turnStarts($)
        await turnEnds($)
        await pass(w, 5_000)
        expect(sentIds(w)).toEqual(['7', '8'])
      }
    })
  }

  test("a subagent's turn end starts nothing", async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, 'antler pr comment 7 -m x', 'agent-1')
    await turnEnds($, 'answer', 'agent-1')
    await pass(w, 60_000)
    expect(w.real).toEqual([])
  })

  const WAYS: [string, ($: unknown) => Promise<unknown>][] = [
    ['a Bash line', ($) => bash($, 'antler pr comment 7 -m x', 'agent-1')],
    ['a write tool', ($) => tool($, { tool: 'mcp__antler__pr_comment', id: '7', message: 'x', agentId: 'agent-1' })],
    ['request_writes', ($) => tool($, { tool: 'mcp__antler__request_writes', commands: ['antler pr comment 7 -m x'], agentId: 'agent-1' })],
  ]
  for (const [name, queue] of WAYS) {
    test(`a write queued by ${name} while the agent is idle starts it`, async ($, on) => {
      const w = await session($, on as never, {}, 'on')
      await turnEnds($)
      await queue($)
      await pass(w, 5_000)
      expect(sentIds(w)).toEqual(['7'])
    })
  }

  test('turned on while a write waits and no turn runs, it starts then; off stops it', async ($, on) => {
    const w = await session($, on as never)
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await typed($, 'antler-auto-approve', 'on')
    await pass(w, 2_000)
    await typed($, 'antler-auto-approve', 'off')
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    await typed($, 'antler-auto-approve', 'bypass')
    await pass(w, 0)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('turned on in the middle of a turn, it waits for the turn to end', async ($, on) => {
    const w = await session($, on as never)
    await bash($, 'antler pr comment 7 -m x')
    await typed($, 'antler-auto-approve', 'bypass')
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    await turnEnds($)
    await pass(w, 0)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('on: it waits while the list has the keyboard, and goes when it is let go', async ($, on) => {
    const o: World = { listFocused: true }
    const w = await session($, on as never, o, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 20_000)
    expect(w.real).toEqual([])
    o.listFocused = false
    await pass(w, 5_000)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('the end of the session stops it', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await ($ as unknown as Raise).session.end({ reason: 'prompt_input_exit', sessionId: 's1', resume: { id: 's1' } })
    await pass(w, 60_000)
    expect(w.real).toEqual([])
  })

  test('the settings: a default level and countdown, and never a default bypass', async (_$, on) => {
    const f = await fresh(world(on))
    const said = async (options: Record<string, unknown>) => {
      setAutoDefaults(options)
      return autoCommand(f.e, '')
    }
    expect(await said({ autoApprove: 'on', autoApproveSeconds: 0 })).toContain('on: 0s after')
    expect(await said({ autoApprove: 'on', autoApproveSeconds: 90 })).toContain('on: 90s after')
    for (const bad of [-1, 601, 'x', undefined]) expect(await said({ autoApprove: 'on', autoApproveSeconds: bad })).toContain('on: 5s after')
    for (const bad of ['bypass', 'x', undefined]) expect(await said({ autoApprove: bad })).toContain('is off')
  })

  const submit = ($: unknown, x: Record<string, unknown> = {}) =>
    ($ as { prompt: { submit: (x: unknown) => Promise<unknown> } }).prompt.submit({ text: 'wait', wait: false, origin: { kind: 'composer' }, ...x })
  const stored = async (w: W, key: string) =>
    (await (w.engine as { state: { get: (r: unknown) => Promise<{ value: unknown }> } }).state.get({ plugin: 'antler', key })).value

  test('a prompt the person sends stops the countdown before its turn starts', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 4_000)
    await submit($)
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    await turnStarts($)
    await turnEnds($)
    await pass(w, 5_000)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('a prompt that was dropped starts no turn, so the countdown begins again', async ($, on) => {
    const w = await session($, on as never, { drop: true }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 4_000)
    await submit($)
    await pass(w, 4_999)
    expect(w.real).toEqual([])
    await pass(w, 1)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('on: it waits while the prompt box holds a draft', async ($, on) => {
    const o: World = { draft: 'wait, do' }
    const w = await session($, on as never, o, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 30_000)
    expect(w.real).toEqual([])
    expect(await stored(w, 'autoArmed')).toBe(0)
    o.draft = ''
    await pass(w, 1_000)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('a module that has heard no turn end sends nothing: one loaded in the middle of a turn', async ($, on) => {
    const o: World = { engine: $ }
    const w = world(on as never, o)
    await start($)
    await w.clock.settle()
    await typed($, 'antler-auto-approve', 'bypass')
    await bash($, 'antler pr comment 7 -m x')
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    await turnEnds($)
    await pass(w, 0)
    expect(sentIds(w)).toEqual(['7'])
  })

  test('whether a turn runs or was interrupted is kept where a reload finds it', async ($, on) => {
    const w = await session($, on as never, {}, 'on')
    await turnEnds($, 'aborted')
    expect(await stored(w, 'autoPhase')).toBe('paused')
    await turnStarts($)
    expect(await stored(w, 'autoPhase')).toBe('running')
    await turnEnds($)
    expect(await stored(w, 'autoPhase')).toBe('idle')
  })

  test('on: a write that changed after it was judged is not sent on that verdict', async ($, on) => {
    let n = 0
    const w = await session($, on as never, { previewFor: () => (n++ === 0 ? 'would comment' : 'another') }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 1_000)
    await typed($, 'antler-approve', '1')
    await pass(w, 60_000)
    expect(w.real).toEqual([])
    expect(w.queue()[0]!.held).toBe('its dry run changed')
  })

  test('bypass: a dry run that failed from the start is not sent', async ($, on) => {
    const w = await session($, on as never, { previewFor: () => ({ out: '404', exit: 1 }) }, 'bypass')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 2_000)
    expect(w.real).toEqual([])
    expect(w.prompts.join()).toContain('NOT SENT')
  })

  test('on: a dry run too long to show whole waits', async ($, on) => {
    const w = await session($, on as never, { previewFor: () => 'x'.repeat(30_000) }, 'on')
    await bash($, 'antler pr comment 7 -m x')
    await turnEnds($)
    await pass(w, 5_000)
    expect(w.judged).toEqual([])
    expect(w.queue()[0]!.held).toContain('too long')
  })

  test('the level ends with the session, a /clear too', async ($, on) => {
    const w = await session($, on as never, {}, 'bypass')
    await ($ as unknown as Raise).session.end({ reason: 'clear', sessionId: 's1', resume: { id: 's1' } })
    await start($)
    await w.clock.settle()
    expect((await typed($, 'antler-auto-approve', '')).text).toContain('is off')
  })

  test('a hidden strip still says BYPASS, and nothing else', async ($, on) => {
    const w = await session($, on as never, {}, 'bypass')
    await typed($, 'antler-strip', 'off')
    await bash($, 'antler pr comment 7 -m x')
    const ui = await mount($, BAND)
    expect(await ui.find({ type: 'Text', text: /^antler · BYPASS/ })).toBeDefined()
    expect(await ui.find({ type: 'Text', text: /waiting/ })).toBeUndefined()
    await ui.unmount()
    void w
  })
})

describe('the strip under auto-approve', () => {
  const at = (cols: number, items: Item[], auto: NonNullable<Parameters<typeof stripText>[2]>) => stripText(items, cols, auto)
  test('says the level, the countdown and why a write is held', () => {
    expect(at(200, [], { level: 'off', armed: null })).toBe(null)
    expect(at(200, [], { level: 'on', armed: null })).toBe('antler · auto-approve on')
    expect(at(200, [], { level: 'bypass', armed: null })).toBe('antler · BYPASS: writes are sent without asking')
    expect(at(200, [one(1)], { level: 'on', armed: 5 })).toBe('antler · 1 waiting · auto-approving in 5s  #1 pr comment 1  /antler-queue to review')
    expect(at(200, [one(1)], { level: 'on', armed: 0 })).toBe('antler · 1 waiting · auto-approve is waiting  #1 pr comment 1  /antler-queue to review')
    expect(at(200, [one(1, { held: 'Merge Without Review' })], { level: 'on', armed: null })).toBe('antler · 1 waiting · auto-approve on  #1 pr comment 1 (Merge Without Review)  /antler-queue to review')
    expect(at(200, [one(1)], { level: 'off', armed: null })).toBe('antler · 1 waiting  #1 pr comment 1  /antler-queue to review')
  })
  test('fits the width in every form', () => {
    for (const cols of [10, 30, 60]) {
      for (const level of ['on', 'bypass'] as const) {
        for (const items of [[], [one(1, { held: 'a long reason indeed' }), one(2)]]) expect((at(cols, items, { level, armed: 5 }) ?? '').length <= cols).toBe(true)
      }
    }
  })
})
