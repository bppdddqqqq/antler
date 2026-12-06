import type { On } from 'claude-code'
import { expect, mock, test } from 'claude-code/testing'

const BAND = {
  component: 'AbovePrompt',
  props: {
    hasSurvey: false,
    isWorking: false,
    maxRows: 6,
    bodyColumns: 100,
    scroll: { offset: 0, bodyRows: 6 },
    view: {},
  },
} as const

// A session whose every antler run fails: the strip draws from the seeded
// queue alone.
function quietWorld(on: On) {
  on('session.start', async (_$, e) => ({ cwd: e.cwd }))
  on('session.cwd', async () => ({ value: '/work/web' }))
  on('process.run', async () => ({ value: { exitCode: 2, stdout: '', stderr: 'unexpected' } }) as never)
}

// The strip: the row above the prompt naming what waits. The queue is seeded
// into the atoms a test's `$` reads, so only the render is under test here.
const waitingItem = (id: number, argv: string[], over: Record<string, unknown> = {}) => ({
  id, command: argv.join(' '), bin: '/opt/antler', argv: ['antler', ...argv], cwd: '/work/web', preview: 'would do it', previewOk: true,
  previewAt: 1, createdAt: 1, scope: 'shared', confirms: true, previewKind: 'dry-run', status: 'waiting', ...over,
})

async function stripWorld(on: On, items: unknown[], extra: Record<string, unknown> = {}) {
  const cells = new Map<string, { value: unknown; version: number }>()
  cells.set('antler/items/', { value: { shape: 'queue-4', value: items }, version: 1 })
  cells.set('antler/queueLatched/', { value: true, version: 1 })
  for (const [k, v] of Object.entries(extra)) cells.set(`antler/${k}/`, { value: v, version: 1 })
  const keyOf = (e: { plugin: string; key: string; id?: string }) => `${e.plugin}/${e.key}/${e.id ?? ''}`
  on('state.get', async (_$, e) => ({ value: cells.get(keyOf(e)) ?? { value: undefined, version: 0 } }) as never)
  on('state.set', async (_$, e) => {
    const cur = cells.get(keyOf(e)) ?? { value: undefined, version: 0 }
    const ifVersion = (e as { ifVersion?: number }).ifVersion
    if (ifVersion !== undefined && ifVersion !== cur.version) return { value: { isSet: false, version: cur.version } } as never
    cells.set(keyOf(e), { value: (e as { value: unknown }).value, version: cur.version + 1 })
    return { value: { isSet: true, version: cur.version + 1 } } as never
  })
  const clock = mock.clock(on, { now: 1_000_000 })
  mock.store(on)
  quietWorld(on)
  return clock
}

const strips = async (ui: { findAll: (q: unknown) => Promise<{ text?: string }[]> }) =>
  (await ui.findAll({ type: 'Text', text: /^antler · / })).map((t) => t.text)

test('the strip lists waiting items and hides when none wait', async ($, on) => {
  const clock = await stripWorld(on, [
    waitingItem(1, ['pr', 'approve', '840']),
    waitingItem(2, ['pr', 'comment', '841', '-m', 'long body']),
    waitingItem(3, ['pr', 'edit', '842'], { status: 'sent' }),
    waitingItem(4, ['issue', 'comment', 'K-1'], { status: 'denied' }),
  ])
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  expect(await strips(ui)).toEqual(['antler · 2 waiting  #1 pr approve 840 · #2 pr comment 841  /antler-queue to review'])
  await ui.unmount()
})

test('no strip draws while nothing waits', async ($, on) => {
  const clock = await stripWorld(on, [waitingItem(1, ['pr', 'approve', '840'], { status: 'sent' })])
  on('ui.render', { component: 'AbovePrompt' }, async ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>engine</Text>
  })
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  expect(await strips(ui)).toEqual([])
  expect(await ui.find({ type: 'Text', text: 'engine' })).toBeDefined()
  await ui.unmount()
})

test('a chain shows as one entry', async ($, on) => {
  const clock = await stripWorld(on, [
    waitingItem(4, ['pr', 'comment', '7'], { steps: [{ n: 1, status: 'waiting' }, { n: 2, status: 'waiting' }] }),
    waitingItem(5, ['pr', 'approve', '9']),
  ])
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  expect(await strips(ui)).toEqual(['antler · 2 waiting  #4 chain of 2 · #5 pr approve 9  /antler-queue to review'])
  await ui.unmount()
})

test('the strip is cut to the width and keeps its closing hint', async ($, on) => {
  const clock = await stripWorld(
    on,
    [1, 2, 3, 4].map((i) => waitingItem(i, ['pr', 'comment', `10${i}`])),
  )
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND, props: { ...BAND.props, bodyColumns: 70 } })
  const [text] = await strips(ui)
  expect(text!.length).toBeLessThanOrEqual(70)
  expect(text!.startsWith('antler · 4 waiting  #1 pr comment 101')).toBe(true)
  expect(text!.endsWith('/antler-queue to review')).toBe(true)
  expect(text).toContain('…')
  await ui.unmount()
  const tiny = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND, props: { ...BAND.props, bodyColumns: 20 } })
  expect((await strips(tiny))[0]!.length).toBeLessThanOrEqual(20)
  await tiny.unmount()
})

test('the turn-end alert colours the strip', async ($, on) => {
  const clock = await stripWorld(on, [waitingItem(1, ['pr', 'approve', '840'])], { queueAlert: true })
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  const el = await ui.find({ type: 'Text', text: /^antler · / })
  expect((el as { props: { color?: string } }).props.color).toBe('warning')
  await ui.unmount()
})

test('a hidden strip draws nothing', async ($, on) => {
  const clock = await stripWorld(on, [waitingItem(1, ['pr', 'approve', '840'])], { stripVisible: false })
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  expect(await strips(ui)).toEqual([])
  await ui.unmount()
})

test('the old chip is gone', async ($, on) => {
  const clock = await stripWorld(on, [waitingItem(1, ['pr', 'approve', '840'])])
  await $.session.start({ cwd: '/work/web', surface: 'terminal', isInteractive: true } as never)
  await clock.settle()
  const ui = await $.ui.mount({ plugin: 'antler', surface: 'terminal', ...BAND })
  expect(await ui.findAll({ type: 'Button' })).toEqual([])
  expect(await ui.find({ type: 'Text', text: /antler writes? waiting/ })).toBeUndefined()
  await ui.unmount()
})
