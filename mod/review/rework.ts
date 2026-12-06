import type { EngineInterface } from 'claude-code'

import { clean } from '../queue/outcome'
import { AGENT_TIMEOUT_MS, REVIEWER, fillPrompt, readPrompt, wakeAndWait } from './agents'
import { findingName, parseBatch, someNames } from './batch'
import type { Batch, StepRef } from './batch'
import { MAX_FAILURES, MAX_RETRIES, MAX_REWORKS } from './decide'
import { setReviewAgent } from './model'
import { prDir, retryPath, reworkPath, roundDir } from './paths'
import type { Settings } from './settings'
import { appendHistory, clearFile, readBatch, readJson, readRetry, readRework, writeJson, writeText } from './store'
import type { HistoryRow, PrEntry, RetryFile, ReworkFile, ReworkItem } from './store'
import {
  Discard, Failed, Lost, Offline, agent, ask, batchAt, checkpoint, cloneFor, contextOf, freshRound, keyOf, log, noteCost, noteRan,
  noteTick, patch, plural, prNow, prReadArgv, queueRound, recorded, reviewerGate, roleLeft, roundGate, say, settle, short, spent, tell, verify,
} from './tick'
import type { Ctx, RoundGate, RoundOf, Run } from './tick'

// What the PR review routine does with a decided chain once the sink has
// recorded it (`outcome.ts`), run by the orchestrator's tick before discovery:
//
// - Rework: what the person struck (with the summary held for it), a review
//   they denied whole, and a comment the server refused when it was queued go
//   back to the round's reviewer with their reasons, if the pull request's
//   head has not moved: woken in this session if it is still there, else a
//   fresh reviewer seeded from the bucket. It writes only replacements, in a
//   round of their own; a fresh verifier checks them; they are queued as a new
//   chain, with a summary only where the old one was held. At most two
//   rework rounds on a head, and none past its two failures.
// - Retry: the steps of an approved chain that did not send, for a reason
//   that says nothing of the review, queued again from the round's
//   `verified.json` as they were, at most twice.
//
// Either, once done or given up, leaves its file as the tombstone.

const COMMENT_ROLES: readonly StepRef['role'][] = ['summary', 'reply', 'inline']

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

// What each item came back for, as the reviewer is told it.
const WHY: Record<ReworkItem['why'], string> = {
  struck: 'struck by the person',
  denied: 'the person denied the whole review',
  held: 'held back because a comment was struck: write it again for what has actually posted, with your replacements',
  refused: 'refused by the server when it was queued',
  unsent: 'not sent',
}

// --- rework ----------------------------------------------------------------

// `tick`: the context of the tick that runs it, which it shares (and marks a
// pull request it leaves for now in); left out, one of its own.
export async function runRework($: EngineInterface, s: Settings, org: string, e: PrEntry, tick?: Ctx): Promise<void> {
  const c = tick ?? (await contextOf($, s, org))
  const path = reworkPath(c.root, c.org, e.repo, e.id, e.round)
  const asked = await readRework($, path)
  if (asked === null) return
  // The round whose batch the items index: this one, or, for a rework round
  // whose chain never reached the server, the round it reworked.
  const old = roundDir(c.root, c.org, e.repo, e.id, asked.round)
  const before = await readBatch($, `${old}/verified.json`)
  if (e.reworks >= MAX_REWORKS && e.reworkHead === asked.head) {
    await drop($, c, e, asked, before, 'it was reworked twice on this head')
    await tell($, `PR #${e.id}: reworked twice, skipped until a new push: ${asked.items.map((i) => findingName(i.finding, before)).join('; ')}`)
    return
  }
  if (e.failures >= MAX_FAILURES && e.failedHead === asked.head) {
    await drop($, c, e, asked, before, 'its review failed twice on this head')
    // The failure itself was told when it was counted; what it costs is told now, by name.
    await tell($, `PR #${e.id}: not reworked, as its review failed twice on this head: ${asked.items.map((i) => findingName(i.finding, before)).join('; ')}`)
    return
  }
  const where = await cloneFor($, c, e.repo)
  if ('why' in where) throw new Discard(where.why)
  const clone = where.clone
  // Merged or declined since: nothing of it is ever posted.
  const now = await prNow($, c, e.repo, e.id, clone)
  if (now.state !== 'open') return drop($, c, e, asked, before, `the pull request is ${clean(now.state)}`)
  const { head, json: pr } = now
  if (head !== asked.head) {
    // Reviewed again at the new head by discovery, from the decided head.
    await clearFile($, path)
    await log($, c, `${e.repo} #${e.id}: moved to ${short(head)}, so what round ${asked.round} sent back for rework is dropped`)
    return
  }
  const range = await readJson($, `${old}/range.json`)
  if (!isObj(range) || typeof range.base !== 'string') return drop($, c, e, asked, before, `round ${asked.round} has no range.json to rework it from`)
  const n = await freshRound($, c, e.repo, e.id, e)
  const dir = roundDir(c.root, c.org, e.repo, e.id, n)
  // Written first: the folder is this round's from now on.
  await writeJson($, `${dir}/pr.json`, pr)
  // A round of its own, so the reviewer kept for it never writes over the
  // round it reworks, and a rework that fails drops only its own agents.
  const run: Run = { key: keyOf(e.repo, e.id), repo: e.repo, id: e.id, head, round: n, startedAt: await $.clock.now(), ended: [] }
  await patch($, c, run.key, (x) => (x === undefined ? x : { ...x, inflight: { head, mode: e.mode ?? 'full', startedAt: run.startedAt, round: n } }))
  await noteTick($, { current: { repo: e.repo, id: e.id, mode: 'rework' } })
  say($, c, `reworking ${e.repo} #${e.id}: what round ${asked.round} sent back`)
  const from = await spent($)
  let offline = false
  try {
    const comments = await ask($, c, prReadArgv(c.org, 'comments', e.repo, e.id), clone)
    await writeJson($, `${dir}/comments.json`, comments)
    await writeJson($, `${dir}/range.json`, { ...range, rework: { of: asked.round, items: asked.items } })
    for (const f of ['old.patch', 'new.patch', 'interdiff.patch']) {
      if (await $.fs.exists(`${old}/${f}`)) await writeText($, `${dir}/${f}`, (await $.fs.read(`${old}/${f}`)) as string)
    }
    const mode = typeof range.mode === 'string' ? range.mode : (e.mode ?? 'full')
    const g = await roundGate($, c, run, clone, mode, range.base)
    const message = reworkMessage(asked, before, { repo: e.repo, id: e.id, file: `${dir}/batch.json`, old, prDir: prDir(c.root, c.org, e.repo, e.id) })
    run.reviewer = await reviewer($, run, e.agentId, g, clone, message, old)
    await batchAt($, `${dir}/batch.json`, 'the reviewer')
    await checkpoint($, c, run, clone)
    const verified = await verify($, c, run, g, clone, `This draft is a rework of round ${asked.round}: it holds only replacements for the items in range.json's \`rework\`. Verify those, and add nothing back.`)
    // A summary only where the old one was held back, or denied with the rest,
    // and no more findings than came back: the reviewer was asked for
    // replacements of those, and only those.
    const room = asked.items.filter((i) => i.finding !== 'summary').length
    if (verified.findings.length > room) {
      await log($, c, `${e.repo} #${e.id}: the rework of round ${asked.round} held ${plural(verified.findings.length, 'finding')}; ${plural(verified.findings.length - room, 'finding')} past the ${room} sent back were left out`)
    }
    const capped = { ...verified, findings: verified.findings.slice(0, room) }
    const batch: Batch = asked.items.some((i) => i.finding === 'summary') ? capped : { ...capped, summary: null, mergeOrder: null }
    const title = isObj(pr) && typeof pr.title === 'string' ? pr.title : ''
    const r: RoundOf = { key: run.key, repo: e.repo, id: e.id, title, head, round: n, clone, run }
    const q = await queueRound($, c, r, batch, comments)
    const kept = await recorded($, c, r, q, { rework: asked.round })
    await clearFile($, path)
    if (!kept) throw new Lost(roleLeft(r))
    offline = q.offline
  } catch (err) {
    await settle($, c, run, err)
    if (!(err instanceof Failed || err instanceof Discard)) throw err
    // Left for the rest of the tick: a fresh review over it now would orphan
    // the rework it still owes and start its failures again.
    c.busy.set(run.key, `its rework stopped part-way: ${err.message}`)
    return
  } finally {
    await noteTick($, { current: null })
    await noteCost($, c, run, from)
  }
  if (offline) throw new Offline('a dry run of its rework could not reach the server')
}

// The round's reviewer, if this session still has it: its gate moved to the
// new round's batch, then woken with the message. Otherwise a fresh one, told
// the same and pointed at the bucket, since it never saw the review.
async function reviewer($: EngineInterface, run: Run, was: string | undefined, g: RoundGate, clone: string, message: string, old: string): Promise<string> {
  const ctx = reviewerGate(g, clone)
  if (was !== undefined && (await alive($, was))) {
    await setReviewAgent($, was, ctx)
    run.ended.push(was)
    const r = await wakeAndWait($, was, message, AGENT_TIMEOUT_MS)
    await noteRan($, run, 'reviewer', was)
    if ('error' in r) throw new Failed(`the reviewer gave no answer to its rework: ${r.error}`)
    if (r.reason !== 'answer') throw new Failed(`the reviewer's turn ended with ${r.reason}`)
    return was
  }
  const seed = `You did not write that review: read what was queued (${old}/verified.json) and how each of its steps ended (history.jsonl, in the folder above it) before you write.`
  return agent($, run, REVIEWER, `${fillPrompt(await readPrompt($, REVIEWER), g.vars)}\n\n${message}\n\n${seed}`, ctx)
}

// Listed by the engine, and not ended for good: an idle agent, or one whose
// turn completed, takes a message and answers it with a turn of its own.
async function alive($: EngineInterface, agentId: string): Promise<boolean> {
  try {
    const a = (await $.agent.list()).find((x) => x.id === agentId)
    return a !== undefined && a.status !== 'failed' && a.status !== 'killed'
  } catch {
    return false
  }
}

function reworkMessage(asked: ReworkFile, batch: Batch | null, o: { repo: string; id: string; file: string; old: string; prDir: string }): string {
  const items = asked.items.map((i) => {
    const reason = i.why === 'held' ? '' : `: ${indent(i.reason)}`
    return `- ${itemName(i.finding, batch)}, ${WHY[i.why]}${reason}`
  })
  return [
    `Rework needed: ${plural(asked.items.length, 'item')} of your review of ${o.repo} #${o.id} at ${short(asked.head)} (round ${asked.round}) came back. Write replacements for these, and only these, to ${o.file}, as the Rework section of your instructions says. What was queued is ${o.old}/verified.json; how each of its steps ended is in ${o.prDir}/history.jsonl.`,
    '',
    ...items,
  ].join('\n')
}

// How the reviewer knows an item: the summary, or a finding by its index, its
// place and the start of its text.
function itemName(finding: number | 'summary', batch: Batch | null): string {
  if (finding === 'summary') return 'the summary'
  const f = batch?.findings[finding]
  if (f === undefined) return `finding ${finding}`
  const where = f.replyTo !== null ? `a reply to comment ${f.replyTo}` : `${f.file}:${f.line}`
  return `finding ${finding} (${f.tag}, ${where}) "${clean(f.text).replace(/\s+/g, ' ').trim().slice(0, 160)}"`
}


// A reason from the person or the server, its later lines indented under the item.
function indent(reason: string): string {
  return clean(reason).trim().split('\n').join('\n    ')
}

// Rework that will not be made: the file is cleared, each item logged with
// its reason, and a refused comment, which never reached the chain, kept in
// the history as failed with the server's words.
async function drop($: EngineInterface, c: Ctx, e: PrEntry, asked: ReworkFile, batch: Batch | null, why: string): Promise<void> {
  const at = await $.clock.now()
  const rows: HistoryRow[] = asked.items
    .filter((i) => i.why === 'refused')
    .map((i) => {
      const f = typeof i.finding === 'number' ? batch?.findings[i.finding] : undefined
      return {
        at, round: asked.round, head: asked.head, finding: i.finding, ...(f !== undefined ? { tag: f.tag, side: f.side } : {}),
        outcome: 'failed' as const, reason: `refused when it was queued: ${clean(i.reason).trim().slice(0, 2000)}`,
      }
    })
  await appendHistory($, c.root, c.org, e.repo, e.id, rows)
  await clearFile($, reworkPath(c.root, c.org, e.repo, e.id, e.round))
  for (const i of asked.items) {
    await log($, c, `${e.repo} #${e.id}: ${itemName(i.finding, batch)} of round ${asked.round} is not reworked, as ${why}: ${WHY[i.why]}${i.why === 'held' ? '' : `: ${i.reason}`}`)
  }
}

// --- retry -----------------------------------------------------------------

// A send to make again that is given up: the person approved those comments
// and was never told they did not go. Named, and not waited on.
async function toldUnsent($: EngineInterface, c: Ctx, e: PrEntry, asked: RetryFile, why: string): Promise<void> {
  const batch = await readBatch($, `${roundDir(c.root, c.org, e.repo, e.id, asked.round)}/verified.json`)
  const names = asked.steps.filter((x) => COMMENT_ROLES.includes(x.role)).map((x) => findingName(x.finding, batch))
  if (names.length === 0) return
  void tell($, `PR #${e.id}: ${plural(names.length, 'comment')} of round ${asked.round} not sent again: ${why} (${someNames(names)})`)
}

export async function runRetry($: EngineInterface, s: Settings, org: string, e: PrEntry, tick?: Ctx): Promise<void> {
  const c = tick ?? (await contextOf($, s, org))
  const name = `${e.repo} #${e.id}`
  const path = retryPath(c.root, c.org, e.repo, e.id, e.round)
  const asked = await readRetry($, path)
  if (asked === null) return
  const comments = asked.steps.filter((x) => COMMENT_ROLES.includes(x.role)).length
  if (e.retries > MAX_RETRIES) {
    // The count stays past the limit on the entry, which the line reads.
    await clearFile($, path)
    await log($, c, `${name}: ${plural(comments, 'comment')} of round ${asked.round} could not be sent after ${MAX_RETRIES} retries, and are not queued again`)
    await tell($, `PR #${e.id}: ${plural(comments, 'comment')} could not be sent after ${MAX_RETRIES} retries`)
    return
  }
  const where = await cloneFor($, c, e.repo)
  if ('why' in where) throw new Discard(where.why)
  const now = await prNow($, c, e.repo, e.id, where.clone)
  if (now.state !== 'open') {
    await clearFile($, path)
    await log($, c, `${name}: the pull request is ${clean(now.state)}, so what did not send of round ${asked.round} is not sent again`)
    await toldUnsent($, c, e, asked, `the pull request is ${clean(now.state)}`)
    return
  }
  const head = now.head
  if (head !== asked.head) {
    // Its comments were written for the head that moved: never sent on another.
    await clearFile($, path)
    await log($, c, `${name}: moved to ${short(head)}, so what did not send of round ${asked.round} is not sent again`)
    await toldUnsent($, c, e, asked, `the pull request moved to ${short(head)}`)
    return
  }
  const dir = roundDir(c.root, c.org, e.repo, e.id, asked.round)
  // A read that fails throws, and the retry stays owed; only a file that is
  // gone or is no batch gives it up, since nothing could be sent again from it.
  const text = (await $.fs.exists(`${dir}/verified.json`)) ? ((await $.fs.read(`${dir}/verified.json`)) as string) : null
  const verified = text === null ? null : parseBatch(text)
  if (verified === null || 'error' in verified) {
    const why = verified === null ? 'is missing' : 'is not a review batch'
    await clearFile($, path)
    await log($, c, `${name}: round ${asked.round}'s verified.json ${why}${verified !== null ? ` (${verified.error})` : ''}, so what did not send is not sent again`)
    await tell($, `PR #${e.id}: ${plural(comments, 'comment')} of round ${asked.round} could not be sent again: its verified.json ${why}`)
    return
  }
  const pr = await readJson($, `${dir}/pr.json`).catch(() => null)
  const title = isObj(pr) && typeof pr.title === 'string' ? pr.title : ''
  const threads = await ask($, c, prReadArgv(c.org, 'comments', e.repo, e.id), where.clone)
  const r: RoundOf = { key: keyOf(e.repo, e.id), repo: e.repo, id: e.id, title, head, round: asked.round, clone: where.clone }
  // The chain built again from the round's verified batch, against the
  // threads as they are now (a thread reopened already needs no unresolve),
  // keeping only the steps that did not go: a summary that posted is not among them.
  const q = await queueRound($, c, r, verified, threads, (ref) => asked.steps.some((x) => x.finding === ref.finding && x.role === ref.role))
  const kept = await recorded($, c, r, q, { retry: true })
  // Kept while its chain waits: the sink clears it once that chain is decided,
  // so a chain withdrawn or released unsent is made again from it. Nothing
  // queued (every step refused, and sent back for rework): nothing to wait on.
  if (q.item === null) await clearFile($, path)
  if (!kept) throw new Lost(roleLeft(r))
  if (q.offline) throw new Offline('a dry run of what is sent again could not reach the server')
}
