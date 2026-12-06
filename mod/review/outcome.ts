import type { EngineInterface } from 'claude-code'

import { listQueue } from '../queue/model'
import type { Item, Step } from '../queue/model'
import { clean } from '../queue/outcome'
import { findingName, someNames } from './batch'
import type { Batch, StepRef } from './batch'
import { appendLog } from './log'
import { dropReviewAgentsIn } from './model'
import { retryPath, reviewRoot, reworkPath, roundDir, statePath } from './paths'
import { addRework, appendHistory, clearFile, patchEntry, readBatch, readJson, readMarker, readState, writeJson } from './store'
import type { ChainRef, HistoryRow, PrEntry, RetryFile, ReworkItem } from './store'
import { MAX_FAILURES } from './decide'
import { ROUTINE, decidedAt, discarded, owedAgain, rangeOf, tell } from './tick'
import type { RoundRange } from './tick'

// The PR review routine's outcome handler: the queue hands it each review
// chain the person decided, once it finished (`setRoutineSink`), and removes
// it from the queue after. Every session that ran one records it, so the
// bucket on disk says how each comment ended whoever sent it; only the
// orchestrator's tick then acts on what is left to do (`rework.ts`).
//
// It runs while the queue's delivery waits on it, so it only reads and writes
// files: no process, no server, no agent. It may be handed one chain twice
// (a removal that failed hands it over again), so each write is made to be
// the same the second time, and a chain the state already holds as decided
// is not recorded again. A failure throws: the chain stays ready, and the
// queue hands it over again later.

type Origin = { org: string; repo: string; id: string; round: number }
// One finding's steps in a chain (a reply with its unresolve and resolve), and
// the one that is its comment.
type Group = { finding: number | 'summary'; comment: Step; steps: { step: Step; role: StepRef['role'] }[] }

const COMMENT_ROLES: readonly string[] = ['summary', 'reply', 'inline']
const KEEP = 2000

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const text = (s: string | undefined) => (s === undefined || s === '' ? undefined : clean(s).trim().slice(0, KEEP))
// The state's chain is this item: by its id and its round, the origin key
// having named the pull request. Not by the session that queued it: a /clear
// gives the same process, and the same queue, a new session id, and the sink
// that records the chain then runs under it. Another session's chain with the
// same id is never handed here: its item was withdrawn, or is that session's.
const sameChain = (ch: ChainRef | undefined, item: Item, round: number) => ch !== undefined && ch.itemId === item.id && ch.round === round

// `<org>/<repo>#<id>@<round>`, as the tick names the chain's origin. The
// organisation is one segment; a repository may hold a `/` (a GitLab group).
function originOf(key: string): Origin | null {
  const m = /^([^/]+)\/(.+)#(\d+)@(\d+)$/.exec(key)
  return m === null ? null : { org: m[1]!, repo: m[2]!, id: m[3]!, round: Number(m[4]) }
}

// A step whose send may have reached the server though it is told as failed:
// it timed out, or a reload cut it off mid-send. Sent again it could post twice.
function mayHaveGone(s: Step): boolean {
  return s.status === 'failed' && (s.timedOut === true || (s.outcome ?? '').startsWith('outcome unknown'))
}

export async function reviewSink($: EngineInterface, items: Item[]): Promise<void> {
  const home = await $.env.get('HOME')
  if (!home) throw new Error('HOME is not set, so the review state directory cannot be found')
  const root = reviewRoot(home)
  const session = await $.session.id()
  const failed: string[] = []
  for (const item of items) {
    // PR review is the one routine: another's item, or one whose origin names
    // no round, is not this handler's to record. It still leaves the queue,
    // so it is said where the person reads why.
    const o = item.origin?.routine === ROUTINE ? originOf(item.origin.key) : null
    if (o === null) {
      await skipped($, root, item)
      continue
    }
    try {
      await recordOne($, root, session, item, o)
    } catch (err) {
      const why = err instanceof Error ? err.message : String(err)
      await appendLog($, root, o.org, `${o.repo} #${o.id}: the outcome of review #${item.id} could not be recorded, and is kept to record again: ${why}`)
      failed.push(why)
    }
  }
  // Every chain recorded is recorded once, so handing them all over again is safe.
  if (failed.length > 0) throw new Error(failed.join('; '))
}

async function recordOne($: EngineInterface, root: string, session: string, item: Item, o: Origin): Promise<void> {
  const key = `${o.repo}#${o.id}`
  const name = `${o.repo} #${o.id}`
  const dir = roundDir(root, o.org, o.repo, o.id, o.round)
  const st = await readState($, root, o.org)
  const was = Object.prototype.hasOwnProperty.call(st.prs, key) ? st.prs[key] : undefined
  // The state names this chain: what it decides is this PR's next step.
  // Otherwise (a chain no state names, or one replaced since) only its history is kept.
  const ours = sameChain(was?.chain, item, o.round)
  // Recorded already, unless an orchestrator decided it without its outcome
  // (`resolved`: taken in a session that never recorded it), which this is.
  if (ours && was?.chain?.status === 'decided' && was.chain.resolved !== true) return
  const head = item.preflight?.expect ?? was?.chain?.head ?? ''
  const groups = groupsOf(item, await stepRefs($, dir))
  // The tags of the findings: a batch that cannot be read costs the rows their tags, never the outcome.
  const batch = await readBatch($, `${dir}/verified.json`)
  const dismissed = item.status === 'denied' && item.dismissed === true
  const diff = item.status === 'failed' && item.diffError === true
  // A retry of a round's chain sends again what did not send; the round's
  // rework.json is the struck comments of that chain, owed whatever becomes
  // of the retry but its dismissal.
  const retried = was?.chain?.retry === true
  const range: RoundRange = diff && ours ? await rangeOf($, root, o.org, o.repo, o.id, o.round) : { mode: null, rework: null }
  // A rework round's own chain owes the rework it was made for, whatever became of it.
  const owed = diff && !retried ? range.rework : null

  if (ours) {
    const rework = reworkPath(root, o.org, o.repo, o.id, o.round)
    const retry = retryPath(root, o.org, o.repo, o.id, o.round)
    if (dismissed) {
      // No rework of any kind, the struck comments a retry's round owes included.
      await clearFile($, retry)
      await clearFile($, rework)
    } else if (diff) {
      // Nothing was sent, and the chain was for another version. A rework
      // round still owes the items it was made for: they go back as they
      // were. A retry's comments go back to the reviewer beside the round's
      // struck ones, never as the round whole again, which would reopen what
      // posted and what the person struck. Any other round's rework is void.
      await clearFile($, retry)
      if (owed !== null) await owedAgain($, root, o.org, was as PrEntry, o.round, head, owed)
      else if (retried) await addRework($, rework, head, o.round, unsentItems(groups))
      else await clearFile($, rework)
    } else {
      await addRework($, rework, head, o.round, reworkItems(item, groups))
      const again = item.status === 'failed' ? retrySteps(groups) : []
      if (again.length > 0) await writeJson($, retry, { head, round: o.round, steps: again } satisfies RetryFile)
      else await clearFile($, retry)
    }
  }

  const chain = `${session}:${item.id}`
  const at = await $.clock.now()
  const rows = groups.map((g) => rowOf(item, g, batch, { at, round: o.round, head, chain }))
  await appendHistory($, root, o.org, o.repo, o.id, rows, chain)

  if (ours) {
    let counted = false
    const after = await patchEntry($, root, o.org, key, (x) => {
      counted = x !== undefined && sameChain(x.chain, item, o.round) && (x.chain?.status === 'waiting' || x.chain?.resolved === true)
      return counted ? decide(x as PrEntry, item, head, { range, rework: owed !== null, retried }) : x
    })
    // The second failure on a head ends it until a push: told once, as the tick's own are.
    const limit = diff && counted && after?.failures === MAX_FAILURES && after.failedHead === head
    // The person approved it and moved on, and no agent is told of a
    // routine's chain: a chain that failed is said, its comments named. Not
    // waited on: delivery waits on this sink.
    if (item.status === 'failed') void tell($, failedText(item, o, groups, batch, diff, limit))
    else if (limit) void tell($, `PR #${o.id}: review failed twice, skipped until a new push`)
    // The round's agents were of a version that is gone: none writes again.
    if (diff) {
      try {
        await dropReviewAgentsIn($, dir)
      } catch (err) {
        await appendLog($, root, o.org, `${name}: the gate could not let go of round ${o.round}'s agents: ${err instanceof Error ? err.message : String(err)}`)
      }
    }
  }
  await appendLog($, root, o.org, `${name}: review #${item.id} of round ${o.round} ${summary(item, rows)}${ours ? '' : ' (recorded in the history only: the state names another chain)'}`)
}

// The entry once the person's decision is in. Dismissed: decided, and left
// until a push or a reply. A diff error: nothing was sent and the round was
// for another version, so no head is decided. It counts one failure on its
// head, so a head whose chains keep changing under the person ends, as two
// failed reviews do, until a push. Its reviewer is let go. A rework round
// gives back the rework round it took, its items being owed again; a retry's
// comments are owed as rework; any other round at the decided head is made
// again (`discarded`). Otherwise the head is decided, and its failures start
// again: the person has decided a round. A send that failed counts one retry.
function decide(x: PrEntry, item: Item, head: string, diff: { range: RoundRange; rework: boolean; retried: boolean }): PrEntry {
  const chain = { ...(x.chain as ChainRef), status: 'decided' as const }
  delete chain.taken
  delete chain.takenAt
  delete chain.resolved
  const e: PrEntry = { ...x, chain }
  if (item.status === 'failed' && item.diffError === true) {
    const counted: PrEntry = { ...e, failures: (e.failedHead === head ? e.failures : 0) + 1, failedHead: head }
    if (!diff.rework && !diff.retried) return discarded(counted, head, diff.range)
    const out: PrEntry = { ...counted, reworks: diff.rework && e.reworkHead === head ? Math.max(0, e.reworks - 1) : e.reworks }
    delete out.agentId
    return out
  }
  const fresh: PrEntry = { ...e, failures: 0 }
  delete fresh.failedHead
  const d = decidedAt(fresh, head)
  if (item.status === 'denied' && item.dismissed === true) return { ...d, dismissedHead: head }
  return item.status === 'failed' ? { ...d, retries: d.retries + 1 } : d
}

// What the person is told of an approved chain that failed: which comments
// did not go, and why. A diff error sent nothing, as the pull request changed
// since the chain was queued; a send that failed part-way sent what went
// before it.
function failedText(item: Item, o: Origin, groups: Group[], batch: Batch | null, diff: boolean, limit: boolean): string {
  const names = groups.filter((g) => g.comment.status === 'failed' || g.comment.status === 'notrun').map((g) => findingName(g.finding, batch))
  const twice = limit ? '; it failed twice on this head, and is skipped until a new push' : ''
  if (diff) return `PR #${o.id}: review #${item.id} was not sent: the pull request changed since it was queued${names.length > 0 ? ` (${someNames(names)})` : ''}${twice}`
  const failedStep = (item.steps ?? []).find((s) => s.status === 'failed')
  const why = firstLine(failedStep?.outcome ?? item.outcome ?? '') || 'it failed'
  const what = names.length > 0 ? `${plural(names.length, 'comment')} of review #${item.id} not sent (${someNames(names)})` : `review #${item.id} failed`
  return `PR #${o.id}: ${what}: ${why}${twice}`
}

const firstLine = (s: string) => clean(s).split('\n').map((l) => l.trim()).find((l) => l !== '')?.replace(/^NOT SENT — /, '').slice(0, 200) ?? ''
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// An item the sink does not record, said in the log of the organisation the
// role is for (its origin may name none), else in the transcript.
async function skipped($: EngineInterface, root: string, item: Item): Promise<void> {
  const what = `antler write #${item.id} (${clean(item.origin?.routine ?? 'no routine')}, ${clean(item.origin?.key ?? 'no key')}) was handed to PR review's outcome handler, which records only its own reviews; it left the queue unrecorded`
  try {
    const m = await readMarker($, root)
    if (m !== null) {
      await appendLog($, root, m.org, what)
      return
    }
  } catch {
    // The transcript, then.
  }
  try {
    $.ui.log(`antler orchestrator: ${what.replace(/\s+/g, ' ')}`)
  } catch {
    // Nobody to tell.
  }
}

// The round's map from each step to its finding. Gone (the bucket removed by
// hand): no step can be told by finding, so no row is written, but the
// decision is still recorded. One that is there and unreadable throws.
async function stepRefs($: EngineInterface, dir: string): Promise<StepRef[]> {
  const v = await readJson($, `${dir}/steps.json`)
  if (v === null) return []
  if (!Array.isArray(v)) throw new Error(`${dir}/steps.json is not a list of steps, so no step can be matched to its finding`)
  return v as StepRef[]
}

// The chain's steps by finding, in the chain's order. A step with no entry
// (none, in a routine chain) or none in steps.json is left out.
function groupsOf(item: Item, refs: StepRef[]): Group[] {
  const out: Group[] = []
  for (const step of item.steps ?? []) {
    const ref = step.entry === undefined ? undefined : refs[step.entry]
    if (!isObj(ref) || (ref.finding !== 'summary' && typeof ref.finding !== 'number')) continue
    let g = out.find((x) => x.finding === ref.finding)
    if (g === undefined) {
      g = { finding: ref.finding, comment: step, steps: [] }
      out.push(g)
    }
    g.steps.push({ step, role: ref.role })
    if (COMMENT_ROLES.includes(ref.role)) g.comment = step
  }
  return out
}

function rowOf(item: Item, g: Group, batch: Batch | null, base: Pick<HistoryRow, 'at' | 'round' | 'head' | 'chain'>): HistoryRow {
  const s = g.comment
  const f = typeof g.finding === 'number' ? batch?.findings[g.finding] : undefined
  const row: HistoryRow = { ...base, finding: g.finding, ...(f !== undefined ? { tag: f.tag, side: f.side } : {}), outcome: 'notrun' }
  if (item.status === 'denied' && item.dismissed === true) return { ...row, outcome: 'dismissed' }
  if (s.status === 'struck') return { ...row, outcome: s.struck?.held ? 'held' : 'struck', ...opt('reason', text(s.struck?.reason)) }
  if (item.status === 'denied') return { ...row, outcome: 'denied', ...opt('reason', text(item.reason)) }
  if (s.status === 'sent') return { ...row, outcome: 'sent', ...opt('output', text(s.outcome)) }
  if (s.status === 'failed') return { ...row, outcome: 'failed', ...opt('output', text(s.outcome)), ...(mayHaveGone(s) ? { reason: 'it may have been posted: check the pull request' } : {}) }
  // Never ran: why the chain stopped.
  return { ...row, ...opt('reason', text(item.outcome)) }
}

const opt = <K extends string>(k: K, v: string | undefined): Partial<Record<K, string>> => (v === undefined ? {} : ({ [k]: v } as Record<K, string>))

// What goes back to the reviewer: every comment the person struck, the
// summary held for it, and, for a review denied whole, every finding with the
// person's words.
function reworkItems(item: Item, groups: Group[]): ReworkItem[] {
  const out: ReworkItem[] = []
  for (const g of groups) {
    const s = g.comment
    if (s.status === 'struck') out.push({ finding: g.finding, reason: text(s.struck?.reason) ?? 'struck', why: s.struck?.held ? 'held' : 'struck' })
    else if (item.status === 'denied') out.push({ finding: g.finding, reason: text(item.reason) ?? 'the whole review was denied', why: 'denied' })
  }
  return out
}

// A retry the pull request changed under: each of its comments goes back to
// the reviewer, one the person struck in it with their reason.
const CHANGED = 'the pull request changed before they were sent'

function unsentItems(groups: Group[]): ReworkItem[] {
  return groups.map((g): ReworkItem =>
    g.comment.status === 'struck'
      ? { finding: g.finding, reason: text(g.comment.struck?.reason) ?? 'struck', why: g.comment.struck?.held ? 'held' : 'struck' }
      : { finding: g.finding, reason: CHANGED, why: 'unsent' },
  )
}

// The steps to send again: each that failed or never ran, but one whose send
// may have gone out. A summary that posted is not among them.
function retrySteps(groups: Group[]): RetryFile['steps'] {
  const out: RetryFile['steps'] = []
  for (const g of groups) {
    for (const { step, role } of g.steps) {
      if (step.status === 'notrun' || (step.status === 'failed' && !mayHaveGone(step))) out.push({ finding: g.finding, role })
    }
  }
  return out
}

function summary(item: Item, rows: HistoryRow[]): string {
  const counts = new Map<string, number>()
  for (const r of rows) counts.set(r.outcome, (counts.get(r.outcome) ?? 0) + 1)
  const status = item.dismissed ? 'dismissed' : item.diffError ? 'not sent: it was for another version' : item.status
  return `${status}: ${[...counts].map(([k, n]) => `${n} ${k}`).join(', ') || 'no comments'}`
}

// The role is leaving this session (`off`, a take-over, the session's end),
// after what waited was withdrawn or dropped: each review chain the state
// still holds waiting under this session is marked for the next orchestrator.
// One still in this session's queue (approved, being sent, decided and not
// yet handed over, or held by a press) is `taken`: never queued again, and
// recorded by this session's sink when it finishes. One no longer in it was
// withdrawn or dropped unsent: `released`, to be queued again. A session that
// crashes marks neither, and its chains are never queued again. `takenAt`
// starts the time an orchestrator waits for a taken chain's outcome
// (`recover`).
export async function markChains($: EngineInterface): Promise<void> {
  const home = await $.env.get('HOME')
  if (!home) throw new Error('HOME is not set, so the review state directory cannot be found')
  const root = reviewRoot(home)
  const session = await $.session.id()
  const queue = (await listQueue($)).filter((i) => i.origin?.routine === ROUTINE)
  const at = await $.clock.now()
  for (const org of await orgsOf($, root)) {
    const st = await readState($, root, org)
    for (const [key, e] of Object.entries(st.prs)) {
      const ch = e.chain
      if (ch === undefined || ch.session !== session || ch.status !== 'waiting' || ch.taken === true || ch.released === true) continue
      const held = queue.some((i) => i.id === ch.itemId && i.origin?.key === `${org}/${e.repo}#${e.id}@${ch.round}`)
      await patchEntry($, root, org, key, (x) =>
        x?.chain !== undefined && x.chain.itemId === ch.itemId && x.chain.session === session && x.chain.round === ch.round && x.chain.status === 'waiting'
          ? { ...x, chain: { ...x.chain, ...(held ? { taken: true as const, takenAt: at } : { released: true as const }) } }
          : x,
      )
    }
  }
}

// Every organisation with a review state under the root (the role may have
// watched another than the one the marker names now), and the marker's own
// even where the listing is refused.
async function orgsOf($: EngineInterface, root: string): Promise<string[]> {
  const out = new Set<string>()
  const m = await readMarker($, root).catch(() => null)
  if (m !== null && typeof m.org === 'string') out.add(m.org)
  try {
    for (const d of await $.fs.list(root)) {
      if (d.kind !== 'dir') continue
      try {
        const org = decodeURIComponent(d.name)
        if (await $.fs.exists(statePath(root, org))) out.add(org)
      } catch {
        // Not a name this routine wrote.
      }
    }
  } catch {
    // The marker's organisation alone.
  }
  return [...out]
}
