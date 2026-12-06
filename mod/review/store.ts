// The review routine's state on disk, through the engine's `$.fs`.
//
// Every file is written whole or not at all: to a file of its own beside the
// target, then renamed over it, which replaces the target in one step
// (`writeText`). A write in place could be read half done by another session,
// and one a crash cut short left half a file that every later read refused.
// `$.fs` has no append, so an append is a read-modify-write, and the marker is
// still "deleted" by writing its tombstone (`null`): it is the role's lock
// (`writeMarkerIf`), and a missing file would be a version of its own.
import type { EngineInterface } from 'claude-code'

import { parseBatch } from './batch'
import type { Batch, StepRef } from './batch'
import { historyPath, markerPath, statePath } from './paths'

export type Tag = 'blocker' | 'important' | 'nit' | 'question'
export type Mode = 'full' | 'delta' | 'replies'
// Set by the session that queued it, as the role leaves it (`stop`): `taken`,
// the person took it (approved it) before its outcome was recorded, so it is
// theirs, never queued again by another session, and `decided` once that
// session's sink records it; `released`, it was withdrawn or dropped unsent,
// so the next orchestrator may queue it again. A waiting chain of another
// session with neither was left by a session that crashed: it may have been
// approved and partly sent, so it is never queued again. `takenAt`: when it
// was marked taken. `resolved`: decided by an orchestrator because the session
// that took it never recorded it (`recover`); the sink, if it runs after all,
// still records it. `retry`: it sends again what did not send of its round,
// not the round's own review.
export type ChainRef = {
  itemId: number
  session: string
  status: 'waiting' | 'decided'
  head: string
  round: number
  taken?: true
  takenAt?: number
  released?: true
  resolved?: true
  retry?: true
}
export type PrEntry = {
  repo: string
  id: string
  round: number
  decidedHead?: string
  cursor?: string
  mode?: Mode
  failures: number
  failedHead?: string
  reworks: number
  reworkHead?: string // the head the rework count belongs to
  dismissedHead?: string
  retries: number
  chain?: ChainRef
  agentId?: string
  // A round at this head was discarded (a diff error, a crashed session) after
  // the head was decided: review it again in that round's mode, whatever
  // else the decision table would say, a replies round from `cursor`, where
  // the replies it owed began. Cleared by the next review recorded.
  redo?: { head: string; mode: Mode; cursor?: string }
  // A review under way: its head and mode, and, naming the run that holds it,
  // when it started and its round. A run that finds it cleared or replaced is
  // no longer the PR's, and records nothing.
  inflight?: { head: string; mode: Mode; startedAt: number; round: number }
  // What `status` says of the last round recorded: the model and effort each
  // of its agents ran at, as the engine reported them (absent where it did
  // not), and each recent round's cost, an estimate from the session's usage.
  ran?: { reviewer?: Ran; verifier?: Ran }
  costs?: RoundCost[]
}
export type Ran = { model: string; effort?: string }
export type RoundCost = { at: number; usd: number; round: number }
export type ReviewState = { prs: Record<string, PrEntry> } // key `<repo>#<id>`
// A marker whose heartbeat is older than this, with no `endedAt`, is a
// session that crashed; a session that has just taken the role gives the one
// it took it from this long to say what it held.
export const STALE_MS = 180_000
// `cleared`: with `endedAt`, the session ended by a /clear, so other sessions
// say it was cleared rather than closed. `repo` and `clone`: the repository
// the session's directory is a clone of, and that clone's top level, taken as
// `on` ran there (`settings.ts`'s `withClone`); absent where it was no clone.
export type Marker = {
  session: string
  name: string
  org: string
  startedAt: number
  heartbeatAt: number
  endedAt?: number
  cleared?: true
  repo?: string
  clone?: string
}
export type HistoryRow = {
  at: number
  round: number
  head: string
  finding: number | 'summary'
  tag?: Tag
  side?: boolean
  outcome: 'sent' | 'struck' | 'held' | 'failed' | 'notrun' | 'denied' | 'dismissed'
  reason?: string
  output?: string
  // The queued chain the row came from, `<session>:<item id>`, so a chain
  // handed over twice is recorded once.
  chain?: string
}

// What goes back to the reviewer, in the round it came from: a finding the
// server refused when its chain was queued (`refused`, the refusal its
// reason), one the person struck, the summary held back because a comment was
// struck, every finding of a review the person denied, or one a retry was to
// send again when the pull request changed under it (`unsent`). Handled, it
// reads null: `$.fs` removes nothing, so it is overwritten with the tombstone.
export type ReworkItem = { finding: number | 'summary'; reason: string; why: 'refused' | 'struck' | 'held' | 'denied' | 'unsent' }
export type ReworkFile = { head: string; round: number; items: ReworkItem[] }
// The steps of an approved chain whose send failed for a reason that says
// nothing of the review (the network, a token, a server error), to be queued
// again as they were verified. A tombstone once queued.
export type RetryFile = { head: string; round: number; steps: { finding: number | 'summary'; role: StepRef['role'] }[] }

// One read-modify-write of the review state at a time in this process. The
// outcome sink and a tick interleave here (the queue's delivery hands the sink
// a decided chain while a tick awaits an agent or the disk), and each awaits
// the disk between its read and its write: without this, the second write is
// made from a read taken before the first, and loses it. A "decided" lost so
// leaves a chain recorded as waiting whose item has gone, and the next tick
// queues a review that was posted. A promise chain, not a flag: each change
// waits for the one before it, whether that one succeeded or threw. A body
// run here calls only the unlocked reads and `rewrite`, never another locked
// change, which would wait on itself. Another session's writes of the same
// file are `rewrite`'s: it makes the change again on what that session wrote.
let lock: Promise<unknown> = Promise.resolve()

function serially<T>(change: () => Promise<T>): Promise<T> {
  const run = lock.then(change, change)
  lock = run.catch(() => undefined)
  return run
}

// Text of a file, or null when it is not there. Any other failure propagates.
async function readText($: EngineInterface, path: string): Promise<string | null> {
  if (!(await $.fs.exists(path))) return null
  return (await $.fs.read(path)) as string
}

// A name for a write's own file beside its target: two writers, in this
// session or another, never share one.
let temps = 0
function tempOf(path: string): string {
  temps += 1
  return `${path}.${temps.toString(36)}-${Math.random().toString(36).slice(2, 10)}.tmp`
}

// The whole text, or nothing: written beside the target, then renamed over
// it. One that fails on the way leaves the target as it was, and its own file
// is taken away again.
export async function writeText($: EngineInterface, path: string, text: string): Promise<void> {
  const tmp = await written($, path, text)
  await placed($, tmp, path)
}

async function written($: EngineInterface, path: string, text: string): Promise<string> {
  const tmp = tempOf(path)
  try {
    await $.fs.write(tmp, text)
  } catch (e) {
    await $.fs.remove(tmp).catch(() => undefined)
    throw e
  }
  return tmp
}

async function placed($: EngineInterface, tmp: string, path: string): Promise<void> {
  try {
    await $.fs.rename(tmp, path)
  } catch (e) {
    await $.fs.remove(tmp).catch(() => undefined)
    throw e
  }
}

// What a file's name stands at: 0 when it is not there, undefined where the
// engine gives no version (a hook that answered without one), when there is
// nothing to compare. Never to order by: it only moves.
async function versionOf($: EngineInterface, path: string): Promise<number | undefined> {
  if (!(await $.fs.exists(path))) return 0
  try {
    return (await $.fs.stat(path)).version
  } catch {
    // Gone since: what a write of it now would find.
    return (await $.fs.exists(path)) ? undefined : 0
  }
}

// How many times a change is made again on what another session wrote before
// it gives up; each try reads the file afresh.
const TRIES = 3

// A read-modify-write of one file that does not overwrite a write another
// session made meanwhile: the file's version is read before the text, the new
// text written beside it, and the version read again just before the rename;
// moved, the new text is thrown away and the change made again on what is
// there now. `change` answers the new text, or undefined to write nothing.
// Not a lock: a write that lands between that last read and the rename is
// still lost. The orchestrator's role (the marker, `writeMarkerIf`) keeps the
// ticks to one session, and other sessions only record how their own chains ended.
async function rewrite($: EngineInterface, path: string, change: (before: string | null) => string | undefined): Promise<void> {
  for (let attempt = 1; ; attempt++) {
    const before = await versionOf($, path)
    const text = change(await readText($, path))
    if (text === undefined) return
    const tmp = await written($, path, text)
    if (before === undefined || (await versionOf($, path)) === before) return placed($, tmp, path)
    await $.fs.remove(tmp).catch(() => undefined)
    if (attempt >= TRIES) throw new Error(`${path} kept changing while this session wrote it, so nothing was written`)
  }
}

// Malformed JSON throws, naming the file: reading it as empty would let the
// next write replace the person's state with nothing.
export async function readJson($: EngineInterface, path: string): Promise<unknown | null> {
  return parsed(path, await readText($, path))
}

const jsonText = (v: unknown) => `${JSON.stringify(v, null, 2)}\n`

export async function writeJson($: EngineInterface, path: string, v: unknown): Promise<void> {
  await writeText($, path, jsonText(v))
}

// Malformed JSON throws, naming the file, as `readJson` does.
function parsed(path: string, text: string | null): unknown | null {
  if (text === null || text.trim() === '') return null
  try {
    return JSON.parse(text)
  } catch (e) {
    throw new Error(`${path} is not valid JSON: ${e instanceof Error ? e.message : String(e)}`)
  }
}

export async function readState($: EngineInterface, root: string, org: string): Promise<ReviewState> {
  const path = statePath(root, org)
  return stateOf(path, await readText($, path))
}

// A missing file is no state yet. Valid JSON of the wrong shape throws too:
// the next write would empty it.
function stateOf(path: string, text: string | null): ReviewState {
  if (text === null) return { prs: {} }
  const v = parsed(path, text) as { prs?: unknown } | null
  const prs = v?.prs
  const isObject = (x: unknown): x is Record<string, unknown> => typeof x === 'object' && x !== null && !Array.isArray(x)
  if (!isObject(v) || !isObject(prs)) throw new Error(`${path} is not a review state: expected an object whose prs is an object`)
  return { prs: prs as ReviewState['prs'] }
}

export async function writeState($: EngineInterface, root: string, org: string, s: ReviewState): Promise<void> {
  await writeJson($, statePath(root, org), s)
}

const own = <T>(o: Record<string, T>, k: string): T | undefined => (Object.prototype.hasOwnProperty.call(o, k) ? o[k] : undefined)

// Reads the state again, changes one pull request's entry, and writes it back,
// unless `fn` handed back what it was given. A state that cannot be read
// throws: it is never overwritten with less. Every session's writes go
// through here, so none holds the state across a wait, and one at a time in
// this process (`serially`).
export function patchEntry(
  $: EngineInterface,
  root: string,
  org: string,
  key: string,
  fn: (e: PrEntry | undefined) => PrEntry | undefined,
): Promise<PrEntry | undefined> {
  return serially(() => patchNow($, root, org, key, fn))
}

async function patchNow(
  $: EngineInterface,
  root: string,
  org: string,
  key: string,
  fn: (e: PrEntry | undefined) => PrEntry | undefined,
): Promise<PrEntry | undefined> {
  const path = statePath(root, org)
  let result: PrEntry | undefined
  // `fn` may run once more on what another session wrote meanwhile (`rewrite`).
  await rewrite($, path, (text) => {
    const st = stateOf(path, text)
    const was = own(st.prs, key)
    const next = fn(was)
    result = next
    if (next === was) return undefined
    if (next === undefined) delete st.prs[key]
    else st.prs[key] = next
    return jsonText(st)
  })
  return result
}

const isObject = (x: unknown): x is Record<string, unknown> => typeof x === 'object' && x !== null && !Array.isArray(x)
const isFinding = (f: unknown) => f === 'summary' || (typeof f === 'number' && Number.isSafeInteger(f) && f >= 0)
const WHYS: readonly string[] = ['refused', 'struck', 'held', 'denied', 'unsent']
const ROLES: readonly string[] = ['summary', 'unresolve', 'reply', 'resolve', 'inline']

// Null when it is not there or was handled; any other shape throws, naming the
// file, as the state does: the next write must not replace it with less.
export async function readRework($: EngineInterface, path: string): Promise<ReworkFile | null> {
  return reworkOf(path, await readText($, path))
}

function reworkOf(path: string, text: string | null): ReworkFile | null {
  const v = parsed(path, text)
  if (v === null) return null
  const items = isObject(v) ? v.items : undefined
  const ok = isObject(v) && typeof v.head === 'string' && Number.isSafeInteger(v.round) && Array.isArray(items) &&
    items.every((i) => isObject(i) && isFinding(i.finding) && typeof i.reason === 'string' && typeof i.why === 'string' && WHYS.includes(i.why))
  if (!ok) throw new Error(`${path} is not a rework file: expected head, round and items of finding, reason and why`)
  return v as unknown as ReworkFile
}

// Adds what goes back for rework to what is there already (a refusal from
// queue time, then what the person struck): one item per finding, the first
// kept. Written again whole, so writing the same items twice changes nothing.
export function addRework($: EngineInterface, path: string, head: string, round: number, items: ReworkItem[]): Promise<void> {
  if (items.length === 0) return Promise.resolve()
  return serially(() => addReworkNow($, path, head, round, items))
}

async function addReworkNow($: EngineInterface, path: string, head: string, round: number, items: ReworkItem[]): Promise<void> {
  await rewrite($, path, (text) => {
    const was = reworkOf(path, text)
    const kept = was !== null && was.head === head ? [...was.items] : []
    for (const i of items) if (!kept.some((k) => k.finding === i.finding)) kept.push(i)
    return jsonText({ head, round, items: kept } satisfies ReworkFile)
  })
}

export async function readRetry($: EngineInterface, path: string): Promise<RetryFile | null> {
  const v = await readJson($, path)
  if (v === null) return null
  const steps = isObject(v) ? v.steps : undefined
  const ok = isObject(v) && typeof v.head === 'string' && Number.isSafeInteger(v.round) && Array.isArray(steps) &&
    steps.every((s) => isObject(s) && isFinding(s.finding) && typeof s.role === 'string' && ROLES.includes(s.role))
  if (!ok) throw new Error(`${path} is not a retry file: expected head, round and steps of finding and role`)
  return v as unknown as RetryFile
}

// A round's batch (`verified.json`, `batch.json`) for what it says of each
// finding: its tag, its text. Null when it is not there or not a batch, which
// only costs a description; the agents' own answers are checked where they land.
export async function readBatch($: EngineInterface, path: string): Promise<Batch | null> {
  try {
    const text = await readText($, path)
    const b = text === null ? null : parseBatch(text)
    return b !== null && !('error' in b) ? b : null
  } catch {
    return null
  }
}

// The tombstone, written only over a file that holds something: in turn with
// the changes above, so an item added meanwhile is never undone by a clear
// that read the file before it.
export function clearFile($: EngineInterface, path: string): Promise<void> {
  return serially(() => clearNow($, path))
}

async function clearNow($: EngineInterface, path: string): Promise<void> {
  await rewrite($, path, (text) => (parsed(path, text) === null ? undefined : jsonText(null)))
}

// Every row of a pull request's history. A line that is not a row (a write
// cut short) is skipped: the file is only ever appended to, so reading past
// it loses nothing that a later append would overwrite.
export async function readHistory($: EngineInterface, root: string, org: string, repo: string, id: string): Promise<HistoryRow[]> {
  return rowsOf(await readText($, historyPath(root, org, repo, id)))
}

function rowsOf(text: string | null): HistoryRow[] {
  const rows: HistoryRow[] = []
  for (const line of (text ?? '').split('\n')) {
    if (line.trim() === '') continue
    try {
      const v = JSON.parse(line) as unknown
      if (isObject(v)) rows.push(v as unknown as HistoryRow)
    } catch {
      // Not a row.
    }
  }
  return rows
}

// `$.fs` cannot append, so an append reads the file and writes it whole: one
// at a time (`serially`). With `chain`, the rows of one queued chain are
// added only if no row of that chain is there yet, checked in the same turn,
// so a chain handed over twice is recorded once.
export function appendHistory($: EngineInterface, root: string, org: string, repo: string, id: string, rows: HistoryRow[], chain?: string): Promise<void> {
  if (rows.length === 0) return Promise.resolve()
  return serially(() => appendNow($, root, org, repo, id, rows, chain))
}

async function appendNow($: EngineInterface, root: string, org: string, repo: string, id: string, rows: HistoryRow[], chain?: string): Promise<void> {
  const path = historyPath(root, org, repo, id)
  await rewrite($, path, (text) => {
    if (chain !== undefined && rowsOf(text).some((h) => h.chain === chain)) return undefined
    const before = text ?? ''
    const lead = before === '' || before.endsWith('\n') ? before : `${before}\n`
    return lead + rows.map((r) => JSON.stringify(r)).join('\n') + '\n'
  })
}

// The marker is written in place (`writeMarkerIf`: a compare-and-set cannot be
// a rename), so a read can meet one half written by another session: an empty
// file, or JSON cut short. That is read again rather than taken for no marker,
// which would tell a holder its role had gone. The tombstone is `null`, never
// an empty file.
export async function readMarker($: EngineInterface, root: string): Promise<Marker | null> {
  return (await readMarkerAt($, root)).marker
}

// The marker and the version it was read at, for `writeMarkerIf`. The version
// is read first: a write that lands between the two reads moves it, so a write
// at it misses and is made again on what is there, never over it.
export async function readMarkerAt($: EngineInterface, root: string): Promise<{ marker: Marker | null; version: number | undefined }> {
  const path = markerPath(root)
  for (let attempt = 1; ; attempt++) {
    const version = await versionOf($, path)
    const text = await readText($, path)
    try {
      if (text !== null && text.trim() === '') throw new Error(`${path} is empty`)
      return { marker: parsed(path, text) as Marker | null, version }
    } catch (e) {
      if (attempt >= TRIES) {
        if (text !== null && text.trim() === '') return { marker: null, version }
        throw e
      }
    }
  }
}

// The role's lock. Written only at the version it was read at (`$.fs.write`
// with `ifVersion`, at which every session's writes of the same name take
// turns), so a take-over and a heartbeat that cross cannot both land: the one
// that read a marker since moved on misses, writes nothing, and reads it again.
// False: it missed. Where the engine gives no version (`undefined`), there is
// nothing to compare, and it is written as it always was.
export async function writeMarkerIf($: EngineInterface, root: string, m: Marker | null, version: number | undefined): Promise<boolean> {
  const path = markerPath(root)
  if (version === undefined) {
    await $.fs.write(path, jsonText(m))
    return true
  }
  return (await $.fs.write(path, jsonText(m), { ifVersion: version })).isSet
}

