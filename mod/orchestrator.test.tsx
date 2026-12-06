import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface, On } from 'claude-code'

import { forgetBinary } from './queue/cli'
import type { Item } from './queue/model'
import { flush, one, start, world } from './queue/testkit'
import { lineWarns, reviewLineText } from './review/line'
import type { LineView } from './review/line'
import { HEARTBEAT_MS, ON_NOTICE, STALE_MS, registerOrchestrator } from './review/orchestrator'
import type { Routine } from './review/orchestrator'
import { markerPath, reviewRoot } from './review/paths'
import { readSettings, withClone } from './review/settings'
import type { Settings } from './review/settings'
import type { Marker } from './review/store'
import type { ReviewTick } from './types'

// The orchestrator role: one session per machine runs the routines on a timer,
// coordinated through the marker file. Most tests here drive the hooks
// `registerOrchestrator` adds on an engine faked in this file, handing it a
// fake routine: the plugin's own copy runs the registry's (`routinesFor`,
// empty until PR review is built), and a test cannot reach a routine into it. Two sessions are two such engines
// over one disk and one clock: each has its own `$.state` and its own copy of
// the hooks, as two sessions on one machine do. The tests at the end run the
// real plugin under the kit, to show the command and the settings are wired.

const HOME = '/home/u'
const ROOT = reviewRoot(HOME)
const MARKER = markerPath(ROOT)
const EVERY = 15 * 60_000

// One clock for every session in a test: each timer fires in time order as
// `advance` passes it, and a reload stops the `every` timers of one session.
const clockOf = (start = 1_000_000) => {
  let now = start
  type T = { owner: string; at: number; every: number; fn: () => void; live: boolean }
  const timers: T[] = []
  const every = (owner: string, ms: number, fn: () => void) => {
    const t = { owner, at: now + ms, every: ms, fn, live: true }
    timers.push(t)
    return { cancel: () => { t.live = false } }
  }
  const advance = async (ms: number) => {
    const end = now + ms
    for (;;) {
      await flush()
      const due = timers.filter((t) => t.live && t.at <= end).sort((a, b) => a.at - b.at)[0]
      if (due === undefined) break
      now = due.at
      due.at += due.every
      due.fn()
    }
    now = end
    await flush()
  }
  const stop = (owner: string) => timers.filter((t) => t.owner === owner).forEach((t) => { t.live = false })
  const live = (owner: string) => timers.filter((t) => t.owner === owner && t.live).length
  return { now: () => now, every, advance, stop, live }
}
type Clock = ReturnType<typeof clockOf>

// What `on` records: each hook by its event, called as the engine would.
type Hook = ($: EngineInterface, e: unknown, next: (e: unknown) => Promise<unknown>) => Promise<unknown>
const hooksOf = () => {
  const hooks: { event: string; matcher: unknown; hook: Hook }[] = []
  const on = ((event: string, a: unknown, b?: unknown) => {
    const hook = (typeof a === 'function' ? a : b) as Hook
    hooks.push({ event, matcher: typeof a === 'function' ? undefined : a, hook })
    return { catch: () => undefined }
  }) as unknown as On
  return { on, hooks }
}

type Disk = Record<string, string>

// Each name's version on a disk, as the engine keeps one: it moves on every
// change, and a write given `ifVersion` lands only at that version, as one
// step. `between` runs before a session's write of a path lands, once per
// call, for a test to put another session's write in between.
const versionsOf = new WeakMap<Disk, Map<string, number>>()
let versionSeq = 0
const versionOf = (disk: Disk, p: string): number => {
  let v = versionsOf.get(disk)
  if (v === undefined) versionsOf.set(disk, (v = new Map()))
  if (!(p in disk)) return 0
  if (!v.has(p)) v.set(p, ++versionSeq)
  return v.get(p)!
}
const moved = (disk: Disk, p: string) => {
  versionOf(disk, p)
  versionsOf.get(disk)!.set(p, ++versionSeq)
}
type Between = (session: string, path: string) => Promise<void> | void
const betweenOf = new WeakMap<Disk, Between>()
// The plugin's own store (`$.store`), one per machine: every session on a
// disk shares it, as sessions share the configuration directory.
const storesOf = new WeakMap<Disk, Map<string, unknown>>()
const storeOf = (disk: Disk) => {
  let m = storesOf.get(disk)
  if (m === undefined) storesOf.set(disk, (m = new Map()))
  return m
}
// Another session's write, whole, landing now.
const elsewhere = (disk: Disk, p: string, text: string) => {
  disk[p] = text
  moved(disk, p)
}

// One session: its own `$.state`, the shared disk and clock, a fake routine
// that records what it was asked, and the dialog's answers in order.
// `repo`: the repository `antler context` says this checkout is; `top`: the
// checkout's top level as git gives it (null: git cannot say).
function session(
  disk: Disk,
  clock: Clock,
  id: string,
  o: { ask?: string[]; settings?: Settings; cwd?: string; org?: string; repo?: string; top?: string | null; workTree?: string; line?: () => LineView | null; noRoutine?: true; storeFails?: true; failSet?: string[] } = {},
) {
  const cwd = o.cwd ?? '/work/web'
  const cells = new Map<string, { value: unknown; version: number }>()
  const keyOf = (r: { plugin: string; key: string; id?: string }) => `${r.plugin}/${r.key}/${r.id ?? ''}`
  const asks: string[] = []
  const answers = [...(o.ask ?? [])]
  const logs: string[] = []
  const specs: { name: string; description: string; argumentHint?: string; immediate?: true }[] = []
  // What the routine was asked: `run`, `run <repo>#<id>`, `stop`, `status`.
  const calls: string[] = []
  let held: Promise<void> | undefined
  let release = () => undefined as void
  const routine: Routine = {
    name: 'fake',
    run: async (request) => {
      calls.push(request ? `run ${request.repo}#${request.id}` : 'run')
      if (held) await held
    },
    stop: async () => {
      calls.push('stop')
    },
    start: async () => {
      calls.push('start')
    },
    status: async () => {
      calls.push('status')
      return 'would review r#7'
    },
    line: async () => o.line?.() ?? null,
  }
  const $ = {
    state: {
      get: async (r: { plugin: string; key: string; id?: string }) => cells.get(keyOf(r)) ?? { value: undefined, version: 0 },
      set: async (r: { plugin: string; key: string; id?: string }, value: unknown, so?: { ifVersion?: number }) => {
        // `failSet`: the next write of each key named there throws, once.
        const k = o.failSet?.indexOf(r.key) ?? -1
        if (k >= 0) {
          o.failSet!.splice(k, 1)
          throw new Error(`state write of ${r.key} refused`)
        }
        const cur = cells.get(keyOf(r)) ?? { value: undefined, version: 0 }
        if (so?.ifVersion !== undefined && so.ifVersion !== cur.version) return { isSet: false, version: cur.version }
        cells.set(keyOf(r), { value, version: cur.version + 1 })
        return { isSet: true, version: cur.version + 1 }
      },
    },
    fs: {
      read: async (p: string) => {
        if (!(p in disk)) throw new Error(`ENOENT: no such file or directory, open '${p}'`)
        return disk[p]
      },
      write: async (p: string, t: string, c?: { ifVersion: number }) => {
        await betweenOf.get(disk)?.(id, p)
        if (c !== undefined && c.ifVersion !== versionOf(disk, p)) return { isSet: false, version: versionOf(disk, p) }
        disk[p] = t
        moved(disk, p)
        return c !== undefined ? { isSet: true, version: versionOf(disk, p) } : undefined
      },
      rename: async (from: string, to: string) => {
        if (!(from in disk)) throw new Error(`ENOENT: no such file or directory, rename '${from}'`)
        disk[to] = disk[from]!
        delete disk[from]
        moved(disk, to)
      },
      remove: async (p: string) => {
        delete disk[p]
      },
      exists: async (p: string) => p in disk,
      stat: async (p: string) => {
        if (!(p in disk)) throw new Error(`ENOENT: no such file or directory, stat '${p}'`)
        return { kind: 'file', size: disk[p]!.length, mtimeMs: 0, isLink: false, version: versionOf(disk, p) }
      },
    },
    env: { get: async (n: string) => (n === 'HOME' ? HOME : undefined) },
    store: {
      get: async (k: string) => {
        if (o.storeFails) throw new Error('ELOCKED')
        return storeOf(disk).get(k)
      },
      set: async (k: string, v: unknown) => {
        if (o.storeFails) throw new Error('ELOCKED')
        storeOf(disk).set(k, v)
      },
    },
    session: { id: async () => id, cwd: async () => cwd },
    clock: { now: async () => clock.now(), every: (ms: number, fn: () => void) => clock.every(id, ms, fn) },
    ui: {
      ask: async (q: string) => {
        asks.push(q)
        const a = answers.shift()
        if (a === undefined) throw new Error('dismissed')
        return a
      },
      log: (t: string) => {
        logs.push(t)
      },
      toast: () => undefined,
    },
    command: {
      register: async (spec: (typeof specs)[number]) => {
        specs.push(spec)
        return { command: spec.name }
      },
    },
    // antler as the organisation resolves here: it classifies `context` as a
    // read and answers it; anything else fails.
    process: {
      run: async (argv: readonly string[], init?: { cwd?: string }) => {
        const args = argv.slice(1)
        if (args[0] === '__classify') {
          const rest = args.slice(2)
          return {
            exitCode: 0,
            stderr: '',
            stdout: JSON.stringify({
              version: 1, path: rest.slice(0, 1), scope: '', dryRun: false, help: false, parseError: '', effectiveScope: '',
              mutatingFlag: false, hasDryRun: false, hasYes: false, unknownFlag: false, inputFiles: [], short: 'x',
            }),
          }
        }
        if (args[0] === 'context') return { exitCode: 0, stderr: '', stdout: JSON.stringify({ organisation: o.org ?? 'acme', placed: true, repo: o.repo ?? '' }) }
        // From the clone's git directory, git finds a working tree only where
        // the clone's config names one (`workTree`: core.worktree).
        if (argv[0] === 'git' && args[0] === 'rev-parse' && args[1] === '--show-toplevel' && init?.cwd?.endsWith('/.git')) {
          return o.workTree !== undefined ? { exitCode: 0, stderr: '', stdout: `${o.workTree}\n` } : { exitCode: 128, stdout: '', stderr: 'fatal: this operation must be run in a work tree' }
        }
        if (argv[0] === 'git' && args[0] === 'rev-parse' && args[1] === '--show-toplevel') {
          return o.top === null ? { exitCode: 128, stdout: '', stderr: 'fatal: not a git repository' } : { exitCode: 0, stderr: '', stdout: `${o.top ?? cwd}\n` }
        }
        if (argv[0] === 'git' && args[0] === 'rev-parse' && args[1] === '--absolute-git-dir') return { exitCode: 0, stderr: '', stdout: `${init?.cwd}/.git\n` }
        return { exitCode: 2, stdout: '', stderr: 'unexpected' }
      },
    },
    plugin: {},
  } as unknown as EngineInterface
  const load = () => {
    const { on, hooks } = hooksOf()
    registerOrchestrator(on, o.settings ?? readSettings({}), o.noRoutine ? [] : [routine])
    return hooks
  }
  let hooks = load()
  const fire = async (event: string, e: unknown) => {
    const h = hooks.find((x) => x.event === event)
    if (!h) throw new Error(`no ${event} hook`)
    return h.hook($, e, async (x) => x)
  }
  const start = () => fire('session.start', { cwd, surface: 'terminal', isInteractive: true })
  return {
    $,
    asks,
    logs,
    calls,
    specs,
    runs: () => calls.filter((c) => c.startsWith('run')),
    stops: () => calls.filter((c) => c === 'stop').length,
    starts: () => calls.filter((c) => c === 'start').length,
    start,
    end: () => fire('session.end', { reason: 'prompt_input_exit', sessionId: id, resume: { id } }),
    clear: () => fire('session.end', { reason: 'clear', sessionId: id }),
    // Typed by the person, as the engine stamps Enter at the prompt; `cmdFrom`
    // runs it from another origin.
    cmd: async (args: string) => ((await fire('command.run', { command: 'antler-orchestrator', args, origin: { kind: 'composer' } })) as { text?: string }).text ?? '',
    cmdFrom: async (args: string, origin: unknown) => ((await fire('command.run', { command: 'antler-orchestrator', args, origin })) as { text?: string }).text ?? '',
    // A reload: the engine stops this copy's `every` timers and loads the
    // module again; `$.state` and the disk stay; session.start runs again.
    reload: async () => {
      clock.stop(id)
      hooks = load()
      await start()
    },
    // Holds the routine's `run` until `free` lets it go.
    hold: () => {
      held = new Promise<void>((r) => {
        release = r
      })
    },
    free: () => {
      held = undefined
      release()
    },
    atom: (key: string) => cells.get(`antler/${key}/`)?.value,
    timers: () => clock.live(id),
  }
}

const marker = (disk: Disk): Marker | null => (MARKER in disk ? (JSON.parse(disk[MARKER]!) as Marker | null) : null)

describe('the orchestrator role', () => {
  test('on writes the marker, starts the first pass at once, and then ticks every interval', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.start()
    const said = await a.cmd('on acme')
    expect(said).toContain('acme')
    // The first pass's plan: the routine's status, read before the pass starts, which it does at once.
    expect(said).toContain('would review r#7')
    expect(a.calls).toEqual(['start', 'status', 'run'])
    expect(marker(disk)).toEqual({ session: 'sess-a', name: 'web (sess-a)', org: 'acme', startedAt: 1_000_000, heartbeatAt: 1_000_000 })
    expect(a.atom('orchestrating')).toBe(true)
    await clock.advance(EVERY - 1)
    expect(a.runs()).toEqual(['run'])
    await clock.advance(1)
    expect(a.runs()).toEqual(['run', 'run'])
    // The heartbeat kept the marker fresh meanwhile.
    expect(marker(disk)?.heartbeatAt).toBe(1_000_000 + EVERY)
  })

  test('on answers that it reviews now, and ends with what happens next and what the person does', async () => {
    forgetBinary()
    const a = session({}, clockOf(), 'sess-a')
    const said = (await a.cmd('on acme')).split('\n\n')
    // The first `on` on this machine says what PR review does to the person's own things.
    expect(said[0]).toBe(ON_NOTICE)
    expect(said[1]).toBe('PR review is on in this session for acme, every 15 minutes. No clone was taken from here (this directory is no clone of a repository acme is configured with), so it reviews only the repositories in the review clones setting. It is reviewing now:')
    expect(said[2]).toBe('would review r#7')
    expect(said.at(-1)).toBe(
      'Next: each review is said here as it starts and ends. Each finished review waits in /antler-queue, where you approve, strike, deny or dismiss it; nothing is posted before you approve it. /antler-orchestrator approve approves every review waiting there at once.',
    )
    expect(said.length).toBe(4)
  })

  test('on says once on this machine that PR review is experimental, fetches into the clone and reads the memory folders', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b')
    expect(ON_NOTICE).toContain('experimental')
    expect(ON_NOTICE).toContain('git fetch')
    expect(ON_NOTICE).toContain('refs/pr-review/<id>')
    expect(ON_NOTICE).toContain('memory folders')
    expect(await a.cmd('on acme')).toContain(ON_NOTICE)
    await a.cmd('off')
    expect(await a.cmd('on acme')).not.toContain(ON_NOTICE)
    await a.cmd('off')
    // Another session on the same machine has been told already.
    expect(await b.cmd('on acme')).not.toContain(ON_NOTICE)
    await b.cmd('off')
  })

  test('an on that changed nothing has not said it; a store that cannot be read says it again rather than never', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Cancel'] })
    // `b`'s first `on` was refused before the role was taken: nothing said, nothing kept.
    await a.cmd('on acme')
    expect(await b.cmd('on acme')).not.toContain(ON_NOTICE)
    const c = session({}, clockOf(), 'sess-c', { storeFails: true })
    expect(await c.cmd('on acme')).toContain(ON_NOTICE)
    await c.cmd('off')
    expect(await c.cmd('on acme')).toContain(ON_NOTICE)
  })

  // M10: the notice is marked shown only once `on` has answered with it. An
  // `on` that took the role and then failed before answering never said it.
  test('an on that fails after taking the role has not said it, and the next on does', async () => {
    forgetBinary()
    const a = session({}, clockOf(), 'sess-a', { failSet: ['orchestrating'] })
    const failed = await a.cmd('on acme')
    expect(failed).toContain('antler orchestrator: state write of orchestrating refused')
    expect(failed).not.toContain(ON_NOTICE)
    expect(await a.cmd('on acme')).toContain(ON_NOTICE)
    await a.cmd('off')
    expect(await a.cmd('on acme')).not.toContain(ON_NOTICE)
  })

  // A run can outlast the role: `off`, then `on` again while it still runs.
  test('on while a run from before holds the busy flag says the first pass is the next tick', async () => {
    forgetBinary()
    const clock = clockOf()
    const a = session({}, clock, 'sess-a')
    a.hold()
    await a.cmd('on acme')
    expect(a.runs()).toEqual(['run'])
    await a.cmd('off')
    const said = await a.cmd('on acme')
    expect(said).toContain('A review from before is still running here, so the first pass starts at the next tick, in 15 minutes. It would review:')
    expect(said).not.toContain('It is reviewing now')
    expect(a.runs()).toEqual(['run'])
    a.free()
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run'])
  })

  test('on with no routine registered claims no pass and says nothing of one', async () => {
    forgetBinary()
    const a = session({}, clockOf(), 'sess-a', { noRoutine: true })
    const said = await a.cmd('on acme')
    expect(said).toContain('No routine is registered, so nothing runs.')
    expect(said).not.toContain('reviewing now')
    expect(said).not.toContain('Next:')
    expect(a.atom('reviewBusy')).not.toBe(true)
  })

  test('on with no organisation takes the one antler context resolves here', async () => {
    forgetBinary()
    const disk: Disk = {}
    const a = session(disk, clockOf(), 'sess-a', { org: 'globex' })
    await a.start()
    expect(await a.cmd('on')).toContain('globex')
    expect(marker(disk)?.org).toBe('globex')
  })

  // Turned on in a clone of one of the organisation's repositories, it
  // reviews that repository from there, with no setting to make first.
  test('on in a clone reviews its repository from that clone', async () => {
    forgetBinary()
    const disk: Disk = {}
    const a = session(disk, clockOf(), 'sess-a', { cwd: '/work/web/src', repo: 'web', top: '/work/web' })
    await a.start()
    const said = await a.cmd('on')
    expect(marker(disk)).toMatchObject({ org: 'acme', repo: 'web', clone: '/work/web' })
    expect(said).toContain('reviewing web from /work/web')
    // Said in status, here and in any other session.
    expect(await a.cmd('status')).toContain('PR review runs in this session for acme, reviewing web from /work/web.')
    const c = session(disk, clockOf(), 'sess-c')
    await c.start()
    expect(await c.cmd('status')).toContain('PR review runs in src (sess-a) for acme, reviewing web from /work/web.')
    // Named for its organisation, it is captured all the same.
    const other: Disk = {}
    const b = session(other, clockOf(), 'sess-b', { repo: 'web' })
    await b.start()
    await b.cmd('on acme')
    expect(marker(other)).toMatchObject({ repo: 'web', clone: '/work/web' })
  })

  // The setting is the person's deliberate choice, such as a clone kept apart
  // from their work: kept in the marker, the clone here waits behind it.
  test('on says a clone the review clones setting names is the one reviewed from', async () => {
    forgetBinary()
    const disk: Disk = {}
    const a = session(disk, clockOf(), 'sess-a', { repo: 'web', settings: readSettings({ reviewClones: 'web=~/review/web' }) })
    await a.start()
    expect(await a.cmd('on')).toContain('reviewing web from ~/review/web, the clone the review clones setting names')
    expect(marker(disk)).toMatchObject({ repo: 'web', clone: '/work/web' })
    expect(await a.cmd('status')).toContain('PR review runs in this session for acme, reviewing web from ~/review/web, the clone the review clones setting names.')
  })

  // The routine names a repository by its last segment, as `antler status` rows give it.
  test('on takes a repository named by its path as its last segment', async () => {
    forgetBinary()
    const disk: Disk = {}
    const a = session(disk, clockOf(), 'sess-a', { repo: 'group/sub/web' })
    await a.start()
    expect(await a.cmd('on')).toContain('reviewing web from /work/web')
    expect(marker(disk)).toMatchObject({ repo: 'web', clone: '/work/web' })
  })

  test('on captures no clone for another organisation, outside a known repository, where git cannot say, or in a submodule checkout', async () => {
    forgetBinary()
    const cases = [
      { org: 'globex', repo: 'web', args: 'on acme', why: "this directory is globex's, not acme's" },
      { repo: '', args: 'on', why: 'no clone of a repository acme is configured with' },
      { repo: 'web', top: null, args: 'on', why: 'git could not say where this clone starts' },
      // A submodule checkout: every round in it would be refused.
      { repo: 'web', workTree: '/work/web', args: 'on', why: 'core.worktree' },
    ]
    for (const o of cases) {
      const disk: Disk = {}
      const a = session(disk, clockOf(), 'sess-a', o)
      await a.start()
      const said = await a.cmd(o.args)
      expect(marker(disk)?.repo).toBeUndefined()
      expect(marker(disk)?.clone).toBeUndefined()
      expect(said).toContain('the review clones setting')
      expect(said).toContain(o.why)
    }
  })

  test('on in a second session asks before taking over; Cancel changes nothing', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Cancel'] })
    await a.start()
    await b.start()
    await a.cmd('on acme')
    await clock.advance(HEARTBEAT_MS)
    const before = disk[MARKER]
    const said = await b.cmd('on acme')
    expect(b.asks).toEqual(['PR review runs in web (sess-a). Take over?'])
    expect(said).toContain('Not changed')
    expect(disk[MARKER]).toBe(before)
    expect(b.atom('orchestrating')).not.toBe(true)
    expect(b.timers()).toBe(0)
    await clock.advance(EVERY)
    // `on`'s own pass, then a tick.
    expect(a.runs()).toEqual(['run', 'run'])
    expect(b.runs()).toEqual([])
  })

  // The marker is the role's lock (`writeMarkerIf`): a write lands only at the
  // version it was read at, so writes that cross cannot both land.
  test('a heartbeat that crosses a take-over does not write over it: the old holder stops', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.start()
    await a.cmd('on acme')
    const mine = marker(disk)!
    // Between `a`'s read of the marker and its heartbeat's write, `sess-b` takes the role.
    betweenOf.set(disk, (who, p) => {
      if (who !== 'sess-a' || p !== MARKER) return
      betweenOf.delete(disk)
      elsewhere(disk, MARKER, `${JSON.stringify({ ...mine, session: 'sess-b', name: 'web (sess-b)', heartbeatAt: clock.now() })}\n`)
    })
    await clock.advance(HEARTBEAT_MS)
    expect(marker(disk)?.session).toBe('sess-b')
    expect(a.atom('orchestrating')).not.toBe(true)
    expect(a.timers()).toBe(0)
    expect(a.stops()).toBe(1)
  })

  test('a take-over the person agreed to is made though the holder’s heartbeat moved the marker meanwhile', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    // While `b` asked the person, `a`'s heartbeat landed.
    betweenOf.set(disk, (who, p) => {
      if (who !== 'sess-b' || p !== MARKER) return
      betweenOf.delete(disk)
      elsewhere(disk, MARKER, `${JSON.stringify({ ...marker(disk)!, heartbeatAt: clock.now() + 1 })}\n`)
    })
    expect(await b.cmd('on acme')).toContain('PR review is on in this session for acme')
    expect(marker(disk)?.session).toBe('sess-b')
    expect(b.atom('orchestrating')).toBe(true)
    await clock.advance(HEARTBEAT_MS)
    expect(a.atom('orchestrating')).not.toBe(true)
    await b.cmd('off')
  })

  test('two take-overs at once: one session holds the role, and the other says which', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    const c = session(disk, clock, 'sess-c', { ask: ['Take over'] })
    await a.cmd('on acme')
    // `c` read the marker as `a`'s too, and is about to write: `b`'s take-over lands first.
    betweenOf.set(disk, (who, p) => {
      if (who !== 'sess-c' || p !== MARKER) return
      betweenOf.delete(disk)
      elsewhere(disk, MARKER, `${JSON.stringify({ ...marker(disk)!, session: 'sess-b', name: 'web (sess-b)', heartbeatAt: clock.now() })}\n`)
    })
    const said = await c.cmd('on acme')
    expect(said).toBe('Not changed: PR review now runs in web (sess-b), which took it meanwhile. /antler-orchestrator on again asks to take it over.')
    expect(marker(disk)?.session).toBe('sess-b')
    expect(c.atom('orchestrating')).not.toBe(true)
    expect(c.timers()).toBe(0)
    expect(b.timers()).toBe(0)
  })

  test('an off that crosses a heartbeat still takes the marker away', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b')
    await a.cmd('on acme')
    betweenOf.set(disk, (who, p) => {
      if (who !== 'sess-b' || p !== MARKER) return
      betweenOf.delete(disk)
      elsewhere(disk, MARKER, `${JSON.stringify({ ...marker(disk)!, heartbeatAt: clock.now() + 1 })}\n`)
    })
    expect(await b.cmd('off')).toContain('stops at its next heartbeat')
    expect(marker(disk)).toBe(null)
    await clock.advance(HEARTBEAT_MS)
    expect(a.atom('orchestrating')).not.toBe(true)
  })

  test('a session that ends after another took the role leaves that session’s marker alone', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.cmd('on acme')
    betweenOf.set(disk, (who, p) => {
      if (who !== 'sess-a' || p !== MARKER) return
      betweenOf.delete(disk)
      elsewhere(disk, MARKER, `${JSON.stringify({ ...marker(disk)!, session: 'sess-b', name: 'web (sess-b)' })}\n`)
    })
    await a.end()
    expect(marker(disk)?.session).toBe('sess-b')
    expect(marker(disk)?.endedAt).toBeUndefined()
  })

  test('a dismissed take-over dialog changes nothing either', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b')
    await a.cmd('on acme')
    const before = disk[MARKER]
    expect(await b.cmd('on acme')).toContain('Not changed')
    expect(disk[MARKER]).toBe(before)
    expect(b.timers()).toBe(0)
  })

  test('a marker whose session closed, or whose heartbeat is stale, is taken over without asking', async () => {
    forgetBinary()
    for (const left of [
      { session: 'sess-a', name: 'web (sess-a)', org: 'acme', startedAt: 1, heartbeatAt: 1_000_000, endedAt: 1_000_000 },
      { session: 'sess-a', name: 'web (sess-a)', org: 'acme', startedAt: 1, heartbeatAt: 1_000_000 - STALE_MS - 1 },
    ]) {
      const disk: Disk = { [MARKER]: JSON.stringify(left) }
      const b = session(disk, clockOf(), 'sess-b', { ask: ['Cancel'] })
      await b.cmd('on acme')
      expect(b.asks).toEqual([])
      expect(marker(disk)?.session).toBe('sess-b')
    }
  })

  test('a session that lost the marker stops and withdraws at its next heartbeat', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    await clock.advance(1_000)
    await b.cmd('on acme')
    expect(marker(disk)?.session).toBe('sess-b')
    expect(a.stops()).toBe(0)
    await clock.advance(HEARTBEAT_MS)
    expect(a.stops()).toBe(1)
    expect(a.atom('orchestrating')).toBe(false)
    expect(a.timers()).toBe(0)
    // The marker is the other session's: the one that lost it leaves it alone.
    expect(marker(disk)?.session).toBe('sess-b')
    await clock.advance(EVERY)
    // Each ran the pass its own `on` started; only the holder ticks on.
    expect(a.runs()).toEqual(['run'])
    expect(b.runs()).toEqual(['run', 'run'])
  })

  test('a tick that finds the marker gone runs nothing and stops', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a', { settings: { ...readSettings({}), everyMs: 30_000 } })
    await a.cmd('on acme')
    disk[MARKER] = 'null\n'
    await clock.advance(30_000)
    // Only the pass `on` started.
    expect(a.runs()).toEqual(['run'])
    expect(a.stops()).toBe(1)
    expect(a.timers()).toBe(0)
  })

  test('off stops, withdraws and deletes the marker', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.cmd('on acme')
    const said = await a.cmd('off')
    expect(said).toContain('off')
    expect(a.stops()).toBe(1)
    expect(marker(disk)).toBe(null)
    expect(a.atom('orchestrating')).toBe(false)
    expect(a.timers()).toBe(0)
    await clock.advance(EVERY)
    // Only the pass `on` started.
    expect(a.runs()).toEqual(['run'])
  })

  test('off in another session clears a closed orchestrator\'s marker', async () => {
    forgetBinary()
    const disk: Disk = {
      [MARKER]: JSON.stringify({ session: 'sess-a', name: 'web (sess-a)', org: 'acme', startedAt: 1, heartbeatAt: 1_000_000, endedAt: 1_000_000 }),
    }
    const b = session(disk, clockOf(), 'sess-b')
    // The stopped line its watch drew: gone with the marker, not a minute later.
    await b.$.state.set({ plugin: 'antler', key: 'reviewLine' }, { orchestrating: false, waiting: 0, failed: [], offline: false, stopped: 'closed' })
    await b.cmd('off')
    expect(marker(disk)).toBe(null)
    expect(b.stops()).toBe(0)
    expect(b.atom('reviewLine')).toBe(null)
  })

  test('session end writes endedAt', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.cmd('on acme')
    await clock.advance(5_000)
    await a.end()
    expect(marker(disk)).toMatchObject({ session: 'sess-a', heartbeatAt: 1_000_000, endedAt: 1_005_000 })
    expect(a.timers()).toBe(0)
  })

  test('session end stops the routines, as off does, so what the person took is marked theirs', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.cmd('on acme')
    expect(a.stops()).toBe(0)
    await a.end()
    expect(a.stops()).toBe(1)
    // A session that was not the orchestrator has nothing to stop.
    const b = session(disk, clock, 'sess-b')
    await b.end()
    expect(b.stops()).toBe(0)
  })

  test('session end leaves a marker that is another session\'s', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    await b.cmd('on acme')
    const before = disk[MARKER]
    await a.end()
    expect(disk[MARKER]).toBe(before)
  })

  test('a tick due while the routine is busy is skipped', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    a.hold()
    await a.cmd('on acme')
    // `on`'s own pass, held.
    expect(a.runs()).toEqual(['run'])
    expect(a.atom('reviewBusy')).toBe(true)
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run'])
    a.free()
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run'])
    expect(a.atom('reviewBusy')).toBe(false)
  })

  test('review <repo> <id> runs the routine with the request at once', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    expect(await a.cmd('review r 7')).toContain('/antler-orchestrator on')
    expect(a.runs()).toEqual([])
    await a.cmd('on acme')
    await flush()
    a.hold()
    expect(await a.cmd('review r 7')).toContain('r #7')
    await flush()
    expect(a.runs()).toEqual(['run', 'run r#7'])
    // One review at a time: a second request while it runs is refused.
    expect(await a.cmd('review r 8')).toContain('running')
    a.free()
    await flush()
    expect(a.runs()).toEqual(['run', 'run r#7'])
    expect(await a.cmd('review')).toContain('Usage')
  })

  test('review in a session that lost the marker since its heartbeat runs nothing and stops', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    await b.cmd('on acme')
    expect(await a.cmd('review r 7')).toContain('PR review now runs in web (sess-b)')
    await flush()
    // Only the pass its own `on` started.
    expect(a.runs()).toEqual(['run'])
    expect(a.stops()).toBe(1)
    expect(a.timers()).toBe(0)
    expect(marker(disk)?.session).toBe('sess-b')
  })

  test('now runs a full pass at once, refused while one runs and outside the orchestrator', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    expect(await a.cmd('now')).toBe("PR review is not on in this session. Run /antler-orchestrator on first, so the reviews wait in this session's queue.")
    expect(a.runs()).toEqual([])
    a.hold()
    await a.cmd('on acme')
    expect(a.runs()).toEqual(['run'])
    expect(await a.cmd('now')).toBe('A review is running now; ask again once it has finished.')
    a.free()
    await flush()
    expect(await a.cmd('now')).toBe('Reviewing every pull request waiting on you now; each review is said here as it starts and ends. If none is due, nothing is said: /antler-orchestrator status says why.')
    // A whole pass, as a tick runs: no one pull request asked for.
    expect(a.runs()).toEqual(['run', 'run'])
    await flush()
    expect(a.atom('reviewBusy')).toBe(false)
    expect(await a.cmd('now 7')).toContain('Usage')
  })

  test('now in a session that lost the marker since its heartbeat runs nothing and stops', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    await b.cmd('on acme')
    expect(await a.cmd('now')).toBe('PR review now runs in web (sess-b), so it stopped in this session.')
    await flush()
    expect(a.runs()).toEqual(['run'])
    expect(a.stops()).toBe(1)
    expect(a.timers()).toBe(0)
  })

  test('a reload restarts the timers of an orchestrating session from the marker', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.start()
    await a.cmd('on acme')
    a.hold()
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run'])
    // The reload cut the run off (it never finishes, so never lets the flag
    // go); the busy flag it left must not hold off the next tick.
    await a.reload()
    expect(a.timers()).toBe(2)
    // It resumes the timers only: no pass at once, as `on` starts one.
    await flush()
    expect(a.runs()).toEqual(['run', 'run'])
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run', 'run'])
    a.free()
  })

  test('a session.start in the same copy leaves its timers and a run under way alone', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.start()
    await a.cmd('on acme')
    a.hold()
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run'])
    // Not a reload: this copy's timers and its run are still there, so the
    // busy flag is the run's, and the tick due meanwhile is skipped.
    await a.start()
    expect(a.atom('reviewBusy')).toBe(true)
    expect(a.timers()).toBe(2)
    await clock.advance(EVERY)
    expect(a.runs()).toEqual(['run', 'run'])
    a.free()
  })

  test('on and a reload make each routine ready in the session', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.start()
    expect(a.starts()).toBe(0)
    await a.cmd('on acme')
    expect(a.starts()).toBe(1)
    await a.reload()
    expect(a.starts()).toBe(2)
  })

  test('a reload in a session that lost the marker meanwhile stops and withdraws', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    await a.cmd('on acme')
    disk[MARKER] = JSON.stringify({ session: 'sess-b', name: 'web (sess-b)', org: 'acme', startedAt: 1, heartbeatAt: clock.now() })
    await a.reload()
    expect(a.timers()).toBe(0)
    expect(a.stops()).toBe(1)
    expect(a.atom('orchestrating')).toBe(false)
  })

  test('status gives the routines\' status and who holds the role', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b')
    expect(await b.cmd('status')).toContain('off')
    await a.cmd('on acme')
    const said = await b.cmd('status')
    expect(said).toContain('web (sess-a)')
    expect(said).toContain('would review r#7')
  })

  test('a malformed marker is named in the answer and left as it is', async () => {
    forgetBinary()
    const disk: Disk = { [MARKER]: '{not json' }
    const a = session(disk, clockOf(), 'sess-a')
    for (const args of ['on acme', 'off', 'status', 'approve']) {
      expect(await a.cmd(args)).toContain(MARKER)
      expect(disk[MARKER]).toBe('{not json')
    }
    expect(a.timers()).toBe(0)
  })

  test('on draws the routine\'s line and the next tick at once, the heartbeat refreshes the line, a tick moves the next tick on, and off clears both', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    let waiting = 0
    const a = session(disk, clock, 'sess-a', { line: () => ({ orchestrating: true, waiting, failed: [], offline: false }) })
    await a.cmd('on acme')
    expect(a.atom('reviewLine')).toEqual({ orchestrating: true, waiting: 0, failed: [], offline: false })
    expect(a.atom('nextTick')).toBe(1_000_000 + EVERY)
    waiting = 2
    await clock.advance(HEARTBEAT_MS)
    expect(a.atom('reviewLine')).toMatchObject({ waiting: 2 })
    await clock.advance(EVERY - HEARTBEAT_MS)
    expect(a.runs()).toEqual(['run', 'run'])
    expect(a.atom('nextTick')).toBe(1_000_000 + 2 * EVERY)
    await a.cmd('off')
    expect(a.atom('reviewLine')).toBe(null)
    expect(a.atom('nextTick')).toBe(null)
  })

  test('a session that lost the role says once, on its timer, where it went, and clears its line', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a', { line: () => ({ orchestrating: true, waiting: 0, failed: [], offline: false }) })
    const b = session(disk, clock, 'sess-b', { ask: ['Take over'] })
    await a.cmd('on acme')
    await clock.advance(1_000)
    await b.cmd('on acme')
    await clock.advance(3 * HEARTBEAT_MS)
    expect(a.logs).toEqual(['antler orchestrator: PR review now runs in web (sess-b), so it stopped in this session.'])
    expect(a.atom('reviewLine')).toBe(null)
    expect(a.atom('nextTick')).toBe(null)
  })

  test('a malformed marker met on the timers is logged once, and the role kept until it can be read', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a', { settings: { ...readSettings({}), everyMs: 2 * HEARTBEAT_MS } })
    await a.cmd('on acme')
    const good = disk[MARKER]
    disk[MARKER] = '{not json'
    await clock.advance(5 * HEARTBEAT_MS)
    expect(a.logs.length).toBe(1)
    expect(a.logs[0]).toContain(`antler orchestrator: ${MARKER} is not valid JSON`)
    // Only the pass `on` started, while the marker could still be read.
    expect(a.runs()).toEqual(['run'])
    expect(a.timers()).toBe(2)
    // Readable again: the next heartbeat goes through, and a problem met after it is said again.
    disk[MARKER] = good!
    await clock.advance(2 * HEARTBEAT_MS)
    expect(a.runs()).toEqual(['run', 'run'])
    disk[MARKER] = '{not json'
    await clock.advance(HEARTBEAT_MS)
    expect(a.logs.length).toBe(2)
  })

  test('a reload whose resume fails says so on the line, with no next tick, as no timer runs', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a', { line: () => ({ orchestrating: true, waiting: 0, failed: [], offline: false }) })
    await a.start()
    await a.cmd('on acme')
    expect(a.atom('nextTick')).toBe(1_000_000 + EVERY)
    ;(a.$ as unknown as { env: { get: () => Promise<undefined> } }).env.get = async () => undefined
    await a.reload()
    expect(a.timers()).toBe(0)
    expect(a.atom('nextTick')).toBe(null)
    const v = a.atom('reviewLine') as LineView
    expect(lineWarns(v)).toBe(true)
    expect(reviewLineText(v, 300)).toBe('PR review · stopped: it did not start again after a reload: HOME is not set, so the review state directory cannot be found. /antler-orchestrator on starts it')
  })

  test('a reload mid-review leaves no PR under review on the line', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    // The routine's line from its last tick, as the real one reads it.
    const a = session(disk, clock, 'sess-a', {
      line: () => {
        const t = a.atom('reviewTick') as ReviewTick | undefined
        return { orchestrating: true, waiting: 0, failed: [], offline: false, ...(t?.current !== undefined ? { current: { id: t.current.id, mode: t.current.mode } } : {}) }
      },
    })
    await a.start()
    await a.cmd('on acme')
    a.hold()
    await clock.advance(EVERY)
    // The round under way, as the tick notes it.
    await a.$.state.set({ plugin: 'antler', key: 'reviewTick' }, { at: clock.now(), offline: false, current: { repo: 'web', id: '7', mode: 'delta' } })
    await clock.advance(HEARTBEAT_MS)
    expect(reviewLineText(a.atom('reviewLine') as LineView, 300)).toContain('#7 reviewing (delta)')
    // The reload cuts the round off before its finally could clear it.
    await a.reload()
    expect((a.atom('reviewTick') as ReviewTick).current).toBeUndefined()
    expect(reviewLineText(a.atom('reviewLine') as LineView, 300)).not.toContain('reviewing')
    a.free()
  })

  test('a /clear ends the role, says so where the person is, and tells other sessions it was cleared', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a', { line: () => ({ orchestrating: true, waiting: 0, failed: [], offline: false }) })
    await a.cmd('on acme')
    await clock.advance(5_000)
    await a.clear()
    expect(marker(disk)).toEqual({ session: 'sess-a', name: 'web (sess-a)', org: 'acme', startedAt: 1_000_000, heartbeatAt: 1_000_000, endedAt: 1_005_000, cleared: true })
    expect(a.logs).toEqual(['PR review stopped: /clear ended the session it ran in. /antler-orchestrator on runs it again here.'])
    expect(a.stops()).toBe(1)
    expect(a.timers()).toBe(0)
    expect(a.atom('reviewLine')).toBe(null)
    const b = session(disk, clock, 'sess-b')
    expect(await b.cmd('status')).toContain('PR review stopped in web (sess-a): its session was cleared.')
    // Any other end says nothing in the session, and is no clear.
    await b.cmd('on acme')
    await b.end()
    expect(marker(disk)?.cleared).toBeUndefined()
    expect(b.logs).toEqual([])
  })

  // Review chains wait only in the orchestrator's own queue.
  test('approve says where the reviews wait outside the orchestrator, and when none waits in it', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    const b = session(disk, clock, 'sess-b')
    expect(await b.cmd('approve')).toBe('PR review is not on, so no review waits. /antler-orchestrator on runs it in this session.')
    await a.cmd('on acme')
    expect(await b.cmd('approve')).toBe("PR review runs in web (sess-a): its reviews wait in that session's queue, so run /antler-orchestrator approve there.")
    expect(await a.cmd('approve')).toBe('No review is waiting in this session.')
    expect(await a.cmd('approve 7')).toContain('Usage')
    // Its session closed: the queue it held went with it.
    await a.end()
    expect(await b.cmd('approve')).toBe('PR review is not on, so no review waits. /antler-orchestrator on runs it in this session.')
  })

  // The model can schedule a prompt (CronCreate, /loop), and another session's
  // model can send one: neither is the person, and the command is theirs.
  test('a command the person did not type changes nothing; status answers anyone', async () => {
    forgetBinary()
    const disk: Disk = {}
    const clock = clockOf()
    const a = session(disk, clock, 'sess-a')
    for (const origin of [{ kind: 'scheduled-trigger' }, { kind: 'peer-send-message' }, { kind: 'plugin', name: 'other', asUser: true }, undefined]) {
      for (const args of ['on acme', 'now', 'review web 7', 'approve']) {
        expect(await a.cmdFrom(args, origin)).toContain('Not run: /antler-orchestrator')
      }
    }
    expect(marker(disk)).toBe(null)
    expect(a.runs()).toEqual([])
    expect(a.timers()).toBe(0)
    await a.cmd('on acme')
    expect(await a.cmdFrom('off', { kind: 'scheduled-trigger' })).toContain('Not run: /antler-orchestrator starts, stops and runs PR review')
    expect(marker(disk)?.session).toBe('sess-a')
    expect(await a.cmdFrom('approve', { kind: 'scheduled-trigger' })).toContain('Not run: /antler-orchestrator decides antler writes')
    expect(await a.cmdFrom('status', { kind: 'scheduled-trigger' })).toContain('PR review runs in this session for acme')
    await a.cmd('off')
  })

  test('the name in the take-over question is one clean line', async () => {
    forgetBinary()
    const disk: Disk = {
      [MARKER]: JSON.stringify({ session: 'sess-a', name: 'web\u001b[2J\r\n(x)', org: 'acme', startedAt: 1, heartbeatAt: 1_000_000 }),
    }
    const b = session(disk, clockOf(), 'sess-b', { ask: ['Cancel'] })
    await b.cmd('on acme')
    expect(b.asks).toEqual(['PR review runs in web[2J (x). Take over?'])
  })
})

describe('readSettings', () => {
  // The defaults spend what the session already spends: its own model, at
  // the effort Claude Code gives an agent that names none (R-5.6). An opus
  // reviewer at xhigh and an opus verifier on every pull request, every
  // fifteen minutes, was the default before.
  test('readSettings parses clones and fills defaults', () => {
    expect(readSettings({})).toEqual({
      everyMs: 15 * 60_000,
      quietMs: 15 * 60_000,
      reviewer: { model: 'inherit' },
      verifier: { model: 'inherit' },
      clones: {},
      skills: ['antler:reviewing-a-pull-request'],
    })
    // `default` is the menu's word for naming no effort.
    expect(readSettings({ reviewerEffort: 'default', verifierEffort: 'default' }).reviewer).toEqual({ model: 'inherit' })
    expect(
      readSettings({
        reviewEveryMinutes: 5,
        reviewQuietMinutes: 0,
        reviewerModel: 'sonnet',
        reviewerEffort: 'max',
        verifierModel: 'haiku',
        verifierEffort: 'low',
        reviewClones: ' web = ~/src/web ,api=/srv/api,broken, =/x,y=, ',
        reviewSkills: 'antler:reviewing-a-pull-request, org-x:conventions ,',
      }),
    ).toEqual({
      everyMs: 5 * 60_000,
      quietMs: 0,
      reviewer: { model: 'sonnet', effort: 'max' },
      verifier: { model: 'haiku', effort: 'low' },
      clones: { web: '~/src/web', api: '/srv/api' },
      skills: ['antler:reviewing-a-pull-request', 'org-x:conventions'],
    })
  })

  test('a value it cannot use falls back to the default', () => {
    const s = readSettings({ reviewEveryMinutes: 0, reviewQuietMinutes: -1, reviewerEffort: 'extreme', reviewerModel: ' ', reviewSkills: '' })
    expect(s.everyMs).toBe(15 * 60_000)
    expect(s.quietMs).toBe(15 * 60_000)
    expect(s.reviewer).toEqual({ model: 'inherit' })
    // An empty list is the person's choice: no skills.
    expect(s.skills).toEqual([])
  })

  test('a repository named like an object property is an ordinary key', () => {
    const s = readSettings({ reviewClones: '__proto__=/a,constructor=/b' })
    expect(Object.keys(s.clones).sort()).toEqual(['__proto__', 'constructor'])
    expect(s.clones['__proto__']).toBe('/a')
    expect(readSettings({}).clones['constructor']).toBe(undefined)
  })

  // The marker any process can write: only two strings add a clone, and only
  // for a repository the setting names none for; the settings are left as they were.
  test('withClone adds the marker\'s clone where the setting names none, and only from two strings', () => {
    const s = readSettings({ reviewClones: 'web=/elsewhere,api=/work/api' })
    expect({ ...withClone(s, { repo: 'docs', clone: '/work/docs' }).clones }).toEqual({ web: '/elsewhere', api: '/work/api', docs: '/work/docs' })
    expect(withClone(s, { repo: 'web', clone: '/work/web' }).clones['web']).toBe('/elsewhere')
    expect(s.clones['docs']).toBe(undefined)
    for (const m of [{}, { repo: 'docs' }, { repo: 'docs', clone: 7 }, { repo: '', clone: '/work/docs' }, { repo: ['docs'], clone: '/work/docs' }]) expect(withClone(s, m)).toBe(s)
    const odd = withClone(s, { repo: '__proto__', clone: '/work/p' }).clones
    expect(Object.getPrototypeOf(odd)).toBeNull()
    expect(odd['__proto__']).toBe('/work/p')
    expect(odd['constructor']).toBe(undefined)
  })
})

// The real plugin under the kit, over the queue tests' world: its copy runs
// the registry's routines (none yet), so this shows the wiring only: the
// command where antler is placed, none where it is not (C4), the settings from
// `options`, and the marker through the engine's own `$.fs`, `$.env`, `$.session`.
describe('the plugin', () => {
  const kit = (on: On, placed: boolean, queue?: Item[]) => {
    // The world says every path exists and reads them from `files`, so the
    // marker starts as the tombstone, and a write lands where a read finds it.
    const files: Record<string, string> = { [MARKER]: 'null\n' }
    const w = world(on, { placed, files, queue })
    on('fs.write', async (_$, e) => {
      files[e.path] = e.text
      return { value: undefined } as never
    })
    on('env.get', async (_$, e) => ({ value: e.name === 'HOME' ? HOME : undefined }) as never)
    return { w, files }
  }
  const run = async ($: unknown, args: string) =>
    (await ($ as { command: { run: (x: unknown) => Promise<{ text?: string }> } }).command.run({ command: 'antler-orchestrator', args, origin: { kind: 'composer' } })).text

  test('registers /antler-orchestrator where antler is placed, and reads its settings', { options: { reviewEveryMinutes: 5 } }, async ($, on) => {
    forgetBinary()
    const { w, files } = kit(on, true)
    await start($)
    await w.clock.settle()
    expect(w.commandSpecs.filter((s) => s.name === 'antler-orchestrator')).toEqual([
      expect.objectContaining({ argumentHint: 'on [org] | off | status | now | review <repo> <id> | approve', immediate: true }),
    ])
    expect(await run($, 'on acme')).toContain('every 5 minutes')
    expect(JSON.parse(files[MARKER]!)).toEqual({ session: 'sess', name: 'web (sess)', org: 'acme', startedAt: 1_000_000, heartbeatAt: 1_000_000 })
    expect(await run($, 'off')).toContain('off')
    expect(JSON.parse(files[MARKER]!)).toBe(null)
  })

  // Through the plugin's own queue: the claim, the runner and the send a press in /antler-queue makes.
  test('approve approves every review waiting in the orchestrator, and nothing an agent queued', async ($, on) => {
    forgetBinary()
    const origin = { routine: 'pr-review', key: 'acme/web#7@1', label: 'review #7 · 1' }
    const { w } = kit(on, true, [one(1), one(2, { origin }), one(3, { origin: { ...origin, key: 'acme/web#8@1' } })])
    await start($)
    await w.clock.settle()
    await run($, 'on acme')
    expect(await run($, 'approve')).toBe('#2 approved\n#3 approved')
    await w.clock.settle()
    expect(w.real.map((x) => x.argv[3])).toEqual(['2', '3'])
    expect(w.store().find((i) => i.id === 1)?.status).toBe('waiting')
    await run($, 'off')
  })

  // The manifest's defaults, as the engine hands them to `register`: what a
  // tick costs is said in `status`, on the session's own model.
  test('status says what a tick costs, on the manifest\'s defaults', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, true)
    on('session.model', async () => ({ value: 'claude-sonnet-x' }) as never)
    await start($)
    await w.clock.settle()
    await run($, 'on acme')
    const said = (await run($, 'status')) ?? ''
    expect(said).toContain("Cost of a tick: 2 agents for each pull request it reviews, one after the other: the reviewer on the session's model (claude-sonnet-x now) at its default effort, then the verifier on the session's model (claude-sonnet-x now) at its default effort.")
    await run($, 'off')
  })

  test('shows no /antler-orchestrator where antler is not placed', async ($, on) => {
    forgetBinary()
    const { w } = kit(on, false)
    await start($)
    await w.clock.settle()
    expect(w.commands).not.toContain('antler-orchestrator')
  })
})
