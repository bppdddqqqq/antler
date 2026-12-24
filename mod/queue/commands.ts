import type { EngineInterface } from 'claude-code'

import { autoCommand } from './auto'
import { approve, deny, dismiss, strike } from './decide'
import type { IdReport } from './decide'
import { listQueue, setStrip } from './model'

// The typed decisions: `/antler-approve`, `-approve-all`, `-deny`, `-deny-all`,
// `-strike` and `-dismiss` (a routine chain's), and `/antler-strip`, which
// decides nothing but rides the same registration; and a routine's own
// approval of its chains (`approveRoutine`). They are registered
// `immediate`, so they work while the agent is mid-turn, and they only ever
// call the decide core (`approve`, `deny`, `strike`, `dismiss`): the same
// claim, runner and delivery gate as a menu press, never a send of their own.

export const DECISION_COMMANDS = [
  { name: 'antler-approve', description: 'Approve queued antler writes by id', argumentHint: '<id>…' },
  { name: 'antler-approve-all', description: 'Approve every antler write waiting for you', argumentHint: '' },
  { name: 'antler-deny', description: 'Deny a queued antler write, with a reason for the agent', argumentHint: '<id> [reason]' },
  { name: 'antler-deny-all', description: 'Deny every antler write waiting for you, with one reason', argumentHint: '[reason]' },
  { name: 'antler-strike', description: 'Strike one step of a routine chain, with a reason; the rest is sent when you approve it', argumentHint: '<id>.<n> <reason>' },
  { name: 'antler-dismiss', description: 'Dismiss a routine chain: nothing is sent and nothing is reworked', argumentHint: '<id>' },
  { name: 'antler-strip', description: 'Show or hide the strip naming the waiting antler writes', argumentHint: '[on|off]' },
  { name: 'antler-auto-approve', description: "Send the agent's antler writes by itself: on (auto mode's classifier judges each), bypass (everything, never asks), off", argumentHint: '[on|off|bypass]' },
] as const

// Ids as `1` or `#1`, split on spaces or commas. A step id (`4.1`) and anything
// else is `bad`: reported, never guessed at.
export function parseIds(args: string): { ids: number[]; bad: string[] } {
  const ids: number[] = []
  const bad: string[] = []
  for (const t of args.split(/[\s,]+/).filter((x) => x !== '')) {
    const m = /^#?(\d+)$/.exec(t)
    const n = m ? Number(m[1]) : 0
    if (n > 0 && Number.isSafeInteger(n)) ids.push(n)
    else bad.push(t)
  }
  return { ids, bad }
}

const badLine = (t: string): string => {
  const step = /^#?(\d+)\.\d+$/.exec(t)
  return step ? `${t.replace(/^#/, '')} is a chain step: decide #${step[1]}` : `${t} is not an id`
}

// Why an id was left alone, naming it: a reason that does not start with the
// id (`dismiss`'s "only a routine item…") is put after it.
const leftAlone = (r: IdReport): string => (r.why === undefined ? `#${r.id} was not taken` : r.why.startsWith('#') ? r.why : `#${r.id}: ${r.why}`)

// One line per id the decision named, in the order it reported them, then one
// per token that was never an id.
const lines = (reports: readonly IdReport[], verb: string, bad: readonly string[]): string =>
  [...reports.map((r) => (r.ok ? `#${r.id} ${verb}` : leftAlone(r))), ...bad.map(badLine)].join('\n')

const STRIKE_USAGE = 'Usage: /antler-strike <id>.<n> <reason> (a step of a routine chain, as 7.2)'

// A function declaration, not a const: the engine follows `$` past an import
// only into one. `routine`: only the items that routine queued.
async function waitingIds($: EngineInterface, routine?: string): Promise<number[]> {
  return (await listQueue($))
    .filter((i) => i.status === 'waiting' && (routine === undefined || i.origin?.routine === routine))
    .map((i) => i.id)
    .sort((a, b) => a - b)
}

// Every chain `routine` queued that waits, approved in one act as
// `/antler-approve-all` approves, and answered as it answers: never an
// agent's write. `/antler-orchestrator approve` asks it, for PR review. Null:
// none of its chains waits.
export async function approveRoutine($: EngineInterface, routine: string): Promise<string | null> {
  const ids = await waitingIds($, routine)
  if (ids.length === 0) return null
  return lines(await approve($, ids, 'command'), 'approved', [])
}

// What a decision command answers, one line per id. The caller has already
// checked the queue is here.
export async function decisionAnswer($: EngineInterface, command: string, args: string): Promise<string> {
  if (command === 'antler-approve') {
    const { ids, bad } = parseIds(args)
    if (ids.length === 0 && bad.length === 0) return 'Usage: /antler-approve <id>… (ids as 1 or #1)'
    return lines(ids.length > 0 ? await approve($, ids, 'command') : [], 'approved', bad)
  }
  if (command === 'antler-approve-all') {
    const ids = await waitingIds($)
    if (ids.length === 0) return 'Nothing is waiting.'
    return lines(await approve($, ids, 'command'), 'approved', [])
  }
  if (command === 'antler-deny') {
    const m = /^\s*(\S+)\s*([^]*)$/.exec(args)
    if (!m) return 'Usage: /antler-deny <id> [reason] (the id as 1 or #1)'
    const { ids, bad } = parseIds(m[1]!)
    return lines(ids.length > 0 ? await deny($, ids, m[2]!.trim()) : [], 'denied', bad)
  }
  if (command === 'antler-deny-all') {
    const ids = await waitingIds($)
    if (ids.length === 0) return 'Nothing is waiting.'
    return lines(await deny($, ids, args.trim()), 'denied', [])
  }
  if (command === 'antler-strike') {
    // One step, and a reason: what the routine reworks it from.
    const m = /^\s*#?(\d+)\.(\d+)(?:\s+([^]*))?$/.exec(args)
    const id = Number(m?.[1])
    const n = Number(m?.[2])
    const reason = m?.[3]?.trim() ?? ''
    if (!(id > 0 && Number.isSafeInteger(id) && n > 0 && Number.isSafeInteger(n)) || reason === '') return STRIKE_USAGE
    const r = await strike($, id, n, reason)
    if (!r.ok) return leftAlone(r)
    // Only to say whether that strike denied the chain: a read that fails must
    // not answer that a strike which went through did not.
    const now = (await listQueue($).catch(() => [])).find((i) => i.id === id)
    return now?.status === 'denied' ? `#${id}.${n} struck: every step of #${id} is struck now, so #${id} is denied` : `#${id}.${n} struck`
  }
  if (command === 'antler-dismiss') {
    const { ids, bad } = parseIds(args)
    if (ids.length === 0 && bad.length === 0) return 'Usage: /antler-dismiss <id> (a routine chain, as 7 or #7)'
    return lines(ids.length > 0 ? await dismiss($, ids) : [], 'dismissed', bad)
  }
  if (command === 'antler-strip') {
    const a = args.trim().toLowerCase()
    if (a !== '' && a !== 'on' && a !== 'off') return 'Usage: /antler-strip [on|off] (bare toggles)'
    const shown = await setStrip($, a === '' ? (was) => !was : a === 'on')
    return `The antler strip is ${shown ? 'shown' : 'hidden'}.`
  }
  if (command === 'antler-auto-approve') return autoCommand($, args)
  return `${command} is not a decision command`
}
