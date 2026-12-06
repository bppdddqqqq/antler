import type { EngineInterface } from 'claude-code'

import { listQueue, withdrawRoutine } from '../queue/model'
import { registerAgents } from './agents'
import { agentsLine, failedTwice, statusText } from './line'
import type { LineView, StatusMore } from './line'
import { isOrchestrating, readNextTick, readReviewTick } from './model'
import type { Routine } from './orchestrator'
import { markChains } from './outcome'
import { reviewRoot } from './paths'
import { withClone } from './settings'
import type { Settings } from './settings'
import { readHistory, readMarker, readState } from './store'
import type { HistoryRow, ReviewState } from './store'
import { ROUTINE, noteTick, plan, tick } from './tick'

// The PR review routine, bound to one session's engine (`routinesFor`). Its
// methods take no `$`: each closes over the one it was made with and hands
// it only to the declared functions below.

// Whether this module copy registered the agent types: `$.agent.register`
// is asked at `start` (on, or a session.start that resumes the role), and
// again before a run if that failed.
let agentsReady = false

const asText = (e: unknown) => (e instanceof Error ? e.message : String(e))

export function prReviewRoutine($: EngineInterface, settings: Settings): Routine {
  return {
    name: ROUTINE,
    run: (request) => runReview($, settings, request),
    stop: () => withdrawWaiting($),
    status: () => reviewStatus($, settings),
    plan: () => reviewPlan($, settings),
    line: () => reviewLine($),
    start: () => readyAgents($, settings),
  }
}

// Refused, it is the line's problem too: every run would fail on it.
async function readyAgents($: EngineInterface, s: Settings): Promise<void> {
  try {
    await registerAgents($, s)
  } catch (err) {
    const refused = new Error(`the review agents could not be registered: ${asText(err)}`)
    await noteTick($, { problem: refused.message })
    throw refused
  }
  agentsReady = true
}

async function rootOf($: EngineInterface): Promise<string> {
  const home = await $.env.get('HOME')
  if (!home) throw new Error('HOME is not set, so the review state directory cannot be found')
  return reviewRoot(home)
}

// The organisation is the marker's: the one this session was made the
// orchestrator for. A marker that is no longer this session's runs nothing.
// What stops a run before its tick could say so (antler not found, HOME not
// set, the agents refused) is the line's problem, as the tick's own are:
// otherwise every tick would fail while the line said idle.
async function runReview($: EngineInterface, s: Settings, request?: { repo: string; id: string }): Promise<void> {
  try {
    if (!agentsReady) await readyAgents($, s)
    const m = await readMarker($, await rootOf($))
    if (m === null || m.endedAt !== undefined || m.session !== (await $.session.id())) return
    await tick($, withClone(s, m), m.org, request)
  } catch (err) {
    await noteTick($, { current: null, problem: asText(err) })
    throw err
  }
}

// The role is leaving this session: its review chains still waiting leave
// its queue. Their record stays, marked released, so the next orchestrator
// queues them again from `verified.json` once their head is checked. One the
// person already took (approved, being sent) is theirs and finishes sending
// here: it is marked taken, so the next orchestrator never queues it a second
// time, and this session's sink records how it ended.
async function withdrawWaiting($: EngineInterface): Promise<void> {
  const ids = (await listQueue($)).filter((i) => i.origin?.routine === ROUTINE && i.status === 'waiting').map((i) => i.id)
  if (ids.length > 0) await withdrawRoutine($, ids)
  // After the withdrawal: a chain the person took meanwhile is still in the queue, and is marked taken.
  await markChains($)
}

// What the next tick would do: read now, changing nothing. `on`'s answer, so
// the pull requests with no clone set are named in one line with the setting to add.
async function reviewPlan($: EngineInterface, s: Settings): Promise<string> {
  const m = await readMarker($, await rootOf($))
  if (m === null) return 'PR review watches no organisation.'
  return plan($, withClone(s, m), m.org, true)
}

// The full picture from the state on disk, any session's, with what only the
// orchestrator's own session knows (the next tick, the skips its ticks
// noted), then what the next tick would do. A state that cannot be read is
// said, never passed over.
async function reviewStatus($: EngineInterface, s: Settings): Promise<string> {
  const root = await rootOf($)
  const m = await readMarker($, root)
  if (m === null) return 'PR review watches no organisation.'
  const more: StatusMore = {}
  if (await isOrchestrating($)) {
    const t = await readReviewTick($)
    const next = await readNextTick($)
    if (next !== null) more.nextAt = next
    if (t?.current !== undefined) more.current = t.current
    if (t?.problem !== undefined) more.problem = t.problem
    if (t?.noted !== undefined) more.noted = t.noted
  }
  let st: ReviewState = { prs: {} }
  try {
    st = await readState($, root, m.org)
  } catch (e) {
    more.unreadable = asText(e)
  }
  const history: Record<string, HistoryRow[]> = {}
  for (const [key, e] of Object.entries(st.prs)) history[key] = await readHistory($, root, m.org, e.repo, e.id)
  const text = statusText(st, m, history, await $.clock.now(), more)
  // The session's model, for the agents that inherit it; unread, it is not named.
  let model: string | undefined
  try {
    const m = await $.session.model()
    model = typeof m === 'string' ? m : undefined
  } catch {
    model = undefined
  }
  const cost = agentsLine(s, model)
  let next: string
  try {
    next = await plan($, withClone(s, m), m.org)
  } catch (e) {
    next = `What the next tick would do could not be worked out: ${asText(e)}`
  }
  return `${text}\n${cost}\n\n${next}`
}

// The line's view in the orchestrator, from this session's atoms and the
// state on disk: read once a minute (the orchestrator's heartbeat), never as
// the line is drawn. A marker or a state that cannot be read is the line's
// problem, in the warning colour.
async function reviewLine($: EngineInterface): Promise<LineView> {
  const t = await readReviewTick($)
  const next = await readNextTick($)
  const waiting = (await listQueue($)).filter((i) => i.origin?.routine === ROUTINE && i.status === 'waiting').length
  const v: LineView = { orchestrating: true, waiting, failed: [], offline: t?.offline === true }
  const cur = t?.current
  if (cur !== undefined) v.current = { id: cur.id, mode: cur.mode, ...(cur.k !== undefined && cur.n !== undefined ? { k: cur.k, n: cur.n } : {}) }
  if (next !== null) v.nextAt = next
  if (t?.problem !== undefined) v.problem = t.problem
  try {
    const root = await rootOf($)
    const m = await readMarker($, root)
    if (m !== null) v.failed = failedTwice(await readState($, root, m.org), t?.open)
  } catch (e) {
    v.problem = asText(e)
  }
  return v
}
