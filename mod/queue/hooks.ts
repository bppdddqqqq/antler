import type { EngineInterface, On } from 'claude-code'

import { classify, forgetBinary, listWrites, removeSnapshot, resolveBinary, writeTools } from './cli'
import type { WriteTool } from './cli'
import { fieldsFromInput, requestContent, toolTitle } from './fields'
import type { Card } from '../types'
import { armAuto, endAuto, promptSent, turnBegan, turnEnded } from './auto'
import { parseCommand, plainSuggestion } from './command'
import { decisionAnswer } from './commands'
import { isInteractive, queueActive, refreshPlaced, setInteractive } from './gate'
import { cancelDelivery, offerDelivery, setMainTurn } from './decide'
import { setAlert, dropPending, enqueue, latch, linkCard, listQueue, migrateQueue3, readyItems, recoverRunning, waiting } from './model'
import { NOT_HERE, PANE, PANE_TITLE, forgetCommand, announce, syncCommand } from './open'
import { forgetList, surfaceLeft } from './pane'
import { queuedAnswer } from './outcome'
import { registerJudge } from './judge'
import { byPerson, notThePerson } from './person'
import { checkWrite, stageWrite } from './prepare'
import { REMOVE_TOOL, removeQueued } from './remove'
import { ensureRequestTool, forgetRequestTool, requestWrites } from './request'
import { REQUEST_TOOL, isToolEntry } from './toolwrite'
import { ensureWriteTools, forgetWriteTools, writeToolCall } from './tools'

// A card is a convenience drawn under a call; the write is already queued by
// the time one is made, so nothing here may change what the agent is told or
// fail the call. A call with no `tool_use_id` has nothing to hang a card on.
async function linkSafely($: EngineInterface, toolUseId: unknown, make: () => Promise<Card>): Promise<void> {
  if (typeof toolUseId !== 'string' || toolUseId === '') return
  try {
    await linkCard($, toolUseId, await make())
  } catch {
    // The card is lost, the write is not.
  }
}

async function registry($: EngineInterface): Promise<WriteTool[]> {
  const bin = await resolveBinary($)
  return (bin ? await writeTools($, bin) : null) ?? []
}

// The Bash intercept (D1, as widened by C1): an agent's antler write of any
// scope but `auth`, from the main loop or a subagent, is queued for a person to
// decide instead of running. Everything that is not clearly that goes to
// `next(e)`, so the write guard and the harness prompt behave as before.

// A line the mod cannot store as one argv (`cd x && antler ...`, a pipe, `$(...)`).
// When it holds antler writes the agent is told to run each as a plain line,
// which queues, and every one is named, so none is dropped unseen (`approve &&
// merge`). A line with none (`antler issue K | jq .`), a line holding only
// writes the queue never takes (`auth`, `log --seen`, a hidden command), and a
// guard that cannot answer all go on to the guard's own prompt, as before (C2).
async function compound($: EngineInterface, command: string): Promise<{ notRun: string } | null> {
  if (!/\bantler\b/.test(command)) return null
  const bin = await resolveBinary($)
  if (!bin) return null
  const cwd = await $.session.cwd()
  const found = await listWrites($, bin, { command, cwd })
  if (!found) return null
  // A dry run or a help request in a compound line writes nothing, and the
  // plain line would go on to the guard unqueued: refusing it would refuse a
  // read. Nor does a write the plain line would not queue count: telling the
  // agent to run `log --seen` alone "so it is queued" contradicts the answer
  // that line gets. Every other write counts, as does one __classify cannot
  // answer for.
  const writes: (typeof found.writes)[number][] = []
  for (const w of found.writes) {
    if (w.path[0] === 'auth' || w.path[0]?.startsWith('__')) continue
    const c = await classify($, bin, w.argv, cwd)
    if (c && (c.dryRun || c.help)) continue
    if (c && c.path?.length === 1 && c.path[0] === 'log' && c.mutatingFlag) continue
    writes.push(w)
  }
  if (!found.unreadable && writes.length === 0) return null
  const head = writes.length > 1
    ? `NOT RUN — nothing was run or queued. This line holds ${writes.length} antler writes; run each as a plain line instead, so it is queued for the person to approve.`
    : 'NOT RUN — nothing was run or queued. Run this antler write as a plain line instead, so it is queued for the person to approve.'
  const HOW = 'no `&&`, pipe or `$(...)`. A body goes in a quoted heredoc (<<\'EOF\') or `< file`.'
  const GENERIC = 'Run the antler write alone, as a plain line starting with the word `antler` (not a path to the binary, no VAR= prefix or wrapper), with its arguments as literal words: no `$(...)`, `$VAR`, backticks or redirection; a body goes in a quoted heredoc (<<\'EOF\') or `< file`. If the line changed directory, run that `cd` as a command of its own first, then the write.'
  if (writes.length === 0) {
    return { notRun: [
      head,
      'This line looks like it holds an antler write, and it could not be read. Do not repeat it. If it does, run that write alone as a plain line starting with the word `antler` (a body in a quoted heredoc or `< file`), after any `cd` in a command of its own.',
    ].join('\n') }
  }
  // Named only when that exact line, run alone, is the same write in the same
  // place (I1/I2). The argv is the agent's own text, so it is kept on one line
  // and not echoed whole when it is long (a long -m would bury the instruction).
  const lines = writes.map((w) => plainSuggestion(command, w.argv))
  if (writes.length === 1) {
    const line = lines[0]
    return { notRun: [
      head,
      line != null
        ? `Do not repeat the compound line. Run \`${shorten(line)}\` on a line of its own: ${HOW}`
        : `Do not repeat this line. ${GENERIC}`,
    ].join('\n') }
  }
  // Several: each by its plain line where there is one, else by the command it
  // is (antler's own path, never the agent's text), so the agent can account
  // for every one.
  const named = writes.map((w, k) => {
    const line = lines[k]
    return line != null ? `${k + 1}. \`${shorten(line)}\`` : `${k + 1}. the \`antler ${w.path.join(' ')}\` in it (no plain line can be named for it)`
  })
  return { notRun: [
    head,
    `Do not repeat the compound line. Run each of these on a line of its own, in this order: ${HOW}`,
    ...named,
    ...(lines.some((l) => l == null) ? [GENERIC.replace('Run the antler write alone', 'For one with no line named, run it alone')] : []),
    ...(found.unreadable ? ['Part of the line could not be read: if it holds another antler write, run that alone too.'] : []),
    'Each is queued and decided on its own. If a later one must wait for an earlier one to succeed, hand them to request_writes together instead.',
  ].join('\n') }
}

const shorten = (s: string) => (s.length > 300 ? `${s.slice(0, 300)} ... (arguments cut; use the ones from your line)` : s)

async function intercept($: EngineInterface, command: string, agentId: string | undefined) {
  if (!isInteractive()) return null
  const parsed = parseCommand(command)
  if (!parsed) return compound($, command)
  const bin = await resolveBinary($)
  if (!bin) return null
  const cwd = await $.session.cwd()
  const v = await checkWrite($, bin, parsed.argv, cwd)
  if (!v.ok) return v.answer ? { notRun: v.answer } : null
  // Every directory queues the writes above (C4): the placement decides only
  // whether the UI is there before the first one, never whether a write is queued.
  const staged = await stageWrite($, bin, cwd, v.c, parsed, agentId)
  if ('pass' in staged) return null
  if ('refuse' in staged) return { notRun: staged.refuse }
  const ready = staged.item
  try {
    // The first queued write brings the queue's UI and `request_writes` for the
    // rest of the session, wherever it was made (C4). Latched before the enqueue:
    // a failure after it must not leave an item pending while the catch tells
    // the agent nothing was queued.
    await latch($)
    await ensureRequestTool($)
    await ensureWriteTools($)
    return await enqueue($, ready.id, () => ready)
  } catch (e) {
    if (ready.snapshot) await removeSnapshot($, bin, ready.snapshot)
    throw e
  }
}

// `request_writes` and the write tools come and go together: both exist only
// where the queue is wanted (D8, C4), and both are re-registered when the
// engine has dropped them.
async function registerTools($: EngineInterface): Promise<void> {
  if (!(await queueActive($).catch(() => false))) return
  await ensureRequestTool($)
  await ensureWriteTools($)
}

const plural = (n: number) => `${n} antler write${n === 1 ? '' : 's'}`

const REVIEW = 'Review them'
const DISCARD = 'Discard and continue'

export function registerQueue(on: On): void {
  registerJudge(on)
  // The matchers keep these registrations from being bare: the engine refuses a
  // second bare registration of an event, and a pattern every session and
  // every turn satisfies changes nothing else.
  on('session.start', { cwd: /^/ }, async ($, e, next) => {
    forgetBinary()
    forgetCommand()
    forgetRequestTool()
    forgetWriteTools()
    forgetList()
    setInteractive(e.isInteractive === true)
    void syncCommand($)
    // Sends a reload cut off are told as failed first, then the ready items a reload
    // or a crash left behind is flushed. Pending items stay: this event fires
    // again only on a reload, an enable or a respawn (never on /clear), so the
    // agent that was told "QUEUED" is still here to receive their outcomes.
    // Only session.end drops pending writes.
    // A queue-3 store is read into queue-4 first, before anything writes it.
    await migrateQueue3($).catch(() => undefined)
    await recoverRunning($).catch(() => undefined)
    offerDelivery($)
    // A reload took the countdown's timer with it: begun again, or its line cleared.
    if (isInteractive()) await armAuto($)
    // Never in a session nobody can answer (D8). Not awaited: the probes behind
    // `queueActive` may be slow (as `syncCommand`'s are), and a failure here costs
    // the agent a tool, never the session its start.
    if (isInteractive()) void registerTools($)
    return next(e)
  })

  on('tool.call', { tool: 'Bash' }, async ($, e, next) => {
    try {
      const item = await intercept($, e.command, e.agentId)
      if (item === null) return await next(e)
      // An ordinary result, not a deny: nothing ran, nothing was queued.
      if ('notRun' in item) return { result: { stdout: item.notRun, stderr: '', interrupted: false } }
      await announce($, item)
      return { result: { stdout: queuedAnswer(item), stderr: '', interrupted: false } }
    } finally {
      refreshPlaced()
    }
  }).catch(($, e, next) =>
    next.called
      ? next(e)
      : { deny: 'The antler queue failed, so this command was not run. Nothing was sent; do not retry it as is.' },
  )

  // The agent's batch, queued as one chain (or a plain item for one command)
  // and answered at once; nothing is decided here. A failure refuses: nothing ran.
  on('tool.call', { tool: REQUEST_TOOL }, async ($, e) => {
    const r = await requestWrites($, e)
    if ('deny' in r) return r
    // Each step read from the entry as the agent wrote it, `commands[n - 1]`:
    // the item's own `command` is its staged argv quoted back, where an input
    // file names its snapshot copy and a heredoc body is gone. A `{tool, args}`
    // entry shows its arguments, as that tool's own call would.
    await linkSafely($, e.tool_use_id, async () => {
      const given = e.commands as unknown[]
      const staged = r.item.steps ?? [{ n: 1, argv: r.item.argv, ...(r.item.stdin !== undefined ? { stdin: r.item.stdin } : {}) }]
      return {
        id: r.item.id,
        ...requestContent(staged.map((s) => {
          const g = given[s.n - 1]
          return { ...s, ...(isToolEntry(g) ? { call: g } : { command: typeof g === 'string' ? g : '' }) }
        }), await registry($)),
      }
    })
    return { result: r.result }
  }).catch(() => ({
    deny: 'antler request_writes failed, so nothing was run. Do not retry it as is.',
  }))

  // The agent takes back writes it queued by mistake; only waiting ones of its
  // own go, and nothing is sent. A failure refuses: nothing was removed.
  on('tool.call', { tool: REMOVE_TOOL }, ($, e) => removeQueued($, e)).catch(() => ({
    deny: 'antler queue_remove failed, so nothing was removed. Check the queue before retrying.',
  }))

  // A write tool's call, queued as its Bash line would be. `request_writes`
  // and `queue_remove` share the prefix and have their own hooks above. A
  // failure refuses: a tool call has no guard prompt behind it to fall through to.
  on('tool.call', { tool: /^mcp__antler__(?!(request_writes|queue_remove|judge_write)$)/ }, async ($, e) => {
    const r = await writeToolCall($, e)
    if ('deny' in r) return r
    await linkSafely($, e.tool_use_id, async () => {
      const fields = fieldsFromInput(e)
      return { id: r.item.id, title: toolTitle(e.tool.slice('mcp__antler__'.length), fields), fields }
    })
    return { result: r.result }
  }).catch(() => ({
    deny: 'The antler queue failed, so this write was not queued or sent. Do not retry it as is.',
  }))

  // A queue cannot outlive its session (an approval after the agent is gone has
  // nowhere to land), so a command that ends one asks first. Without `next`
  // the command does not run: Review opens the pane, a dismissal changes nothing.
  // Whether the engine routes built-ins here is verified by hand, not by the docs.
  on('command.run', { command: /^(exit|clear|resume)$/ }, async ($, e, next) => {
    if (!isInteractive()) return next(e)
    const n = await waiting($).catch(() => 0)
    if (n === 0) return next(e)
    let answer: string
    try {
      answer = await $.ui.ask(`${plural(n)} still waiting for your decision. Leaving ends them.`, {
        header: 'antler',
        options: [REVIEW, DISCARD],
      })
    } catch {
      return { text: 'Not run: antler writes are still waiting.' }
    }
    if (answer === DISCARD) {
      await dropPending($)
      return next(e)
    }
    if (answer === REVIEW) await $.ui.open({ id: PANE, title: PANE_TITLE, focus: true }).catch(() => undefined)
    return { text: `Not run: ${plural(n)} still waiting.` }
  })

  // The typed decisions. Registered immediate, so they run mid-turn. They
  // decline where the queue is not set up, as /antler-queue does, unless writes
  // are still stored (C4); a failure answers in words and never throws at the
  // person. One the person did not type decides nothing (`person.ts`), first,
  // wherever it was run: the strip too, which is what tells the person a
  // write waits.
  on('command.run', { command: /^antler-(approve|approve-all|deny|deny-all|strike|dismiss|strip|auto-approve)$/ }, async ($, e) => {
    try {
      if (!byPerson(e.origin)) {
        const what = e.command === 'antler-strip' ? 'shows or hides the strip naming the waiting antler writes'
          : e.command === 'antler-auto-approve' ? 'says which antler writes are sent without asking' : 'decides antler writes'
        return { text: notThePerson($, e.command, what, e.origin) }
      }
      if ((await listQueue($)).length === 0 && !(await queueActive($))) return { text: NOT_HERE }
      return { text: await decisionAnswer($, e.command, e.args ?? '') }
    } catch {
      return { text: 'antler queue: that command did not go through; check the queue before repeating it.' }
    }
  })

  // A surface that had the list focused may have left: the delivery gate
  // asks the engine which panes still hold the keyboard.
  on('session.detach', { reason: /^/ }, async ($, e, next) => {
    const r = await next(e)
    surfaceLeft($)
    return r
  })

  // Drops the pending writes without a network call or a send, inside the short
  // shared bound; an approved or in-flight send and the ready items are left to settle and be told.
  on('session.end', { reason: /^/ }, async ($, e, next) => {
    cancelDelivery()
    await endAuto($).catch(() => undefined)
    await dropPending($).catch(() => 0)
    return next(e)
  })

  on('prompt.submit', async ($, e, next) => (byPerson(e.origin) ? promptSent($, e, () => next(e)) : next(e)))
    .catch(($, e, next) => next(e))

  on('turn.complete', { reason: /^/ }, async ($, e, next) => {
    // A message that wakes the agent from now on starts a turn of its own. A
    // subagent's run ending inside the main turn ends nothing of it.
    if (e.agentId === undefined) {
      setMainTurn(false)
      await turnEnded($, e.reason).catch(() => undefined)
    }
    refreshPlaced()
    void syncCommand($)
    // The directory may have become placed since session.start (C4): idempotent.
    if (isInteractive()) void registerTools($)
    // An outcome whose submit threw or was dropped is not left stranded.
    if ((await readyItems($).catch(() => [])).length > 0) offerDelivery($)
    // Where auto-approve takes them, it says itself what goes and what is left.
    const taken = e.agentId === undefined && isInteractive() && (await armAuto($))
    const n = taken ? 0 : await waiting($).catch(() => 0)
    if (n > 0) $.ui.toast(`${plural(n)} still waiting`)
    await setAlert($, n > 0).catch(() => undefined)
    return next(e)
  })

  // A new turn (a typed prompt or an outcome message) ends the turn-end warning.
  // One of the main loop's is where a message that wakes the agent can enter
  // (`setMainTurn`); a subagent's is not.
  on('turn.start', async ($, e, next) => {
    if (e.agentId === undefined) {
      setMainTurn(true)
      await turnBegan($).catch(() => undefined)
    }
    await setAlert($, false).catch(() => undefined)
    return next(e)
  })
}
