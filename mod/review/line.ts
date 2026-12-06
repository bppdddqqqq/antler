// The PR review routine's line above the prompt and its `status`, as text.
// Pure: what is drawn is worked out here from values handed in, never from a
// file, so a drawing never waits on the disk. The orchestrator refreshes the
// line's view into an atom on a one-minute clock (`orchestrator.ts`); the
// AbovePrompt hook reads only that atom and cuts the text to its width.
import { clean } from '../queue/outcome'
import type { LineView } from '../types'
import { MAX_FAILURES, MAX_REWORKS } from './decide'
import { STALE_MS } from './store'
import type { HistoryRow, Marker, Mode, PrEntry, ReviewState, Tag } from './store'

// What the line shows: declared with the state contract (`types.d.ts`),
// whose `reviewLine` atom holds it.
export type { LineView }

export const COMMAND = 'antler-orchestrator'

// Status's inputs that are this session's own (its atoms), not on disk: when
// the next tick is due, what runs now, the tick's last problem, the skip it
// last noted per pull request; and a state that could not be read.
export type StatusMore = {
  nextAt?: number
  current?: { repo: string; id: string; mode: Mode | 'rework' }
  problem?: string
  unreadable?: string
  noted?: Record<string, string>
  tz?: string
}

// A server's or an agent's text, as one clean line.
const one = (s: unknown) => clean(String(s)).replace(/\s+/g, ' ').trim()
const short = (sha: string) => one(sha).slice(0, 12)
const usd = (n: number) => `$${n.toFixed(2)}`
const own = <T>(o: Record<string, T>, k: string): T | undefined => (Object.prototype.hasOwnProperty.call(o, k) ? o[k] : undefined)

function cut(text: string, cols: number): string {
  if (text.length <= cols) return text
  return cols < 1 ? '' : `${text.slice(0, cols - 1)}…`
}

// `HH:MM` in `tz` (the machine's own when absent); UTC where the zone is unknown.
export function hhmm(at: number, tz?: string): string {
  try {
    return new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', ...(tz !== undefined ? { timeZone: tz } : {}) }).format(new Date(at))
  } catch {
    return new Date(at).toISOString().slice(11, 16)
  }
}

// The calendar day of `at` in `tz`, to say what was spent today.
function dayOf(at: number, tz?: string): string {
  try {
    return new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', day: '2-digit', ...(tz !== undefined ? { timeZone: tz } : {}) }).format(new Date(at))
  } catch {
    return new Date(at).toISOString().slice(0, 10)
  }
}

export function reviewLineText(v: LineView, cols: number, tz?: string): string | null {
  let text: string
  if (v.orchestrating) {
    // Idle only when nothing stopped it: a problem says what did, below.
    const parts = ['PR review']
    const c = v.current
    // Its place in the pass, for a review discovery found (a rework, or a quiet retry of a drop, has none).
    const of = c !== undefined && Number.isSafeInteger(c.k) && Number.isSafeInteger(c.n) ? `, ${c.k} of ${c.n}` : ''
    if (c !== undefined) parts.push(`#${one(c.id)} reviewing (${one(c.mode)}${of})`)
    else if (v.problem === undefined) parts.push('idle')
    if (v.nextAt !== undefined) parts.push(`next ${hhmm(v.nextAt, tz)}`)
    if (v.waiting > 0) parts.push(`${v.waiting} waiting`)
    if (v.failed.length > 0) parts.push(`${v.failed.map((id) => `#${one(id)}`).join(', ')} failed twice`)
    if (v.offline) parts.push('offline')
    if (v.problem !== undefined) parts.push(`stopped: ${one(v.problem)}`)
    text = parts.join(' · ')
  } else if (v.problem !== undefined) {
    text = `PR review · ${one(v.problem)}`
  } else if (v.stopped !== undefined) {
    // A crash (a stale heartbeat) reads as a closed session: either way
    // nothing runs until someone turns it on.
    text = `PR review stopped · ${v.stopped === 'cleared' ? 'its session was cleared' : 'its session closed'} · /${COMMAND} on`
  } else {
    return null
  }
  return cut(text, cols)
}

// The warning colour: something the person may need to act on.
export function lineWarns(v: LineView): boolean {
  return v.problem !== undefined || (v.orchestrating && (v.failed.length > 0 || v.offline))
}

// Another session's view from the marker: nothing while its session holds the
// role (or none does), stopped once it closed or its heartbeat went stale.
export function stoppedView(m: Marker | null, now: number): LineView | null {
  if (m === null) return null
  const base = { orchestrating: false, waiting: 0, failed: [], offline: false }
  if (m.endedAt !== undefined) return { ...base, stopped: m.cleared === true ? 'cleared' : 'closed' }
  if (now - m.heartbeatAt > STALE_MS) return { ...base, stopped: 'stale' }
  return null
}

// The pull requests whose review failed twice on their head, by id: of those
// the last tick saw waiting on the person (`open`, quiet or not), so one
// merged or closed since drops out, and one just commented on stays.
export function failedTwice(st: ReviewState, open?: readonly string[]): string[] {
  return Object.entries(st.prs)
    .filter(([key, e]) => e.failures >= MAX_FAILURES && e.failedHead !== undefined && (open === undefined || open.includes(key)))
    .map(([, e]) => e.id)
    .sort((a, b) => Number(a) - Number(b) || a.localeCompare(b))
}

const TAGS: readonly Tag[] = ['blocker', 'important', 'nit', 'question']

// What the person reads in `/antler-orchestrator status`, before the next
// tick's plan: the organisation, the next tick, what runs now, each pull
// request's state, the record by tag, and the cost, always as an estimate.
export function statusText(state: ReviewState, marker: Marker | null, history: Record<string, HistoryRow[]>, now: number, more: StatusMore = {}): string {
  const tz = more.tz
  const head: string[] = [marker !== null ? `PR review for ${one(marker.org)}.` : 'PR review watches no organisation.']
  if (more.unreadable !== undefined) head.push(`The review state could not be read: ${one(more.unreadable)}`)
  if (more.nextAt !== undefined) head.push(`Next tick at ${hhmm(more.nextAt, tz)}.`)
  head.push(runningNow(state, more, tz))
  if (more.problem !== undefined) head.push(`The last tick stopped: ${one(more.problem)}`)

  const keys = [...new Set([...Object.keys(state.prs), ...Object.keys(more.noted ?? {})])].sort()
  const prs = keys.length === 0 ? ['Pull requests: none reviewed yet.'] : ['Pull requests:', ...keys.flatMap((k) => prLines(k, own(state.prs, k), own(more.noted ?? {}, k)))]

  return [...head, '', ...prs, '', tagLine(history), ...costLine(state, now, tz)].join('\n')
}

function runningNow(state: ReviewState, more: StatusMore, tz?: string): string {
  const running = Object.entries(state.prs).filter(([, e]) => e.inflight !== undefined)
  if (running.length === 0) return 'Running now: nothing.'
  return `Running now: ${running
    .map(([key, e]) => {
      const f = e.inflight!
      const cur = more.current
      const mode = cur !== undefined && `${cur.repo}#${cur.id}` === key ? cur.mode : f.mode
      return `${one(e.repo)} #${one(e.id)}, a ${one(mode)} review of ${short(f.head)} since ${hhmm(f.startedAt, tz)}`
    })
    .join('; ')}.`
}

function prLines(key: string, e: PrEntry | undefined, noted: string | undefined): string[] {
  const at = key.lastIndexOf('#')
  const name = e !== undefined ? `${one(e.repo)} #${one(e.id)}` : `${one(key.slice(0, at))} #${one(key.slice(at + 1))}`
  const out: string[] = []
  if (e === undefined) {
    out.push(`- ${name}: not reviewed`)
  } else {
    const parts = [e.decidedHead !== undefined ? `decided ${short(e.decidedHead)}${e.mode !== undefined ? ` (${one(e.mode)})` : ''}, round ${e.round}` : 'nothing decided yet']
    const ch = e.chain
    if (ch !== undefined) parts.push(`review #${ch.itemId} ${ch.status === 'decided' ? 'decided' : ch.taken === true ? 'approved, being sent' : 'waiting on you'}`)
    parts.push(`failures ${e.failures} of ${MAX_FAILURES}, reworks ${e.reworks} of ${MAX_REWORKS}`)
    out.push(`- ${name}: ${parts.join('; ')}`)
    const why = skipped(e)
    if (why !== null) out.push(`  skipped: ${why}`)
  }
  if (noted !== undefined) {
    // `<head> <text>`, the text led by the PR's own name.
    const text = noted.slice(noted.indexOf(' ') + 1)
    const lead = `${key.slice(0, at)} #${key.slice(at + 1)}: `
    out.push(`  last tick: ${one(text.startsWith(lead) ? text.slice(lead.length) : text).slice(0, 300)}`)
  }
  if (e !== undefined) {
    const ran = (['reviewer', 'verifier'] as const)
      .map((role) => {
        const r = e.ran?.[role]
        return r === undefined ? null : `${role} ${one(r.model)}${r.effort !== undefined ? ` at ${one(r.effort)}` : ''}`
      })
      .filter((x): x is string => x !== null)
    const cost = e.costs?.at(-1)
    const last = [...(ran.length > 0 ? [ran.join(', ')] : []), ...(cost !== undefined ? [`${usd(cost.usd)} (estimate)`] : [])]
    if (last.length > 0) out.push(`  last round: ${last.join('; ')}`)
  }
  return out
}

// Why the decision table leaves this pull request alone at the head it names.
function skipped(e: PrEntry): string | null {
  if (e.failures >= MAX_FAILURES && e.failedHead !== undefined) return `failed twice at ${short(e.failedHead)}, until a new push`
  if (e.reworks >= MAX_REWORKS && e.reworkHead !== undefined) return `reworked twice at ${short(e.reworkHead)}, until a new push`
  if (e.dismissedHead !== undefined && e.dismissedHead === e.decidedHead) return `dismissed at ${short(e.dismissedHead)}`
  return null
}

function tagLine(history: Record<string, HistoryRow[]>): string {
  const count: Record<string, { sent: number; struck: number }> = {}
  for (const rows of Object.values(history)) {
    for (const r of rows) {
      if (r.tag === undefined || !TAGS.includes(r.tag) || (r.outcome !== 'sent' && r.outcome !== 'struck')) continue
      const c = (count[r.tag] ??= { sent: 0, struck: 0 })
      c[r.outcome] += 1
    }
  }
  const parts = TAGS.filter((t) => count[t] !== undefined).map((t) => `${t} ${count[t]!.sent} / ${count[t]!.struck}`)
  return parts.length === 0 ? 'By tag: nothing sent or struck yet.' : `By tag, sent / struck: ${parts.join(', ')}.`
}

// Each round's cost is the session's own `/cost` total taken before and after
// it: everything else the session spent meanwhile is in it too, so it is
// only ever an estimate. None recorded (the engine gave no usage): no line.
// What a tick costs, in the terms the engine gives: how many agents, each on
// which model at which effort. Every pull request a tick reviews runs a
// reviewer, then a verifier; a rework round runs both again. The money is an
// estimate known only afterwards (`costLine`); this is what the person can
// weigh before. `sessionModel`: the session's model as `/model` shows it,
// for the agents that inherit it.
export function agentsLine(s: { reviewer: { model: string; effort?: string }; verifier: { model: string; effort?: string } }, sessionModel?: string): string {
  const on = (r: { model: string; effort?: string }) => {
    const model = r.model === 'inherit' ? `the session's model${sessionModel !== undefined && sessionModel !== '' ? ` (${one(sessionModel)} now)` : ''}` : one(r.model)
    return `${model} at ${r.effort !== undefined ? `${one(r.effort)} effort` : 'its default effort'}`
  }
  return (
    `Cost of a tick: 2 agents for each pull request it reviews, one after the other: the reviewer on ${on(s.reviewer)}, ` +
    `then the verifier on ${on(s.verifier)}. A rework round runs both again.`
  )
}

function costLine(state: ReviewState, now: number, tz?: string): string[] {
  const costs = Object.values(state.prs).flatMap((e) => e.costs ?? [])
  if (costs.length === 0) return []
  const total = costs.reduce((n, c) => n + c.usd, 0)
  const today = dayOf(now, tz)
  const spent = costs.filter((c) => dayOf(c.at, tz) === today).reduce((n, c) => n + c.usd, 0)
  return [`Cost (estimate): ${usd(total / costs.length)} per review over ${costs.length}; ${usd(spent)} today.`]
}
