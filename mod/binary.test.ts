import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface, On } from 'claude-code'

import { BINARY_NOTICED, registerBinaryCheck } from './queue/binary'

// The plugin's check, at session start, that an antler resolves and is the
// plugin's version (I1). A plugin installed from a git URL brings no binary,
// and one whose binary is older or newer than its mod and skills misreads what
// they ask of it: either is said to the person, once per plugin version, with
// what was found and how to install the matching one. Driven on an engine faked
// here: two sessions on one machine are two `session.start`s over one store.

const ROOT = '/plugins/antler'
const MANIFEST = `${ROOT}/.claude-plugin/plugin.json`

type Answer = { exitCode?: number; stdout?: string } | Error
type Hook = ($: EngineInterface, e: unknown, next: (e: unknown) => Promise<unknown>) => Promise<unknown>

function machine(o: { version?: string; bins?: Record<string, Answer>; env?: string; noManifest?: true; storeFails?: true } = {}) {
  const store = new Map<string, unknown>()
  const runs: (readonly string[])[] = []
  const said: string[] = []
  const reads: string[] = []
  let version = o.version ?? '2.35.0'
  const $ = {
    plugin: { name: 'antler', root: ROOT },
    env: { get: async (k: string) => (k === 'ANTLER_WRITE_GUARD_BIN' ? o.env : undefined) },
    fs: {
      read: async (p: string) => {
        reads.push(p)
        if (o.noManifest || p !== MANIFEST) throw new Error('ENOENT')
        return JSON.stringify({ name: 'antler', version })
      },
    },
    process: {
      run: async (argv: readonly string[]) => {
        runs.push(argv)
        const a = (o.bins ?? {})[argv[0] ?? '']
        // The engine rejects a command that cannot start.
        if (a === undefined) throw new Error(`ENOENT: uv_spawn '${argv[0]}'`)
        if (a instanceof Error) throw a
        return { exitCode: 0, stdout: '', stderr: '', ...a }
      },
    },
    store: {
      get: async (k: string) => {
        if (o.storeFails) throw new Error('ELOCKED')
        return store.get(k)
      },
      set: async (k: string, v: unknown) => {
        if (o.storeFails) throw new Error('ELOCKED')
        store.set(k, v)
      },
    },
    ui: { log: (text: string) => said.push(text) },
  } as unknown as EngineInterface

  const hooks: { event: string; hook: Hook }[] = []
  const on = ((event: string, a: unknown, b?: unknown) => {
    hooks.push({ event, hook: (typeof a === 'function' ? a : b) as Hook })
    return { catch: () => undefined }
  }) as unknown as On
  registerBinaryCheck(on)
  const flush = async () => {
    for (let k = 0; k < 200; k++) await Promise.resolve()
  }
  // A session starting: every session.start hook, as the engine runs them.
  const start = async (isInteractive = true) => {
    const e = { cwd: '/work', surface: isInteractive ? 'terminal' : null, isInteractive }
    for (const h of hooks.filter((x) => x.event === 'session.start')) {
      expect(await h.hook($, e, async (x) => x)).toEqual(e)
    }
    await flush()
  }
  const update = (v: string) => {
    version = v
  }
  return { start, said, runs, reads, store, update }
}

const says = (v: string) => ({ stdout: `antler ${v} (abc1234, 2026-12-03)\n` })

describe('the plugin says once when its antler is missing or another version', () => {
  test('none found: what is missing, and every route to install the matching one', async () => {
    const m = machine()
    await m.start()
    expect(m.said.length).toBe(1)
    const s = m.said[0]!
    for (const want of [
      'no antler', `${ROOT}/bin/antler`, 'PATH', '2.35.0',
      'brew install bppdddqqqq/antler/antler', 'https://github.com/bppdddqqqq/antler/releases/tag/v2.35.0',
      './dev/build-go.sh', 'claude plugin update antler',
    ]) expect({ want, s }).toEqual({ want, s: expect.stringContaining(want) })
    // Each candidate was asked its version, in the guard's order, and nothing else was run.
    expect(m.runs).toEqual([['antler', '--version'], [`${ROOT}/bin/antler`, '--version']])
  })

  test('another version: which antler, which version, and the matching one to install', async () => {
    const m = machine({ bins: { antler: says('2.34.0') } })
    await m.start()
    expect(m.said.length).toBe(1)
    expect(m.said[0]).toContain('2.34.0')
    expect(m.said[0]).toContain('on PATH')
    expect(m.said[0]).toContain('releases/tag/v2.35.0')
    expect(m.said[0]).toContain('brew upgrade antler')
    // The first that runs is the one the plugin runs: the plugin's own copy is not asked.
    expect(m.runs).toEqual([['antler', '--version']])
  })

  test('a newer antler leads with the plugin update, not an install of the older one', async () => {
    // A stale marketplace copy of the plugin under a newer Homebrew antler:
    // `brew upgrade antler` changes nothing, and the archive for the plugin's
    // version is a downgrade. The plugin is the one behind.
    const m = machine({ bins: { antler: says('2.36.0') } })
    await m.start()
    expect(m.said.length).toBe(1)
    const s = m.said[0]!
    expect(s).toContain('antler 2.36.0, newer than the plugin')
    expect(s).toContain('claude plugin marketplace update antler && claude plugin update antler')
    expect(s).not.toContain('brew upgrade antler')
    expect(s.indexOf('claude plugin marketplace update')).toBeLessThan(s.indexOf('start a new session'))
  })

  test('a version with more digits in a part is compared by number, not text', async () => {
    const newer = machine({ version: '2.9.0', bins: { antler: says('2.10.0') } })
    await newer.start()
    expect(newer.said[0]).toContain('newer than the plugin')
    const older = machine({ version: '2.10.0', bins: { antler: says('2.9.0') } })
    await older.start()
    expect(older.said[0]).not.toContain('newer than the plugin')
    expect(older.said[0]).toContain('brew upgrade antler')
  })

  test('the matching version says nothing and marks nothing', async () => {
    const m = machine({ bins: { antler: says('2.35.0') } })
    await m.start()
    expect(m.said).toEqual([])
    expect(m.store.has(BINARY_NOTICED)).toBe(false)
  })

  test('once: a second session start is silent and asks no binary', async () => {
    const m = machine()
    await m.start()
    expect(m.said.length).toBe(1)
    const asked = m.runs.length
    await m.start()
    expect(m.said.length).toBe(1)
    expect(m.runs.length).toBe(asked)
  })

  test('once per plugin version: an updated plugin says it again', async () => {
    const m = machine({ bins: { antler: says('2.34.0') } })
    await m.start()
    m.update('2.36.0')
    await m.start()
    expect(m.said.length).toBe(2)
    expect(m.said[1]).toContain('2.36.0')
  })

  test('the override comes first, then PATH, then the plugin', async () => {
    const m = machine({ env: '/opt/mine', bins: { '/opt/mine': says('2.30.0'), antler: says('2.35.0') } })
    await m.start()
    expect(m.said.length).toBe(1)
    expect(m.said[0]).toContain('/opt/mine')
    expect(m.said[0]).toContain('ANTLER_WRITE_GUARD_BIN')
    const p = machine({ bins: { [`${ROOT}/bin/antler`]: says('2.35.0') } })
    await p.start()
    expect(p.said).toEqual([])
    expect(p.runs.map((r) => r[0])).toEqual(['antler', `${ROOT}/bin/antler`])
  })

  test('the plugin’s own copy at another version is told to update with its checkout', async () => {
    const m = machine({ bins: { [`${ROOT}/bin/antler`]: says('2.34.0') } })
    await m.start()
    expect(m.said[0]).toContain(`${ROOT}/bin/antler`)
    expect(m.said[0]).toContain('claude plugin update antler')
  })

  test('one that runs but does not say a version is not the plugin’s', async () => {
    const m = machine({ bins: { antler: { exitCode: 1, stdout: '' } } })
    await m.start()
    expect(m.said.length).toBe(1)
    expect(m.said[0]).toContain('did not say its version')
  })

  test('nobody at the prompt: nothing is said or marked, so the person still hears it', async () => {
    const m = machine()
    await m.start(false)
    expect(m.said).toEqual([])
    expect(m.runs).toEqual([])
    expect(m.store.has(BINARY_NOTICED)).toBe(false)
  })

  test('a plugin whose version cannot be read says nothing and runs nothing', async () => {
    const m = machine({ noManifest: true })
    await m.start()
    expect(m.said).toEqual([])
    expect(m.runs).toEqual([])
  })

  test('a store that cannot be read says it again rather than never', async () => {
    const m = machine({ storeFails: true })
    await m.start()
    await m.start()
    expect(m.said.length).toBe(2)
  })
})
