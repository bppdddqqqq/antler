import type { EngineInterface } from 'claude-code'

import { approve, listHolds, mainTurnRunning } from './decide'
import { CHANGED, ensureJudgeTool, holding } from './judge'
import { autoPhase, listQueue, markHeld, setAlert, setAutoArmed, setAutoLevel, setAutoPhase, storedAutoLevel } from './model'
import type { AutoLevel } from '../types'

// `/antler-auto-approve`: the person's standing approval. When the agent's turn
// ends, what waits is approved as `/antler-approve-all` would approve it, with
// nobody pressing: `on`, after a countdown, what `judge.ts` lets through;
// `bypass`, everything, at once. It decides only which writes and when: the
// claim, the dry run made again, the send, the order and the telling are the
// decide core's, as for a press.

const LEVELS: readonly string[] = ['off', 'on', 'bypass']
const SECONDS = 5
const SECONDS_MAX = 600

// The plugin's settings. `bypass` is never one: it is typed, session by session.
let byDefault: { level: 'off' | 'on'; seconds: number } = { level: 'off', seconds: SECONDS }

export function setAutoDefaults(options: Record<string, unknown>): void {
  const s = options.autoApproveSeconds
  byDefault = {
    level: options.autoApprove === 'on' ? 'on' : 'off',
    seconds: typeof s === 'number' && Number.isFinite(s) && s >= 0 && s <= SECONDS_MAX ? s : SECONDS,
  }
}

export async function autoLevel($: EngineInterface): Promise<AutoLevel> {
  return (await storedAutoLevel($)) ?? byDefault.level
}

// Each arming, and whatever ends one, takes the next number. Everything that
// waits (a verdict, a timer, the list) looks at it again before it acts, so a
// turn that began meanwhile, or an `off`, stops a send already on its way here.
let round = 0
let timer: { cancel: () => void } | undefined
// What holds each write, as asked since the last turn: a write queued during a
// countdown starts the countdown again, not the verdicts already asked for.
let asked = new Map<number, Promise<string | null>>()

export async function cancelAuto($: EngineInterface): Promise<void> {
  round += 1
  timer?.cancel()
  timer = undefined
  asked = new Map()
  await setAutoArmed($, null)
}

// The main turn ended. Anything but an answer (Esc, a refusal, an error) sends
// nothing until one does, a background agent's write included.
export async function turnEnded($: EngineInterface, reason: string): Promise<void> {
  await setAutoPhase($, reason === 'answer' ? 'idle' : 'paused')
}

// A main turn began. The number moves first, so nothing already on its way
// here outlives the wait for the store.
export async function turnBegan($: EngineInterface): Promise<void> {
  round += 1
  await setAutoPhase($, 'running')
  await cancelAuto($)
}

// The session ended (`/clear` too, after which the stored state is still
// there): the standing approval was for that conversation.
export async function endAuto($: EngineInterface): Promise<void> {
  round += 1
  await setAutoLevel($, null)
  await turnBegan($)
}

// The person's prompt, from their Enter: hooks run before its turn starts, and
// what it says may be not to send. A dropped one starts no turn, so what waited
// starts again. One typed into a running turn changes nothing here, and a
// command may start none, so it only starts the countdown over.
export async function promptSent<R>($: EngineInterface, e: { command?: unknown; turnId?: string }, run: () => Promise<R>): Promise<R> {
  if (e.turnId !== undefined || mainTurnRunning()) return run()
  await cancelAuto($).catch(() => undefined)
  const was = await autoPhase($).catch(() => 'running' as const)
  if (e.command === undefined) await setAutoPhase($, 'running').catch(() => undefined)
  const r = await run()
  if (mainTurnRunning()) return r
  const dropped = typeof r === 'object' && r !== null && 'drop' in r
  if (dropped) await setAutoPhase($, was).catch(() => undefined)
  if (dropped || e.command !== undefined) await armAuto($)
  return r
}

// As the footer names it: the engine's `default` is "manual mode" on screen.
async function permissionMode($: EngineInterface): Promise<string> {
  try {
    const m = await $.state.get({ plugin: 'engine', key: 'mode' } as const)
    if (m.value === 'default') return 'manual'
    return typeof m.value === 'string' ? m.value : 'an unknown'
  } catch {
    return 'an unknown'
  }
}

const named = (ids: readonly number[]) => ids.map((i) => `#${i}`).join(' ')

function toast($: EngineInterface, text: string): void {
  try {
    void Promise.resolve($.ui.toast(text)).catch(() => undefined)
  } catch {
    // The strip still says it.
  }
}

async function waitingItems($: EngineInterface) {
  return (await listQueue($)).filter((i) => i.status === 'waiting').sort((a, b) => a.id - b.id)
}

// Starts it for what waits now. True: it has taken charge of the waiting
// writes, so nobody needs telling yet that they wait. Never throws.
export async function armAuto($: EngineInterface): Promise<boolean> {
  round += 1
  const mine = round
  timer?.cancel()
  timer = undefined
  try {
    const level = await autoLevel($)
    const mayStart = level !== 'off' && !mainTurnRunning() && (await autoPhase($)) === 'idle'
    const items = mayStart ? await waitingItems($) : []
    if (mine !== round) return false
    if (items.length === 0) {
      await setAutoArmed($, null)
      return false
    }
    if (level === 'bypass') {
      const ids = items.map((i) => i.id)
      toast($, `antler auto-approve: bypass, sending ${named(ids)}`)
      await approve($, ids, 'bypass')
      return true
    }
    const mode = await permissionMode($)
    if (mine !== round) return false
    if (mode !== 'auto') {
      await setAutoArmed($, null)
      toast($, `antler auto-approve needs auto mode to judge writes; this session is in ${mode} mode, so ${items.length} antler write${items.length === 1 ? ' is' : 's are'} left to you`)
      return false
    }
    for (const i of items) if (!asked.has(i.id)) asked.set(i.id, holding($, i))
    const verdicts = items.map((i) => ({ id: i.id, at: i.previewAt, was: i.held, why: asked.get(i.id)! }))
    await setAutoArmed($, byDefault.seconds)
    if (mine !== round) return false
    timer = $.clock.after(byDefault.seconds * 1000, () => void due($, mine, verdicts).catch(() => undefined))
    return true
  } catch {
    return false
  }
}

// How often the list and the prompt box are asked again while the person is in one.
const BUSY_MS = 1000

// The person is deciding, or writing what may be "don't".
async function personBusy($: EngineInterface): Promise<boolean> {
  if (await listHolds($)) return true
  return (await $.prompt.read()).text.trim() !== ''
}

type Asked = { id: number; at: number; was: string | undefined; why: Promise<string | null> }

// The countdown is over: once every verdict is in and the person is in neither
// the list nor the prompt box, what nothing holds is approved in one act, and the rest is said.
async function due($: EngineInterface, mine: number, verdicts: readonly Asked[]): Promise<void> {
  await setAutoArmed($, 0)
  const judged = await Promise.all(verdicts.map(async (v) => ({ ...v, why: await v.why })))
  if (mine !== round) return
  const busy = await personBusy($)
  if (mine !== round) return
  if (busy) {
    timer = $.clock.after(BUSY_MS, () => void due($, mine, verdicts).catch(() => undefined))
    return
  }
  // A verdict is about what the write read as then. One the person decided
  // meanwhile is no longer this round's, and one that changed waits for them.
  const now = new Map((await waitingItems($)).map((i) => [i.id, i]))
  if (mine !== round) return
  const all = judged.filter((v) => now.has(v.id)).map((v) => {
    const i = now.get(v.id)!
    return i.rewaited || i.previewAt !== v.at ? { ...v, why: v.why ?? CHANGED } : v
  })
  await setAutoArmed($, null)
  await markHeld($, new Map(all.map((v) => [v.id, v.why])))
  if (mine !== round) return
  const go = all.filter((v) => v.why === null).map((v) => v.id)
  const held = all.filter((v) => v.why !== null)
  if (go.length > 0) {
    toast($, `antler auto-approve: sending ${named(go)}`)
    await approve($, go, 'auto')
  }
  // Said once per reason: a write held turn after turn stays in the strip.
  for (const v of held) if (v.why !== v.was) toast($, `antler auto-approve: #${v.id} is left to you (${v.why})`)
  if (held.length > 0) await setAlert($, true)
}

const USAGE = 'Usage: /antler-auto-approve [on|off|bypass]'

async function levelText($: EngineInterface, level: AutoLevel): Promise<string> {
  if (level === 'off') return 'Auto-approve is off: every write waits for you.'
  if (level === 'bypass') return 'Auto-approve is bypass: everything the agent queues is sent when its turn ends, without asking, until you turn it off or the session ends.'
  const mode = await permissionMode($)
  return `Auto-approve is on: ${byDefault.seconds}s after the agent's turn ends, what auto mode's classifier allows is sent, and the rest waits for you.`
    + (mode === 'auto' ? '' : ` This session is in ${mode} mode, where nothing can judge a write, so all of them wait.`)
}

// `/antler-auto-approve`, already known to be the person's own (`hooks.ts`).
export async function autoCommand($: EngineInterface, args: string): Promise<string> {
  const a = args.trim().toLowerCase()
  if (a === '') return levelText($, await autoLevel($))
  if (!LEVELS.includes(a)) return USAGE
  const level = a as AutoLevel
  await cancelAuto($)
  await setAutoLevel($, level)
  await markHeld($, null)
  // Now, not at the first verdict: the tool list the model is sent changes once.
  if (level === 'on') await ensureJudgeTool($).catch(() => undefined)
  // Typed with writes already waiting and the agent idle: they are what it is for.
  await armAuto($)
  return levelText($, level)
}
