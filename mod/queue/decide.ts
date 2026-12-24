import type { EngineInterface, JsonValue } from 'claude-code'

import { readField } from './cli'
import {
  agentWaiting,
  approveBy,
  cardTitles,
  claimStep,
  claimWaiting,
  failPreflight,
  finishStep,
  holders,
  holdInFlight,
  listQueue,
  markInflight,
  patchItem,
  readyItems,
  readyRoutine,
  recordQuiet,
  recordTold,
  recoverOne,
  releaseInFlight,
  removeReported,
  returnToWaiting,
  send,
  settle,
  strikeSteps,
  toldRows,
  unfinished,
} from './model'
import type { Decision, Item, Press, Step, Told } from './model'
import { PANE } from './open'
import { clean, kindOf, outcomeMessage, rewaitedMessage } from './outcome'
import { previewAgain } from './prepare'
import { decidedText } from './summary'
import type { Preflight } from '../types'

// The decide core: every decision on a queued write — a typed command, a menu
// press, the pane — goes through `approve` or `deny` here, or, for a routine's
// chain, `strike` (one step out, the rest still to decide) and `dismiss` (a
// deny that asks the routine for no rework); every approved write is sent by
// the one runner below, one at a time. Delivery to the agent
// is gated here too (`maybeDeliver`): one message per round, which starts a
// turn only when the agent has something to do (`tellAgent`).

// What a decision did with each id it named: taken, or why not.
export type IdReport = { id: number; ok: boolean; why?: string }

// The one sequential runner. Every approve appends its items to this chain, so
// an approve made while another item is mid-send queues behind it: two sends
// never overlap. It never rejects: each link catches whatever its run threw.
let runner: Promise<void> = Promise.resolve()
// Items appended and not yet run to the end; delivery waits while any are.
let queued = 0

// Whether the list (the queue's own UI) has the keyboard. While it has, the
// person may still be deciding, so nothing is delivered (Delivery, the
// person's "user must defocus/close the queue window").
//
// Asked live when the gate decides (`listHolds`): a pick being decided in the
// list (`deciding`, its dialog up or its answer being stored) holds, and so
// does the pane holding the keyboard on any surface, as the engine's own
// record (`$.ui.panes()`) says now. Never a remembered drawing: a surface that
// detached, a pane unloaded or hidden behind a tab draws nothing more, and a
// remembered "focused" would hold delivery for good. `keyboard` is the last
// drawing's word, used only where the engine cannot be asked.
let keyboard = false
let deciding = false

export function listHasKeyboard(on: boolean): void {
  keyboard = on
}

export function listDeciding(on: boolean): void {
  deciding = on
}

// Whether a turn of the main loop is running: from a `turn.start` with no
// `agentId` to its `turn.complete` (hooks.ts). A message that wakes the agent
// then enters that turn (`wait: false`) instead of starting another once it
// ends. It starts false, a reload included, and errs that way: a wrong false
// costs a turn of its own, as every message cost before; never a message.
let mainTurn = false

export function setMainTurn(running: boolean): void {
  mainTurn = running
}

export function mainTurnRunning(): boolean {
  return mainTurn
}

export async function listHolds($: EngineInterface): Promise<boolean> {
  if (deciding) return true
  let panes: readonly { id: string; isFocused: boolean }[]
  try {
    panes = await $.ui.panes()
  } catch {
    return keyboard
  }
  return panes.some((p) => p.id === PANE && p.isFocused)
}

// Resolves once every item approved so far has run. For a caller that must
// see the outcome of its own press (the pane), and for tests.
export function idle(): Promise<void> {
  return runner
}

// For tests: the module's own state back to a fresh load, after the runner
// has drained. Every test shares this module, so one that fails mid-run must
// not leave the next a queued round, a timer or the keyboard.
export async function resetForTests(): Promise<void> {
  await runner
  timer?.cancel()
  timer = undefined
  net?.cancel()
  net = undefined
  offers = 0
  runner = Promise.resolve()
  queued = 0
  keyboard = false
  deciding = false
  delivering = false
  again = false
  holdStart = undefined
  routineSink = undefined
  mainTurn = false
}

// Why `id` was not taken, from the store as it is now.
export function whyNot(id: number, items: readonly Item[]): string {
  if (!Number.isFinite(id) || id <= 0) return `#${id} is not an id in the queue`
  if (!Number.isInteger(id)) {
    const chain = Math.trunc(id)
    return `#${id} is a step of #${chain}: approve or deny #${chain} as a whole`
  }
  const i = items.find((x) => x.id === id)
  if (i === undefined) return `#${id} is not in the queue`
  if (holders(items, id) > 1) return `#${id} names more than one write in the queue, so neither was decided`
  if (i.status === 'denied') return `#${id} was denied`
  // Only a race: it was enqueued, or sent back to waiting, after this claim read the store.
  if (i.status === 'waiting') return `#${id} was not ready to take just then; try again`
  return `#${id} is already approved`
}

// One report per distinct id, in the order named: taken ones `ok`, the others
// with the reason they were left alone.
async function report($: EngineInterface, ids: readonly number[], taken: readonly Item[]): Promise<IdReport[]> {
  const got = new Set(taken.map((i) => i.id))
  const items = got.size === ids.length ? [] : await listQueue($).catch(() => [] as Item[])
  return ids.map((id): IdReport => (got.has(id) ? { id, ok: true } : { id, ok: false, why: whyNot(id, items) }))
}

// Claims the `waiting` items among `ids` as `approved` in one compare-and-set
// (a second press finds nothing waiting, so nothing is sent twice), mints one
// Decision for what this act took, and appends them, in id order, to the
// runner. Returns at once with a report per id; the sends follow.
export async function approve($: EngineInterface, ids: number[], press: Press): Promise<IdReport[]> {
  ids = [...new Set(ids)]
  // Held before the claim, so a session.start cannot tell a claimed item as not
  // sent while it is about to go; the ids not taken are let go at once, and
  // each taken one when its run ends.
  holdInFlight(ids)
  let taken: Item[]
  try {
    const as: Partial<Item> = press === 'auto' || press === 'bypass' ? { status: 'approved', auto: press } : { status: 'approved' }
    taken = (await claimWaiting($, ids, (i) => ({ ...i, ...as })))
      .map((i): Item => ({ ...i, ...as }))
      .sort((a, b) => a.id - b.id)
  } catch (e) {
    releaseInFlight(ids)
    throw e
  }
  const held = new Set(taken.map((i) => i.id))
  releaseInFlight(ids.filter((id) => !held.has(id)))
  if (taken.length > 0) {
    // Covers what this act took, never every id it named.
    const d = approveBy(press, taken.map((i) => i.id))
    queued += 1
    runner = runner.then(() => runAll($, taken, d)).catch(() => undefined)
  }
  return report($, ids, taken)
}

// Claims the `waiting` items among `ids` as `denied` with the person's
// words, and offers delivery. Nothing is sent.
export async function deny($: EngineInterface, ids: number[], reason: string): Promise<IdReport[]> {
  ids = [...new Set(ids)]
  const taken = await claimWaiting($, ids, (i) => ({ ...i, status: 'denied', reason }))
  await settle($, taken.map((i): Item => ({ ...i, status: 'denied', reason })))
  const out = await report($, ids, taken)
  // Guarded as the runner's offer is: a clock that cannot take a timer must not
  // reject a deny whose write is already stored. The next turn.complete or
  // session.start offers it.
  if (taken.length > 0) {
    try {
      offerDelivery($)
    } catch {
      // Nothing to do now.
    }
  }
  return out
}

// Offered once a decision has stored an outcome. Guarded as `deny`'s offer
// is: the next turn.complete or session.start offers it otherwise.
function offerQuietly($: EngineInterface): void {
  try {
    offerDelivery($)
  } catch {
    // Nothing to do now.
  }
}

const NOT_ROUTINE = 'only a routine item can be dismissed'

// The person does not want a routine's item at all ("not now", "I'll do this
// one myself"): each `waiting` one among `ids` is claimed as `denied` and
// marked `dismissed`, so the routine does not rework it. Nothing is sent. An
// agent's write is denied, never dismissed. Whether an item has an origin is
// read first and is fixed from its enqueue, so only the claim needs to be the
// compare-and-set.
export async function dismiss($: EngineInterface, ids: number[]): Promise<IdReport[]> {
  ids = [...new Set(ids)]
  const before = await listQueue($)
  const routine = ids.filter((id) => before.find((i) => i.id === id)?.origin !== undefined)
  const taken = routine.length === 0 ? [] : await claimWaiting($, routine, (i) => ({ ...i, status: 'denied', dismissed: true }))
  await settle($, taken.map((i): Item => ({ ...i, status: 'denied', dismissed: true })))
  const got = new Set(taken.map((i) => i.id))
  const after = got.size === ids.length ? [] : await listQueue($).catch(() => [] as Item[])
  const out = ids.map((id): IdReport => {
    if (got.has(id)) return { id, ok: true }
    const i = before.find((x) => x.id === id)
    return i !== undefined && i.origin === undefined ? { id, ok: false, why: NOT_ROUTINE } : { id, ok: false, why: whyNot(id, after) }
  })
  if (taken.length > 0) offerQuietly($)
  return out
}

// Why step `n` of `id` was not struck, from the store as it is now.
function whyNotStruck(id: number, n: number, items: readonly Item[]): string {
  const i = items.find((x) => x.id === id)
  if (i === undefined) return `#${id} is not in the queue`
  if (i.origin === undefined || i.steps === undefined) return `#${id} is not a routine chain: only a routine chain's steps can be struck`
  if (i.status !== 'waiting') return whyNot(id, items)
  const s = i.steps.find((x) => x.n === n)
  if (s === undefined) return `#${id} has no step ${n}`
  if (s.status !== 'waiting') return `#${id}.${n} is already ${s.status}`
  // Only a race: it was struck or decided, and put back, after the strike read the store.
  return `#${id}.${n} was not ready to strike just then; try again`
}

// The person strikes step `n` of a waiting routine chain (`strikeSteps`):
// nothing is sent, and the rest of the chain still waits for its approval.
// A strike that struck the last step denied the chain, so it is ready, and
// delivery is offered.
export async function strike($: EngineInterface, id: number, n: number, reason: string): Promise<IdReport> {
  const r = await strikeSteps($, id, n, reason)
  if (r === 'not-waiting') return { id, ok: false, why: whyNotStruck(id, n, await listQueue($).catch(() => [] as Item[])) }
  if (r === 'denied') offerQuietly($)
  return { id, ok: true }
}

// One approve's items, one after another. Each releases its own hold when its
// run ends, however it ends; the round then offers delivery. Never throws: the
// runner chain must not reject, or every later approve would be skipped.
async function runAll($: EngineInterface, items: readonly Item[], d: Decision): Promise<void> {
  try {
    for (const was of items) {
      let cut = false
      try {
        if (was.steps !== undefined) await runChain($, was, d)
        else await runSingle($, was, d)
      } catch {
        // A store write failed mid-run. The item is told now, as a reload
        // would tell it (approved: not sent; in flight: outcome unknown), so it
        // does not hold every later delivery. The next item still runs.
        cut = true
      } finally {
        releaseInFlight([was.id])
      }
      if (cut) await recoverOne($, was.id).catch(() => undefined)
    }
  } finally {
    queued -= 1
  }
  try {
    offerDelivery($)
  } catch {
    // No timer: the next turn.complete or session.start offers it.
  }
}

const NOT_PREVIEWED = 'NOT SENT — antler could not preview it again before the send, so it was not sent on a preview nobody saw.'
// Under `bypass` nobody is asked again, so a changed dry run is accepted, but
// one that now fails says the write would too: told as a failure, not sent.
const nowFails = (preview: string): string => `NOT SENT — its dry run now fails, so it was not sent. It now reads:\n${clean(preview)}`
const NO_SINGLE_PREFLIGHT = 'NOT SENT — it asks for a preflight, which only a chain is checked by, so it was not sent unchecked.'

// Why the re-check could not run, when the reason is plain: the directory the
// write was queued from is gone (a worktree removed before the approval), so
// the agent is told that rather than left to guess at it. Anything else, or an
// engine that cannot say, keeps the general words.
async function notPreviewed($: EngineInterface, cwd: string): Promise<string> {
  try {
    if (!(await $.fs.exists(cwd))) {
      return `NOT SENT — the directory it was queued from (${clean(cwd)}) no longer exists, so antler could not preview it again and nothing was sent. Queue it again from a directory that exists.`
    }
  } catch {
    // The general words.
  }
  return NOT_PREVIEWED
}

// A notice only, after the store is written: a toast that fails must never
// leave an item unsettled.
function toast($: EngineInterface, text: string): void {
  try {
    void Promise.resolve($.ui.toast(text)).catch(() => undefined)
  } catch {
    // Nothing to tell.
  }
}

const why = (e: unknown) => (e instanceof Error ? e.message : String(e))

// The dry run made again just before the send (D4); null when it could not
// run at all, which is told as not sent, never sent unseen.
async function repreview($: EngineInterface, item: Parameters<typeof previewAgain>[1]): Promise<Awaited<ReturnType<typeof previewAgain>>> {
  try {
    return await previewAgain($, item)
  } catch {
    return null
  }
}

// Tells the agent that a write it queued went back to wait (`rewaitedMessage`),
// into the running main turn when there is one, as a failure would be. A
// routine's item is the routine's, which the agent did not queue: it is not
// told. A delivery that fails costs the agent the message, never the person
// the write: it still waits in the list.
async function tellRewaited($: EngineInterface, item: Item, now: Item): Promise<void> {
  if (item.origin !== undefined) return
  try {
    const titles = await cardTitles($, [item]).catch(() => undefined)
    const text = rewaitedMessage(item, now, titles?.get(item.id))
    await recordQuietly($, text, [item])
    await $.prompt.submit({ text, ...(mainTurn ? { wait: false } : {}) })
  } catch {
    // Nothing more to do: the person has the toast and the list.
  }
}

// A single write: previewed again, then sent, then settled as soon as its own
// send is over. A preview that moved sends it back to `waiting` for the person
// to decide again on what it would do now (Ruling 4), reported to nobody yet.
async function runSingle($: EngineInterface, was: Item, d: Decision): Promise<void> {
  // A preflight is honoured for a chain (`runChain`), and a routine queues
  // nothing else; a single write that asks for one is never sent unchecked.
  if (was.preflight !== undefined) {
    await settle($, [{ ...was, status: 'failed', outcome: NO_SINGLE_PREFLIGHT }])
    return
  }
  let item = was
  if (item.previewKind === 'dry-run') {
    const r = await repreview($, item)
    if (r === null) {
      await settle($, [{ ...item, previewOk: false, status: 'failed', outcome: await notPreviewed($, item.cwd) }])
      toast($, `antler write #${item.id} could not be previewed again, so it was not sent`)
      return
    }
    const bypass = d.press === 'bypass'
    // Failing is no reason to ask under `bypass`, but it is one not to send.
    if (bypass && !r.previewOk) {
      await settle($, [{ ...item, preview: r.preview, previewOk: false, status: 'failed', outcome: nowFails(r.preview) }])
      return
    }
    if (!r.same && !bypass) {
      // False: no longer approved (told already); nothing to say then.
      if (await returnToWaiting($, item.id, { preview: r.preview, previewOk: r.previewOk, previewAt: r.previewAt })) {
        toast($, `antler write #${item.id} changed while it waited: check it and approve again`)
        await tellRewaited($, item, { ...item, preview: r.preview, previewOk: r.previewOk })
      }
      return
    }
    item = { ...item, preview: r.preview, previewOk: r.previewOk, previewAt: r.previewAt, ...(r.same ? {} : { changed: true as const }) }
    await patchItem($, item.id, (i) => ({ ...i, previewAt: r.previewAt }))
  }
  // The stored copy says the send is out before it runs. Not approved any
  // more: something told it already, so nothing is sent.
  if (!(await markInflight($, item.id))) return
  let out: Item
  try {
    out = await send($, item, d)
  } catch (e) {
    // `send` throws only before it runs anything.
    out = { ...item, status: 'failed', outcome: `NOT SENT — the queue could not send it: ${why(e)}` }
  }
  await settle($, [out])
}

type StepResult = Pick<Step, 'status' | 'outcome' | 'exitCode' | 'timedOut' | 'changed'>

// A chain: each step handed out once by `claimStep`, previewed again, sent,
// and its result written by `finishStep` — after every step handed out, a
// refused or failed one included, so the chain's hold is always released. The
// first failure stops the chain (`finishStep` marks the rest not run). A
// routine chain that asks for a preflight passes it first, or nothing of it
// is sent.
async function runChain($: EngineInterface, was: Item, d: Decision): Promise<void> {
  const id = was.id
  if (was.preflight !== undefined && !(await preflight($, was, was.preflight, d))) return
  for (;;) {
    const s = await claimStep($, id)
    if (s === null || s.step === undefined) return
    let r: StepResult
    try {
      r = await runStep($, s, d)
    } catch (e) {
      r = { status: 'failed', outcome: `NOT SENT — the queue could not send it: ${why(e)}` }
    }
    const after = await finishStep($, id, s.step, r)
    if (after === null || after.status !== 'inflight') return
  }
}

const MOVED = 'NOT SENT — the pull request moved since this review was queued'
const UNCHECKED = 'NOT SENT — the pull request could not be checked before sending: '

// Before any step of a routine chain is sent: the pull request's head must
// still be the one the review was written against, and then every waiting
// step's dry run must read as it did when the chain was queued. A `pr
// comment` dry run names no commit, so after a push that leaves its lines
// anchorable the step-by-step re-check alone reads the same, and would post
// comments against code they were not written for. Either failing is a diff
// error, and nothing of the chain is sent. A head that cannot be read, or a
// dry run that cannot be made again, sends nothing either, but is no diff
// error: it says nothing of the version the review was written for, so it
// must not discard a good review (`failPreflight`'s `unchecked`). A struck
// step is never sent, so it is not checked; a step with no dry run has
// nothing to compare, as in `runStep`. The chain stays `approved` throughout,
// so no strike, dismissal or withdrawal can take it meanwhile. A `bypass`
// approval takes a dry run that changed and still passes; the head it never
// waives. True: send the steps.
async function preflight($: EngineInterface, chain: Item, p: Preflight, d: Decision): Promise<boolean> {
  const head = await readField($, chain.bin, p.argv, chain.cwd, p.field)
  if ('error' in head) {
    await failPreflight($, chain.id, `${UNCHECKED}${clean(head.error)}`, 'unchecked')
    return false
  }
  if (head.value !== p.expect) {
    await failPreflight($, chain.id, MOVED, 'diff')
    return false
  }
  for (const s of chain.steps ?? []) {
    if (s.status !== 'waiting' || s.previewKind !== 'dry-run') continue
    const r = await repreview($, { bin: chain.bin, cwd: chain.cwd, argv: s.argv, stdin: s.stdin, preview: s.preview, previewOk: s.previewOk })
    if (r === null) {
      const why = (await notPreviewed($, chain.cwd)).replace(/^NOT SENT — /, '')
      await failPreflight($, chain.id, `${UNCHECKED}step ${s.n}: ${why}`, 'unchecked')
      return false
    }
    if ((!r.same && d.press !== 'bypass') || !r.previewOk) {
      await failPreflight($, chain.id, `NOT SENT — step ${s.n}'s preview changed, so nothing of the chain was sent. It now reads:\n${clean(r.preview)}`, 'diff')
      return false
    }
  }
  return true
}

// One step as `claimStep` handed it out. A preview that moved fails the step
// (decision 8): the chain was approved on what it showed then.
async function runStep($: EngineInterface, s: Item, d: Decision): Promise<StepResult> {
  let changed = false
  if (s.previewKind === 'dry-run') {
    const r = await repreview($, s)
    if (r === null) return { status: 'failed', outcome: await notPreviewed($, s.cwd) }
    if (d.press === 'bypass' && !r.previewOk) return { status: 'failed', outcome: nowFails(r.preview) }
    if (!r.same && d.press === 'bypass') {
      changed = true
    } else if (!r.same) {
      return {
        status: 'failed',
        outcome: `NOT SENT — its preview changed after the chain was approved, so it was not sent and the steps after it were not run. It now reads:\n${clean(r.preview)}`,
      }
    }
  }
  const out = await send($, s, d)
  return { status: out.status === 'sent' ? 'sent' : 'failed', outcome: out.outcome, exitCode: out.exitCode, timedOut: out.timedOut, ...(changed ? { changed: true as const } : {}) }
}

// How long after a decision, a round of sends or a hook's offer the gate is
// asked: a run of presses becomes one message rather than one each.
const OFFER_MS = 1500
let timer: { cancel: () => void } | undefined

// The safety net (Ruling 6): every NET_MS while something is ready, the gate is
// asked again. Delivery otherwise hangs on an event — a decision, a round of
// sends, a hook, a drawing without the keyboard, a close — and if the engine
// neither redraws nor closes the pane on Esc, nothing would ask until the
// person typed. The gate still decides live, so the net never sends past a
// list that has the keyboard or a send in flight. It runs from the clock,
// never from a drawing, and stops once nothing is ready.
const NET_MS = 15_000
let net: { cancel: () => void } | undefined
// Counts offers. A tick that finds nothing ready stops the net only when no
// offer came while it read: an offer made then saw the net running and armed
// none, so stopping it would strand what that offer was for.
let offers = 0

// Asks the gate OFFER_MS from now, and keeps the safety net running. Arming a
// timer writes no state, so a drawing may call this; the gate itself runs
// later, from the clock.
export function offerDelivery($: EngineInterface): void {
  offers += 1
  timer?.cancel()
  timer = $.clock.after(OFFER_MS, () => void maybeDeliver($).catch(() => undefined))
  net ??= $.clock.every(NET_MS, () => void netTick($).catch(() => undefined))
}

async function netTick($: EngineInterface): Promise<void> {
  // A round still running offers delivery itself when it ends.
  if (queued > 0) return
  const seen = offers
  // A routine's outcome counts only while there is a sink to hand it to, so a
  // session without one does not keep the net running for nothing; with one,
  // a sink that threw is asked again.
  const ready = (await readyItems($)).length + (routineSink !== undefined ? (await readyRoutine($)).length : 0)
  if (ready === 0) {
    if (seen === offers) {
      net?.cancel()
      net = undefined
    }
    return
  }
  await maybeDeliver($)
}

// A session that ends asks for nothing more; what is ready stays ready, and
// its hold ends with it: a round in the next is held afresh.
export function cancelDelivery(): void {
  timer?.cancel()
  timer = undefined
  net?.cancel()
  net = undefined
  holdStart = undefined
}

let delivering = false
let again = false

// A quiet round waits while the agent's own writes still wait for the person,
// so a run of approvals made one at a time reads as one message, but never
// longer than HOLD_MS: the person may have walked away. The start is kept here,
// not in the store, so a reload starts a fresh hold (at most HOLD_MS more)
// rather than one on a clock nobody can see; a quiet outcome is the one kind
// that can wait.
const HOLD_MS = 120_000
let holdStart: number | undefined

// True when the round should wait: quiet, the agent's writes still waiting,
// and the hold not yet used up. An act or continue round is never held.
async function holdsRound($: EngineInterface): Promise<boolean> {
  const ready = await readyItems($)
  if (ready.length === 0 || kindOf(ready) !== 'quiet' || (await agentWaiting($)) === 0) {
    holdStart = undefined
    return false
  }
  const now = await $.clock.now()
  holdStart ??= now
  return now - holdStart < HOLD_MS
}

// The gate (Delivery): one outcome message with every ready item the agent
// queued, and a routine's ready items handed to its sink, only when
// nothing approved is unfinished and the list does not have the keyboard.
// Asked through `offerDelivery` after every round of sends, every deny, and
// by the hooks; directly by whatever releases the keyboard.
export async function maybeDeliver($: EngineInterface): Promise<void> {
  if (delivering) {
    // Asked while a message is going out: look again when it has.
    again = true
    return
  }
  delivering = true
  try {
    do {
      again = false
      if (queued > 0 || (await listHolds($))) return
      if ((await unfinished($)) > 0) return
      if (await holdsRound($)) {
        // A routine's items are no part of the agent's round: they go on.
        await handToRoutine($)
        return
      }
      const went = await deliver($)
      // Told or not, this hold is over: a round asked again after a delivery
      // that failed is held afresh, as one after a delivery that went is.
      holdStart = undefined
      if (!went) return
    } while (again)
  } finally {
    delivering = false
  }
}

// How long a delivery waits for a view of it (a card's record, a card's row)
// before it goes on without it.
const RECORD_MS = 1000

// Waits for `work`, a write that only draws, at most RECORD_MS. It never fails
// the delivery and never holds it longer: a view lost or late costs the person
// a card, never the agent its message.
async function bounded($: EngineInterface, work: Promise<unknown>): Promise<void> {
  let timer: { cancel: () => void } | undefined
  try {
    const write = work.catch(() => undefined)
    const late = new Promise<void>((done) => {
      try {
        timer = $.clock.after(RECORD_MS, done)
      } catch {
        // No clock: do not wait at all.
        done()
      }
    })
    await Promise.race([write, late])
  } catch {
    // Nothing to do: the message goes regardless.
  } finally {
    try {
      timer?.cancel()
    } catch {
      // Nothing to cancel.
    }
  }
}

// The record the message's short card is drawn from (`recordTold`): lost or
// late, the message draws as the engine's plain row.
async function recordQuietly($: EngineInterface, text: string, items: readonly Item[]): Promise<void> {
  await bounded($, recordTold($, text, items))
}

// Where a routine's outcomes go (`setRoutineSink`): the items a routine
// queued, once they are ready, are handed to it and never put in an
// `[antler-queue]` message. The agent did not queue them and is not told.
// It is not handed `$`: the engine's hooks scan follows `$` only into a
// function declared in, or imported from, the module's own files, and refuses
// to load a module that passes it to a value such as this. A sink that needs
// the engine closes over the `$` of the hook that sets it, passing it on only
// to a declared function: `setRoutineSink((items) => onOutcome($, items))`.
export type RoutineSink = (items: Item[]) => Promise<void>
let routineSink: RoutineSink | undefined

// Undefined takes it away, and a routine's ready items then stay in the
// store, ready, until a sink is set.
export function setRoutineSink(sink: RoutineSink | undefined): void {
  routineSink = sink
}

// The routine's ready items first, then the agent's. True when either went.
async function deliver($: EngineInterface): Promise<boolean> {
  const handed = await handToRoutine($)
  return (await tellAgent($)) || handed
}

// Hands the routine its ready items and removes them once it took them. A
// sink that throws leaves them in the store, ready: the next offer, or the
// safety net, hands them over again. False when nothing was handed over.
async function handToRoutine($: EngineInterface): Promise<boolean> {
  const sink = routineSink
  if (sink === undefined) return false
  const items = await readyRoutine($)
  if (items.length === 0) return false
  try {
    await sink(items)
  } catch {
    return false
  }
  await removeReported($, items.map((i) => i.id))
  return true
}

// Tells the agent its ready items in one message and removes them once it
// went in. A round where every write went and nothing waits on it (`quiet`)
// goes as a row its next request carries, never a turn of its own; one that
// needs the agent (`act`), or where it said what it does next (`continue`),
// is submitted, into the running main turn when there is one. False when
// there was nothing to tell or nothing went in.
async function tellAgent($: EngineInterface): Promise<boolean> {
  const items = await readyItems($)
  if (items.length === 0) return false
  let text: string
  try {
    // A titles read that fails names a tool write by its command instead.
    text = outcomeMessage(items, await cardTitles($, items).catch(() => undefined))
  } catch {
    return false
  }
  if (kindOf(items) === 'quiet' && (await tellQuietly($, text, items))) return true
  try {
    // Never throws.
    await recordQuietly($, text, items)
    const r = await $.prompt.submit({ text, ...(mainTurn ? { wait: false } : {}) })
    // A hook may drop the prompt; then nothing entered and nothing is cleared.
    if (r.drop !== undefined) return false
  } catch {
    // Left in the store, ready: the next turn.complete (or session.start) offers it again.
    return false
  }
  await removeReported($, items.map((i) => i.id))
  return true
}

// A quiet round: the message as a `user` row, which waits for the agent's next
// request and goes in as a reminder, never starting a turn, then the card as a
// `system` row the person sees at once. True once the `user` row was taken:
// the agent is told, so the items leave the store then, before either view is
// written, and a reload while one is being written finds nothing to tell
// again. The views work from `items` in hand; they are the person's, bounded as
// a record is, and their failure costs the card, never a second telling. False
// when the engine has no such call, it threw or a hook refused it: the caller
// then submits the message as before, so nothing is lost.
async function tellQuietly($: EngineInterface, text: string, items: readonly Item[]): Promise<boolean> {
  try {
    const r = await $.session.append({ message: { type: 'user', name: 'antler.outcome', content: [{ type: 'text', text }] } })
    // Taken only when the engine says so: an answer of nothing could be a
    // row that was never stored, and an outcome never told is worse than one
    // told twice.
    if (r === undefined || r === null || r.deny !== undefined) return false
  } catch {
    return false
  }
  await removeReported($, items.map((i) => i.id))
  await bounded($, recordQuiet($, text))
  await bounded($, appendDecided($, items))
  return true
}

// A named row's data is held to 100,000 characters, which one Bash write's
// command (its body in it) or one line of output could pass, and a row the
// engine refuses costs the card. The card is a short one: each title and line
// is kept to HELD characters, past what a line of output shows (160).
const HELD = 300
const hold = (s: string) => (s.length > HELD ? `${s.slice(0, HELD - 1)}…` : s)
const held = (d: Told): Told => ({
  ...d,
  title: hold(d.title),
  line: hold(d.line),
  ...(d.steps !== undefined ? { steps: d.steps.map((s) => ({ ...s, line: hold(s.line) })) } : {}),
})

// The card of a quiet round, as a notice the model never reads: the decisions
// as a message's card records them, in its data, and the card's lines as its
// text, which the terminal shows the first of where no hook draws the row.
async function appendDecided($: EngineInterface, items: readonly Item[]): Promise<void> {
  const decisions = (await toldRows($, items)).map(held)
  // Plain data: every field is set or left out, never undefined.
  const data = { decisions } as unknown as JsonValue
  await $.session.append({ message: { type: 'system', name: 'antler.decided', content: [{ type: 'text', text: decidedText(decisions) }], data } })
}
