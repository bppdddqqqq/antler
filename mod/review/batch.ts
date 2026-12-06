import { clean } from '../queue/outcome'
import type { RoutineEntry } from '../queue/routine'
import type { Tag } from './store'

// What a reviewer subagent leaves in its batch file, checked, and the chain of
// write-tool entries built from it. Pure: no process, no file, no clock. The
// shape is the reference routine's `SCHEMA`/`FINDING` plus optional
// `resolve`/`reopen` on a reply.

export type Finding = {
  tag: Tag
  side: boolean
  file: string | null
  line: number | null
  lineType: 'ADDED' | 'REMOVED' | 'CONTEXT' | null
  replyTo: string | null
  resolve?: boolean
  reopen?: boolean
  text: string
  evidence: string
}
export type Batch = { summary: string | null; mergeOrder: string | null; findings: Finding[]; dropped: { text: string; reason: string }[] }

const TAGS = ['blocker', 'important', 'nit', 'question']
const LINE_TYPES = ['ADDED', 'REMOVED', 'CONTEXT']

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const strOrNull = (v: unknown) => v === null || typeof v === 'string'

// The first problem with finding `i`, or null. A reply names a thread and no
// place; an inline names a place and no thread; nothing else is a comment.
function findingProblem(f: unknown): string | null {
  if (!isObj(f)) return 'is not an object'
  if (typeof f.tag !== 'string' || !TAGS.includes(f.tag)) return 'has an unknown tag'
  if (typeof f.side !== 'boolean') return 'has a side that is not a boolean'
  if (typeof f.text !== 'string') return 'has no text'
  if (typeof f.evidence !== 'string') return 'has no evidence'
  for (const k of ['resolve', 'reopen']) if (f[k] !== undefined && typeof f[k] !== 'boolean') return `has a ${k} that is not a boolean`
  if (!strOrNull(f.file) || !strOrNull(f.replyTo)) return 'has a file or replyTo that is neither a string nor null'
  if (f.line !== null && !Number.isInteger(f.line)) return 'has a line that is neither an integer nor null'
  if (f.lineType !== null && !(typeof f.lineType === 'string' && LINE_TYPES.includes(f.lineType))) return 'has an unknown lineType'
  if (f.replyTo !== null) {
    if (f.replyTo === '') return 'has an empty replyTo'
    if (f.file !== null || f.line !== null || f.lineType !== null) return 'is a reply (replyTo) but also names a file, line or lineType'
    return null
  }
  if (f.file === null || f.line === null || f.lineType === null) return 'is neither a reply (replyTo) nor an inline comment (file, line and lineType)'
  return null
}

export function parseBatch(text: string): Batch | { error: string } {
  let v: unknown
  try {
    v = JSON.parse(text)
  } catch (e) {
    return { error: `the batch is not valid JSON: ${e instanceof Error ? e.message : String(e)}` }
  }
  if (!isObj(v)) return { error: 'the batch is not a JSON object' }
  if (!strOrNull(v.summary) || v.summary === undefined) return { error: 'summary must be a string or null' }
  if (!strOrNull(v.mergeOrder) || v.mergeOrder === undefined) return { error: 'mergeOrder must be a string or null' }
  if (!Array.isArray(v.findings)) return { error: 'findings must be an array' }
  if (!Array.isArray(v.dropped)) return { error: 'dropped must be an array' }
  for (let i = 0; i < v.findings.length; i++) {
    const p = findingProblem(v.findings[i])
    if (p) return { error: `finding ${i} ${p}` }
  }
  for (let i = 0; i < v.dropped.length; i++) {
    const d = v.dropped[i]
    if (!isObj(d) || typeof d.text !== 'string' || typeof d.reason !== 'string') return { error: `dropped ${i} needs a text and a reason, both strings` }
  }
  return v as unknown as Batch
}

// The merge-order warning is the summary's first line, unless the summary
// already opens with it (its first 40 characters, as the reference compares).
export function withMergeOrder(b: Batch): Batch {
  const mo = b.mergeOrder
  if (mo && b.summary && !b.summary.startsWith(mo.slice(0, 40))) return { ...b, summary: `${mo}\n${b.summary}` }
  if (mo && !b.summary) return { ...b, summary: mo }
  return b
}

// A finding as the person is told it: the summary, or a finding by its index,
// tag and place. The place is the reviewer's text, so it is cleaned.
export function findingName(finding: number | 'summary', batch: Batch | null): string {
  if (finding === 'summary') return 'the summary'
  const f = batch?.findings[finding]
  if (f === undefined) return `finding ${finding}`
  return `finding ${finding} (${f.tag}, ${clean(f.replyTo !== null ? `a reply to comment ${f.replyTo}` : `${f.file}:${f.line}`).replace(/\s+/g, ' ').trim()})`
}

// At most `n` of them, and how many more.
export function someNames(names: string[], n = 5): string {
  return names.length <= n ? names.join('; ') : `${names.slice(0, n).join('; ')}; and ${names.length - n} more`
}

export type StepRef = { entry: number; finding: number | 'summary'; role: 'summary' | 'unresolve' | 'reply' | 'resolve' | 'inline' }

const COMMENT = 'mcp__antler__pr_comment'

// Summary, then each reply (with the resolve or reopen that goes with it),
// then the inline comments. `myThreads`/`resolvedThreads` hold thread root ids;
// `replyTo` is read as the root. A resolve or reopen on a thread the person
// did not start is dropped and the reply kept. One unresolve per thread, before
// its first reply, and one resolve, after its last: a reply into a thread
// already resolved is refused by the server, and a second resolve or unresolve
// changes nothing. Each belongs to the group of the reply that asked for it
// (the first to ask a reopen, the last to ask a resolve), so striking that
// reply takes it too. `evidence` and `dropped` are for the verifier and the
// person's own reading: never part of an entry.
export function chainEntries(
  b: Batch,
  ctx: { org: string; repo: string; id: string; myThreads: ReadonlySet<string>; resolvedThreads: ReadonlySet<string> },
): { entries: RoutineEntry[]; refs: StepRef[] } {
  const entries: RoutineEntry[] = []
  const refs: StepRef[] = []
  const base = { id: ctx.id, repo: [ctx.repo], for: ctx.org }
  const push = (e: RoutineEntry, finding: number | 'summary', role: StepRef['role']) => {
    refs.push({ entry: entries.length, finding, role })
    entries.push(e)
  }
  const comment = (f: Finding, anchor: Record<string, unknown>): RoutineEntry['args'] => ({
    ...base, message: f.text, ...anchor, ...(f.tag === 'blocker' && !f.side ? { blocker: true } : {}),
  })

  if (b.summary) push({ tool: COMMENT, args: { ...base, message: b.summary }, heldOnStrike: true }, 'summary', 'summary')

  // Per thread: its first and last reply, the first reply asking to reopen
  // it and the last asking to resolve it, each by finding index.
  const first = new Map<string, number>()
  const last = new Map<string, number>()
  const reopener = new Map<string, number>()
  const resolver = new Map<string, number>()
  b.findings.forEach((f, i) => {
    if (f.replyTo === null) return
    if (!first.has(f.replyTo)) first.set(f.replyTo, i)
    last.set(f.replyTo, i)
    if (f.reopen && !reopener.has(f.replyTo)) reopener.set(f.replyTo, i)
    if (f.resolve) resolver.set(f.replyTo, i)
  })
  b.findings.forEach((f, i) => {
    const t = f.replyTo
    if (t === null) return
    const mine = ctx.myThreads.has(t)
    const thread = { ...base, comment_id: t }
    const opens = reopener.get(t)
    if (first.get(t) === i && opens !== undefined && mine && ctx.resolvedThreads.has(t)) push({ tool: 'mcp__antler__comment_unresolve', args: thread, group: opens }, opens, 'unresolve')
    push({ tool: COMMENT, args: comment(f, { reply: t }), group: i }, i, 'reply')
    const closes = resolver.get(t)
    if (last.get(t) === i && closes !== undefined && mine) push({ tool: 'mcp__antler__comment_resolve', args: thread, group: closes }, closes, 'resolve')
  })

  b.findings.forEach((f, i) => {
    if (f.replyTo !== null) return
    push({ tool: COMMENT, args: comment(f, { file: f.file, line: f.line, line_type: f.lineType }) }, i, 'inline')
  })
  return { entries, refs }
}
