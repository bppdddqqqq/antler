import type { EngineInterface } from 'claude-code'

import { antlerJson, antlerJsonWithPartial, gitFetch, gitRead, interdiff, pinReviewed, readField, resolveBinary } from '../queue/cli'
import type { PartialRead, ReadErr } from '../queue/cli'
import { listQueue, withdrawRoutine } from '../queue/model'
import type { Item } from '../queue/model'
import { QUEUE_COMMAND } from '../queue/open'
import { clean } from '../queue/outcome'
import { queueRoutineChain } from '../queue/routine'
import type { Refusal, RoutineEntry } from '../queue/routine'
import type { GateCtx, ReviewTick } from '../types'
import { AGENT_TIMEOUT_MS, REVIEWER, VERIFIER, fillPrompt, ranOf, readPrompt, spawnAndWait } from './agents'
import { chainEntries, parseBatch, withMergeOrder } from './batch'
import type { Batch, StepRef } from './batch'
import { MAX_FAILURES, decideMode, newRepliesInMyThreads, threadList, waitingCandidates } from './decide'
import type { Candidate, Plan } from './decide'
import { memoryRoots } from './gate'
import { hhmm } from './line'
import { appendLog } from './log'
import { dropReviewAgentsIn, isOrchestrating, patchReviewTick, readNextTick, readReviewTick, setReviewAgent } from './model'
import { notesPath, overlapPath, prDir, retryPath, reviewRoot, reworkPath, roundDir, sharedDir } from './paths'
// A cycle, as the queue's open → commands → decide is: rework.ts builds on
// this file's rounds, and the tick runs it before discovery. Neither reads the
// other at load, only inside functions.
import { runRetry, runRework } from './rework'
import type { Settings } from './settings'
import { STALE_MS, addRework, clearFile, patchEntry, readHistory, readJson, readMarker, readState, writeJson, writeText } from './store'
import type { ChainRef, Mode, PrEntry, Ran, ReworkFile, ReworkItem } from './store'

// The PR review routine's tick, ported from the reference poll script (`main`,
// `review_pr`, `prepare`, `overlap`): find the pull requests waiting on the
// person, decide each, fetch it into the person's clone, prepare a round, run
// a reviewer and then a verifier, check the head after each, and queue the
// verified batch as one chain the person decides. Nothing here posts.
//
// The state on disk is every session's (whichever session sends a chain
// records its outcome), so it is never held across a wait: each change reads
// it again and changes one pull request's entry (`patch`).

export const ROUTINE = 'pr-review'

const TITLE = 'PR review'
const COMMENT = 'mcp__antler__pr_comment'
// `antler pr list`'s per-repository limit for the overlap. A repository that
// fills it may have more open pull requests, so its notes are not pruned.
const OPEN_LIMIT = 100

export type Ctx = {
  root: string
  home: string
  org: string
  session: string
  bin: string
  // The session's directory, where the organisation-wide reads run.
  here: string
  s: Settings
  // The person's login on the code host, asked once per tick.
  me?: string
  // Open pull requests sharing files, worked out once per tick, when the first round needs it.
  overlap?: Record<string, OverlapRow[]>
  // Pull requests left alone this tick, and why: a chain of theirs is with the
  // person (approved, being sent) or could not be checked, or what they are
  // owed (a rework, a retry) could not be made just now.
  busy: Map<string, string>
  // The skip last logged per pull request (`noteOnce`), as the last tick left
  // it, and the pull requests this tick noted a skip for.
  noted: Record<string, string>
  seen: Set<string>
  // The tick's progress, said in the session's transcript as it goes (`say`).
  pass: Pass
  // How the review or the owed work under way ended, set by `recorded` and
  // `settle` for the line that says it.
  outcome?: Outcome
}
// One tick, as the person reads it: discovery's pull requests to review (`n`),
// the `k`th under way, how each piece of work ended (for the summary), and
// whether it said anything, which a tick with nothing to do never does.
// `quiet`: the review under way was dropped at this same head before
// (`droppedBefore`), so it is not counted, and a drop again is not said.
type Pass = { k: number; n: number; told: boolean; quiet: boolean; ended: Partial<Record<Outcome['kind'], number>> }
type Outcome = {
  kind: 'queued' | 'nothing' | 'refused' | 'failed' | 'dropped' | 'skipped' | 'offline' | 'lost' | 'stopped'
  comments?: number
  why?: string
}
type OverlapRow = { pr: string; title: string; sharedFiles: string[] }
type OpenPr = { repo: string; id: string; title: string; source: string; target: string }
type Pr = { json: unknown; title: string; source: string; target: string }
// One round under way. `startedAt` and `round` are the run's claim on the
// PR's `inflight`; `ended` holds the agents whose turn ended; `ran`, the
// model and effort each of its agents ran at, for `status`.
export type Run = {
  key: string
  repo: string
  id: string
  head: string
  round: number
  startedAt: number
  ended: string[]
  reviewer?: string
  ran?: { reviewer?: Ran; verifier?: Ran }
}
type Review = Exclude<Plan, { skip: string }>
type Assessed =
  | { skip: string; noClone?: true }
  | { clone: string; head: string; entry: PrEntry | undefined; plan: Review; pr?: Pr; guessed: boolean }
type Prepared = { cursor: string; comments: unknown; base: string }
// What a round queues for: one PR at one head, in one round's folder; `run`
// when the round was reviewed by this run, absent when it is queued again.
export type RoundOf = { key: string; repo: string; id: string; title: string; head: string; round: number; clone: string; run?: Run }
type Rework = { finding: number | 'summary'; reason: string }
// `offline`: a dry run found the server unreachable, yet the chain could not
// be withdrawn (the person took it first), so it is recorded and the tick stops.
type Queued = { item: Item | null; rework: Rework[]; entries: RoutineEntry[]; refs: StepRef[]; batch: Batch; offline: boolean }

// How a round ends early.
// Offline: the servers cannot be reached. The run's own `inflight` is cleared,
// nothing else changes, and the tick stops.
// Discard: this PR is left for this tick, not counted (it moved, a read or a
// fetch failed, its git history cannot be read): the head, when known, lets
// the log say it once per head.
// Failed: one failure on its head, for the agents' own outcomes only: no
// valid batch, an agent's error, no answer in time.
// Lost: the run no longer holds the role, or its round was taken over (a
// reload started another run); it stops, and records nothing.
// Anything else (a prompt file missing, a write to disk or a state read
// failing) is the tick's own problem: it stops the tick, is reported, and is
// counted against no pull request.
export class Offline extends Error {}
export class Discard extends Error {
  constructor(message: string, readonly head?: string) {
    super(message)
  }
}
export class Failed extends Error {}
export class Lost extends Error {}

const asText = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const short = (sha: string) => sha.slice(0, 12)
const oneLine = (s: string) => clean(s).replace(/\s+/g, ' ').trim()
const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const own = <T>(o: Record<string, T>, k: string): T | undefined => (Object.prototype.hasOwnProperty.call(o, k) ? o[k] : undefined)
export const keyOf = (repo: string, id: string) => `${repo}#${id}`
const isSha = (s: string) => /^[0-9a-f]{7,64}$/i.test(s)
const linesOf = (s: string) => s.split('\n').map((l) => l.trim()).filter((l) => l !== '')
export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

function isReadErr(v: unknown): v is ReadErr {
  return isObj(v) && typeof v.error === 'string' && Object.keys(v).every((k) => k === 'error' || k === 'offline')
}

export function prArgv(org: string, repo: string, id: string): string[] {
  return ['antler', 'pr', id, '--repo', repo, '--for', org, '--json']
}

export function prReadArgv(org: string, verb: 'comments' | 'activity', repo: string, id: string): string[] {
  return ['antler', 'pr', verb, id, '--repo', repo, '--for', org, '--json']
}

// The routine's own `git diff`: none of the person's diff drivers
// (`diff.external`, a driver's `command`), textconv filters or colours, which
// would run a program or change what is written to the round's files.
const DIFF = ['diff', '--no-ext-diff', '--no-textconv', '--no-color']

function originKey(org: string, repo: string, id: string, round: number): string {
  return `${org}/${repo}#${id}@${round}`
}

// --- reads --------------------------------------------------------------

// An antler read about one pull request: unreachable is Offline, any other
// failure leaves that pull request for this tick.
export async function ask($: EngineInterface, c: Ctx, argv: string[], cwd: string): Promise<unknown> {
  const r = await antlerJson($, c.bin, argv, cwd)
  if (isReadErr(r)) throw r.offline ? new Offline(r.error) : new Discard(`antler ${argv.slice(1, 3).join(' ')}: ${r.error}`)
  return r
}

// An antler read the whole tick needs: a failure other than an unreachable
// server stops the tick and is reported.
async function askAll($: EngineInterface, c: Ctx, argv: string[]): Promise<unknown> {
  const r = await antlerJson($, c.bin, argv, c.here)
  if (!isReadErr(r)) return r
  if (r.offline) throw new Offline(r.error)
  throw new Error(`antler ${argv[1]} failed: ${r.error}`)
}

// The PR's head as antler reports it: the read the chain's preflight repeats.
export async function headOf($: EngineInterface, c: Ctx, repo: string, id: string, cwd: string): Promise<string> {
  const r = await readField($, c.bin, prArgv(c.org, repo, id), cwd, 'source.commit')
  if ('error' in r) throw r.offline ? new Offline(r.error) : new Discard(`its head could not be read: ${r.error}`)
  if (!isSha(r.value)) throw new Discard(`its head ${JSON.stringify(r.value)} is not a commit`)
  return r.value
}

// The pull request as antler reads it now: whether it is still open (antler
// normalises `state` to open, merged or declined; one it does not give is
// taken as open), and, while it is, its head.
export async function prNow($: EngineInterface, c: Ctx, repo: string, id: string, cwd: string): Promise<{ json: unknown; state: string; head: string }> {
  const json = await ask($, c, prArgv(c.org, repo, id), cwd)
  const state = isObj(json) && typeof json.state === 'string' && json.state !== '' ? json.state : 'open'
  if (state !== 'open') return { json, state, head: '' }
  const src = isObj(json) ? json.source : undefined
  const head = isObj(src) && typeof src.commit === 'string' ? src.commit : ''
  if (!isSha(head)) throw new Discard(`its head ${JSON.stringify(head)} is not a commit`)
  return { json, state, head }
}

// The person's login on the code host. whoami prints every row and then exits
// non-zero over a failed one -- a tracker down, a wiki credential missing --
// so the row is read from a failed run's document too: only the code row is
// needed, and a failure elsewhere is no reason to stop the tick. A run with no
// usable code row fails as any whole-tick read does (askAll).
async function meOf($: EngineInterface, c: Ctx): Promise<string> {
  if (c.me !== undefined) return c.me
  const r = await antlerJsonWithPartial($, c.bin, ['antler', 'whoami', '--for', c.org, '--json'], c.here)
  const failed = isPartialRead(r)
  const who = failed ? r.partial : r
  const rows = isObj(who) && Array.isArray(who.rows) ? who.rows : []
  const row = rows.find((x) => isObj(x) && x.role === 'code' && typeof x.login === 'string' && x.login !== '')
  if (!isObj(row)) {
    if (failed && r.offline) throw new Offline(r.error)
    if (failed) throw new Error(`antler whoami failed: ${r.error}`)
    throw new Error(`antler whoami names no login on ${c.org}'s code host, so the person's threads cannot be told`)
  }
  c.me = row.login as string
  return c.me
}

function isPartialRead(v: unknown): v is PartialRead {
  return isObj(v) && typeof v.error === 'string' && Object.keys(v).every((k) => k === 'error' || k === 'offline' || k === 'partial')
}

// A git read in the clone. One that fails reads a pull request's history,
// which may be missing or unrelated: that pull request is left for the tick.
async function gitText($: EngineInterface, clone: string, args: string[]): Promise<string> {
  const r = await gitRead($, clone, args)
  if ('error' in r) {
    if (r.offline) throw new Offline(r.error)
    throw new Discard(`git ${args[0]}: ${r.error}`)
  }
  if (r.exitCode !== 0) throw new Discard(`git ${args.slice(0, 2).join(' ')} exited ${r.exitCode}`)
  return r.out
}

async function isAncestor($: EngineInterface, clone: string, old: string, head: string): Promise<boolean> {
  if (!isSha(old)) return false
  const r = await gitRead($, clone, ['merge-base', '--is-ancestor', old, head])
  if ('error' in r && r.offline) throw new Offline(r.error)
  return !('error' in r) && r.exitCode === 0
}

// --- where things are ----------------------------------------------------

// The person's clone of `repo`, from the settings: absolute once `~` is
// HOME, and there. Else why it cannot be used.
export async function cloneFor($: EngineInterface, c: Ctx, repo: string): Promise<{ clone: string } | { why: string }> {
  const given = own(c.s.clones, repo)
  if (given === undefined) return { why: `no clone of ${repo} is set: add ${repo}=<path> to the review clones setting` }
  const path = (given === '~' ? c.home : given.startsWith('~/') ? `${c.home}${given.slice(1)}` : given).replace(/(.)\/+$/, '$1')
  if (!path.startsWith('/') || path.split('/').some((p) => p === '.' || p === '..')) return { why: `the clone of ${repo}, ${given}, is not an absolute path` }
  if (!(await $.fs.exists(path))) return { why: `the clone of ${repo}, ${path}, is not there` }
  return { clone: path }
}

function isBranch(name: string): boolean {
  return /^[A-Za-z0-9._/-]+$/.test(name) && !name.startsWith('-') && !name.includes('..') && !name.endsWith('.lock') && name.split('/').every((p) => p !== '' && !p.startsWith('.'))
}

// A branch name from one end of a pull request (`source`, `target`), or null
// when it is not one a refspec can carry.
function branchOf(ref: unknown): string | null {
  if (!isObj(ref)) return null
  const id = typeof ref.id === 'string' ? ref.id : ''
  const name = id.startsWith('refs/heads/') ? id.slice('refs/heads/'.length) : typeof ref.display === 'string' ? ref.display : ''
  return isBranch(name) ? name : null
}

function fetchSpecs(target: string, source: string, id: string): string[] {
  return [`+refs/heads/${target}:refs/remotes/origin/${target}`, `+refs/heads/${source}:refs/remotes/pr/${id}`]
}

async function existing($: EngineInterface, paths: string[]): Promise<string[]> {
  const out: string[] = []
  for (const p of paths) if (await $.fs.exists(p)) out.push(p)
  return out
}

// The folders of the skills the agents preload, each named as the session
// lists it: `<plugin>:<skill>` for a plugin's, this plugin's own in its root,
// another's beside it in a checkout (`plugins/<plugin>`) or in the plugin
// cache under any marketplace (`<cache>/<marketplace>/<plugin>/<version>`);
// a bare name for one of the person's own (`~/.claude/skills/<name>`), or of
// the project the session runs in. Never a bare name in this plugin's folder:
// the engine does not read it so. Only those there. One that cannot be placed
// is logged: the agents still have it preloaded, but cannot read its other files.
async function skillRoots($: EngineInterface, c: Ctx): Promise<string[]> {
  const root = ($.plugin.root ?? '').replace(/\/+$/, '')
  const word = /^[A-Za-z0-9][A-Za-z0-9._-]*$/
  const out: string[] = []
  for (const skill of c.s.skills) {
    const at = skill.indexOf(':')
    const plugin = at < 0 ? '' : skill.slice(0, at)
    const name = at < 0 ? skill : skill.slice(at + 1)
    let places: string[] = []
    if (word.test(name) && at < 0) places = [`${c.home}/.claude/skills/${name}`, `${c.here}/.claude/skills/${name}`]
    else if (word.test(name) && word.test(plugin) && root !== '') {
      places = plugin === 'antler' ? [`${root}/skills/${name}`] : [`${root}/plugins/${plugin}/skills/${name}`, ...(await cachedSkill($, root, plugin, name))]
    }
    const found: string[] = []
    for (const p of places) if (await $.fs.exists(p)) found.push(p)
    if (found.length === 0) await log($, c, `the skill ${clean(skill)}, preloaded into the review agents, could not be placed, so they cannot read its files: name a plugin's skill as <plugin>:<skill>, and one of your own by its bare name`)
    for (const p of found) if (!out.includes(p)) out.push(p)
  }
  return out
}

// A plugin's skill in the plugin cache, when this plugin is in it
// (`<cache>/<marketplace>/antler/<version>`): under every marketplace, each
// version of `plugin` there.
async function cachedSkill($: EngineInterface, root: string, plugin: string, name: string): Promise<string[]> {
  const cache = root.split('/').slice(0, -3).join('/')
  if (!cache.endsWith('/plugins/cache')) return []
  const out: string[] = []
  try {
    for (const m of await $.fs.list(cache)) {
      if (m.kind !== 'dir') continue
      const dir = `${cache}/${m.name}/${plugin}`
      if (!(await $.fs.exists(dir))) continue
      for (const v of await $.fs.list(dir)) if (v.kind === 'dir') out.push(`${dir}/${v.name}/skills/${name}`)
    }
  } catch {
    // Placed nowhere in the cache.
  }
  return out
}

// --- the state -----------------------------------------------------------

function blank(repo: string, id: string): PrEntry {
  return { repo, id, round: 0, failures: 0, reworks: 0, retries: 0 }
}

function without(e: PrEntry, ...keys: ('inflight' | 'chain' | 'failedHead' | 'reworkHead' | 'redo')[]): PrEntry {
  const out = { ...e }
  for (const k of keys) delete out[k]
  return out
}

async function entryOf($: EngineInterface, c: Ctx, key: string): Promise<PrEntry | undefined> {
  return own((await readState($, c.root, c.org)).prs, key)
}

// One entry changed, the state read again first (`patchEntry`).
export function patch($: EngineInterface, c: Ctx, key: string, fn: (e: PrEntry | undefined) => PrEntry | undefined): Promise<PrEntry | undefined> {
  return patchEntry($, c.root, c.org, key, fn)
}

// Whether the PR's review under way is still this run's.
function owns(e: PrEntry | undefined, run: Run): boolean {
  return e?.inflight?.round === run.round && e.inflight.startedAt === run.startedAt
}

function sameChain(e: PrEntry | undefined, ch: ChainRef): boolean {
  const x = e?.chain
  return x !== undefined && x.itemId === ch.itemId && x.session === ch.session && x.round === ch.round && x.status === 'waiting'
}

// A new decided head starts its retry count again, and its rework count
// unless that count is already this head's: a first review whose comments
// were all refused is reworked before any head is decided, and those rounds
// count against the head the person then decides.
export function decidedAt(e: PrEntry, head: string): PrEntry {
  if (e.decidedHead === head) return e
  const out: PrEntry = { ...e, decidedHead: head, retries: 0 }
  return e.reworkHead === head ? out : { ...without(out, 'reworkHead'), reworks: 0 }
}

// A round discarded before it reached the server as written (a diff error, a
// crashed session): its reviewer is not woken again, its context being of
// that round, and at a head already decided the round is made again
// (`redo`), since its cursor may already be past what it owed: `cursor`,
// where the replies a replies round owed began.
export function discarded(e: PrEntry, head: string, round: RoundRange): PrEntry {
  const out: PrEntry = { ...e }
  delete out.agentId
  if (e.decidedHead === head) out.redo = { head, mode: round.mode ?? e.mode ?? 'full', ...(round.cursor !== undefined ? { cursor: round.cursor } : {}) }
  return out
}

// What a round's range.json says of it: its mode, the cursor it was given
// (for a replies round, where the replies it owed began), and, for a rework
// round (`runRework`), the round its items index and the items.
export type RoundRange = { mode: Mode | null; cursor?: string; rework: Omit<ReworkFile, 'head'> | null }

export async function rangeOf($: EngineInterface, root: string, org: string, repo: string, id: string, round: number): Promise<RoundRange> {
  let range: unknown
  try {
    range = await readJson($, `${roundDir(root, org, repo, id, round)}/range.json`)
  } catch {
    range = null
  }
  if (!isObj(range)) return { mode: null, rework: null }
  const mode = range.mode === 'full' || range.mode === 'delta' || range.mode === 'replies' ? range.mode : null
  const w = range.rework
  const rework = isObj(w) && Number.isSafeInteger(w.of) && Array.isArray(w.items) && w.items.length > 0 ? { round: w.of as number, items: w.items as ReworkItem[] } : null
  return { mode, ...(typeof range.cursor === 'string' ? { cursor: range.cursor } : {}), rework }
}

// What a rework round's chain owed, put back as its round's rework.json (the
// round its items index kept): the chain never reached the server, so the
// next tick makes the rework again, on the head as it is then.
export async function owedAgain($: EngineInterface, root: string, org: string, e: PrEntry, round: number, head: string, w: Omit<ReworkFile, 'head'>): Promise<void> {
  await writeJson($, reworkPath(root, org, e.repo, e.id, round), { head, round: w.round, items: w.items } satisfies ReworkFile)
}

// Rework sent back, or a send to retry, waits in the PR's last round (the
// sink and the queue-time refusals write them; a handled one reads null).
async function reworkPendingOf($: EngineInterface, c: Ctx, e: PrEntry | undefined): Promise<boolean> {
  if (e === undefined || e.round < 1) return false
  for (const path of [reworkPath(c.root, c.org, e.repo, e.id, e.round), retryPath(c.root, c.org, e.repo, e.id, e.round)]) {
    if ((await readJson($, path)) !== null) return true
  }
  return false
}

// --- telling -------------------------------------------------------------

export async function log($: EngineInterface, c: Ctx, text: string): Promise<void> {
  await appendLog($, c.root, c.org, text)
}

// A notification, or a toast where no channel sent it. Never throws.
export async function tell($: EngineInterface, text: string): Promise<void> {
  try {
    const r = await $.ui.notify(text, { title: TITLE })
    if (!r.isSent) $.ui.toast(text)
  } catch {
    try {
      $.ui.toast(text)
    } catch {
      // Nobody to tell; the log has it.
    }
  }
}

// One line of the tick's progress in the orchestrator session's transcript,
// where the person is: drawn as a notice and never sent to its model, so it
// never wakes it. Never throws: the review goes on, and the log has what it did.
export function say($: EngineInterface, c: Ctx, text: string): void {
  try {
    $.ui.log(`${TITLE}: ${oneLine(text)}`)
    c.pass.told = true
  } catch {
    // Said nowhere.
  }
}

// How one review, or one pull request's owed work, ended: said, and counted
// for the tick's summary.
function ended($: EngineInterface, c: Ctx, name: string, o: Outcome): void {
  if (c.pass.quiet && o.kind === 'dropped') return
  c.pass.ended[o.kind] = (c.pass.ended[o.kind] ?? 0) + 1
  const why = o.why ?? ''
  const how = {
    queued: ` queued with ${plural(o.comments ?? 0, 'comment')} → /${QUEUE_COMMAND}`,
    nothing: ': nothing to raise',
    refused: ': every comment was refused by the server, so it goes back for rework',
    failed: ` failed: ${why}`,
    dropped: ` dropped: ${why}`,
    skipped: ` skipped: ${why}`,
    offline: ': offline, so nothing was queued and the pass stopped',
    lost: ': PR review left this session, so nothing was queued',
    stopped: `: the pass stopped: ${why}`,
  }[o.kind]
  say($, c, `${name}${how}`)
}

// What a review that threw ended as; the tick's catch says how the tick stopped.
function thrown(err: unknown): Outcome {
  if (err instanceof Offline) return { kind: 'offline' }
  if (err instanceof Lost) return { kind: 'lost' }
  return { kind: 'stopped', why: asText(err) }
}

// The tick's last line, once it has said anything: what its work came to, how
// it stopped if it did, and when the next tick is due (none once the role left).
async function summarise($: EngineInterface, c: Ctx, stop?: 'offline' | 'lost' | 'problem'): Promise<void> {
  const p = c.pass
  if (!p.told) return
  const n = p.ended
  const parts = [
    n.queued ? `${n.queued} queued → /${QUEUE_COMMAND}` : '',
    n.nothing ? `${n.nothing} with nothing to raise` : '',
    n.refused ? `${n.refused} sent back for rework` : '',
    n.failed ? `${n.failed} failed` : '',
    n.dropped ? `${n.dropped} dropped` : '',
    n.skipped ? `${n.skipped} skipped` : '',
  ].filter((x) => x !== '')
  const after = p.n > 0 ? ` after ${p.k} of ${p.n}` : ''
  const how =
    stop === undefined ? 'pass done'
    : stop === 'offline' ? `pass stopped offline${after}`
    : stop === 'lost' ? `pass stopped${after}, as PR review left this session`
    : `pass stopped${after}`
  let next = ''
  try {
    const at = stop === 'lost' ? null : await readNextTick($)
    if (at !== null) next = ` Next tick at ${hhmm(at)}.`
  } catch {
    // Said without it.
  }
  say($, c, `${how}${parts.length > 0 ? `: ${parts.join(', ')}` : ''}.${next}`)
}

// What the line shows of this tick: `null` clears a field, undefined keeps it.
// `open`: the pull requests discovery found waiting. Bookkeeping: it never
// stops a tick.
export async function noteTick(
  $: EngineInterface,
  o: { offline?: boolean; current?: ReviewTick['current'] | null; problem?: string | null; open?: string[] },
): Promise<void> {
  try {
    const at = await $.clock.now()
    await patchReviewTick($, (was) => {
      const next: ReviewTick = { at, offline: o.offline ?? was?.offline ?? false }
      const current = o.current === undefined ? was?.current : (o.current ?? undefined)
      const problem = o.problem === undefined ? was?.problem : (o.problem ?? undefined)
      const open = o.open ?? was?.open
      if (current !== undefined) next.current = current
      if (problem !== undefined) next.problem = problem
      if (was?.noted !== undefined) next.noted = was.noted
      if (open !== undefined) next.open = open
      return next
    })
  } catch {
    // The line keeps what it had.
  }
}

// Agents never woken again are let go of by the gate. A failure is logged:
// the gate then keeps holding that agent to its own files, which is safe.
async function pruneAgents($: EngineInterface, c: Ctx, ids: string[]): Promise<void> {
  for (const id of ids) {
    try {
      await setReviewAgent($, id, null)
    } catch (err) {
      await log($, c, `the gate could not let go of agent ${id}: ${asText(err)}`)
    }
  }
}

// Every agent of a round that is dropped or cut off, whether it answered,
// gave no answer in time or lost its waiter to a reload: none may write the
// round's files, or the notes the next review is given, from now on.
async function dropRound($: EngineInterface, c: Ctx, repo: string, id: string, round: number): Promise<void> {
  try {
    await dropReviewAgentsIn($, roundDir(c.root, c.org, repo, id, round))
  } catch (err) {
    await log($, c, `${repo} #${id}: the gate could not let go of round ${round}'s agents: ${asText(err)}`)
  }
}

// A skip is logged once per head: again only when the head or the reason
// changes. Kept on the line's atom, so a reload does not log it again.
async function noteOnce($: EngineInterface, c: Ctx, key: string, head: string, text: string): Promise<void> {
  c.seen.add(key)
  const said = `${head} ${text}`
  if (own(c.noted, key) === said) return
  c.noted[key] = said
  await log($, c, text)
}

// The skips noted, kept for the next tick; a tick that looked at every
// waiting pull request forgets those no longer skipped.
async function keepNoted($: EngineInterface, c: Ctx, whole: boolean): Promise<void> {
  const noted: Record<string, string> = {}
  for (const [k, v] of Object.entries(c.noted)) if (!whole || c.seen.has(k)) noted[k] = v
  try {
    const at = await $.clock.now()
    await patchReviewTick($, (was) => ({ ...(was ?? { offline: false }), at: was?.at ?? at, noted }))
  } catch {
    // Logged again next tick at worst.
  }
}

// Whether this session still holds the role for this organisation: a review
// can finish after `off` or a take-over, and must then queue nothing. Asked
// again once a chain is queued and recorded (`recorded`), as the role can
// leave while its dry runs run.
async function holdsRole($: EngineInterface, c: Ctx): Promise<boolean> {
  if (!(await isOrchestrating($))) return false
  const m = await readMarker($, c.root)
  return m !== null && m.session === c.session && m.endedAt === undefined && m.org === c.org
}

// --- the tick ------------------------------------------------------------

export async function contextOf($: EngineInterface, s: Settings, org: string): Promise<Ctx> {
  const home = await $.env.get('HOME')
  if (!home) throw new Error('HOME is not set, so the review state directory cannot be found')
  const bin = await resolveBinary($)
  if (!bin) throw new Error('antler could not be found, so no pull request can be read')
  return {
    root: reviewRoot(home), home, org, session: await $.session.id(), bin, here: await $.session.cwd(), s,
    busy: new Map(), noted: {}, seen: new Set(), pass: { k: 0, n: 0, told: false, quiet: false, ended: {} },
  }
}

// The pull requests to review now (waiting on the person, quiet long
// enough), and every one waiting on the person, quiet or not, for the line.
async function discover($: EngineInterface, c: Ctx): Promise<{ cands: Candidate[]; open: string[] }> {
  const status = await askAll($, c, ['antler', 'status', '--waiting', '--for', c.org, '--json'])
  return { cands: waitingCandidates(status, c.s.quietMs), open: waitingCandidates(status, 0).map((x) => keyOf(x.repo, x.id)) }
}

// One tick for `org`: the spec's "One tick". `request` (`review <repo> <id>`)
// reviews that pull request alone, with no discovery and no quiet threshold.
// The orchestrator holds `reviewBusy` for the whole of it.
export async function tick($: EngineInterface, s: Settings, org: string, request?: { repo: string; id: string }): Promise<void> {
  if (request !== undefined && !/^\d+$/.test(request.id)) throw new Error(`not a pull request number: ${request.id}`)
  const c = await contextOf($, s, org)
  c.noted = { ...((await readReviewTick($))?.noted ?? {}) }
  const pass = c.pass
  let whole = false
  let stop: 'offline' | 'lost' | 'problem' | undefined
  try {
    await recover($, c)
    await pending($, c, request !== undefined ? keyOf(request.repo, request.id) : undefined)
    let cands: ToReview[]
    let skipped = new Map<string, string[]>()
    if (request !== undefined) {
      cands = [{ cand: { repo: request.repo, id: request.id, title: '', quietMs: 0, sinceMs: 0 }, quiet: false }]
    } else {
      const found = await discover($, c)
      await noteTick($, { open: found.open })
      const sorted = await sortOut($, c, found.cands)
      cands = sorted.review
      skipped = sorted.skipped
    }
    pass.n = cands.filter((x) => !x.quiet).length
    // The command that asked for one pull request said it starts.
    if (request === undefined && pass.n > 0) say($, c, startLine(pass.n, skipped))
    for (const { cand, quiet } of cands) {
      pass.quiet = quiet
      if (!quiet) pass.k += 1
      await consider($, c, cand, request !== undefined)
    }
    pass.quiet = false
    whole = request === undefined
    // Nothing is under review once the tick is done, whatever a round cut
    // off before its own `finally` (a reload) left noted.
    await noteTick($, { offline: false, problem: null, current: null })
  } catch (err) {
    if (err instanceof Offline) {
      stop = 'offline'
      await noteTick($, { offline: true, current: null })
      await log($, c, `offline, so the tick stopped and changed nothing: ${asText(err)}`)
      return
    }
    if (err instanceof Lost) {
      stop = 'lost'
      await noteTick($, { current: null })
      await log($, c, asText(err))
      return
    }
    // A state that cannot be read, a login that cannot be found: said where
    // the person looks, and thrown for the orchestrator to report.
    stop = 'problem'
    await noteTick($, { current: null, problem: asText(err) })
    await log($, c, `the tick stopped: ${asText(err)}`)
    throw err
  } finally {
    await keepNoted($, c, whole)
    await summarise($, c, stop)
  }
}

// Why a pull request with no clone set is skipped, grouped in what a tick
// says and in `on`'s plan: the setting to add names each repository once.
const NO_CLONE = 'with no clone set'

// Skipped for want of a clone the person never set (not one set that is
// unusable), where the clone setting is the fix.
function unsetClone(c: Ctx, a: Assessed, repo: string): boolean {
  return 'skip' in a && a.noClone === true && own(c.s.clones, repo) === undefined
}

// A pull request discovery found that the tick reviews; `quiet`, see `Pass`.
type ToReview = { cand: Candidate; quiet: boolean }

// Whether the last tick that tried this pull request dropped its review at
// this same head: `noteOnce` keeps the last thing it logged of it, as
// `<head> <name>: <why>`, a skip's why starting `skipped,`. Such a drop tends
// to come again at that head (a fork's branch that origin lacks, a clone git
// would show the working copy of), so the review is still made, but quietly:
// otherwise the transcript would say the same drop every tick.
function droppedBefore(c: Ctx, key: string, head: string, name: string): boolean {
  const said = own(c.noted, key)
  return said !== undefined && said.startsWith(`${head} ${name}: `) && !said.startsWith(`${head} ${name}: skipped, `)
}

// What a tick will do with what discovery found, read before any of it is
// reviewed, fetching nothing (as `plan` reads it), so it can say at its start
// how many it will review and why it skips the rest: by why, each repository
// with no clone set named. Each one to review is assessed again as its turn
// comes, since a review before it may have changed what it would do. A skip is
// logged as `consider` logs one.
async function sortOut($: EngineInterface, c: Ctx, cands: Candidate[]): Promise<{ review: ToReview[]; skipped: Map<string, string[]> }> {
  const review: ToReview[] = []
  const skipped = new Map<string, string[]>()
  const skip = (why: string, repo: string) => skipped.set(why, [...(skipped.get(why) ?? []), repo])
  for (const cand of cands) {
    const name = `${cand.repo} #${cand.id}`
    try {
      const a = await assess($, c, cand, true)
      if (!('skip' in a)) {
        review.push({ cand, quiet: droppedBefore(c, keyOf(cand.repo, cand.id), a.head, name) })
        continue
      }
      if (a.noClone) await noteOnce($, c, keyOf(cand.repo, cand.id), await headQuietly($, c, cand), `${name}: skipped, ${a.skip}`)
      skip(unsetClone(c, a, cand.repo) ? NO_CLONE : a.noClone ? 'with no usable clone' : a.skip, cand.repo)
    } catch (err) {
      if (!(err instanceof Discard)) throw err
      await noteOnce($, c, keyOf(cand.repo, cand.id), err.head ?? '', `${name}: ${asText(err)}`)
      skip('that could not be read', cand.repo)
    }
  }
  return { review, skipped }
}

// The tick's first line: how many it will review, and the rest by why.
function startLine(n: number, skipped: Map<string, string[]>): string {
  const total = [...skipped.values()].reduce((m, l) => m + l.length, 0)
  const groups = [...skipped].map(([why, repos]) => `${repos.length} ${why}${why === NO_CLONE ? ` (${[...new Set(repos)].join(', ')})` : ''}`)
  return `${plural(n, 'pull request')} to review${total > 0 ? `; ${total} skipped: ${groups.join(', ')}` : ''}`
}

// Step 1: what a reload, a crash or another session left. An `inflight` is a
// review whose waits were lost: dropped, not counted. A waiting chain of this
// session's, whose PR moved, is withdrawn (only `waiting` can go: an approved
// one is the person's). A waiting chain not in this session's queue (another
// session's that released it as the role left, or this one's after `off`) is
// made again as what it owed (`requeue`). Another session's that it did not
// release is left for a take-over's grace, then discarded as a crash's.
async function recover($: EngineInterface, c: Ctx): Promise<void> {
  // The queue before the state: an outcome is recorded in the state before its
  // item leaves the queue, so an item missing here is never one whose outcome
  // the state does not hold yet.
  const queue = await listQueue($)
  const st = await readState($, c.root, c.org)
  // Taken over a moment ago: the session the role left marks its chains at its
  // next heartbeat, so one it has not marked yet may still be live there.
  const m = await readMarker($, c.root)
  const fresh = m !== null && m.session === c.session && (await $.clock.now()) - m.startedAt < STALE_MS
  for (const [key, e] of Object.entries(st.prs)) {
    const cut = e.inflight
    if (cut === undefined) continue
    await patch($, c, key, (x) => (x?.inflight !== undefined ? without(x, 'inflight') : x))
    // Its agents may still run, with no waiter left to hear them.
    if (typeof cut.round === 'number') await dropRound($, c, e.repo, e.id, cut.round)
    await log($, c, `${e.repo} #${e.id}: a review of ${short(cut.head)} was cut off (a reload or a crash) and is dropped; not counted`)
  }
  for (const [key, e] of Object.entries(st.prs)) {
    const ch = e.chain
    if (ch === undefined || ch.status !== 'waiting') continue
    const mine = ch.session === c.session
    // Taken by the person in a session that lost the role: its outcome is that
    // session's to record, unless it has not for longer than STALE_MS. One its
    // history holds was recorded, and only the state write lost under another
    // session's: what its sink left (a retry.json of what failed again) is
    // still owed, so it is decided as recorded, never resolved as unrecorded.
    if (!mine && ch.taken === true) {
      if ((await $.clock.now()) - (ch.takenAt ?? m?.startedAt ?? 0) > STALE_MS && !(await decidedInHistory($, c, key, e, ch))) await resolveTaken($, c, key, e, ch)
      continue
    }
    const item = mine ? queue.find((i) => i.id === ch.itemId && i.origin?.routine === ROUTINE && i.origin.key === originKey(c.org, e.repo, e.id, ch.round)) : undefined
    try {
      if (!mine && ch.released !== true && fresh) c.busy.set(key, 'its review may still be with the session that held the role, which has not said yet')
      else if (!mine && ch.released !== true) await discardCrashed($, c, key, e, ch)
      else if (item === undefined) await requeue($, c, key, e, ch)
      else if (item.status !== 'waiting') c.busy.set(key, WITH_YOU)
      else await recheck($, c, key, e, ch)
    } catch (err) {
      if (!(err instanceof Discard)) throw err
      c.busy.set(key, `its waiting review could not be checked: ${asText(err)}`)
      await log($, c, `${e.repo} #${e.id}: its waiting review was left as it is: ${asText(err)}`)
    }
  }
}

const WITH_YOU = 'its review is with you: approved, or being sent'

// A chain the person took in a session the role then left, and that session
// never recorded: it closed mid-send, or its sink could not run. Waited on, it
// would hold its pull request for good, as a chain still with the person.
// Past STALE_MS it is taken as decided at its head, which is what the person
// did with it, as far as anyone knows; whatever it posted is on the pull
// request, where the next round reads it. `resolved`: if that session's sink
// runs after all, it still records the chain whole (its history, the comments
// struck for rework, a send to retry). Logged, and told once: the chain is
// decided from then on. A retry chain's retry.json goes with it, as a crash's
// does (`discardCrashed`): it holds what that session was sending, and made
// again it would queue a second time comments that may have posted. The pull
// request sits out the rest of the tick, so `pending` cannot act on a file
// that session's late sink may still be writing.
async function resolveTaken($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef): Promise<void> {
  let did = false
  await patch($, c, key, (x) => {
    const y = x?.chain
    if (x === undefined || y === undefined || y.itemId !== ch.itemId || y.round !== ch.round || y.status !== 'waiting' || y.taken !== true) return x
    did = true
    const chain: ChainRef = { ...y, status: 'decided', resolved: true }
    delete chain.taken
    delete chain.takenAt
    return decidedAt({ ...without(x, 'failedHead'), failures: 0, chain }, ch.head)
  })
  if (!did) return
  c.busy.set(key, 'its review was approved in a session that left PR review, and is taken as decided this tick')
  if (ch.retry === true) await clearFile($, retryPath(c.root, c.org, e.repo, e.id, ch.round))
  await log($, c, `${e.repo} #${e.id}: its review of ${short(ch.head)} (#${ch.itemId}, round ${ch.round}) was taken by the person in a session that left PR review, and never recorded there in ${STALE_MS / 60_000} minutes: taken as decided at that head`)
  await tell($, `PR #${e.id}: review #${ch.itemId}, approved in a session that no longer runs PR review, was never recorded there; taken as decided at ${short(ch.head)}`)
}

// A waiting chain of another session that neither withdrew it nor marked it
// taken, past the grace a take-over gives: that session stopped without
// ending (a crash), and the chain may have been approved and partly sent. It
// is never queued again. The round is discarded, deciding no head, so a fresh
// review reads the pull request's comments and replies as they are now,
// rather than repeating what may have posted. A retry is void with it; the
// rework its round owes (struck comments, which were never to be sent) stays.
async function discardCrashed($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef): Promise<void> {
  const range = await rangeOf($, c.root, c.org, e.repo, e.id, ch.round)
  await clearFile($, retryPath(c.root, c.org, e.repo, e.id, ch.round))
  if (ch.retry !== true) await clearFile($, reworkPath(c.root, c.org, e.repo, e.id, ch.round))
  await patch($, c, key, (x) => (sameChain(x, ch) ? discarded(without(x as PrEntry, 'chain'), ch.head, range) : x))
  await log($, c, `${e.repo} #${e.id}: its review of ${short(ch.head)} waited in a session that stopped without ending (a crash), and may have been approved and partly sent: it is not queued again, and the pull request is reviewed afresh`)
}

// Step 1, after recover: a send to make again, then rework sent back, each
// waiting in a PR's last round (written by the sink of whichever session ran
// the chain, or by a queue-time refusal), before discovery decides anything
// else of that PR. Never beside a chain still with the person. `only`: the
// one pull request a `review <repo> <id>` asked for.
async function pending($: EngineInterface, c: Ctx, only?: string): Promise<void> {
  const st = await readState($, c.root, c.org)
  for (const [key, e] of Object.entries(st.prs)) {
    if ((only !== undefined && key !== only) || c.busy.has(key) || e.inflight !== undefined || e.chain?.status === 'waiting' || e.round < 1) continue
    // Said as it ends only when it came to something (queued, failed): one
    // given up before it started says nothing here, as the log has it.
    let name = `${e.repo} #${e.id}`
    c.outcome = undefined
    try {
      if ((await readJson($, retryPath(c.root, c.org, e.repo, e.id, e.round))) !== null) {
        name += ' (retry)'
        await runRetry($, c.s, c.org, e, c)
      } else if ((await readJson($, reworkPath(c.root, c.org, e.repo, e.id, e.round))) !== null) {
        name += ' (rework)'
        await runRework($, c.s, c.org, e, c)
      }
    } catch (err) {
      if (!(err instanceof Discard)) {
        ended($, c, name, thrown(err))
        throw err
      }
      // Left alone for the rest of the tick too: a fresh review now would
      // orphan what it is owed and start its failures again.
      c.busy.set(key, `what it is owed waits: ${asText(err)}`)
      await noteOnce($, c, key, err.head ?? '', `${e.repo} #${e.id}: what waits for it was left for now: ${asText(err)}`)
      c.outcome = { kind: 'skipped', why: `left for now: ${asText(err)}` }
    }
    if (c.outcome !== undefined) ended($, c, name, c.outcome)
  }
}

async function recheck($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef): Promise<void> {
  const where = await cloneFor($, c, e.repo)
  const head = await headOf($, c, e.repo, e.id, 'clone' in where ? where.clone : c.here)
  if (head === ch.head) return
  // A compare-and-set on `waiting`: of this and the person's press, one wins.
  const gone = await withdrawRoutine($, [ch.itemId])
  if (gone.length === 0) {
    c.busy.set(key, WITH_YOU)
    return
  }
  try {
    $.ui.toast(`review #${e.id} withdrawn: the pull request moved`)
  } catch {
    // The log says it too.
  }
  await patch($, c, key, (x) => (sameChain(x, ch) ? without(x as PrEntry, 'chain') : x))
  await log($, c, `${e.repo} #${e.id}: moved to ${short(head)}, so its review of ${short(ch.head)} was withdrawn`)
}

// A waiting chain released unsent, or dropped from this session's own queue.
// A round's own review is queued again from its `verified.json`. A retry or a
// rework is not: its round's batch holds more than it owed (the comments that
// posted, a summary the reviewer was not asked for). It is made again as what
// it owed: a retry's steps are still in retry.json, which the sink alone
// clears; a rework's items go back to its round's rework.json. `pending` then
// makes exactly that.
async function requeue($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef): Promise<void> {
  if (await decidedInHistory($, c, key, e, ch)) return
  if (ch.retry === true) return dropChain($, c, key, e, ch, 'what it sends again is made again from retry.json')
  const owed = (await rangeOf($, c.root, c.org, e.repo, e.id, ch.round)).rework
  if (owed !== null) {
    await owedAgain($, c.root, c.org, e, ch.round, ch.head, owed)
    // The rework round it took never reached the person: given back.
    await patch($, c, key, (x) =>
      x !== undefined && sameChain(x, ch) ? { ...without(x, 'chain'), reworks: x.reworkHead === ch.head ? Math.max(0, x.reworks - 1) : x.reworks } : x,
    )
    await log($, c, `${e.repo} #${e.id}: its rework of round ${owed.round}, which waited outside this session's queue, is made again from its items`)
    return
  }
  const where = await cloneFor($, c, e.repo)
  if ('why' in where) throw new Discard(where.why)
  const head = await headOf($, c, e.repo, e.id, where.clone)
  if (head !== ch.head) return dropChain($, c, key, e, ch, `the pull request moved to ${short(head)}`)
  const dir = roundDir(c.root, c.org, e.repo, e.id, ch.round)
  const path = `${dir}/verified.json`
  const verified = (await $.fs.exists(path)) ? parseBatch((await $.fs.read(path)) as string) : { error: 'it has no verified.json' }
  if ('error' in verified) return dropChain($, c, key, e, ch, verified.error)
  let title = ''
  try {
    const pr = await readJson($, `${dir}/pr.json`)
    if (isObj(pr) && typeof pr.title === 'string') title = pr.title
  } catch {
    // The title only names the chain.
  }
  const comments = await ask($, c, prReadArgv(c.org, 'comments', e.repo, e.id), where.clone)
  // Decided meanwhile (an outcome recorded by the session that sent it): nothing to queue.
  if (!sameChain(await entryOf($, c, key), ch)) return
  const r: RoundOf = { key, repo: e.repo, id: e.id, title, head, round: ch.round, clone: where.clone }
  const q = await queueRound($, c, r, verified, comments)
  if (!(await recorded($, c, r, q))) throw new Lost(roleLeft(r))
  if (q.offline) throw new Offline('a dry run of its review could not reach the server')
}

// A chain the history holds rows of was decided, whatever the state says: the
// sink writes its rows before its state, and a state write that raced it could
// lose its "decided" (the store's lock now keeps that from happening within
// one process; another session's write still can). Queued again, a review
// that posted would post twice. So it never is: one that sent or was decided
// in any part is decided at its head, as the sink would have recorded it; one
// that sent nothing (every row not run) never reached the server, and is
// dropped. What its decision left (rework, a retry) is in its files, which
// `pending` reads. Its rows are matched by its item: `<session>:<item id>`, and
// the round, so a retry, made in the round of the chain it retries, is not
// taken for that chain.
async function decidedInHistory($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef): Promise<boolean> {
  const rows = (await readHistory($, c.root, c.org, e.repo, e.id)).filter(
    (h) => h.round === ch.round && typeof h.chain === 'string' && h.chain.slice(h.chain.lastIndexOf(':') + 1) === String(ch.itemId),
  )
  if (rows.length === 0) return false
  if (rows.every((h) => h.outcome === 'notrun')) {
    await dropChain($, c, key, e, ch, 'its history says it sent nothing')
    return true
  }
  const dismissed = rows.some((h) => h.outcome === 'dismissed')
  await patch($, c, key, (x) => {
    if (!sameChain(x, ch)) return x
    const out = decidedAt({ ...without(x as PrEntry, 'failedHead'), failures: 0, chain: { ...ch, status: 'decided' } }, ch.head)
    delete out.chain?.taken
    delete out.chain?.released
    return dismissed ? { ...out, dismissedHead: ch.head } : out
  })
  await log($, c, `${e.repo} #${e.id}: its review of ${short(ch.head)} (#${ch.itemId}, round ${ch.round}) is in its history as decided, so it is taken as decided at that head and never queued again`)
  return true
}

// A waiting chain that cannot be queued again is dropped: the round never
// reached the person, so the PR is decided afresh from its decided head.
async function dropChain($: EngineInterface, c: Ctx, key: string, e: PrEntry, ch: ChainRef, why: string): Promise<void> {
  await patch($, c, key, (x) => (sameChain(x, ch) ? without(x as PrEntry, 'chain') : x))
  await log($, c, `${e.repo} #${e.id}: its review of ${short(ch.head)}, which waited outside this session's queue, is dropped: ${why}`)
}

// The `k`th of the tick's `n` pull requests to review, said as it starts and
// as it ends.
async function consider($: EngineInterface, c: Ctx, cand: Candidate, asked: boolean): Promise<void> {
  const name = `${cand.repo} #${cand.id}`
  if (!c.pass.quiet) say($, c, `reviewing ${name} (${c.pass.k} of ${c.pass.n})`)
  c.outcome = undefined
  try {
    const a = await assess($, c, cand, false)
    if ('skip' in a) {
      if (a.noClone) await noteOnce($, c, keyOf(cand.repo, cand.id), await headQuietly($, c, cand), `${name}: skipped, ${a.skip}`)
      if (asked) await tell($, `PR #${cand.id}: not reviewed: ${oneLine(a.skip)}`)
      ended($, c, name, { kind: 'skipped', why: a.skip })
      return
    }
    await review($, c, cand, a)
  } catch (err) {
    if (!(err instanceof Discard)) {
      ended($, c, name, thrown(err))
      throw err
    }
    await noteOnce($, c, keyOf(cand.repo, cand.id), err.head ?? '', `${name}: ${asText(err)}`)
    if (asked) await tell($, `PR #${cand.id}: not reviewed: ${oneLine(asText(err))}`)
    ended($, c, name, { kind: 'dropped', why: asText(err) })
    return
  }
  // Set by `recorded`, or by `settle` for a round that failed or was dropped.
  if (c.outcome !== undefined) ended($, c, name, c.outcome)
}

// The head of a pull request that is not reviewed, only so its skip is
// logged once per head; nothing about the tick turns on it.
async function headQuietly($: EngineInterface, c: Ctx, cand: Candidate): Promise<string> {
  const r = await readField($, c.bin, prArgv(c.org, cand.repo, cand.id), c.here, 'source.commit')
  return 'value' in r ? r.value : ''
}

// Steps 2-3: the head, the clone, the facts, the decision. `dry` (status)
// fetches nothing and changes nothing, so a moved head's ancestry is guessed.
async function assess($: EngineInterface, c: Ctx, cand: Candidate, dry: boolean): Promise<Assessed> {
  const key = keyOf(cand.repo, cand.id)
  const busy = c.busy.get(key)
  if (busy !== undefined) return { skip: busy }
  const where = await cloneFor($, c, cand.repo)
  if ('why' in where) return { skip: where.why, noClone: true }
  const head = await headOf($, c, cand.repo, cand.id, where.clone)
  const e = await entryOf($, c, key)
  if (e?.inflight !== undefined) return { skip: 'a review of it is under way' }
  const reworkPending = await reworkPendingOf($, c, e)
  // A skip that no fact can turn into a review costs no fetch and no read.
  const ceiling = decideMode(e, head, { reworkPending, ancestor: true, newReplies: true })
  if ('skip' in ceiling) return { skip: ceiling.skip }
  const facts: { ancestor?: boolean; newReplies?: boolean; reworkPending: boolean } = { reworkPending }
  let pr: Pr | undefined
  let guessed = false
  if (e?.decidedHead !== undefined && e.decidedHead !== head) {
    if (dry) {
      facts.ancestor = true
      guessed = true
    } else {
      // The ancestry needs the new head in the clone.
      pr = await fetchPr($, c, cand, where.clone, head)
      facts.ancestor = await isAncestor($, where.clone, e.decidedHead, head)
    }
  }
  if (e?.decidedHead === head && e.cursor !== undefined && !reworkPending && e.chain?.status !== 'waiting') {
    const comments = await ask($, c, prReadArgv(c.org, 'comments', cand.repo, cand.id), where.clone)
    facts.newReplies = newRepliesInMyThreads(comments, await meOf($, c), e.cursor)
  }
  const plan = decideMode(e, head, facts)
  if ('skip' in plan) return { skip: plan.skip }
  return { clone: where.clone, head, entry: e, plan, pr, guessed: guessed && plan.mode === 'delta' }
}

// Step 4: the PR's own branches, named by its JSON, into remote-tracking refs
// of the clone (never its branches, never its working copy), and the fetched
// commit checked against the head antler reported.
async function fetchPr($: EngineInterface, c: Ctx, cand: Candidate, clone: string, head: string): Promise<Pr> {
  const json = await ask($, c, prArgv(c.org, cand.repo, cand.id), clone)
  const src = isObj(json) ? json.source : undefined
  if (!isObj(src) || src.commit !== head) throw new Discard('it moved while it was read; the next tick reviews it')
  const source = branchOf(src)
  const target = branchOf(isObj(json) ? json.target : undefined)
  if (source === null || target === null) throw new Discard('its branches have names a fetch cannot carry', head)
  // A fork's branch is not on origin: that fetch fails, and the PR is skipped.
  const f = await gitFetch($, clone, fetchSpecs(target, source, cand.id))
  if ('error' in f) throw f.offline ? new Offline(f.error) : new Discard(`git fetch failed: ${f.error}`, head)
  const got = await gitRead($, clone, ['rev-parse', `refs/remotes/pr/${cand.id}`])
  if ('error' in got && got.offline) throw new Offline(got.error)
  const at = 'error' in got || got.exitCode !== 0 ? '' : got.out.trim()
  if (at !== head) throw new Discard(`its branch was fetched at ${short(at) || 'nothing'}, not ${short(head)}: it moved, and the next tick reviews it`)
  return { json, title: isObj(json) && typeof json.title === 'string' ? json.title : cand.title, source, target }
}

// The next round's number: one past the last recorded, and past any folder
// already there (a round dropped, or a state lost), so a round never finds
// another's files.
export async function freshRound($: EngineInterface, c: Ctx, repo: string, id: string, e: PrEntry | undefined): Promise<number> {
  let n = (e?.round ?? 0) + 1
  while (await $.fs.exists(roundDir(c.root, c.org, repo, id, n))) n += 1
  return n
}

// Steps 4-8 for one pull request.
async function review($: EngineInterface, c: Ctx, cand: Candidate, a: Extract<Assessed, { clone: string }>): Promise<void> {
  const { clone, head, plan } = a
  const key = keyOf(cand.repo, cand.id)
  // Asked before the round starts: a login antler cannot give is the tick's
  // problem, never a failure of this pull request.
  await meOf($, c)
  const pr = a.pr ?? (await fetchPr($, c, cand, clone, head))
  const n = await freshRound($, c, cand.repo, cand.id, a.entry)
  // Written first: the folder is this round's from now on.
  await writeJson($, `${roundDir(c.root, c.org, cand.repo, cand.id, n)}/pr.json`, pr.json)
  const run: Run = { key, repo: cand.repo, id: cand.id, head, round: n, startedAt: await $.clock.now(), ended: [] }
  await patch($, c, key, (x) => ({ ...(x ?? blank(cand.repo, cand.id)), inflight: { head, mode: plan.mode, startedAt: run.startedAt, round: n } }))
  const place = c.pass.quiet ? {} : { k: c.pass.k, n: c.pass.n }
  await noteTick($, { current: { repo: cand.repo, id: cand.id, mode: plan.mode, ...place } })
  const from = await spent($)
  let offline = false
  let kept = true
  try {
    // A replies round owes the replies since the cursor before it (a redo's,
    // the round it replaces had); its own is recorded for the next decision.
    const since = plan.mode !== 'replies' ? undefined : a.entry?.redo?.head === head && a.entry.redo.cursor !== undefined ? a.entry.redo.cursor : a.entry?.cursor
    const prep = await prepare($, c, run, plan, pr, clone, since)
    const verified = await reviewAndVerify($, c, run, plan, prep, clone)
    const r: RoundOf = { key, repo: cand.repo, id: cand.id, title: pr.title, head, round: n, clone, run }
    const q = await queueRound($, c, r, verified, prep.comments)
    kept = await recorded($, c, r, q, { review: { cursor: prep.cursor, mode: plan.mode } })
    offline = q.offline
  } catch (err) {
    await settle($, c, run, err)
    if (err instanceof Failed || err instanceof Discard) return
    throw err
  } finally {
    await noteTick($, { current: null })
    await noteCost($, c, run, from)
  }
  // A chain the person took while a dry run found the server unreachable
  // is recorded as theirs, and then the tick stops; so does one queued as the
  // role left, once it is withdrawn or marked.
  if (!kept) throw new Lost(roleLeft({ repo: cand.repo, id: cand.id }))
  if (offline) throw new Offline('a dry run of its review could not reach the server')
}

// Step 5: the round's inputs.
async function prepare($: EngineInterface, c: Ctx, run: Run, plan: Review, pr: Pr, clone: string, since?: string): Promise<Prepared> {
  const dir = roundDir(c.root, c.org, run.repo, run.id, run.round)
  // Taken before anything else is read, so a reply posted from here on is
  // after it and starts the next round.
  const cursor = await cursorOf($, c, run, clone)
  const comments = await ask($, c, prReadArgv(c.org, 'comments', run.repo, run.id), clone)
  const overlap = await overlapOf($, c, run.repo, run.id)
  const target = `refs/remotes/origin/${pr.target}`
  const base = (await gitText($, clone, ['merge-base', target, run.head])).trim()
  if (!isSha(base)) throw new Discard(`no merge base of ${short(run.head)} and ${pr.target}`, run.head)
  const files = linesOf(await gitText($, clone, [...DIFF, '--name-only', base, run.head]))
  const range: Record<string, unknown> = { pr: run.id, repo: run.repo, head: run.head, base, mode: plan.mode, cursor: since ?? cursor, files, overlap }
  if (plan.mode === 'delta' && plan.prevHead !== undefined) {
    // The PR's net patch before and after, each against its own base, so the
    // target branch's own changes in between drop out of the interdiff.
    const prevBase = (await gitText($, clone, ['merge-base', target, plan.prevHead])).trim()
    if (!isSha(prevBase)) throw new Discard(`no merge base of ${short(plan.prevHead)} and ${pr.target}`, run.head)
    await writeText($, `${dir}/old.patch`, await gitText($, clone, [...DIFF, prevBase, plan.prevHead]))
    await writeText($, `${dir}/new.patch`, await gitText($, clone, [...DIFF, base, run.head]))
    await writeText($, `${dir}/interdiff.patch`, await interdiff($, dir, 'old.patch', 'new.patch'))
    range.prevHead = plan.prevHead
    range.prevBase = prevBase
  }
  await writeJson($, `${dir}/range.json`, range)
  await writeJson($, `${dir}/comments.json`, comments)
  return { cursor, comments, base }
}

// The latest activity on the PR; a host with no activity feed gives the
// round's own start.
async function cursorOf($: EngineInterface, c: Ctx, run: Run, clone: string): Promise<string> {
  let act: unknown = null
  try {
    act = await ask($, c, prReadArgv(c.org, 'activity', run.repo, run.id), clone)
  } catch (err) {
    if (!(err instanceof Discard)) throw err
  }
  let best: string | undefined
  let bestAt = -Infinity
  for (const ev of isObj(act) && Array.isArray(act.events) ? act.events : []) {
    const when = isObj(ev) && typeof ev.when === 'string' ? ev.when : undefined
    const t = when === undefined ? NaN : Date.parse(when)
    if (!Number.isNaN(t) && t > bestAt) {
      best = when
      bestAt = t
    }
  }
  return best ?? new Date(run.startedAt).toISOString()
}

// Why a clone whose git directory finds a working tree is refused.
export const NAMES_WORK_TREE = 'git config names a working tree (core.worktree, as a submodule checkout\'s does), which would show the review agents uncommitted work'

// The working tree git finds from a clone's git directory, where the review
// agents run: '' for a plain clone or a linked worktree, whose git directory
// git says is in no working tree (exit 128 since git 2.25; an empty answer
// before it), and the path when the clone's config names one (`core.worktree`,
// as every submodule checkout's does). There a revision-less read would show
// the agents uncommitted work.
export async function workTreeFrom($: EngineInterface, gitDir: string): Promise<{ workTree: string } | ReadErr> {
  const r = await gitRead($, gitDir, ['rev-parse', '--show-toplevel'])
  if ('error' in r) return r
  return { workTree: r.exitCode === 0 ? r.out.trim() : '' }
}

// What a round's agents are given: the prompt's values, and the folders the
// gate lets them read. `mode` and `base` are the review's, whatever the round.
// `gitDir`: the clone's git directory, where the agents run.
export type RoundGate = { vars: Record<string, string>; readRoots: string[]; dir: string; notes: string; gitDir: string }

export async function roundGate($: EngineInterface, c: Ctx, run: Run, clone: string, mode: string, base: string): Promise<RoundGate> {
  const dir = roundDir(c.root, c.org, run.repo, run.id, run.round)
  const pDir = prDir(c.root, c.org, run.repo, run.id)
  const sDir = sharedDir(c.root, c.org)
  const notes = notesPath(c.root, c.org, run.repo, run.id)
  const memory = await existing($, memoryRoots(clone, c.home))
  const readRoots = [pDir, sDir, ...memory, ...(await skillRoots($, c))]
  // A linked worktree's is under its main clone's `.git/worktrees/`; either
  // way git finds the repository from there, with no working copy.
  const gitDir = (await gitText($, clone, ['rev-parse', '--absolute-git-dir'])).trim()
  if (!gitDir.startsWith('/') || gitDir.includes('\n')) throw new Discard(`its clone's git directory could not be found: ${JSON.stringify(gitDir)}`, run.head)
  // Unless the clone's git config names its working tree: then git finds the
  // working copy from there too (`workTreeFrom`).
  const top = await workTreeFrom($, gitDir)
  if ('error' in top) {
    if (top.offline) throw new Offline(top.error)
    throw new Discard(`whether its clone's git directory has a working tree could not be read: ${top.error}`, run.head)
  }
  if (top.workTree !== '') throw new Discard(`its clone's ${NAMES_WORK_TREE}: set a plain clone in the review clones setting`, run.head)
  const vars: Record<string, string> = {
    repo: run.repo, id: run.id, me: await meOf($, c), org: c.org, mode, round: String(run.round),
    roundDir: dir, prDir: pDir, sharedDir: sDir, notesFile: notes, memoryDirs: memory.length > 0 ? memory.join(', ') : 'none',
    head: run.head, base,
  }
  return { vars, readRoots, dir, notes, gitDir }
}

// What the gate holds a round's reviewer to: its batch and its PR's notes.
export function reviewerGate(g: RoundGate, clone: string): GateCtx {
  return { clone, gitDir: g.gitDir, readRoots: g.readRoots, writeFiles: [`${g.dir}/batch.json`, g.notes], writeDir: '' }
}

// Step 6: the reviewer, then the verifier, each a fresh agent in the clone's
// git directory, each held by the gate to its own files, the head checked
// after each.
async function reviewAndVerify($: EngineInterface, c: Ctx, run: Run, plan: Review, prep: Prepared, clone: string): Promise<Batch> {
  const g = await roundGate($, c, run, clone, plan.mode, prep.base)
  run.reviewer = await agent($, run, REVIEWER, fillPrompt(await readPrompt($, REVIEWER), g.vars), reviewerGate(g, clone))
  await batchAt($, `${g.dir}/batch.json`, 'the reviewer')
  await checkpoint($, c, run, clone)
  return verify($, c, run, g, clone)
}

// Step 7: a fresh verifier on the round's batch, the head checked after it.
// `note`: what its prompt adds (a rework says what the draft replaces).
export async function verify($: EngineInterface, c: Ctx, run: Run, g: RoundGate, clone: string, note = ''): Promise<Batch> {
  // Only the verifier writes it, so one there already is not its answer.
  if (await $.fs.exists(`${g.dir}/verified.json`)) throw new Failed('a verified.json was there before the verifier started')
  const verifierCtx: GateCtx = { clone, gitDir: g.gitDir, readRoots: g.readRoots, writeFiles: [`${g.dir}/verified.json`], writeDir: '' }
  const prompt = fillPrompt(await readPrompt($, VERIFIER), g.vars)
  await agent($, run, VERIFIER, note === '' ? prompt : `${prompt}\n\n${note}`, verifierCtx)
  const verified = await batchAt($, `${g.dir}/verified.json`, 'the verifier')
  await checkpoint($, c, run, clone)
  return verified
}

// A fresh agent in the clone's git directory (`ctx.gitDir`).
export async function agent($: EngineInterface, run: Run, type: string, prompt: string, ctx: GateCtx): Promise<string> {
  const who = type === REVIEWER ? 'the reviewer' : 'the verifier'
  const r = await spawnAndWait($, type, prompt, ctx.gitDir, ctx, AGENT_TIMEOUT_MS)
  if ('error' in r) {
    // One that never started (refused, unregistered) is the tick's problem;
    // one that started and gave no answer in time is the agent's outcome.
    if (r.agentId === undefined) throw new Error(`${who} could not be started: ${r.error}`)
    throw new Failed(`${who} gave no answer: ${r.error}`)
  }
  run.ended.push(r.agentId)
  await noteRan($, run, type === REVIEWER ? 'reviewer' : 'verifier', r.agentId)
  if (r.reason !== 'answer') throw new Failed(`${who}'s turn ended with ${r.reason}`)
  return r.agentId
}

// The model and effort an agent of the round ran at, when the engine says.
export async function noteRan($: EngineInterface, run: Run, role: 'reviewer' | 'verifier', agentId: string): Promise<void> {
  const ran = await ranOf($, agentId)
  if (ran !== undefined) run.ran = { ...run.ran, [role]: ran }
}

// What the session has cost so far by `/cost`, or undefined where the
// engine keeps no ledger (or cannot be asked).
export async function spent($: EngineInterface): Promise<number | undefined> {
  try {
    const usd = (await $.session.usage()).cost?.usd
    return typeof usd === 'number' && Number.isFinite(usd) ? usd : undefined
  } catch {
    return undefined
  }
}

// The rounds' costs kept per pull request: enough for today's total.
const COSTS_KEPT = 20

// A round's cost, the session's spending across it (`from`, taken as it
// began), kept on its pull request for `status`: whatever else the session
// spent meanwhile is in it, so it is only an estimate. Bookkeeping: it
// never stops a tick, and costs nothing where the engine gives no usage.
export async function noteCost($: EngineInterface, c: Ctx, run: Run, from: number | undefined): Promise<void> {
  if (from === undefined) return
  try {
    const to = await spent($)
    if (to === undefined) return
    // To the millionth of a dollar: a difference of two sums carries float noise.
    const cost = { at: await $.clock.now(), usd: Math.max(0, Math.round((to - from) * 1e6) / 1e6), round: run.round }
    await patch($, c, run.key, (x) => (x === undefined ? x : { ...x, costs: [...(x.costs ?? []), cost].slice(-COSTS_KEPT) }))
  } catch (err) {
    await log($, c, `${run.repo} #${run.id}: the cost of round ${run.round} could not be kept: ${asText(err)}`)
  }
}

export async function batchAt($: EngineInterface, path: string, who: string): Promise<Batch> {
  const name = path.slice(path.lastIndexOf('/') + 1)
  if (!(await $.fs.exists(path))) throw new Failed(`${who} wrote no ${name}`)
  const b = parseBatch((await $.fs.read(path)) as string)
  if ('error' in b) throw new Failed(`${who}'s ${name}: ${b.error}`)
  return b
}

// The round is still this run's, and the PR still at the head it reviewed.
export async function checkpoint($: EngineInterface, c: Ctx, run: Run, clone: string): Promise<void> {
  if (!owns(await entryOf($, c, run.key), run)) {
    throw new Lost(`${run.repo} #${run.id}: its review of ${short(run.head)} is no longer this run's (a reload started another), so this run stops`)
  }
  const head = await headOf($, c, run.repo, run.id, clone)
  if (head !== run.head) throw new Discard(`moved to ${short(head)} during its review of ${short(run.head)}; the round is dropped, and the next tick reviews the new head`)
}

// Roots of the threads the person started, and of those resolved.
function threadsOf(comments: unknown, me: string): { mine: Set<string>; resolved: Set<string> } {
  const mine = new Set<string>()
  const resolved = new Set<string>()
  for (const t of threadList(comments)) {
    if (!isObj(t) || (typeof t.id !== 'number' && typeof t.id !== 'string')) continue
    const id = String(t.id)
    if (isObj(t.author) && t.author.name === me) mine.add(id)
    if (t.resolved === true) resolved.add(id)
  }
  return { mine, resolved }
}

function refusalText(x: Refusal): string {
  return (x.preview ? `${x.why}\n${x.preview}` : x.why).slice(0, 2000)
}

// Step 8: the chain built from the batch (`steps.json` beside it, mapping each
// entry to its finding), the head checked and the role checked, then queued.
// A step whose dry run refuses it is left out and goes back for rework; one
// that takes a step of its own group with it (a refused reply with its resolve
// queued) has the chain queued again without the whole group. A refused dry
// run is the reviewer's only once the head, read again, is still the one
// reviewed (`whyRefused`): a server out of reach makes the tick offline, a
// head that moved or cannot be read drops the round, and either way nothing
// stays queued.
// `only`: the steps to queue, by finding and role (a send made again queues
// only what did not go); unset, every step of the batch.
export async function queueRound($: EngineInterface, c: Ctx, r: RoundOf, verified: Batch, comments: unknown, only?: (ref: StepRef) => boolean): Promise<Queued> {
  const threads = threadsOf(comments, await meOf($, c))
  const batch = withMergeOrder(verified)
  let { entries, refs } = chainEntries(batch, { org: c.org, repo: r.repo, id: r.id, myThreads: threads.mine, resolvedThreads: threads.resolved })
  if (only !== undefined) {
    const keep = refs.map((_, i) => i).filter((i) => only(refs[i]!))
    entries = keep.map((i) => entries[i]!)
    refs = keep.map((i, k) => ({ ...refs[i]!, entry: k }))
  }
  const dir = roundDir(c.root, c.org, r.repo, r.id, r.round)
  const preflight = { argv: prArgv(c.org, r.repo, r.id), field: 'source.commit', expect: r.head }
  const why = `PR review of ${r.repo} #${r.id} at ${short(r.head)}${r.title ? `: ${r.title}` : ''}`
  const rework: Rework[] = []
  const add = (refused: Refusal[], at: StepRef[]) => {
    for (const x of refused) {
      const finding = at[x.index]?.finding
      if (finding !== undefined && !rework.some((w) => w.finding === finding)) rework.push({ finding, reason: refusalText(x) })
    }
  }
  for (let attempt = 0; ; attempt++) {
    await writeJson($, `${dir}/steps.json`, refs)
    if (r.run !== undefined) await checkpoint($, c, r.run, r.clone)
    else if ((await headOf($, c, r.repo, r.id, r.clone)) !== r.head) throw new Discard('it moved before its review could be queued again')
    if (!(await holdsRole($, c))) throw new Lost(`${r.repo} #${r.id}: PR review left this session before its review was queued, so nothing was queued`)
    const these = entries
    const count = (kept: readonly number[]) => `review #${r.id} · ${kept.filter((i) => these[i]?.tool === COMMENT).length}`
    const origin = { routine: ROUTINE, key: originKey(c.org, r.repo, r.id, r.round), label: count(these.map((_, i) => i)) }
    // The strip counts the comments queued, a refused one left out.
    const q = await queueRoutineChain($, origin, entries, { why, cwd: r.clone, preflight, label: count })
    const not = q.refused.some((x) => x.preview !== undefined) ? await whyRefused($, c, r) : null
    if (not !== null) {
      if (q.item === null || (await withdrawRoutine($, [q.item.id])).length > 0) throw not
      // The person took it first: theirs now, and recorded, so no tick queues a
      // second; its preflight finds a head that moved before anything is sent.
      return { item: q.item, rework: [], entries, refs, batch, offline: not instanceof Offline }
    }
    add(q.refused, refs)
    const refused = new Set(q.refused.map((x) => x.index))
    const torn = new Set(q.refused.map((x) => entries[x.index]?.group).filter((g): g is number => g !== undefined))
    const tornQueued = (q.item?.steps ?? []).some((st) => {
      const g = st.entry === undefined ? undefined : entries[st.entry]?.group
      return g !== undefined && torn.has(g)
    })
    if (q.item === null || !tornQueued || attempt > 0) return { item: q.item, rework, entries, refs, batch, offline: false }
    if ((await withdrawRoutine($, [q.item.id])).length === 0) return { item: q.item, rework, entries, refs, batch, offline: false }
    const keep = entries.map((_, i) => i).filter((i) => !refused.has(i) && !torn.has(entries[i]!.group ?? -1))
    refs = keep.map((i, k) => ({ ...refs[i]!, entry: k }))
    entries = keep.map((i) => entries[i]!)
  }
}

// Why a dry run refused a step, when it was not the reviewer's doing: the
// refusal's own text is never read for it, since it carries the pull request's
// paths, line numbers and number, which can spell anything. The head read,
// made again now, says it: a server out of reach (Offline), a head that moved
// or could not be read (Discard, counted against nothing). Null: the server
// answered with the head reviewed, so the refusal is the reviewer's mistake on
// the right version.
async function whyRefused($: EngineInterface, c: Ctx, r: RoundOf): Promise<Offline | Discard | null> {
  const now = await readField($, c.bin, prArgv(c.org, r.repo, r.id), r.clone, 'source.commit')
  if ('error' in now) {
    return now.offline
      ? new Offline(`a dry run of its review was refused, and the server could not be reached: ${now.error}`)
      : new Discard(`a dry run of its review was refused, and its head could not be read to tell why: ${now.error}`, r.head)
  }
  if (now.value !== r.head) return new Discard(`moved to ${short(now.value)} while its review of ${short(r.head)} was queued; nothing was queued, and the next tick reviews the new head`, r.head)
  return null
}

// What a round queued for: a review of its own (`review`, with the cursor and
// mode it took), a rework of an earlier round (`rework`, that round), a send
// made again (`retry`), or, none of these, a chain another session left,
// queued again from its `verified.json`.
export type Recorded = { review?: { cursor: string; mode: Mode }; rework?: number; retry?: true }

export const roleLeft = (r: { repo: string; id: string }) => `${r.repo} #${r.id}: PR review left this session while its review was queued, so it was withdrawn or marked for the next orchestrator`

// Step 9: what was queued is recorded, and the person told. A finding the
// server refused counts one failure on the head, as an agent's failure does
// (the reviewer wrote it for this very version); its second ends the head.
// False: the role left this session while the chain was queued, so the chain
// was withdrawn (or, the person having taken it, marked theirs) and the
// person is not told of it; the caller stops the tick (`Lost`) once its own
// bookkeeping is done.
export async function recorded($: EngineInterface, c: Ctx, r: RoundOf, q: Queued, as: Recorded = {}): Promise<boolean> {
  const name = `${r.repo} #${r.id}`
  // Nothing to raise and nothing refused: the round is decided at once.
  const decided = q.item === null && q.rework.length === 0
  const chain: ChainRef | undefined =
    q.item !== null ? { itemId: q.item.id, session: c.session, status: 'waiting', head: r.head, round: r.round, ...(as.retry ? { retry: true as const } : {}) } : undefined
  let before: PrEntry | undefined
  let after: PrEntry | undefined
  try {
    if (q.rework.length > 0) {
      const items = q.rework.map((w) => ({ finding: w.finding, reason: w.reason, why: 'refused' as const }))
      await addRework($, reworkPath(c.root, c.org, r.repo, r.id, r.round), r.head, r.round, items)
    }
    after = await patch($, c, r.key, (x) => {
      before = x
      let e = without(x ?? blank(r.repo, r.id), 'chain')
      if (as.review !== undefined) {
        // The head's failures start again only with a new head, or once the
        // person decides a round (the sink): a round that replaces a discarded
        // one on the same head keeps them, so a loop of diff errors ends.
        e = { ...without(e, 'inflight', 'redo'), round: r.round, cursor: as.review.cursor, mode: as.review.mode }
        if (e.failedHead !== r.head) e = { ...without(e, 'failedHead'), failures: 0 }
        if (r.run?.reviewer !== undefined) e.agentId = r.run.reviewer
        if (r.run?.ran !== undefined) e.ran = r.run.ran
      }
      if (as.rework !== undefined) {
        // A rework round counts against the head it was made on.
        e = { ...without(e, 'inflight'), round: r.round, reworks: (e.reworkHead === r.head ? e.reworks : 0) + 1, reworkHead: r.head }
        if (r.run?.reviewer !== undefined) e.agentId = r.run.reviewer
        if (r.run?.ran !== undefined) e.ran = r.run.ran
      }
      if (q.rework.length > 0) e = { ...e, failures: (e.failedHead === r.head ? e.failures : 0) + 1, failedHead: r.head }
      if (chain !== undefined) e.chain = chain
      return decided ? decidedAt(e, r.head) : e
    })
  } catch (err) {
    // A chain no state names would be queued a second time by the next tick:
    // it leaves the queue unless the person has taken it already.
    if (q.item !== null) {
      const gone = (await withdrawRoutine($, [q.item.id])).length > 0
      await log($, c, `${name}: its review could not be recorded, so #${q.item.id} ${gone ? 'was withdrawn' : 'stays, the person having taken it'}: ${asText(err)}`)
    }
    throw err
  }
  if (r.run !== undefined) {
    // The verifier is never woken again, nor the reviewer of the round this one replaces.
    const old = before?.agentId !== undefined && before.agentId !== r.run.reviewer ? [before.agentId] : []
    await pruneAgents($, c, [...r.run.ended.filter((a) => a !== r.run?.reviewer), ...old])
    try {
      await pinReviewed($, r.clone, r.id, r.head)
    } catch (err) {
      await log($, c, `${name}: ${short(r.head)} could not be kept as refs/pr-review/${r.id}: ${asText(err)}`)
    }
  }
  // The role may have left while the chain was queued: `stop` withdraws and
  // marks only what the queue and the state held when it ran, which may have
  // been before this chain was in either. Asked after the record, so whichever
  // ran last sees the chain.
  if (chain !== undefined && !(await holdsRole($, c))) {
    await leftWith($, c, r, chain)
    return false
  }
  const steps = q.item?.steps ?? []
  const comments = steps.filter((st) => st.entry !== undefined && q.entries[st.entry]?.tool === COMMENT).length
  const found = new Set(steps.map((st) => (st.entry === undefined ? undefined : q.refs[st.entry]?.finding)).filter((f): f is number => typeof f === 'number'))
  const blockers = [...found].filter((f) => q.batch.findings[f]?.tag === 'blocker' && q.batch.findings[f]?.side === false).length
  const how =
    as.review !== undefined ? `reviewed at ${short(r.head)} (${as.review.mode}), round ${r.round}`
    : as.rework !== undefined ? `round ${as.rework} reworked at ${short(r.head)}, round ${r.round}`
    : as.retry ? `what did not send of round ${r.round} queued again at ${short(r.head)}`
    : `queued again from round ${r.round} at ${short(r.head)}`
  if (q.item !== null) {
    c.outcome = { kind: 'queued', comments }
    await log($, c, `${name}: ${how}: ${plural(comments, 'comment')} waiting as #${q.item.id}${q.rework.length > 0 ? `, ${q.rework.length} refused and sent back` : ''}`)
    await tell($, `PR #${r.id}: ${plural(comments, 'comment')} waiting (${plural(blockers, 'blocker')})`)
  } else if (decided) {
    c.outcome = { kind: 'nothing' }
    await log($, c, `${name}: ${how}: nothing to raise`)
    await tell($, `PR #${r.id}: reviewed, nothing to raise`)
  } else {
    c.outcome = { kind: 'refused' }
    await log($, c, `${name}: ${how}: every comment was refused and sent back`)
  }
  // Skipped until a push only once nothing of it waits: deciding a chain
  // still waiting starts the head's count again.
  if (q.item === null && q.rework.length > 0 && after?.failures === MAX_FAILURES && after.failedHead === r.head) {
    await tell($, `PR #${r.id}: review failed twice, skipped until a new push`)
  }
  return true
}

// A chain recorded waiting under this session after the role left it: done
// for it here as `stop` does for the rest. Withdrawn, it is `released`, so the
// next orchestrator queues it again; one the person took first (a press holds
// it, or it is approved) stays in this queue, `taken`, theirs, recorded by
// this session's sink. One `stop` already marked is left as it marked it.
async function leftWith($: EngineInterface, c: Ctx, r: RoundOf, ch: ChainRef): Promise<void> {
  const gone = (await withdrawRoutine($, [ch.itemId])).length > 0
  const held = !gone && (await listQueue($)).some((i) => i.id === ch.itemId && i.origin?.routine === ROUTINE)
  const at = await $.clock.now()
  await patch($, c, r.key, (x) =>
    sameChain(x, ch) && x?.chain?.taken !== true && x?.chain?.released !== true
      ? { ...(x as PrEntry), chain: { ...ch, ...(held ? { taken: true as const, takenAt: at } : { released: true as const }) } }
      : x,
  )
  await log($, c, `${roleLeft(r)}: #${ch.itemId} ${held ? 'stays, the person having taken it' : 'was withdrawn, for the next orchestrator to queue again'}`)
}

// A round that ended early. Every agent of its round is let go by the gate;
// its `inflight` is cleared if it is still this run's; a failure is counted on
// its head, and the second one on a head is told once.
export async function settle($: EngineInterface, c: Ctx, run: Run, err: unknown): Promise<void> {
  const name = `${run.repo} #${run.id}`
  // Every agent of the round, the one that gave no answer in time included.
  await dropRound($, c, run.repo, run.id, run.round)
  if (err instanceof Failed) c.outcome = { kind: 'failed', why: asText(err) }
  if (err instanceof Discard) c.outcome = { kind: 'dropped', why: asText(err) }
  if (err instanceof Failed) {
    let counted = false
    const e = await patch($, c, run.key, (x) => {
      if (!owns(x, run)) return x
      counted = true
      const prior = x?.failedHead === run.head ? (x?.failures ?? 0) : 0
      return { ...without(x as PrEntry, 'inflight'), failures: prior + 1, failedHead: run.head }
    })
    if (!counted || e === undefined) return
    await log($, c, `${name}: its review of ${short(run.head)} failed (${e.failures} of ${MAX_FAILURES}): ${asText(err)}`)
    if (e.failures === MAX_FAILURES) await tell($, `PR #${run.id}: review failed twice, skipped until a new push`)
    return
  }
  await patch($, c, run.key, (x) => (owns(x, run) ? without(x as PrEntry, 'inflight') : x))
  // Offline, Lost and the tick's own problems are logged once, by the tick.
  if (err instanceof Discard) await noteOnce($, c, run.key, err.head ?? run.head, `${name}: ${asText(err)}`)
}

// --- the overlap ---------------------------------------------------------

async function overlapOf($: EngineInterface, c: Ctx, repo: string, id: string): Promise<OverlapRow[]> {
  if (c.overlap === undefined) c.overlap = await computeOverlap($, c)
  return own(c.overlap, keyOf(repo, id)) ?? []
}

function openPr(repo: string, p: unknown): OpenPr | null {
  if (!isObj(p) || (typeof p.id !== 'number' && typeof p.id !== 'string') || !/^\d+$/.test(String(p.id))) return null
  const source = branchOf(p.source)
  const target = branchOf(p.target)
  if (source === null || target === null) return null
  return { repo, id: String(p.id), title: typeof p.title === 'string' ? p.title : '', source, target }
}

// `shared/overlap.json`: for each open PR in a repository with a clone, the
// other open PRs there that change a file it changes. Written once per tick
// that reviews, and the notes of PRs no longer open are pruned. Advisory: a
// failure other than an unreachable server leaves it out of the round.
async function computeOverlap($: EngineInterface, c: Ctx): Promise<Record<string, OverlapRow[]>> {
  let listing: unknown
  try {
    listing = await ask($, c, ['antler', 'pr', 'list', '--state', 'open', '--limit', String(OPEN_LIMIT), '--for', c.org, '--json'], c.here)
  } catch (err) {
    if (!(err instanceof Discard)) throw err
    await log($, c, `the open pull requests' overlap was not worked out: ${asText(err)}`)
    return {}
  }
  const changed = new Map<string, { pr: OpenPr; files: Set<string> }>()
  const open = new Set<string>()
  const complete: string[] = []
  for (const [repo, list] of Object.entries(isObj(listing) ? listing : {})) {
    if (!Array.isArray(list)) continue
    for (const p of list) if (isObj(p) && (typeof p.id === 'number' || typeof p.id === 'string')) open.add(keyOf(repo, String(p.id)))
    if (list.length < OPEN_LIMIT) complete.push(repo)
    const where = await cloneFor($, c, repo)
    if ('why' in where) continue
    const prs = list.map((p) => openPr(repo, p)).filter((p): p is OpenPr => p !== null)
    for (const p of await fetchOpen($, where.clone, prs)) {
      const files = await changedFiles($, where.clone, p)
      if (files !== null) changed.set(keyOf(repo, p.id), { pr: p, files: new Set(files) })
    }
  }
  const out: Record<string, OverlapRow[]> = {}
  for (const [key, a] of changed) {
    const rows: OverlapRow[] = []
    for (const [other, b] of changed) {
      if (other === key || b.pr.repo !== a.pr.repo) continue
      const shared = [...a.files].filter((f) => b.files.has(f)).sort()
      if (shared.length > 0) rows.push({ pr: b.pr.id, title: b.pr.title, sharedFiles: shared })
    }
    if (rows.length > 0) out[key] = rows
  }
  await writeJson($, overlapPath(c.root, c.org), { updatedAt: new Date(await $.clock.now()).toISOString(), overlaps: out })
  await pruneNotes($, c, complete, open)
  return out
}

// One fetch for every open PR; a branch that is gone fails it whole, so then
// each PR on its own. The PRs fetched now: one that was not has only refs
// from an earlier fetch, which say nothing of it today.
async function fetchOpen($: EngineInterface, clone: string, prs: OpenPr[]): Promise<OpenPr[]> {
  const all = [...new Set(prs.flatMap((p) => fetchSpecs(p.target, p.source, p.id)))]
  if (all.length === 0) return []
  const f = await gitFetch($, clone, all)
  if (!('error' in f)) return prs
  if (f.offline) throw new Offline(f.error)
  const fetched: OpenPr[] = []
  for (const p of prs) {
    const g = await gitFetch($, clone, fetchSpecs(p.target, p.source, p.id))
    if (!('error' in g)) fetched.push(p)
    else if (g.offline) throw new Offline(g.error)
  }
  return fetched
}

async function changedFiles($: EngineInterface, clone: string, p: OpenPr): Promise<string[] | null> {
  const ref = `refs/remotes/pr/${p.id}`
  try {
    const base = (await gitText($, clone, ['merge-base', `refs/remotes/origin/${p.target}`, ref])).trim()
    if (!isSha(base)) return null
    return linesOf(await gitText($, clone, [...DIFF, '--name-only', base, ref]))
  } catch (err) {
    if (err instanceof Offline) throw err
    return null
  }
}

// `$.fs` removes nothing, so a note of a PR no longer open is emptied. Only
// in a repository whose listing was whole.
async function pruneNotes($: EngineInterface, c: Ctx, repos: string[], open: Set<string>): Promise<void> {
  const dir = `${sharedDir(c.root, c.org)}/notes`
  let names: string[]
  try {
    if (!(await $.fs.exists(dir))) return
    names = (await $.fs.list(dir)).filter((e) => e.kind === 'file').map((e) => e.name)
  } catch {
    return
  }
  for (const repo of repos) {
    let prefix: string
    try {
      const sample = notesPath(c.root, c.org, repo, '0')
      prefix = sample.slice(sample.lastIndexOf('/') + 1, -'0.md'.length)
    } catch {
      continue
    }
    for (const name of names) {
      if (!name.startsWith(prefix) || !name.endsWith('.md')) continue
      const id = name.slice(prefix.length, -'.md'.length)
      if (!/^\d+$/.test(id) || open.has(keyOf(repo, id))) continue
      try {
        const path = `${dir}/${name}`
        if (((await $.fs.read(path)) as string) === '') continue
        await writeText($, path, '')
        await log($, c, `${repo} #${id}: no longer open, so its notes for other reviews were emptied`)
      } catch {
        // Left as it is.
      }
    }
  }
}

// --- status --------------------------------------------------------------

// What the next tick would do, read and changed nothing: the reference's dry
// run. A moved head's ancestry needs a fetch, so it is guessed. `grouped`
// (`on`'s answer): the pull requests skipped for want of a clone the person
// never set go in one last line naming the setting to add, rather than one
// line each saying it again; `status` keeps each one's own.
export async function plan($: EngineInterface, s: Settings, org: string, grouped = false): Promise<string> {
  const c = await contextOf($, s, org)
  const out = [`PR review for ${oneLine(org)}: pull requests waiting on you, quiet for ${s.quietMs / 60_000} min.`]
  let cands: Candidate[]
  try {
    cands = (await discover($, c)).cands
  } catch (err) {
    if (!(err instanceof Offline)) throw err
    return [...out, `The server could not be reached: ${oneLine(asText(err))}`].join('\n')
  }
  if (cands.length === 0) out.push('Nothing waits on you now.')
  const unset: Candidate[] = []
  for (const cand of cands) {
    // A repository's name and a title are the server's: one clean line each.
    const name = oneLine(`${cand.repo} #${cand.id}${cand.title ? ` ${cand.title}` : ''}`)
    try {
      const a = await assess($, c, cand, true)
      if (grouped && unsetClone(c, a, cand.repo)) {
        unset.push(cand)
        continue
      }
      out.push(`- ${name}: ${'skip' in a ? `skipped, ${oneLine(a.skip)}` : `would review (${a.guessed ? 'delta, or full if its history was rewritten' : a.plan.mode})`}`)
    } catch (err) {
      if (err instanceof Offline) {
        out.push(`- ${name}: the server could not be reached`)
        break
      }
      if (!(err instanceof Discard)) throw err
      out.push(`- ${name}: ${oneLine(asText(err))}`)
    }
  }
  if (unset.length > 0) {
    const names = unset.map((x) => oneLine(`${x.repo} #${x.id}`)).join(', ')
    const pairs = [...new Set(unset.map((x) => `${oneLine(x.repo)}=<path>`))].join(',')
    out.push(`- ${names}: skipped, as no clone is set. Add ${pairs} to the "PR review: clones" option to review them.`)
  }
  return out.join('\n')
}
