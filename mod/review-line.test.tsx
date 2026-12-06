import type { On } from 'claude-code'
import { describe, expect, mock, test } from 'claude-code/testing'

import { forgetBinary } from './queue/cli'
import { start, world } from './queue/testkit'
import { agentsLine, lineWarns, reviewLineText, statusText, stoppedView } from './review/line'
import type { LineView } from './review/line'
import { markerPath, statePath } from './review/paths'
import { prReviewRoutine } from './review/routine'
import { STALE_MS } from './review/store'
import type { HistoryRow, Marker, ReviewState } from './review/store'
import { CHAIN_ITEM, H1, KEY, MIN, NOW, ORG, ROOT, S, entryOf, rig, row as waiting } from './review/testkit'
import { tick } from './review/tick'

// The PR review routine's line above the prompt and its status: the text of
// each form, cleaned and cut; the strip and the line drawn together by the
// plugin; the stopped line another session reads from the marker on its
// one-minute clock; and what a round leaves for status (the model and effort
// each agent ran at, what the round cost).

const AT_1415 = Date.parse('2026-11-26T14:15:00Z')
const view = (o: Partial<LineView> = {}): LineView => ({ orchestrating: true, waiting: 0, failed: [], offline: false, ...o })
const STOPPED = 'PR review stopped · its session closed · /antler-orchestrator on'
const CONTROL = /[\u0000-\u001f\u007f-\u009f]/

describe('the line', () => {
  test('in the orchestrator it names the review under way, or idle, and the next tick', () => {
    expect(reviewLineText(view({ current: { id: '1210', mode: 'delta' }, nextAt: AT_1415 }), 100, 'UTC')).toBe('PR review · #1210 reviewing (delta) · next 14:15')
    expect(reviewLineText(view({ nextAt: AT_1415 }), 100, 'UTC')).toBe('PR review · idle · next 14:15')
    expect(reviewLineText(view({ nextAt: AT_1415 }), 100, 'Europe/Prague')).toBe('PR review · idle · next 15:15')
    expect(reviewLineText(view({ current: { id: '7', mode: 'rework' } }), 100, 'UTC')).toBe('PR review · #7 reviewing (rework)')
    // In a pass over what discovery found, its place in that pass.
    expect(reviewLineText(view({ current: { id: '1229', mode: 'full', k: 1, n: 5 }, nextAt: AT_1415 }), 100, 'UTC')).toBe('PR review · #1229 reviewing (full, 1 of 5) · next 14:15')
  })

  test('then, as they occur, what waits, what failed twice, and offline', () => {
    expect(reviewLineText(view({ nextAt: AT_1415, waiting: 2 }), 100, 'UTC')).toBe('PR review · idle · next 14:15 · 2 waiting')
    expect(reviewLineText(view({ nextAt: AT_1415, failed: ['1198'] }), 100, 'UTC')).toBe('PR review · idle · next 14:15 · #1198 failed twice')
    expect(reviewLineText(view({ nextAt: AT_1415, offline: true }), 100, 'UTC')).toBe('PR review · idle · next 14:15 · offline')
    expect(reviewLineText(view({ current: { id: '1210', mode: 'delta' }, nextAt: AT_1415, waiting: 2, failed: ['1198', '1201'], offline: true }), 200, 'UTC')).toBe(
      'PR review · #1210 reviewing (delta) · next 14:15 · 2 waiting · #1198, #1201 failed twice · offline',
    )
    // A problem the tick or the line met stops nothing silently.
    // Not idle, then: it says what stopped it.
    expect(reviewLineText(view({ problem: 'state.json is not valid JSON' }), 200, 'UTC')).toBe('PR review · stopped: state.json is not valid JSON')
    expect(reviewLineText(view({ problem: 'x', nextAt: AT_1415, waiting: 1 }), 200, 'UTC')).toBe('PR review · next 14:15 · 1 waiting · stopped: x')
  })

  test('is drawn in the warning colour for a failure, offline or a problem only', () => {
    expect(lineWarns(view())).toBe(false)
    expect(lineWarns(view({ current: { id: '7', mode: 'full' }, waiting: 3, nextAt: AT_1415 }))).toBe(false)
    expect(lineWarns(view({ failed: ['1198'] }))).toBe(true)
    expect(lineWarns(view({ offline: true }))).toBe(true)
    expect(lineWarns(view({ problem: 'x' }))).toBe(true)
    expect(lineWarns(stoppedView({ session: 's', name: 'n', org: 'o', startedAt: 0, heartbeatAt: 0, endedAt: 1 }, 2)!)).toBe(false)
  })

  test('a title or id carrying escapes and control characters comes out cleaned (Review Focus 3)', () => {
    const text = reviewLineText(
      view({ current: { id: '12\u001b]0;x\u0007', mode: 'full' }, failed: ['1198 Fix\u001b[2J the\r\nthing'], problem: 'bad\u001b[31m\rnews' }),
      300,
      'UTC',
    )
    expect(text).toBe('PR review · #12]0;x reviewing (full) · #1198 Fix[2J the thing failed twice · stopped: bad[31mnews')
    expect(text).not.toMatch(CONTROL)
  })

  test('is cut to the width', () => {
    const v = view({ current: { id: '1210', mode: 'delta' }, nextAt: AT_1415, waiting: 2, failed: ['1198'], offline: true })
    const text = reviewLineText(v, 40, 'UTC')!
    expect(text.length).toBe(40)
    expect(text.startsWith('PR review · #1210 reviewing')).toBe(true)
    expect(text.endsWith('…')).toBe(true)
    expect(reviewLineText(v, 1, 'UTC')).toBe('…')
    expect(reviewLineText(stoppedView({ session: 's', name: 'n', org: 'o', startedAt: 0, heartbeatAt: 0, endedAt: 1 }, 2)!, 20)!.length).toBe(20)
  })

  test('in another session: nothing while it runs or with no marker, the stopped line once it closed or went stale', () => {
    const m: Marker = { session: 'sess-a', name: 'web (sess-a)', org: ORG, startedAt: 1, heartbeatAt: NOW }
    expect(stoppedView(null, NOW)).toBe(null)
    expect(stoppedView(m, NOW)).toBe(null)
    expect(stoppedView(m, NOW + STALE_MS)).toBe(null)
    const closed = stoppedView({ ...m, endedAt: NOW }, NOW)!
    expect(closed.stopped).toBe('closed')
    expect(reviewLineText(closed, 100)).toBe(STOPPED)
    const stale = stoppedView(m, NOW + STALE_MS + 1)!
    expect(stale.stopped).toBe('stale')
    expect(reviewLineText(stale, 100)).toBe(STOPPED)
    // A /clear is not a closed session: the person is still there.
    expect(reviewLineText(stoppedView({ ...m, endedAt: NOW, cleared: true }, NOW)!, 100)).toBe('PR review stopped · its session was cleared · /antler-orchestrator on')
    expect(reviewLineText({ orchestrating: false, waiting: 0, failed: [], offline: false }, 100)).toBe(null)
    // A marker that cannot be read is said, in the warning colour.
    const broken = { orchestrating: false, waiting: 0, failed: [], offline: false, problem: 'its marker could not be read: \u001b[2Jbad' }
    expect(reviewLineText(broken, 100)).toBe('PR review · its marker could not be read: [2Jbad')
    expect(lineWarns(broken)).toBe(true)
  })
})

const MARK: Marker = { session: 'sess', name: 'here (sess)', org: ORG, startedAt: 0, heartbeatAt: NOW }
const OPUS = 'claude-opus-4-5'
const row = (tag: HistoryRow['tag'], outcome: HistoryRow['outcome'], finding: HistoryRow['finding'] = 0): HistoryRow => ({
  at: NOW, round: 1, head: H1, finding, outcome, ...(tag !== undefined ? { tag } : {}),
})

describe('status', () => {
  test('says the organisation, the next tick, what runs now, each PR, the record by tag, and the cost as an estimate', () => {
    const st: ReviewState = {
      prs: {
        [KEY]: entryOf({
          round: 3, decidedHead: 'aaaa1111bbbb2222cccc', mode: 'delta', failures: 1, failedHead: H1, reworks: 1, reworkHead: 'aaaa1111bbbb2222cccc',
          chain: { itemId: 12, session: 'sess', status: 'waiting', head: 'aaaa1111bbbb2222cccc', round: 3 },
          ran: { reviewer: { model: OPUS, effort: 'xhigh' }, verifier: { model: OPUS, effort: 'medium' } },
          costs: [{ at: NOW - 3_600_000, usd: 0.5, round: 2 }, { at: NOW - 60_000, usd: 0.42, round: 3 }],
        }),
        'api#9': {
          repo: 'api', id: '9', round: 1, failures: 2, failedHead: 'dddd4444eeee5555', reworks: 0, retries: 0,
          inflight: { head: 'ffff0000', mode: 'full', startedAt: NOW - 120_000, round: 2 },
          costs: [{ at: NOW - 2 * 86_400_000, usd: 1, round: 1 }],
        },
      },
    }
    const history = {
      [KEY]: [row('blocker', 'sent'), row('blocker', 'struck', 1), row('nit', 'sent', 2), row('nit', 'sent', 3), row(undefined, 'sent', 'summary'), row('question', 'failed', 4)],
      'api#9': [],
    }
    expect(statusText(st, MARK, history, NOW, { nextAt: AT_1415, tz: 'UTC' }).split('\n')).toEqual([
      'PR review for acme.',
      'Next tick at 14:15.',
      'Running now: api #9, a full review of ffff0000 since 09:58.',
      '',
      'Pull requests:',
      '- api #9: nothing decided yet; failures 2 of 2, reworks 0 of 2',
      '  skipped: failed twice at dddd4444eeee, until a new push',
      '  last round: $1.00 (estimate)',
      '- web #7: decided aaaa1111bbbb (delta), round 3; review #12 waiting on you; failures 1 of 2, reworks 1 of 2',
      `  last round: reviewer ${OPUS} at xhigh, verifier ${OPUS} at medium; $0.42 (estimate)`,
      '',
      'By tag, sent / struck: blocker 1 / 1, nit 2 / 0.',
      'Cost (estimate): $0.64 per review over 3; $0.92 today.',
    ])
  })

  test('says why a PR is skipped, and leaves out what the engine never reported', () => {
    const st: ReviewState = {
      prs: {
        'a#1': entryOf({ repo: 'a', id: '1', round: 2, decidedHead: H1, mode: 'full', reworks: 2, reworkHead: H1 }),
        'b#2': entryOf({ repo: 'b', id: '2', round: 1, decidedHead: H1, mode: 'full', dismissedHead: H1, chain: { itemId: 4, session: 's', status: 'decided', head: H1, round: 1 } }),
        'c#3': entryOf({ repo: 'c', id: '3', round: 1, chain: { itemId: 5, session: 's', status: 'waiting', head: H1, round: 1, taken: true } }),
      },
    }
    const noted = { 'other#9': ' other #9: skipped, no clone of other is set', 'a#1': `${H1} a #1: git fetch failed: no such ref` }
    expect(statusText(st, MARK, {}, NOW, { noted, tz: 'UTC' }).split('\n')).toEqual([
      'PR review for acme.',
      'Running now: nothing.',
      '',
      'Pull requests:',
      '- a #1: decided aaaa1111 (full), round 2; failures 0 of 2, reworks 2 of 2',
      '  skipped: reworked twice at aaaa1111, until a new push',
      '  last tick: git fetch failed: no such ref',
      '- b #2: decided aaaa1111 (full), round 1; review #4 decided; failures 0 of 2, reworks 0 of 2',
      '  skipped: dismissed at aaaa1111',
      '- c #3: nothing decided yet; review #5 approved, being sent; failures 0 of 2, reworks 0 of 2',
      '- other #9: not reviewed',
      '  last tick: skipped, no clone of other is set',
      '',
      'By tag: nothing sent or struck yet.',
    ])
  })

  test('cleans every server value, and says a problem rather than swallowing it', () => {
    const st: ReviewState = { prs: { 'we\u001b[2Jb#7': entryOf({ repo: 'we\u001b[2Jb\r', id: '7\u0007' }) } }
    const text = statusText(st, { ...MARK, org: 'ac\u001b]0;me' }, {}, NOW, { problem: 'boom\u001b[31m', unreadable: 'state.json is not valid JSON\r\n', tz: 'UTC' })
    expect(text).not.toMatch(/[\u0000-\u0009\u000b-\u001f\u007f-\u009f]/)
    expect(text).toContain('PR review for ac]0;me.')
    expect(text).toContain('- we[2Jb #7: nothing decided yet')
    expect(text).toContain('The last tick stopped: boom[31m')
    expect(text).toContain('The review state could not be read: state.json is not valid JSON')
    expect(statusText({ prs: {} }, null, {}, NOW)).toContain('PR review watches no organisation.')
  })
})

// What a tick costs, in the terms the engine gives: agents, and the model
// and effort each runs at. The money is an estimate after the fact (the
// cost line); this is what the person can weigh before turning it on.
describe('the cost of a tick', () => {
  test('names the agents per pull request, each one\'s model and effort, and that a rework runs both again', () => {
    expect(agentsLine({ reviewer: { model: 'opus', effort: 'xhigh' }, verifier: { model: 'sonnet', effort: 'medium' } })).toBe(
      'Cost of a tick: 2 agents for each pull request it reviews, one after the other: the reviewer on opus at xhigh effort, ' +
        'then the verifier on sonnet at medium effort. A rework round runs both again.',
    )
  })

  test('the defaults read as the session\'s own model, named as it stands, at the default effort', () => {
    expect(agentsLine({ reviewer: { model: 'inherit' }, verifier: { model: 'inherit' } }, 'claude-opus-5-5')).toBe(
      "Cost of a tick: 2 agents for each pull request it reviews, one after the other: the reviewer on the session's model " +
        "(claude-opus-5-5 now) at its default effort, then the verifier on the session's model (claude-opus-5-5 now) at its default effort. " +
        'A rework round runs both again.',
    )
    expect(agentsLine({ reviewer: { model: 'inherit' }, verifier: { model: 'haiku\u001b[2J' } })).toContain("the reviewer on the session's model at its default effort, then the verifier on haiku[2J at")
  })
})

describe('the routine', () => {
  test('its line counts the review chains waiting here, the PRs failed twice that still wait, and offline', async (_$, on) => {
    const failed = entryOf({ failures: 2, failedHead: H1 })
    const r = await rig(on, { state: { prs: { [KEY]: failed } }, queue: [CHAIN_ITEM(3, 1), CHAIN_ITEM(4, 1, { status: 'approved' })] })
    const routine = prReviewRoutine(r.e, S)
    expect(await routine.line()).toEqual({ orchestrating: true, waiting: 1, failed: ['7'], offline: false })
    // A tick that saw which PRs wait leaves out one that no longer waits (merged, say).
    await r.e.state.set({ plugin: 'antler', key: 'reviewTick' }, { at: NOW, offline: true, open: ['web#8'], current: { repo: 'web', id: '8', mode: 'delta' } })
    await r.e.state.set({ plugin: 'antler', key: 'nextTick' }, AT_1415)
    expect(await routine.line()).toEqual({ orchestrating: true, waiting: 1, failed: [], offline: true, current: { id: '8', mode: 'delta' }, nextAt: AT_1415 })
  })

  test('its line says a state or a marker it cannot read', async (_$, on) => {
    const r = await rig(on)
    r.disk[statePath(ROOT, ORG)] = '{"prs": '
    const v = (await prReviewRoutine(r.e, S).line())!
    expect(v.problem).toContain(`${statePath(ROOT, ORG)} is not valid JSON`)
    expect(lineWarns(v)).toBe(true)
    r.disk[markerPath(ROOT)] = '{not json'
    expect((await prReviewRoutine(r.e, S).line())?.problem).toContain(`${markerPath(ROOT)} is not valid JSON`)
  })

  test('its status is the full picture, then what the next tick would do; a state it cannot read is said', async (_$, on) => {
    const r = await rig(on, { state: { prs: { [KEY]: entryOf({ round: 1, decidedHead: H1, mode: 'full' }) } } })
    const said = await prReviewRoutine(r.e, S).status()
    expect(said).toContain('PR review for acme.')
    expect(said).toContain('- web #7: decided aaaa1111 (full), round 1')
    expect(said).toContain('By tag: nothing sent or struck yet.')
    expect(said).toContain("Cost of a tick: 2 agents for each pull request it reviews, one after the other: the reviewer on the session's model")
    // The plan, read now from the server.
    expect(said).toMatch(/web #7 Fix the thing: /)
    r.disk[statePath(ROOT, ORG)] = '{"prs": '
    expect(await prReviewRoutine(r.e, S).status()).toContain('The review state could not be read')
  })

  test('a round records the model and effort each agent ran at, and what it cost by the session’s usage', async (_$, on) => {
    const r = await rig(on)
    const e = r.e as unknown as {
      session: Record<string, unknown>
      agent: { list: () => Promise<{ id: string; type: string }[]> }
    }
    const listed = e.agent.list
    e.agent.list = async () =>
      (await listed()).map((a) => ({ ...a, model: OPUS, lastRequest: { at: NOW, model: OPUS, effort: a.type.endsWith('reviewer') ? 'xhigh' : 'medium' } }))
    const usage = [1.25, 1.67]
    e.session.usage = async () => ({ startedAt: 0, context: {}, rateLimits: [], cost: { usd: usage.shift() ?? 9 } })
    await tick(r.e, S, ORG)
    expect(r.entry()?.ran).toEqual({ reviewer: { model: OPUS, effort: 'xhigh' }, verifier: { model: OPUS, effort: 'medium' } })
    expect(r.entry()?.costs).toEqual([{ at: NOW, usd: 0.42, round: 1 }])
  })

  test('a run that fails before its tick starts (antler not found) says so on the line', async (_$, on) => {
    const r = await rig(on)
    const e = r.e as unknown as { process: { run: (argv: readonly string[], init?: unknown) => Promise<unknown> } }
    const run = e.process.run
    // Every candidate binary fails the probe, as a slow or missing antler does.
    e.process.run = async (argv, init) => (argv[1] === '__classify' && argv.slice(2).join(' ') === '-- pr list' ? { exitCode: 1, stdout: '', stderr: 'no' } : run(argv, init))
    const routine = prReviewRoutine(r.e, S)
    await expect(routine.run()).rejects.toThrow('antler could not be found')
    const v = (await routine.line())!
    expect(v.problem).toContain('antler could not be found')
    expect(lineWarns(v)).toBe(true)
    expect(reviewLineText(v, 300)).toMatch(/^PR review · stopped: antler could not be found/)
  })

  test('agent types the engine refuses to register say so on the line', async (_$, on) => {
    const r = await rig(on)
    ;(r.e as unknown as { agent: { register: () => Promise<never> } }).agent.register = async () => {
      throw new Error('agent registration refused')
    }
    const routine = prReviewRoutine(r.e, S)
    await expect(routine.start!()).rejects.toThrow('refused')
    const v = (await routine.line())!
    expect(v.problem).toContain('agent registration refused')
    expect(lineWarns(v)).toBe(true)
  })

  test('a PR that failed twice stays on the line while it waits, quiet or not, and leaves it once it no longer waits', async (_$, on) => {
    // Commented on a minute ago: not quiet, so not a candidate, but still waiting.
    const r = await rig(on, { state: { prs: { [KEY]: entryOf({ failures: 2, failedHead: H1 }) } }, rows: [waiting('web', '7', { quietMs: MIN })] })
    await tick(r.e, S, ORG)
    expect(r.spawns).toEqual([])
    expect((await prReviewRoutine(r.e, S).line())?.failed).toEqual(['7'])
    // Merged: it waits on nobody.
    r.server.rows = []
    await tick(r.e, S, ORG)
    expect((await prReviewRoutine(r.e, S).line())?.failed).toEqual([])
  })

  test('a tick that reviewed nothing leaves no PR under review on the line', async (_$, on) => {
    const r = await rig(on, { rows: [] })
    // What a round cut off by a reload left behind.
    await r.e.state.set({ plugin: 'antler', key: 'reviewTick' }, { at: NOW, offline: false, current: { repo: 'web', id: '7', mode: 'full' } })
    await tick(r.e, S, ORG)
    expect((await prReviewRoutine(r.e, S).line())?.current).toBeUndefined()
  })

  test('with no usage from the engine, no cost is recorded', async (_$, on) => {
    const r = await rig(on)
    await tick(r.e, S, ORG)
    expect(r.entry()?.chain?.status).toBe('waiting')
    expect(r.entry()?.costs).toBeUndefined()
    expect(r.entry()?.ran).toBeUndefined()
  })
})

// The plugin itself draws the strip and the line, from their atoms alone.
const BAND = {
  component: 'AbovePrompt',
  props: { hasSurvey: false, isWorking: false, maxRows: 6, bodyColumns: 100, scroll: { offset: 0, bodyRows: 6 }, view: {} },
} as const

const waitingItem = (id: number, argv: string[]) => ({
  id, command: argv.join(' '), bin: '/opt/antler', argv: ['antler', ...argv], cwd: '/work/web', preview: 'would do it', previewOk: true,
  previewAt: 1, createdAt: 1, scope: 'shared', confirms: true, previewKind: 'dry-run', status: 'waiting',
})

// Atoms seeded as `$` reads them; every antler run fails, so nothing but the
// seeded atoms reaches the drawing.
function bandWorld(on: On, items: unknown[], line: LineView | null) {
  const cells = new Map<string, { value: unknown; version: number }>()
  cells.set('antler/items/', { value: { shape: 'queue-4', value: items }, version: 1 })
  cells.set('antler/queueLatched/', { value: true, version: 1 })
  cells.set('antler/reviewLine/', { value: line, version: 1 })
  const keyOf = (e: { plugin: string; key: string; id?: string }) => `${e.plugin}/${e.key}/${e.id ?? ''}`
  on('state.get', async (_$, e) => ({ value: cells.get(keyOf(e)) ?? { value: undefined, version: 0 } }) as never)
  on('state.set', async (_$, e) => {
    const cur = cells.get(keyOf(e)) ?? { value: undefined, version: 0 }
    cells.set(keyOf(e), { value: (e as { value: unknown }).value, version: cur.version + 1 })
    return { value: { isSet: true, version: cur.version + 1 } } as never
  })
  const clock = mock.clock(on, { now: 1_000_000 })
  mock.store(on)
  on('session.start', async (_$, e) => ({ cwd: e.cwd }))
  on('session.cwd', async () => ({ value: '/work/web' }))
  on('process.run', async () => ({ value: { exitCode: 2, stdout: '', stderr: 'unexpected' } }) as never)
  return clock
}

type Drawn = { type?: string; text?: string; props: Record<string, unknown> }
const texts = async (ui: { findAll: (q: unknown) => Promise<Drawn[]> }) => (await ui.findAll({ type: 'Text' })).map((t) => t.text)

describe('above the prompt', () => {
  test('the strip and the line are drawn together, the line beneath the strip', async ($, on) => {
    const clock = bandWorld(on, [waitingItem(1, ['pr', 'approve', '840'])], view({ current: { id: '7', mode: 'full' }, waiting: 1 }))
    await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
    await clock.settle()
    const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
    expect(await texts(ui)).toEqual(['antler · 1 waiting  #1 pr approve 840  /antler-queue to review', 'PR review · #7 reviewing (full) · 1 waiting'])
    const box = (await ui.findAll({ type: 'Box' }))[0]!
    expect(box.props.flexDirection).toBe('column')
    const line = await ui.find({ type: 'Text', text: /^PR review/ })
    expect((line as Drawn).props.color).toBeUndefined()
    await ui.unmount()
  })

  test('the line alone is drawn when nothing waits, in the warning colour when a PR failed twice', async ($, on) => {
    const clock = bandWorld(on, [], view({ failed: ['1198'] }))
    await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
    await clock.settle()
    const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
    expect(await texts(ui)).toEqual(['PR review · idle · #1198 failed twice'])
    expect(((await ui.find({ type: 'Text', text: /^PR review/ })) as Drawn).props.color).toBe('warning')
    await ui.unmount()
  })

  test('nothing is drawn when neither the strip nor the line has anything to say', async ($, on) => {
    const clock = bandWorld(on, [], { orchestrating: false, waiting: 0, failed: [], offline: false })
    on('ui.render', { component: 'AbovePrompt' }, async ($, e) => {
      const { Text } = $.ui.resolve(e)
      return <Text>engine</Text>
    })
    await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
    await clock.settle()
    const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
    expect(await texts(ui)).toEqual(['engine'])
    await ui.unmount()
  })
})

// Another session: the line comes from the marker, read once a minute, and
// only where antler's commands are (C4).
describe('the stopped line in another session', () => {
  const MARKER = markerPath(ROOT)
  const kit = (on: On, marker: unknown, placed = true) => {
    const files: Record<string, string> = { [MARKER]: JSON.stringify(marker) }
    const w = world(on, { placed, files })
    on('env.get', async (_$, e) => ({ value: e.name === 'HOME' ? '/home/u' : undefined }) as never)
    return { w, files }
  }
  const lines = async ($: { ui: { mount: (x: unknown) => Promise<{ findAll: (q: unknown) => Promise<Drawn[]>; unmount: () => Promise<void> }> } }, cols = 100) => {
    const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND, props: { ...BAND.props, bodyColumns: cols } })
    const got = (await ui.findAll({ type: 'Text', text: /^PR review/ })).map((t) => t.text)
    await ui.unmount()
    return got
  }
  const live = (at: number): Marker => ({ session: 'sess-a', name: 'web (sess-a)', org: ORG, startedAt: 1, heartbeatAt: at })

  test('from a marker whose session closed', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, { ...live(1_000_000), endedAt: 1_000_000 })
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([STOPPED])
  })

  test('from a stale heartbeat, once the one-minute clock reads it so', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, live(1_000_000))
    await start($)
    await w.clock.settle()
    // Running elsewhere: nothing.
    expect(await lines($ as never)).toEqual([])
    await w.clock.advance(STALE_MS + 60_000)
    expect(await lines($ as never)).toEqual([STOPPED])
  })

  test('nothing with no marker, and nothing where antler is not placed', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, null)
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([])
  })

  test('nothing where antler is not placed, even from a closed marker', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, { ...live(1_000_000), endedAt: 1_000_000 }, false)
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([])
  })

  test('what the watch cannot do is logged, once', async ($, on) => {
    forgetBinary()
    const files: Record<string, string> = { [MARKER]: 'null' }
    const w = world(on, { placed: true, files })
    // The engine refuses the read, as `fs.read` refuses a missing file.
    on('env.get', async () => ({ deny: 'env exploded' }) as never)
    const logs: string[] = []
    on('ui.log', async (_$, e) => {
      logs.push(e.text)
      return { value: undefined } as never
    })
    await start($)
    await w.clock.settle()
    await w.clock.advance(3 * 60_000)
    // Three minutes of failing reads, one line: the engine names the call before the refusal.
    const said = logs.filter((l) => l.includes('env exploded'))
    expect(said.length).toBe(1)
    expect(said[0]).toMatch(/^antler orchestrator: the line could not be read: .*env exploded$/)
  })

  // A /clear ends the conversation, not the process, and no session.start
  // follows it (the engine's own words): a watch it stopped would never start
  // again, and the line would go quiet for the rest of the process.
  test('a /clear keeps the watch running', async ($, on) => {
    forgetBinary()
    const { w, files } = kit(on, live(1_000_000))
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([])
    await ($ as unknown as { session: { end: (x: unknown) => Promise<unknown> } }).session.end({ reason: 'clear', sessionId: 'sess' })
    files[MARKER] = JSON.stringify({ ...live(1_000_000), endedAt: 1_000_000 })
    await w.clock.advance(2 * 60_000)
    expect(await lines($ as never)).toEqual([STOPPED])
  })

  test('any other session.end stops the watch, and the next session.start starts it again', async ($, on) => {
    forgetBinary()
    const { w, files } = kit(on, live(1_000_000))
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([])
    await ($ as unknown as { session: { end: (x: unknown) => Promise<unknown> } }).session.end({ reason: 'resume', sessionId: 'sess' })
    files[MARKER] = JSON.stringify({ ...live(1_000_000), endedAt: 1_000_000 })
    await w.clock.advance(2 * 60_000)
    expect(await lines($ as never)).toEqual([])
    await start($)
    await w.clock.settle()
    expect(await lines($ as never)).toEqual([STOPPED])
  })

  test('a marker that cannot be read is said on the line', async ($, on) => {
    forgetBinary()
    const { w, files } = kit(on, null)
    files[MARKER] = '{not json'
    await start($)
    await w.clock.settle()
    const [line] = await lines($ as never, 300)
    expect(line).toContain(`PR review · the orchestrator's marker could not be read: ${MARKER} is not valid JSON`)
  })
})
