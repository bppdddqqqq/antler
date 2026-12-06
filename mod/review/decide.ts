// Discovery and the decision table, ported from the reference poll script.
// Pure: nothing here runs a process or reads a file.
import type { Mode, PrEntry } from './store'

export type Candidate = { repo: string; id: string; title: string; quietMs: number; sinceMs: number }
export type Plan = { mode: Mode; prevHead?: string } | { skip: string }

export const MAX_FAILURES = 2
export const MAX_REWORKS = 2
// A send that failed for a reason not the review's is queued again this many times.
export const MAX_RETRIES = 2

// `antler status --json` gives each section only a title (no stable key), so
// match the title status.go gives the section of reviews waiting on me.
const WAITING_TITLE = 'reviews waiting on me'

const isObj = (x: unknown): x is Record<string, unknown> => typeof x === 'object' && x !== null && !Array.isArray(x)

// `since` is ISO 8601 in antler's --json (it was epoch `sinceMs` before the one
// time format); the sort and the candidates keep milliseconds, which is what
// they compare. A missing or unparseable stamp sorts first, as a 0 always did.
const sinceOf = (x: unknown): number => {
  const t = typeof x === 'string' ? Date.parse(x) : NaN
  return Number.isNaN(t) ? 0 : t
}

export function waitingCandidates(status: unknown, quietMs: number): Candidate[] {
  if (!Array.isArray(status)) return []
  const section = status.find((s) => isObj(s) && s.title === WAITING_TITLE)
  const rows = isObj(section) && Array.isArray(section.rows) ? section.rows : []
  const out: Candidate[] = []
  for (const r of rows) {
    if (!isObj(r) || r.draft === true) continue
    const w = r.waiting
    if (!isObj(w) || w.on !== 'me') continue
    const quiet = typeof w.quietMs === 'number' ? w.quietMs : 0
    if (quiet < quietMs) continue
    // The key ends `<repo>#<id>`; the repo slug is the segment before the `#`.
    const m = /([^/:#]+)#(\d+)$/.exec(typeof r.key === 'string' ? r.key : '')
    // Both groups always take part in a match; the checks are for the type,
    // which reads an indexed group as possibly undefined.
    const repo = m?.[1]
    const id = m?.[2]
    if (repo === undefined || id === undefined) continue
    out.push({ repo, id, title: typeof r.title === 'string' ? r.title : '', quietMs: quiet, sinceMs: sinceOf(w.since) })
  }
  return out.sort((a, b) => a.sinceMs - b.sinceMs)
}

// The spec's table, on the decided head: the head of the last round the person
// decided. A withdrawn round clears `chain` and never sets `decidedHead`, so it
// cannot be the base of a delta.
export function decideMode(
  e: PrEntry | undefined,
  head: string,
  facts: { ancestor?: boolean; newReplies?: boolean; reworkPending?: boolean },
): Plan {
  if (!e) return { mode: 'full' }
  if (e.failures >= MAX_FAILURES && e.failedHead === head) return { skip: 'failed twice' }
  if (e.reworks >= MAX_REWORKS && e.reworkHead === head) return { skip: 'rework limit' }
  if (e.chain?.status === 'waiting' && e.chain.head === head) return { skip: 'waiting on you' }
  if (!e.decidedHead) return { mode: 'full' }
  if (e.decidedHead !== head) return facts.ancestor ? { mode: 'delta', prevHead: e.decidedHead } : { mode: 'full' }
  if (facts.reworkPending) return { skip: 'rework in progress' }
  // A round at the decided head that never reached the server as written: its
  // cursor may already be past what it answered, so it is made again. Only a
  // replies round has a mode of its own here; any other is reviewed whole.
  if (e.redo?.head === head) return { mode: e.redo.mode === 'replies' ? 'replies' : 'full' }
  if (facts.newReplies) return { mode: 'replies' }
  return { skip: e.dismissedHead === head ? 'dismissed' : 'nothing new' }
}

function* walkReplies(node: unknown): Generator<unknown> {
  const replies = isObj(node) && Array.isArray(node.replies) ? node.replies : []
  for (const r of replies) {
    yield r
    yield* walkReplies(r)
  }
}

const authorOf = (x: unknown): string | undefined => {
  const a = isObj(x) ? x.author : undefined
  return isObj(a) && typeof a.name === 'string' ? a.name : undefined
}

// The threads out of `antler pr comments --json`: `{threads, truncated}` since
// that document said whether -n cut it, a bare array from a binary before that.
export function threadList(comments: unknown): unknown[] {
  if (Array.isArray(comments)) return comments
  return isObj(comments) && Array.isArray(comments.threads) ? comments.threads : []
}

// A reply by someone other than me, after the cursor, in a thread I started.
export function newRepliesInMyThreads(comments: unknown, me: string, cursor: string): boolean {
  const cur = Date.parse(cursor)
  if (Number.isNaN(cur)) return false
  for (const thread of threadList(comments)) {
    if (authorOf(thread) !== me) continue
    for (const r of walkReplies(thread)) {
      const created = isObj(r) && typeof r.created === 'string' ? Date.parse(r.created) : NaN
      if (authorOf(r) !== me && created > cur) return true
    }
  }
  return false
}
