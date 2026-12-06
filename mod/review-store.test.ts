import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface } from 'claude-code'

import * as P from './review/paths'
import { addRework, appendHistory, clearFile, patchEntry, readHistory, readJson, readMarker, readMarkerAt, readRework, readState, writeJson, writeMarkerIf, writeState } from './review/store'
import type { HistoryRow, Marker, ReviewState } from './review/store'

// A map-backed `$.fs`, as the engine's: `write` (with `ifVersion`, a compare
// and set in one step), `rename` (replaces the target in one step), `remove`,
// `exists`, and `stat` with a version per name, which moves on every change.
// `ops` records each change; `hooks.before` runs before one lands, as another
// session's write would come in between; `hooks.read` may answer a read in
// place of the file (a write half done in another session).
type Hooks = { before?: (op: 'write' | 'rename', path: string) => Promise<void> | void; read?: (path: string) => string | undefined }
const rig = (files: Record<string, string> = {}, o: { unversioned?: true } = {}) => {
  const versions = new Map<string, number>()
  let next = 1
  const bump = (p: string) => versions.set(p, next++)
  for (const p of Object.keys(files)) bump(p)
  const ops: string[] = []
  const hooks: Hooks = {}
  const enoent = (p: string) => new Error(`ENOENT: no such file or directory, '${p}'`)
  const $ = {
    fs: {
      read: async (p: string) => {
        const torn = hooks.read?.(p)
        if (torn !== undefined) return torn
        if (!(p in files)) throw enoent(p)
        return files[p]
      },
      write: async (p: string, t: string, c?: { ifVersion: number }) => {
        await hooks.before?.('write', p)
        ops.push(`write ${p}`)
        if (c !== undefined) {
          const cur = p in files ? versions.get(p)! : 0
          if (c.ifVersion !== cur) return { isSet: false, version: cur }
        }
        files[p] = t
        bump(p)
        return c !== undefined ? { isSet: true, version: versions.get(p)! } : undefined
      },
      rename: async (a: string, b: string) => {
        await hooks.before?.('rename', b)
        if (!(a in files)) throw enoent(a)
        ops.push(`rename ${a} ${b}`)
        files[b] = files[a]!
        delete files[a]
        versions.delete(a)
        bump(b)
      },
      remove: async (p: string) => {
        if (!(p in files)) throw enoent(p)
        ops.push(`remove ${p}`)
        delete files[p]
        versions.delete(p)
      },
      exists: async (p: string) => p in files,
      stat: async (p: string) => {
        if (!(p in files)) throw enoent(p)
        return { kind: 'file', size: files[p]!.length, mtimeMs: 0, isLink: false, ...(o.unversioned ? {} : { version: versions.get(p) }) }
      },
    },
  } as unknown as EngineInterface
  // Another session's write of a file: whole, and its version moves.
  const elsewhere = (p: string, t: string) => {
    files[p] = t
    bump(p)
  }
  return { $, files, ops, hooks, elsewhere }
}

const root = P.reviewRoot('/home/u')

describe('review paths', () => {
  test('are built under the state directory', () => {
    expect(root).toBe('/home/u/.local/state/antler/review')
    expect(P.markerPath(root)).toBe(`${root}/orchestrator.json`)
    expect(P.orgDir(root, 'o')).toBe(`${root}/o`)
    expect(P.statePath(root, 'o')).toBe(`${root}/o/state.json`)
    expect(P.prDir(root, 'o', 'r', '7')).toBe(`${root}/o/prs/r-7`)
    expect(P.roundDir(root, 'o', 'r', '7', 2)).toBe(`${root}/o/prs/r-7/round-2`)
    expect(P.historyPath(root, 'o', 'r', '7')).toBe(`${root}/o/prs/r-7/history.jsonl`)
    expect(P.sharedDir(root, 'o')).toBe(`${root}/o/shared`)
    expect(P.notesPath(root, 'o', 'r', '7')).toBe(`${root}/o/shared/notes/r-7.md`)
    expect(P.overlapPath(root, 'o')).toBe(`${root}/o/shared/overlap.json`)
    expect(P.logPath(root, 'o')).toBe(`${root}/o/logs/review.log`)
  })
})

describe('review path safety', () => {
  test('a repo that climbs stays one segment under the prs directory', () => {
    const d = P.prDir(root, 'o', '../../x', '7')
    expect(d.startsWith(`${root}/o/prs/`)).toBe(true)
    const seg = d.slice(`${root}/o/prs/`.length)
    expect(seg.includes('/')).toBe(false)
    expect(seg).not.toBe('..')
    expect(P.historyPath(root, 'o', '../../x', '7').split('/')).not.toContain('..')
    expect(P.notesPath(root, 'o', '../../x', '7').split('/')).not.toContain('..')
  })
  test('a group/sub repo is one segment', () => {
    const seg = P.prDir(root, 'o', 'group/sub', '7').slice(`${root}/o/prs/`.length)
    expect(seg).toBe('group%2Fsub-7')
  })
  test('empty, dot and dot-dot segments throw', () => {
    expect(() => P.prDir(root, 'o', 'r', '..')).toThrow()
    expect(() => P.prDir(root, 'o', '.', '7')).toThrow()
    expect(() => P.orgDir(root, '')).toThrow()
    expect(() => P.statePath(root, '..')).toThrow()
    expect(() => P.overlapPath(root, '')).toThrow()
    expect(() => P.logPath(root, '')).toThrow()
  })
  test('a round must be a non-negative safe integer', () => {
    expect(() => P.roundDir(root, 'o', 'r', '7', -1)).toThrow()
    expect(() => P.roundDir(root, 'o', 'r', '7', 1.5)).toThrow()
    expect(() => P.roundDir(root, 'o', 'r', '7', NaN)).toThrow()
    expect(P.roundDir(root, 'o', 'r', '7', 0)).toBe(`${root}/o/prs/r-7/round-0`)
  })
})

describe('review store', () => {
  test('readState of a missing file is empty', async () => {
    expect(await readState(rig().$, root, 'o')).toEqual({ prs: {} })
  })

  test('state round-trips', async () => {
    const { $ } = rig()
    const s: ReviewState = { prs: { 'r#7': { repo: 'r', id: '7', round: 1, failures: 0, reworks: 0, retries: 0, mode: 'delta' } } }
    await writeState($, root, 'o', s)
    expect(await readState($, root, 'o')).toEqual(s)
  })

  test('a malformed state file throws instead of reading as empty', async () => {
    const { $ } = rig({ [P.statePath(root, 'o')]: '{not json' })
    await expect(readState($, root, 'o')).rejects.toThrow(/state\.json/)
  })

  test('a valid JSON state file of the wrong shape throws', async () => {
    for (const bad of ['[]', '"x"', '{}', '{"prs": 5}', '{"prs": []}', 'null']) {
      const { $ } = rig({ [P.statePath(root, 'o')]: bad })
      await expect(readState($, root, 'o')).rejects.toThrow(/state\.json/)
    }
  })

  test('a read error that is not a missing file propagates', async () => {
    const { $ } = rig({ x: '1' })
    ;($.fs as unknown as { read: unknown }).read = async () => {
      throw new Error('EACCES')
    }
    await expect(readJson($, 'x')).rejects.toThrow('EACCES')
  })

  test('readJson of a missing file is null; writeJson round-trips', async () => {
    const { $ } = rig()
    expect(await readJson($, '/a/b.json')).toBeNull()
    await writeJson($, '/a/b.json', { a: [1] })
    expect(await readJson($, '/a/b.json')).toEqual({ a: [1] })
  })

  test('marker round-trips, and null removes it', async () => {
    const { $ } = rig()
    const m: Marker = { session: 's', name: 'n', org: 'o', startedAt: 1, heartbeatAt: 2 }
    expect(await readMarker($, root)).toBeNull()
    expect(await writeMarkerIf($, root, m, (await readMarkerAt($, root)).version)).toBe(true)
    expect(await readMarker($, root)).toEqual(m)
    expect(await writeMarkerIf($, root, null, (await readMarkerAt($, root)).version)).toBe(true)
    expect(await readMarker($, root)).toBeNull()
  })

  test('history appends one JSON line per row', async () => {
    const { $, files } = rig()
    const a: HistoryRow = { at: 1, round: 1, head: 'h', finding: 1, tag: 'nit', outcome: 'sent' }
    const b: HistoryRow = { at: 2, round: 1, head: 'h', finding: 'summary', outcome: 'held', reason: 'x' }
    await appendHistory($, root, 'o', 'r', '7', [a])
    await appendHistory($, root, 'o', 'r', '7', [b])
    const text = files[P.historyPath(root, 'o', 'r', '7')]
    expect(text.endsWith('\n')).toBe(true)
    expect(text.trim().split('\n').map((l) => JSON.parse(l))).toEqual([a, b])
  })

  test('appending no rows writes nothing', async () => {
    const { $, files } = rig()
    await appendHistory($, root, 'o', 'r', '7', [])
    expect(Object.keys(files)).toEqual([])
  })
})

// The sink and a tick run in one process, each awaiting the disk between its
// read and its write: without one lock across both, the second write is made
// from a read taken before the first, and loses it (a "decided" lost so, a
// posted review is queued again).
describe('the store’s read-modify-writes', () => {
  const entry = (id: string) => ({ repo: 'web', id, round: 1, failures: 0, reworks: 0, retries: 0 })
  const row = (finding: number): HistoryRow => ({ at: 1, round: 1, head: 'aaaa1111', finding, outcome: 'sent' })

  test('two patches made at once both land', async () => {
    const { $ } = rig()
    await Promise.all([
      patchEntry($, root, 'o', 'web#1', () => entry('1')),
      patchEntry($, root, 'o', 'web#2', () => entry('2')),
      patchEntry($, root, 'o', 'web#1', (e) => (e === undefined ? e : { ...e, failures: e.failures + 1 })),
    ])
    const st = await readState($, root, 'o')
    expect(Object.keys(st.prs).sort()).toEqual(['web#1', 'web#2'])
    expect(st.prs['web#1']?.failures).toBe(1)
  })

  test('two appends to a history made at once keep every row', async () => {
    const { $ } = rig()
    await Promise.all([appendHistory($, root, 'o', 'web', '7', [row(0)]), appendHistory($, root, 'o', 'web', '7', [row(1)]), appendHistory($, root, 'o', 'web', '7', [row(2)])])
    expect((await readHistory($, root, 'o', 'web', '7')).map((r) => r.finding).sort()).toEqual([0, 1, 2])
  })

  test('rework added at once from two places keeps both items, and a patch beside them is kept too', async () => {
    const { $ } = rig()
    const path = P.reworkPath(root, 'o', 'web', '7', 1)
    await Promise.all([
      addRework($, path, 'aaaa1111', 1, [{ finding: 0, reason: 'refused', why: 'refused' }]),
      patchEntry($, root, 'o', 'web#7', () => entry('7')),
      addRework($, path, 'aaaa1111', 1, [{ finding: 'summary', reason: 'held', why: 'held' }]),
    ])
    expect((await readRework($, path))?.items.map((i) => i.finding)).toEqual([0, 'summary'])
    expect((await readState($, root, 'o')).prs['web#7']).toEqual(entry('7'))
    // A clear queued behind them runs after them.
    await Promise.all([addRework($, path, 'aaaa1111', 1, [{ finding: 1, reason: 'x', why: 'struck' }]), clearFile($, path)])
    expect(await readRework($, path)).toBe(null)
  })

  test('a failing change lets the next one run', async () => {
    const { $ } = rig()
    await expect(patchEntry($, root, 'o', 'web#1', () => { throw new Error('no') })).rejects.toThrow('no')
    await patchEntry($, root, 'o', 'web#1', () => entry('1'))
    expect((await readState($, root, 'o')).prs['web#1']).toEqual(entry('1'))
  })
})

// A write in place could be read half done, and one a crash cut short left
// half a file that the next read refused: the person's review state, gone.
// Every write goes to a file of its own beside the target and is renamed over
// it, which replaces the target in one step.
describe('the store’s writes land whole', () => {
  const tmp = /^write \/a\/b\.json\.[^/]+\.tmp$/

  test('a write is made beside the file, then renamed over it', async () => {
    const { $, files, ops } = rig({ '/a/b.json': '{"old":1}\n' })
    await writeJson($, '/a/b.json', { a: [1] })
    expect(ops.length).toBe(2)
    expect(ops[0]).toMatch(tmp)
    expect(ops[1]).toBe(`rename ${ops[0]!.slice('write '.length)} /a/b.json`)
    expect(Object.keys(files)).toEqual(['/a/b.json'])
    expect(await readJson($, '/a/b.json')).toEqual({ a: [1] })
  })

  test('a write that fails before its rename leaves the file as it was, and nothing beside it', async () => {
    const { $, files, hooks } = rig({ '/a/b.json': '{"old":1}\n' })
    hooks.before = (op) => {
      if (op === 'rename') throw new Error('EIO: i/o error')
    }
    await expect(writeJson($, '/a/b.json', { a: [1] })).rejects.toThrow('EIO')
    expect(files).toEqual({ '/a/b.json': '{"old":1}\n' })
  })

  test('a history append and the marker land whole too', async () => {
    const { $, ops } = rig()
    await appendHistory($, root, 'o', 'web', '7', [{ at: 1, round: 1, head: 'h', finding: 1, outcome: 'sent' }])
    expect(ops.map((x) => x.split(' ')[0])).toEqual(['write', 'rename'])
    expect(ops[1]!.endsWith(` ${P.historyPath(root, 'o', 'web', '7')}`)).toBe(true)
  })
})

// The review state is read, changed and written by more than one session: the
// orchestrator's ticks, and the sink of a session that took a chain before it
// lost the role. A write another session made between this one's read and its
// write is not overwritten: the change is made again on what that one wrote.
describe('a read-modify-write across sessions', () => {
  const entry = (id: string, failures = 0) => ({ repo: 'web', id, round: 1, failures, reworks: 0, retries: 0 })
  const state = (...ids: string[]) => `${JSON.stringify({ prs: Object.fromEntries(ids.map((id) => [`web#${id}`, entry(id)])) })}\n`
  const path = P.statePath(root, 'o')

  test('a patch whose file another session wrote meanwhile is made again on what that session wrote', async () => {
    const { $, hooks, elsewhere } = rig({ [path]: state('1') })
    let once = false
    hooks.before = (op, p) => {
      // As this session's new text is written, another session adds #9.
      if (op === 'write' && p.startsWith(`${path}.`) && !once) {
        once = true
        elsewhere(path, state('1', '9'))
      }
    }
    await patchEntry($, root, 'o', 'web#1', (e) => (e === undefined ? e : { ...e, failures: e.failures + 1 }))
    const st = await readState($, root, 'o')
    expect(Object.keys(st.prs).sort()).toEqual(['web#1', 'web#9'])
    expect(st.prs['web#1']?.failures).toBe(1)
  })

  test('a history append keeps the rows another session appended meanwhile', async () => {
    const hp = P.historyPath(root, 'o', 'web', '7')
    const row = (finding: number): HistoryRow => ({ at: 1, round: 1, head: 'h', finding, outcome: 'sent' })
    const { $, hooks, elsewhere } = rig({ [hp]: `${JSON.stringify(row(0))}\n` })
    let once = false
    hooks.before = (op, p) => {
      if (op === 'write' && p.startsWith(`${hp}.`) && !once) {
        once = true
        elsewhere(hp, `${JSON.stringify(row(0))}\n${JSON.stringify(row(1))}\n`)
      }
    }
    await appendHistory($, root, 'o', 'web', '7', [row(2)])
    expect((await readHistory($, root, 'o', 'web', '7')).map((r) => r.finding)).toEqual([0, 1, 2])
  })

  test('a patch that keeps losing gives up, says so, and leaves what the other session wrote', async () => {
    const { $, files, hooks, elsewhere } = rig({ [path]: state('1') })
    let n = 0
    hooks.before = (op, p) => {
      if (op === 'write' && p.startsWith(`${path}.`)) elsewhere(path, state('1', String(100 + ++n)))
    }
    await expect(patchEntry($, root, 'o', 'web#1', (e) => (e === undefined ? e : { ...e, failures: 1 }))).rejects.toThrow(/kept changing/)
    expect(JSON.parse(files[path]!).prs['web#1'].failures).toBe(0)
    expect(Object.keys(files)).toEqual([path])
  })

  test('where the engine gives no version, a patch is written as before, whole', async () => {
    const { $ } = rig({ [path]: state('1') }, { unversioned: true })
    await patchEntry($, root, 'o', 'web#2', () => entry('2'))
    expect(Object.keys((await readState($, root, 'o')).prs).sort()).toEqual(['web#1', 'web#2'])
  })
})

// The marker is the role's lock: whoever's session it names runs the reviews.
// It is written only at the version it was read at (`$.fs.write`'s
// `ifVersion`, which every session's writes of it take turns at), so a take-over
// and a heartbeat that cross cannot both land.
describe('the marker is written only at the version it was read at', () => {
  const m = (session: string, heartbeatAt = 1): Marker => ({ session, name: session, org: 'o', startedAt: 1, heartbeatAt })

  test('a write at the version read lands; one at a version since moved on does not, and changes nothing', async () => {
    const { $, files } = rig()
    const none = await readMarkerAt($, root)
    expect(none).toEqual({ marker: null, version: 0 })
    expect(await writeMarkerIf($, root, m('a'), none.version)).toBe(true)
    const read = await readMarkerAt($, root)
    expect(read.marker).toEqual(m('a'))
    expect(await writeMarkerIf($, root, m('a', 2), read.version)).toBe(true)
    // `b` read before `a`'s heartbeat: its take-over is made on a marker gone by.
    expect(await writeMarkerIf($, root, m('b'), read.version)).toBe(false)
    expect(JSON.parse(files[P.markerPath(root)]!)).toEqual(m('a', 2))
    // Two sessions that both found no marker: one takes it.
    const { $: $2 } = rig()
    expect(await writeMarkerIf($2, root, m('a'), 0)).toBe(true)
    expect(await writeMarkerIf($2, root, m('b'), 0)).toBe(false)
    expect((await readMarker($2, root))?.session).toBe('a')
  })

  test('the tombstone is a write at the version read, like any other', async () => {
    const { $ } = rig()
    await writeMarkerIf($, root, m('a'), 0)
    const read = await readMarkerAt($, root)
    expect(await writeMarkerIf($, root, null, read.version)).toBe(true)
    expect(await readMarker($, root)).toBe(null)
  })

  test('a marker read while another session writes it is read again, not taken for no marker', async () => {
    const { $, hooks } = rig()
    await writeMarkerIf($, root, m('a'), 0)
    for (const torn of ['', '{"session": "a", "na']) {
      let left = 1
      hooks.read = () => (left-- > 0 ? torn : undefined)
      expect((await readMarker($, root))?.session).toBe('a')
      left = 1
      expect((await readMarkerAt($, root)).marker?.session).toBe('a')
    }
  })
})
