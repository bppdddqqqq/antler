import { atom, read, update } from 'claude-code'
import type { EngineInterface } from 'claude-code'

import { removeSnapshot, run, verifySnapshot, withFlag } from './cli'

import type { AutoLevel, AutoPhase, Card, CardFinal, Item, Status, Step, Told } from '../types'

export type { Item, Status, Step, Told }

// The one store: every queued write, from waiting until the agent is told its
// outcome. The shape tag moves when Item does; a reload under another tag reads
// absent. It has a key of its own, not the `queue-3` build's `queue`, so no
// write to it can overwrite what that build left before `migrateQueue3` reads it.
export const queue = atom({ plugin: 'antler', key: 'items' } as const, [], { shape: 'queue-4' })
// What a `queue-3` build kept: its queue and its outbox, under its own tag.
// Read and emptied only by `migrateQueue3`.
const queue3 = atom({ plugin: 'antler', key: 'queue' } as const, [], { shape: 'queue-3' })
const outbox3 = atom({ plugin: 'antler', key: 'outbox' } as const, [], { shape: 'queue-3' })
export const queueSeq = atom({ plugin: 'antler', key: 'queueSeq' } as const, 0)
// The highest write number this session has handed out: plain session state,
// never kept with the conversation, so a rewind -- which puts `queueSeq` back
// -- leaves it where it was (`nextIds`).
const queueHigh = atom({ plugin: 'antler', key: 'queueHigh' } as const, 0)
export const queueLatched = atom({ plugin: 'antler', key: 'queueLatched' } as const, false)
// The item whose details the list shows under its menu: none, or one id.
const queueOpen = atom({ plugin: 'antler', key: 'queueOpen' } as const, [])

// The card of each queued tool call, by `tool_use_id`. It outlives the item:
// the queue forgets a write once the agent is told, and the card still has to
// say how it ended, so `removeReported` writes the final state in here first.
export const cards = atom({ plugin: 'antler', key: 'cards' } as const, {} as Record<string, Card>)

// What each `[antler-queue]` result message reported, by `toldKey` of its exact
// text, written by `deliver` just before the submit. Its short card is drawn from
// this, never from the text: a command or a server's output inside the message
// cannot move or invent a line. A message with no record draws as the engine does.
// `quiet`: the message went as a row the agent's next request carries, and the
// person saw its card as the round's `antler.decided` row, so it draws as one
// dim line. Still `told-1`: a build that knows no `quiet` reads it as no record.
export const told = atom({ plugin: 'antler', key: 'told' } as const, {} as Record<string, Told[] | 'quiet'>, { shape: 'told-1' })

// Whether the strip above the prompt is drawn (`/antler-strip`); on until the
// person turns it off, and kept for the session.
export const stripVisible = atom({ plugin: 'antler', key: 'stripVisible' } as const, true)

// Auto-approve (`auto.ts`): the level typed in this session, null for the
// setting's, and the countdown under way.
const autoLevelAtom = atom({ plugin: 'antler', key: 'autoLevel' } as const, null as AutoLevel | null)
const autoArmedAtom = atom({ plugin: 'antler', key: 'autoArmed' } as const, null as number | null)
// Stored, where a reload in the middle of a turn, or after an Esc, still finds
// it. `running` until a turn is heard to end: a wrong one makes a write wait, a
// wrong `idle` would send it.
const autoPhaseAtom = atom({ plugin: 'antler', key: 'autoPhase' } as const, 'running' as AutoPhase)

// Set when an agent's turn ends with writes still pending, so the strip
// draws in its warning colour; the next turn starting clears it.
export const queueAlert = atom({ plugin: 'antler', key: 'queueAlert' } as const, false)

// The reads and writes of these atoms live here, beside the atoms: the hooks
// scan reads a state source only in the file that declares it, and follows `$`
// into an imported function only when it is a function declaration.
// `id`: one already drawn with `allocateIds` (a snapshot is named after it).
export async function enqueue($: EngineInterface, given: number | undefined, make: (id: number) => Item): Promise<Item> {
  const id = given ?? (await nextIds($, 1))
  const item = make(id)
  await update($, queue, (q) => [...q, item])
  return item
}

// Ids drawn before their item is built: a write that copies its input files
// takes its id first, because the copies' directory is named after it, and the
// migration gives an id-less old entry one. The same numbering as `enqueue`.
export async function allocateIds($: EngineInterface, n: number): Promise<number[]> {
  const last = await nextIds($, n)
  return Array.from({ length: n }, (_, k) => last - n + 1 + k)
}

// The last of `n` new write numbers. The person reads a number off a card and
// types it, so a number is never handed out while anything still holds it: the
// next is one past the highest of the counter, every item in the queue, every
// card, and the highest this session has handed out (`queueHigh`).
//
// The counter is kept with the conversation (`lasts: 'transcript'`, on every
// write: the last write decides whether a resume brings it back), so after
// `--resume`, where nothing else survives, numbering goes on from where it
// stood. That is all it is kept for. A rewind puts it back too ("a rewind puts
// back what stood there") while the queue keeps the writes queued after the
// rewind point; numbered from the counter alone, a new write took a number a
// waiting one held, and `/antler-approve 2` typed off the new card sent the
// old write (C1). `/clear` starts it without its value, and the items,
// cards and high-water mark, which are the session's, are what keep a number
// shown above the `/clear` from naming a new write.
//
// Read before the counter's compare-and-set, which is what serialises two
// draws: a second draw that loses the race runs again on the first's count.
async function nextIds($: EngineInterface, n: number): Promise<number> {
  const held = Math.max(
    counted(await read($, queueHigh)),
    ...(await read($, queue)).map((i) => counted(i.id)),
    ...Object.values(await read($, cards)).map((c) => counted(c.id)),
  )
  const last = await update($, queueSeq, (v) => Math.max(counted(v), held) + n, { lasts: 'transcript' })
  await update($, queueHigh, (h) => Math.max(counted(h), last))
  return last
}

// The counter as it was kept. A resume hands back what the transcript file
// holds, which anyone who can edit that file can change: anything but a
// count starts again rather than numbering a write NaN.
function counted(v: unknown): number {
  return typeof v === 'number' && Number.isSafeInteger(v) && v >= 0 ? v : 0
}

export async function latch($: EngineInterface): Promise<void> {
  await update($, queueLatched, () => true)
}

export function isLatched($: EngineInterface): Promise<boolean> {
  return read($, queueLatched)
}

const READY: readonly Status[] = ['sent', 'failed', 'denied']
const isReady = (i: Item) => READY.includes(i.status)

// The decided items that finished and the agent has not been told. An item a
// routine queued is never among them: its outcome is the routine's
// (`readyRoutine`), and no `[antler-queue]` message carries it.
export async function readyItems($: EngineInterface): Promise<Item[]> {
  return (await read($, queue)).filter((i) => isReady(i) && i.origin === undefined)
}

// The decided items a routine queued that finished and it has not been handed.
export async function readyRoutine($: EngineInterface): Promise<Item[]> {
  return (await read($, queue)).filter((i) => isReady(i) && i.origin !== undefined)
}

// The agent has been told: these leave the store. Only a ready item goes, so a
// stale id can never take a waiting or sending write with it.
export async function removeReported($: EngineInterface, ids: readonly number[]): Promise<void> {
  // Before the filter: an item gone from the queue with no final on its card
  // would leave the card unable to say how the write ended. A failure here is
  // swallowed: the queue filter below must still run, or the next delivery
  // tells the agent the same outcome again. A lost final costs a card that
  // reads `REMOVED`, never a second message.
  try {
    const dropped = (await read($, queue)).filter((i) => isReady(i) && ids.includes(i.id))
    if (dropped.length > 0) {
      const finals = new Map(dropped.map((i) => [i.id, finalOf(i)]))
      await update($, cards, (c) => {
        const next = { ...c }
        for (const [k, card] of Object.entries(c)) {
          const final = finals.get(card.id)
          if (final) next[k] = { ...card, final }
        }
        return next
      })
    }
  } catch {
    // The card loses its final; the write is still forgotten once.
  }
  await update($, queue, (q) => q.filter((i) => !(isReady(i) && ids.includes(i.id))))
}

function finalOf(i: Item): CardFinal {
  return {
    status: i.status,
    ...(i.outcome !== undefined ? { outcome: i.outcome } : {}),
    ...(i.reason !== undefined ? { reason: i.reason } : {}),
    ...(i.timedOut !== undefined ? { timedOut: i.timedOut } : {}),
    ...(i.steps ? { steps: i.steps.map(stepEnd) } : {}),
  }
}

// How a chain step ended, as its card keeps it: a timed-out failure may still
// have reached the server, and the card has to say so; a struck step, why.
export function stepEnd(s: Step): NonNullable<CardFinal['steps']>[number] {
  return {
    n: s.n,
    status: s.status,
    ...(s.outcome !== undefined ? { outcome: s.outcome } : {}),
    ...(s.timedOut !== undefined ? { timedOut: s.timedOut } : {}),
    ...(s.struck !== undefined ? { struck: { ...s.struck } } : {}),
  }
}

export async function linkCard($: EngineInterface, toolUseId: string, card: Card): Promise<void> {
  await update($, cards, (c) => ({ ...c, [toolUseId]: card }))
}

// The card and the queued write it belongs to, which is undefined once the
// queue has dropped it (the card's `final` then holds the ending). null, and
// the row drawn as the engine draws it, when more than one item holds the
// card's number: a card found by number alone could show another write's
// status (`holders`).
export async function readCard($: EngineInterface, toolUseId: string): Promise<{ card: Card; live: Item | undefined } | null> {
  const card = (await read($, cards))[toolUseId]
  if (!card) return null
  const q = await read($, queue)
  if (holders(q, card.id) > 1) return null
  return { card, live: q.find((i) => i.id === card.id) }
}

// The newest card filed under a write number, with its live item; null as
// `readCard` is.
export async function cardById($: EngineInterface, id: number): Promise<{ card: Card; live: Item | undefined } | null> {
  const card = Object.values(await read($, cards)).filter((c) => c.id === id).pop()
  if (!card) return null
  const q = await read($, queue)
  if (holders(q, id) > 1) return null
  return { card, live: q.find((i) => i.id === id) }
}

// How many items hold this number. `nextIds` never hands one out twice; should
// two items ever hold one, nothing that finds an item by number acts on it
// under that number -- a decision, the in-flight mark, the way back to
// waiting, an outcome written back, `queue_remove`, a card -- and each says so
// by name, because acting on every item the number matches is what sent a
// write the person did not approve (C1).
export const holders = (q: readonly Item[], id: number): number => q.filter((i) => i.id === id).length

// What an approved write whose number another item holds is told as, by
// `markInflight` and `returnToWaiting`: settled, so it does not hold delivery.
const duplicate = (id: number): string =>
  `NOT SENT — #${id} names more than one write in the queue, so it was not sent under that number; queue it again if still wanted`

// The approved single write under `id` told as `duplicate`, the rest as they are.
const refuseDuplicate = (q: readonly Item[], id: number): Item[] =>
  q.map((i): Item => (i.id === id && i.status === 'approved' && i.steps === undefined ? { ...i, status: 'failed', outcome: duplicate(id) } : i))

// FNV-1a (32 bits) over the UTF-16 code units, with the length: a key for one
// exact message text. Pure, so the hook finds what `deliver` recorded.
export function toldKey(text: string): string {
  let h = 0x811c9dc5
  for (let k = 0; k < text.length; k++) {
    h ^= text.charCodeAt(k)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return `${text.length}:${h.toString(16).padStart(8, '0')}`
}

const firstOf = (s: string | undefined) => (s ?? '').split('\n').find((l) => l.trim() !== '') ?? ''

// A sent write's result as one line, for the agent's `→` line and the
// person's card alike. Under `--yes` antler prints its confirmation summary
// first, then `--yes given; sent.` after each request it sent, then the
// command's own result (`posted comment #55`, `created PROJ-7`): the first
// line of the output is the summary, which restates the request and names no
// result, so the line after the last marker is taken. `sent` when the marker
// ends the output (the write went; antler printed no result). With no marker at
// all (a local write, an older binary) the last line: a summary comes first, so
// a result is at the end. Trimmed, not cleaned: each reader cleans and cuts it.
const SENT = '--yes given; sent.'
export function resultLine(out: string | undefined): string {
  const lines = (out ?? '').split('\n').map((l) => l.trim())
  const at = lines.lastIndexOf(SENT)
  if (at < 0) return lines.filter((l) => l !== '').pop() ?? ''
  return lines.slice(at + 1).find((l) => l !== '') ?? 'sent'
}

// What `outcomeMessage(items)` reports, item by item as it reports them: the
// rows a card is drawn from. The title is the write's card's, else its command
// (a Bash write), else, for a chain with no card, its step count.
export async function toldRows($: EngineInterface, items: readonly Item[]): Promise<Told[]> {
  const all = Object.values(await read($, cards))
  const rows: Told[] = []
  for (const i of items) {
    if (i.status !== 'sent' && i.status !== 'failed' && i.status !== 'denied') continue
    const card = all.filter((c) => c.id === i.id).pop()
    const title = card?.title ?? (i.steps !== undefined ? `a chain of ${i.steps.length} writes` : i.command)
    rows.push({
      id: i.id,
      ...(i.agent ? { agent: i.agent } : {}),
      status: i.status,
      title,
      line: i.status === 'sent' ? resultLine(i.outcome) : firstOf(i.status === 'denied' ? i.reason : i.outcome),
      timedOut: i.status === 'failed' && i.timedOut === true,
      ...(i.auto !== undefined ? { auto: i.auto } : {}),
      ...(i.changed ? { changed: true as const } : {}),
      ...(i.steps !== undefined && i.status !== 'denied'
        ? {
            steps: i.steps.map((s) => ({
              n: s.n,
              status: s.status === 'sent' || s.status === 'failed' || s.status === 'struck' ? s.status : ('notrun' as const),
              line: s.status === 'sent' ? resultLine(s.outcome) : firstOf(s.status === 'struck' ? s.struck?.reason : s.outcome),
              timedOut: s.status === 'failed' && s.timedOut === true,
              ...(s.status === 'struck' && s.struck?.held ? { held: true as const } : {}),
              ...(s.changed ? { changed: true as const } : {}),
            })),
          }
        : {}),
    })
  }
  return rows
}

// Records `toldRows(items)` under the key of `text`, the message that reports them.
export async function recordTold($: EngineInterface, text: string, items: readonly Item[]): Promise<void> {
  const rows = await toldRows($, items)
  const key = toldKey(text)
  await update($, told, (t) => ({ ...(t ?? {}), [key]: rows }))
}

// Records that the message with exactly this text went as a quiet row.
export async function recordQuiet($: EngineInterface, text: string): Promise<void> {
  const key = toldKey(text)
  await update($, told, (t) => ({ ...(t ?? {}), [key]: 'quiet' as const }))
}

// What the message with exactly this text reported, or `quiet`; null when
// nothing was recorded for it (a message from an earlier build, or a lost record).
export async function toldFor($: EngineInterface, text: string): Promise<Told[] | 'quiet' | null> {
  const rows = (await read($, told))?.[toldKey(text)]
  if (rows === 'quiet') return rows
  return Array.isArray(rows) && rows.length > 0 ? rows : null
}

// The title of each item's card, by id: a tool write is named by it in the
// message rather than by its argv. A Bash write has no card.
export async function cardTitles($: EngineInterface, items: readonly Item[]): Promise<Map<number, string>> {
  const all = Object.values(await read($, cards))
  const titles = new Map<number, string>()
  for (const i of items) {
    const card = all.filter((c) => c.id === i.id).pop()
    if (card !== undefined) titles.set(i.id, card.title)
  }
  return titles
}

const OLD_STATUS: Record<string, Status> = { pending: 'waiting', running: 'inflight', sent: 'sent', failed: 'failed', denied: 'denied' }

const isStrings = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === 'string')

// A `queue-3` item as `queue-4` keeps it; null for one this build cannot read.
function fromQueue3(raw: unknown): Item | null {
  if (raw === null || typeof raw !== 'object') return null
  const { selected, status, ...rest } = raw as Record<string, unknown>
  void selected
  const to = typeof status === 'string' ? OLD_STATUS[status] : undefined
  if (to === undefined || typeof rest.id !== 'number' || typeof rest.command !== 'string' || typeof rest.bin !== 'string'
    || typeof rest.cwd !== 'string' || !isStrings(rest.argv)) return null
  const item = { ...rest, status: to } as Item
  if (to !== 'denied') return item
  // queue-3 kept a deny reason in `outcome`; queue-4 keeps it in `reason` alone.
  const { outcome, ...denied } = item
  return typeof outcome === 'string' ? { ...denied, reason: outcome } : denied
}

const UNKNOWN = 'outcome unknown — it may have been sent; check the server before retrying'
const RELOADED = 'NOT SENT — the session reloaded before it was sent; queue it again if still wanted'

// An old entry this build cannot read is still told, never dropped: as an
// unknown outcome when it was being sent, as not sent when it waited, and
// otherwise as an outcome that could not be read. Ready, so it is reported.
function unreadable(raw: unknown, id: number): Item {
  const r = (raw !== null && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  const shown = (() => {
    try {
      return JSON.stringify(raw)?.slice(0, 300) ?? String(raw)
    } catch {
      return String(raw)
    }
  })()
  const outcome = r.status === 'running'
    ? UNKNOWN
    : r.status === 'pending'
      ? `NOT SENT — this queued write could not be read after the queue was updated; queue it again if still wanted. It read: ${shown}`
      : `an earlier antler write's outcome could not be read after the queue was updated; check the server. It read: ${shown}`
  return {
    id,
    command: typeof r.command === 'string' ? r.command : '(an antler write that could not be read)',
    bin: typeof r.bin === 'string' ? r.bin : 'antler',
    argv: isStrings(r.argv) ? r.argv : [],
    scope: 'shared',
    confirms: false,
    previewKind: 'none',
    cwd: typeof r.cwd === 'string' ? r.cwd : '',
    preview: '',
    previewOk: false,
    previewAt: 0,
    createdAt: 0,
    status: 'failed',
    outcome,
  }
}

// Reads what a `queue-3` build left, once, into the `queue-4` store: pending
// is waiting, running is in flight (`recoverRunning`, after this, tells it as
// unknown), and an outbox entry keeps its status, to be reported. The new
// store is written first and the old keys are emptied after: a crash between
// the two leaves entries this skips by id the next time, never a lost outcome.
// An entry it cannot read is kept as a ready `failed` one (`unreadable`); one
// without a usable id takes a new one from the counter.
export async function migrateQueue3($: EngineInterface): Promise<void> {
  const raw = [...((await read($, queue3)) as unknown[]), ...((await read($, outbox3)) as unknown[])]
  if (raw.length === 0) return
  const old: Item[] = []
  for (const r of raw) {
    const item = fromQueue3(r)
    if (item !== null) {
      old.push(item)
      continue
    }
    const given = r !== null && typeof r === 'object' ? (r as { id?: unknown }).id : undefined
    const id = typeof given === 'number' ? given : (await allocateIds($, 1))[0]!
    old.push(unreadable(r, id))
  }
  await update($, queue, (q) => [...q, ...old.filter((o) => !q.some((i) => i.id === o.id))])
  await update($, queue3, () => [])
  await update($, outbox3, () => [])
}

export function listQueue($: EngineInterface): Promise<Item[]> {
  return read($, queue)
}

// The id whose details the list shows, if any; an id no longer stored draws nothing.
export async function detailsShown($: EngineInterface): Promise<number | undefined> {
  return (await read($, queueOpen))[0]
}

export async function showDetails($: EngineInterface, id: number | undefined): Promise<void> {
  await update($, queueOpen, () => (id === undefined ? [] : [id]))
}

export async function patchItem($: EngineInterface, id: number, fn: (i: Item) => Item): Promise<void> {
  await update($, queue, (q) => q.map((i) => (i.id === id ? fn(i) : i)))
}

// Takes the `waiting` items among `ids` in one compare-and-set write and moves
// them on with `to`; returns them as they were. A second caller, or the same
// press twice, finds nothing waiting and takes nothing: this is what makes a
// decision exactly-once. `update` may run its function again after a lost
// race, so `taken` is rebuilt on every pass.
export async function claimWaiting($: EngineInterface, ids: readonly number[], to: (i: Item) => Item): Promise<Item[]> {
  let taken: Item[] = []
  await update($, queue, (q) => {
    taken = q.filter((i) => i.status === 'waiting' && ids.includes(i.id) && holders(q, i.id) === 1)
    const got = new Set(taken.map((i) => i.id))
    return q.map((i) => (got.has(i.id) ? to(i) : i))
  })
  return taken
}

// `approved` → `inflight`, as one compare-and-set, written before the send
// runs. False when the item is no longer `approved` (a session.start told it
// as not sent, say): the caller then sends nothing. A single write only; a
// chain's steps go out through `claimStep`. False, and the approved write told
// as not sent, when another item holds its number (`holders`).
export async function markInflight($: EngineInterface, id: number): Promise<boolean> {
  let ok = false
  await update($, queue, (q) => {
    ok = false
    if (holders(q, id) > 1) return refuseDuplicate(q, id)
    ok = q.some((i) => i.id === id && i.status === 'approved' && i.steps === undefined)
    return ok ? q.map((i): Item => (i.id === id ? { ...i, status: 'inflight' } : i)) : q
  })
  return ok
}

// A write put back to wait: marked `rewaited`, and no longer auto-approve's.
function backToWaiting(i: Item, fresh: Pick<Item, 'preview' | 'previewOk' | 'previewAt'>): Item {
  const { auto, ...rest } = i
  void auto
  return { ...rest, ...fresh, status: 'waiting', rewaited: true }
}

// The one way back from `approved` to `waiting` (Ruling 4): a single write
// whose re-preview changed before its send, so the person decides again on
// what it would do now. A chain step whose preview changed fails that step
// instead. False when the item is no longer an `approved` single write, and,
// told as not sent, when another item holds its number (`holders`): put back,
// it would wait under a number the person cannot decide it by.
export async function returnToWaiting($: EngineInterface, id: number, fresh: Pick<Item, 'preview' | 'previewOk' | 'previewAt'>): Promise<boolean> {
  let ok = false
  await update($, queue, (q) => {
    ok = false
    if (holders(q, id) > 1) return refuseDuplicate(q, id)
    ok = q.some((i) => i.id === id && i.status === 'approved' && i.steps === undefined)
    return ok ? q.map((i): Item => (i.id === id ? backToWaiting(i, fresh) : i)) : q
  })
  return ok
}

// A finished item is written back in place with its outcome; it stays in the
// store, ready, until the agent is told (`removeReported`).
//
// Not under a number more than one item holds (`holders`): written back by
// number, the outcome overwrote every item holding it, and the other write
// was gone with no outcome of its own. There, no item takes the value; each
// run the outcome could be finishing -- an approved or in-flight item, which
// would otherwise hold delivery until a reload -- is told by name as
// `recoverRunning` tells one (approved: not sent; in flight: perhaps sent),
// and the rest are left as they are, their copies with them, since two items
// holding a number may share a snapshot directory.
export async function settle($: EngineInterface, items: Item[]): Promise<void> {
  if (items.length === 0) return
  let refused = new Set<number>()
  await update($, queue, (q) => {
    refused = new Set(items.map((i) => i.id).filter((id) => holders(q, id) > 1))
    const byId = new Map(items.filter((i) => !refused.has(i.id)).map((i) => [i.id, i]))
    return [
      ...q.map((i) => (refused.has(i.id) ? (isRunning(i) ? cutOff(i, duplicateUnknown(i.id), duplicate(i.id)) : i) : byId.get(i.id) ?? i)),
      ...items.filter((i) => !refused.has(i.id) && !q.some((x) => x.id === i.id)),
    ]
  })
  // Sent, failed or denied, the copies have done their job; after the outcome
  // is written, so a removal can never cost one.
  await forgetSnapshots($, items.filter((i) => !refused.has(i.id)))
}

const isRunning = (i: Item) => i.status === 'approved' || i.status === 'inflight'

// What a run in flight under a number another item holds is told as, by
// `settle`: it may have gone, and its outcome cannot be matched to it.
const duplicateUnknown = (id: number): string =>
  `outcome unknown — it may have been sent; #${id} names more than one write in the queue, so its outcome could not be told under that number; check the server before retrying`

// Every `__snapshot` directory an item holds: its own, or each of its steps'.
const snapshotsOf = (i: Item): string[] =>
  [i.snapshot, ...(i.steps ?? []).map((s) => s.snapshot)].filter((x): x is string => typeof x === 'string')

// Removes the copies of each item that has them. Never throws.
async function forgetSnapshots($: EngineInterface, items: readonly Item[]): Promise<void> {
  await Promise.all(items.flatMap((i) => snapshotsOf(i).map((snap) => removeSnapshot($, i.bin, snap))))
}

// A chain's step as the one write `send` takes: the chain's id (so the
// Decision covering the chain covers it), bin, cwd and scope, with the step's
// own argv, stdin, copies and preview, and `step` naming it. Built only by
// `claimStep`, which hands the step out once; `send` refuses a step value it
// did not hand out.
function stepItem(chain: Item, s: Step): Item {
  // Nothing of the chain's own input or result is carried: only the step's.
  const { steps, snapshot, copies, stdin, outcome, exitCode, timedOut, ...base } = chain
  void [steps, snapshot, copies, stdin, outcome, exitCode, timedOut]
  return {
    ...base,
    command: s.command,
    argv: s.argv,
    confirms: s.confirms,
    previewKind: s.previewKind,
    ...(s.snapshot !== undefined ? { snapshot: s.snapshot } : {}),
    ...(s.copies !== undefined ? { copies: s.copies } : {}),
    ...(s.stdin !== undefined ? { stdin: s.stdin } : {}),
    preview: s.preview,
    previewOk: s.previewOk,
    previewAt: s.previewAt,
    status: 'approved',
    step: s.n,
  }
}

// The steps `claimStep` has handed out in this process and `send` has not yet
// taken, as `<chain id>.<n>`. `send` deletes the ticket before it runs
// anything, so one hand-out is one send; a reload empties the set, and a step
// value from before it can never be sent.
const handedOut = new Set<string>()
// The hand-outs whose chain id `claimStep` holds in flight, until `finishStep`.
const stepHolds = new Set<string>()
const ticket = (id: number, n: number) => `${id}.${n}`

// Hands out the next step of an approved chain, once: in one compare-and-set
// on the stored chain, only while it is `approved` or `inflight`, only the
// first step neither `sent` nor `struck` (a struck step is never sent), and
// only when that step is `waiting` (never one after a failure). The step is
// marked `inflight` and the chain `inflight` in the same write, so a second
// call finds nothing, and a reload tells the step as an unknown outcome. null
// when there is nothing to hand out.
export async function claimStep($: EngineInterface, chainId: number): Promise<Item | null> {
  let out: Item | null = null
  await update($, queue, (q) => {
    out = null
    const chain = q.find((i) => i.id === chainId)
    if (!chain?.steps || (chain.status !== 'approved' && chain.status !== 'inflight')) return q
    const k = chain.steps.findIndex((s) => s.status !== 'sent' && s.status !== 'struck')
    const s = chain.steps[k]
    if (s === undefined || s.status !== 'waiting') return q
    const steps = chain.steps.map((x, j): Step => (j === k ? { ...x, status: 'inflight' } : x))
    out = stepItem(chain, s)
    return q.map((i): Item => (i.id === chainId ? { ...chain, status: 'inflight', steps } : i))
  })
  const got = out as Item | null
  if (got !== null && got.step !== undefined) {
    handedOut.add(ticket(chainId, got.step))
    // Held until `finishStep` writes the result, so a session.start in this
    // process between the hand-out and the send does not tell a step that has
    // not gone as an unknown outcome. The caller calls `finishStep` after every
    // step it was handed, a refused send included.
    if (!stepHolds.has(ticket(chainId, got.step))) {
      stepHolds.add(ticket(chainId, got.step))
      holdInFlight([chainId])
    }
  }
  return got
}

// Writes a step's result back: `sent` or `failed` from `send`'s answer. A
// failure stops the chain: the later waiting steps are `notrun` (a struck one
// stays struck) and the chain is `failed`; once every step is sent or struck
// it is `sent`. Only a step that is `inflight` takes a result. Returns the
// chain as stored after, or null.
export async function finishStep($: EngineInterface, chainId: number, n: number, r: Pick<Step, 'status' | 'outcome' | 'exitCode' | 'timedOut' | 'changed'>): Promise<Item | null> {
  let after: Item | null = null
  if (stepHolds.delete(ticket(chainId, n))) releaseInFlight([chainId])
  await update($, queue, (q) => {
    after = null
    const chain = q.find((i) => i.id === chainId)
    const k = chain?.steps?.findIndex((s) => s.n === n) ?? -1
    if (!chain?.steps || chain.steps[k]?.status !== 'inflight') return q
    const failed = r.status !== 'sent'
    const steps = chain.steps.map((s, j): Step => {
      if (j === k) return { ...s, status: failed ? 'failed' : 'sent', outcome: r.outcome, exitCode: r.exitCode, timedOut: r.timedOut, ...(r.changed ? { changed: true as const } : {}) }
      return failed && j > k && s.status === 'waiting' ? { ...s, status: 'notrun' } : s
    })
    const done = failed || steps.every((s) => s.status === 'sent' || s.status === 'struck')
    const next: Item = { ...chain, steps, ...(done ? { status: failed ? 'failed' : 'sent', outcome: r.outcome } : {}) }
    after = next
    return q.map((i) => (i.id === chainId ? next : i))
  })
  const got = after as Item | null
  if (got !== null && isReady(got)) await forgetSnapshots($, [got])
  return got
}

// A routine chain its preflight stopped before any step went out: `failed`,
// with `why`; its waiting steps never ran, and a struck one stays struck.
// `diff`: the preflight found the pull request moved, or a step's dry run
// changed or now fails, so the review was written for another version of it
// (`diffError`). `unchecked`: the head could not be read, or a dry run could
// not be made again, which says nothing about the review, so it is no diff
// error. One compare-and-set, only while the chain is `approved` and so
// before its first step was handed out (`claimStep` makes it `inflight` with
// that hand-out): a chain any step of which went out is never told as sending
// nothing. Settled in the same write, as `finishStep` settles a chain; its
// copies go after, so a removal can never cost the outcome.
export async function failPreflight($: EngineInterface, id: number, why: string, kind: 'diff' | 'unchecked'): Promise<void> {
  let failed: Item | null = null
  await update($, queue, (q) => {
    failed = null
    const chain = q.find((i) => i.id === id)
    if (chain?.steps === undefined || chain.status !== 'approved') return q
    const steps = chain.steps.map((s): Step => (s.status === 'waiting' ? { ...s, status: 'notrun' } : s))
    const next: Item = { ...chain, status: 'failed', ...(kind === 'diff' ? { diffError: true as const } : {}), outcome: why, steps }
    failed = next
    return q.map((i) => (i.id === id ? next : i))
  })
  const got = failed as Item | null
  if (got !== null) await forgetSnapshots($, [got])
}

// Ids `approve` is sending in this process. A session.start that fires while
// this module stays loaded (an enable, a respawn, a reload of other modules)
// must not fail a send that is still out; a reload of this module resets the
// set, which is exactly when a `running` item is orphaned.
// Counted, so two presses naming one id (one takes it, one releases it as not
// taken) do not drop each other's hold. Held before the claim: a session.start
// between the claim and the `inflight` write must not tell the item as not
// sent while it is about to go.
const inFlight = new Map<number, number>()
// Each id once per call: a call naming an id twice holds or releases it once.
export const holdInFlight = (ids: readonly number[]): void => new Set(ids).forEach((i) => inFlight.set(i, (inFlight.get(i) ?? 0) + 1))
export const releaseInFlight = (ids: readonly number[]): void =>
  new Set(ids).forEach((i) => {
    const n = (inFlight.get(i) ?? 0) - 1
    if (n > 0) inFlight.set(i, n)
    else inFlight.delete(i)
  })

// An `approved` or `inflight` item at session.start is one whose run a reload
// or a crash cut off. Never put back to `waiting`, which would allow a second
// send. `inflight` is written before any send runs (`markInflight`,
// `claimStep`), so an `approved` item, or a chain whose current step never
// went in flight, provably was not sent and is told so; an `inflight` one (or
// step) may have reached the server and is told as an unknown outcome. A chain
// keeps the steps that finished; those after the cut never ran.
export async function recoverRunning($: EngineInterface): Promise<void> {
  const stuck = (await read($, queue)).filter((i) => (i.status === 'approved' || i.status === 'inflight') && !inFlight.has(i.id))
  await settle($, stuck.map((i) => cutOff(i)))
}

// One run cut off in this process (a store write threw mid-run): the same
// telling as `recoverRunning`, for that id alone, and only while it is still
// `approved` or `inflight` — read and written in one compare-and-set, so a
// result written meanwhile is never overwritten. Without it the item would
// hold delivery (`unfinished`) until a session.start that /clear never brings.
export async function recoverOne($: EngineInterface, id: number): Promise<void> {
  let told: Item | null = null
  await update($, queue, (q) => {
    told = null
    const i = q.find((x) => x.id === id)
    if (i === undefined || (i.status !== 'approved' && i.status !== 'inflight')) return q
    const t = cutOff(i)
    told = t
    return q.map((x) => (x.id === id ? t : x))
  })
  const got = told as Item | null
  if (got !== null) await forgetSnapshots($, [got])
}

// `unknown` is what a send that may have gone out is told as, `notSent` one
// that provably did not: a reload's words by default, `settle`'s for a number
// two items hold.
function cutOff(i: Item, unknown = UNKNOWN, notSent = RELOADED): Item {
  if (i.steps === undefined) return { ...i, status: 'failed', outcome: i.status === 'inflight' ? unknown : notSent }
  const out = i.steps.some((s) => s.status === 'inflight')
  let first = true
  const steps = i.steps.map((s): Step => {
    if (s.status === 'inflight') return { ...s, status: 'failed', outcome: unknown }
    if (s.status !== 'waiting') return s
    // Nothing was out: the step the run stopped before says why.
    if (!out && first) {
      first = false
      return { ...s, status: 'notrun', outcome: notSent }
    }
    return { ...s, status: 'notrun' }
  })
  return { ...i, status: 'failed', outcome: out ? unknown : notSent, steps }
}

// What a session end and "Discard and continue" do: only `waiting` writes are
// ever dropped. An approved or in-flight row is a send that may really happen,
// and a ready one an outcome the agent has not been told; both stay. session.start does
// not call this: it fires on a reload, not on /clear, and the agent that queued
// the writes is still there. An id in flight is a send of this process, never
// dropped. Returns how many went.
export async function dropPending($: EngineInterface): Promise<number> {
  let gone: Item[] = []
  await update($, queue, (q) => {
    gone = q.filter((i) => i.status === 'waiting' && !inFlight.has(i.id))
    return q.filter((i) => !gone.includes(i))
  })
  await forgetSnapshots($, gone)
  return gone.length
}

// Why `withdraw` left an id in place.
export type Kept = { id: number; why: 'missing' | 'ambiguous' | 'routine' | 'sending' | 'decided' | 'other-agent'; status?: Status; agent?: string }

// The agent takes back writes it queued by mistake (`queue_remove`): only a
// `waiting` item, so nothing a person approved, nothing in flight and no
// outcome the agent has not been told can go; and only the caller's own
// (`agent` as it was queued; undefined is the main loop), so a subagent cannot
// withdraw another agent's write. A number more than one item holds takes
// back neither (`holders`): found by number, the first of them went, which
// need not be the write the agent meant. A routine's item is no agent's,
// whatever its status: it is kept as the person's before anything else is
// asked, so the answer never says its outcome reaches the agent. One
// compare-and-set, as `claimWaiting`: a press racing it either took the item
// first (then it is kept, as sending or decided) or finds nothing waiting.
// `update` may run its function again after a lost race, so both lists are
// rebuilt on every pass.
export async function withdraw($: EngineInterface, ids: readonly number[], agent: string | undefined): Promise<{ removed: Item[]; kept: Kept[] }> {
  let removed: Item[] = []
  let kept: Kept[] = []
  await update($, queue, (q) => {
    removed = []
    kept = []
    for (const id of new Set(ids)) {
      const i = q.find((x) => x.id === id)
      if (i === undefined) kept.push({ id, why: 'missing' })
      else if (holders(q, id) > 1) kept.push({ id, why: 'ambiguous' })
      else if (i.origin !== undefined) kept.push({ id, why: 'routine', status: i.status })
      else if (i.status === 'approved' || i.status === 'inflight' || inFlight.has(i.id)) kept.push({ id, why: 'sending', status: i.status })
      else if (i.status !== 'waiting') kept.push({ id, why: 'decided', status: i.status })
      else if (i.agent !== agent) kept.push({ id, why: 'other-agent', ...(i.agent ? { agent: i.agent } : {}) })
      else removed.push(i)
    }
    return removed.length === 0 ? q : q.filter((i) => !removed.includes(i))
  })
  await forgetSnapshots($, removed)
  return { removed, kept }
}

// The routine takes back its own items (the PR's head moved, the role was
// lost): only a `waiting` item with an origin, and none a press of this
// process holds, so a chain the person approved is never withdrawn. One
// compare-and-set on `waiting`, as `claimWaiting`: of a press and a withdrawal
// racing for one chain, exactly one wins. Rebuilt on every pass of `update`.
export async function withdrawRoutine($: EngineInterface, ids: readonly number[]): Promise<Item[]> {
  let removed: Item[] = []
  await update($, queue, (q) => {
    removed = q.filter((i) => i.origin !== undefined && i.status === 'waiting' && ids.includes(i.id) && !inFlight.has(i.id))
    return removed.length === 0 ? q : q.filter((i) => !removed.includes(i))
  })
  await forgetSnapshots($, removed)
  return removed
}

// What a step struck only because another was is told as.
const HELD = 'held for rework'

// The person strikes step `n` of a waiting routine chain, with a reason; the
// rest is sent on approval. Every step of its `group` goes with it (a reply
// and the resolve that belongs to it), and every `heldOnStrike` step (the
// summary) is held for rework. Only a step still `waiting` is struck: one
// struck already keeps its reason. Every step struck is a deny, with this
// reason. One compare-and-set on `waiting`, as `claimWaiting`: a strike that
// lands first is what an approve then sends around, and one after the press
// finds the chain no longer waiting and changes nothing, so an approved chain
// is never struck. An agent's chain is decided whole: `not-waiting`, as for
// any chain, or step, that is not waiting. Rebuilt on every pass of `update`.
export async function strikeSteps($: EngineInterface, id: number, n: number, reason: string): Promise<'struck' | 'denied' | 'not-waiting'> {
  let out: 'struck' | 'denied' | 'not-waiting' = 'not-waiting'
  let denied: Item | null = null
  await update($, queue, (q) => {
    out = 'not-waiting'
    denied = null
    const i = q.find((x) => x.id === id)
    if (i?.steps === undefined || i.origin === undefined || i.status !== 'waiting') return q
    const hit = i.steps.find((s) => s.n === n)
    if (hit?.status !== 'waiting') return q
    const steps = i.steps.map((s): Step => {
      if (s.status !== 'waiting') return s
      if (s.n === n || (hit.group !== undefined && s.group === hit.group)) return { ...s, status: 'struck', struck: { reason } }
      if (s.heldOnStrike) return { ...s, status: 'struck', struck: { reason: HELD, held: true } }
      return s
    })
    const all = steps.every((s) => s.status === 'struck')
    const next: Item = all ? { ...i, steps, status: 'denied', reason } : { ...i, steps }
    out = all ? 'denied' : 'struck'
    if (all) denied = next
    return q.map((x) => (x.id === id ? next : x))
  })
  // Settled in the write above, as `finishStep` settles a chain: a second
  // write could put back an item delivery has already handed over. Its copies
  // go after, so a removal can never cost the outcome.
  const got = denied as Item | null
  if (got !== null) await forgetSnapshots($, [got])
  return out
}

export async function setAlert($: EngineInterface, on: boolean): Promise<void> {
  await update($, queueAlert, () => on)
}

export function alerting($: EngineInterface): Promise<boolean> {
  return read($, queueAlert)
}

// What still needs the person.
export async function waiting($: EngineInterface): Promise<number> {
  return (await read($, queue)).filter((i) => i.status === 'waiting').length
}

// The agent's own writes still waiting for the person: a routine's never count,
// as its outcome never reaches the agent.
export async function agentWaiting($: EngineInterface): Promise<number> {
  return (await read($, queue)).filter((i) => i.status === 'waiting' && i.origin === undefined).length
}

export async function setStrip($: EngineInterface, on: boolean | ((was: boolean) => boolean)): Promise<boolean> {
  return update($, stripVisible, (was) => (typeof on === 'function' ? on(was ?? true) : on))
}

export function stripShown($: EngineInterface): Promise<boolean> {
  return read($, stripVisible)
}

export async function setAutoPhase($: EngineInterface, phase: AutoPhase): Promise<void> {
  if ((await read($, autoPhaseAtom)) !== phase) await update($, autoPhaseAtom, () => phase)
}

export function autoPhase($: EngineInterface): Promise<AutoPhase> {
  return read($, autoPhaseAtom)
}

// Null: the setting's level again.
export async function setAutoLevel($: EngineInterface, level: AutoLevel | null): Promise<void> {
  await update($, autoLevelAtom, () => level)
}

export function storedAutoLevel($: EngineInterface): Promise<AutoLevel | null> {
  return read($, autoLevelAtom)
}

export async function setAutoArmed($: EngineInterface, seconds: number | null): Promise<void> {
  if ((await read($, autoArmedAtom)) !== seconds) await update($, autoArmedAtom, () => seconds)
}

export function autoArmed($: EngineInterface): Promise<number | null> {
  return read($, autoArmedAtom)
}

// Writes down why each waiting write was left to the person, or that nothing
// holds it now; null, that nothing is known of any.
export async function markHeld($: EngineInterface, why: ReadonlyMap<number, string | null> | null): Promise<void> {
  await update($, queue, (q) =>
    q.map((i): Item => {
      if (i.status !== 'waiting' || (why !== null && !why.has(i.id))) return i
      const { held, ...rest } = i
      void held
      const now = why?.get(i.id) ?? null
      return now === null ? rest : { ...rest, held: now }
    }))
}

// One waiting item as the strip names it: a routine's by its label
// (`#7 review #1210 · 5`), else `#4 chain of 2`, or `#1 pr approve 840` (its
// argv up to the first flag, so a long `-m` body never reaches the strip).
const stripEntry = (i: Item): string => {
  // Single-line, and nothing the agent or a server wrote can drive the terminal.
  const line = (s: string) => s.trim().replace(/[\u0000-\u001f\u007f-\u009f]/g, '')
  const why = i.held === undefined ? '' : ` (${i.held})`
  if (i.origin !== undefined) return line(`#${i.id} ${i.origin.label}${why}`)
  if (i.steps !== undefined && i.steps.length > 1) return line(`#${i.id} chain of ${i.steps.length}${why}`)
  const words: string[] = []
  for (const a of i.argv.slice(1)) {
    if (a.startsWith('-')) break
    words.push(a)
  }
  return line(`#${i.id} ${words.join(' ')}${why}`)
}

// The strip's one line for the waiting items, cut to `cols`: whole entries
// while they fit, then `…`, and the closing hint always kept. Where even that
// is too wide the line is cut hard. null when nothing waits, unless
// auto-approve is on, which is said the whole time it is.
export function stripText(items: readonly Item[], cols: number, auto?: { level: AutoLevel; armed: number | null }): string | null {
  const cut = (s: string) => (s.length <= cols ? s : `${s.slice(0, Math.max(0, cols - 1))}…`)
  const level = auto?.level ?? 'off'
  const BYPASS = 'BYPASS: writes are sent without asking'
  const w = items.filter((i) => i.status === 'waiting').sort((a, b) => a.id - b.id)
  if (w.length === 0) return level === 'off' ? null : cut(`antler · ${level === 'bypass' ? BYPASS : 'auto-approve on'}`)
  const says = level === 'off' ? '' : level === 'bypass' ? ` · ${BYPASS}` : auto?.armed === 0 ? ' · auto-approve is waiting' : auto?.armed != null ? ` · auto-approving in ${auto.armed}s` : ' · auto-approve on'
  const head = `antler · ${w.length} waiting${says}`
  const tail = '/antler-queue to review'
  const entries = w.map(stripEntry)
  for (let k = entries.length; k >= 0; k--) {
    const line = [head, ...(k > 0 ? [entries.slice(0, k).join(' · ') + (k < entries.length ? ' …' : '')] : []), tail].join('  ')
    if (line.length <= cols) return line
  }
  return cut(`${head}  ${tail}`)
}

// Approved and not finished: what delivery waits for.
export async function unfinished($: EngineInterface): Promise<number> {
  return (await read($, queue)).filter((i) => i.status === 'approved' || i.status === 'inflight').length
}

// The human's press, as a value. The class is module-private and the secret is
// never exported, so the only way to hold a Decision is `approveBy`, which a
// decision act calls once: a typed command, a menu press, or one dialog answer.
// It covers every id that act approved; a chain's id covers its steps. This
// mirrors `write.Approval`.
const mint = Symbol('antler-queue decision')

//
// `auto` and `bypass` are no press: they are the standing approval the person
// gave with `/antler-auto-approve`, and only `auto.ts` passes them
// (`tests/test_mod_send_site.py`). `bypass` alone sends a write whose dry run
// changed since it was queued.
export type Press = 'command' | 'menu' | 'dialog' | 'auto' | 'bypass'

class DecisionImpl {
  // A true private field makes the type nominal: a plain `{ press, ids }` is
  // not assignable to Decision, so the guarantee holds at compile time too.
  readonly #brand = true
  readonly press: Press
  readonly ids: readonly number[]
  constructor(token: symbol, press: Press, ids: number[]) {
    if (token !== mint) throw new Error('a Decision is minted only by approveBy')
    this.press = press
    this.ids = Object.freeze([...ids])
    void this.#brand
  }
}

export type Decision = DecisionImpl

export function approveBy(press: Press, ids: number[]): Decision {
  return new DecisionImpl(mint, press, ids)
}

const TAIL_LINES = 40
const TAIL_CHARS = 4000

const tail = (out: string) => {
  const lines = out.replace(/\s+$/, '').split('\n')
  const t = lines.slice(-TAIL_LINES).join('\n')
  return t.length > TAIL_CHARS ? t.slice(-TAIL_CHARS) : t
}

// The one send site, and the one place in the mod that adds `--yes`, only where
// the command takes it. It accepts only an item as it was when claimed
// (`approved`; a chain's step as `stepItem` builds it) and returns it with its
// new status (`sent` or `failed`); a caller that marks the item `inflight`
// marks the stored copy, and passes this one. A reused Decision therefore
// cannot re-send a waiting, in-flight, sent or denied item. `run` takes the
// full argv, leading 'antler' included, and swaps in the pinned binary itself.
export async function send($: EngineInterface, item: Item, d: Decision): Promise<Item> {
  if (!(d instanceof DecisionImpl) || !d.ids.includes(item.id)) {
    throw new Error(`no decision covers antler write #${item.id}`)
  }
  if (item.status !== 'approved') throw new Error(`antler write #${item.id} is ${item.status}, not approved`)
  // A chain goes only step by step, through `claimStep`: never whole, and
  // never as a value that dropped its `step`. Every write is stored from the
  // moment it is queued, so a stored chain under this id with no `step` here
  // is a step value that lost its ticket.
  if (item.steps !== undefined) throw new Error(`antler write #${item.id} is a chain; its steps are sent one by one`)
  if (item.step === undefined && (await read($, queue)).some((i) => i.id === item.id && i.steps !== undefined)) {
    throw new Error(`antler write #${item.id} is a chain; a step goes only as it was handed out`)
  }
  // A chain step goes only as `claimStep` handed it out, once: the ticket is
  // taken before anything runs, and the stored step must still be in flight.
  if (item.step !== undefined) {
    if (!handedOut.delete(ticket(item.id, item.step))) {
      throw new Error(`antler write #${item.id}.${item.step} was not handed out to be sent, or was sent already`)
    }
    const stored = (await read($, queue)).find((i) => i.id === item.id)?.steps?.find((s) => s.n === item.step)
    if (stored?.status !== 'inflight') throw new Error(`antler write #${item.id}.${item.step} is ${stored?.status ?? 'gone'}, not in flight`)
  }
  // A copy is what the person approved only while its digest is the one taken
  // when it was queued: anything can write to the directory in between.
  if (item.snapshot) {
    const bad = item.copies?.length ? await verifySnapshot($, item.bin, item.snapshot, item.copies) : 'no digest was recorded for its copies'
    if (bad !== null) {
      return { ...item, status: 'failed', outcome: `NOT SENT — a file it would send changed after it was queued, so it is not what was approved: ${bad}` }
    }
  }
  // Only to a command that defines `--yes`: cobra refuses the whole command for
  // a flag it does not know (`log watch`), and with no prompt there is nothing to confirm.
  const argv = item.confirms ? withFlag(item.argv, '--yes') : item.argv
  const r = await run($, item.bin, argv, item.cwd, item.stdin)
  return {
    ...item,
    status: r.exitCode === 0 ? 'sent' : 'failed',
    outcome: tail(r.out),
    timedOut: r.timedOut || undefined,
    exitCode: r.exitCode,
  }
}

// A fence one backtick longer than the longest run in the text cannot be closed
// by the text.
export function fence(text: string): string {
  const longest = Math.max(2, ...(text.match(/`+/g) ?? []).map((m) => m.length))
  const f = '`'.repeat(longest + 1)
  return `${f}\n${text}\n${f}`
}
