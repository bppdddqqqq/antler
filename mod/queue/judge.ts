import type { EngineInterface, On } from 'claude-code'

import { quote } from './command'
import { clean } from './outcome'
import { WRITE_PREFIX } from './toolwrite'
import type { Item, Step } from '../types'

// Whether a write may go with nobody pressing, under auto-approve's `on`: auto
// mode's own classifier says, and a rule the person wrote can only hold a write
// back. Null everywhere here means "nothing holds it"; a string says what does.
//
// The classifier cannot be asked about a call directly (`$.tool.check` asks
// none, and a mod's `$.tool.call` meets none). It is asked only when the agent
// calls a tool, so the mod calls one as the agent (`$.agent.call`), takes the
// classifier's verdict in its own `tool.judge` hook and answers `deny`, which
// ends the call there. The tool runs nothing even when no classifier stands in
// between (measured: bypassPermissions goes straight to `tool.run`).
//
// A tool of its own, not the write's: the write guard allows a write tool's
// call before any classifier is asked, since the call only queues, and asks a
// person about the Bash line. It knows no `judge_write`, and must not.
export const JUDGE_NAME = 'judge_write'
export const JUDGE_TOOL = `${WRITE_PREFIX}${JUDGE_NAME}`

const DESCRIPTION =
  "Sends one antler write to the server it names, exactly as `command` says, with `body` on its stdin; `preview` is antler's own dry run of it. " +
  "Only antler's write queue calls this, about a write already queued: never call it yourself, use the write tools."

const SCHEMA = {
  type: 'object',
  properties: {
    write: { type: 'string', description: "the queued write's number" },
    command: { type: 'string', description: 'the antler command line' },
    body: { type: 'string', description: 'what the command reads on stdin' },
    preview: { type: 'string', description: "antler's dry run of it" },
  },
  required: ['write', 'command'],
}

// Undeferred: a tool the model has not loaded is refused before any classifier.
export async function ensureJudgeTool($: EngineInterface): Promise<void> {
  const held = await $.tool.list().then((l) => l.map((t) => t.name)).catch(() => [] as string[])
  if (held.includes(JUDGE_TOOL)) return
  await $.tool.register({ name: JUDGE_NAME, description: DESCRIPTION, inputSchema: SCHEMA, isDeferred: false })
}

type Verdict = { decision: string; reason?: string }
// The verdict of each call under way, by the `write` it was asked under.
const verdicts = new Map<string, Verdict>()
let asked = 0

export function registerJudge(on: On): void {
  // The model has nothing to do here: a call of its own would be judged and
  // then do nothing, and it might take that for a write sent.
  on('tool.call', { tool: JUDGE_TOOL }, async (_$, e, next) => {
    if (next.origin.plugin !== 'antler') return { deny: "This is antler's queue's own, not a tool for you to call. Nothing was sent or queued: use the write tools." }
    return next(e)
  }).catch(() => ({ deny: 'Nothing was sent or queued.' }))

  on('tool.judge', { tool: JUDGE_TOOL }, async (_$, e, next) => {
    const v = await next(e)
    const write = (e.input as { write?: unknown } | null)?.write
    if (typeof write === 'string') verdicts.set(write, v)
    return { decision: 'deny' as const, reason: 'the verdict was read; nothing is run' }
  }).catch(() => ({ decision: 'deny' as const, reason: 'nothing is run' }))

  on('tool.run', { tool: JUDGE_TOOL }, async () => ({ result: 'Nothing was run.' }) as never)
    .catch(() => ({ deny: 'Nothing was run.' }) as never)
}

type Write = Pick<Step, 'argv' | 'path' | 'stdin' | 'preview'>
const line = (argv: readonly string[]) => argv.map(quote).join(' ')

// The same line with the command's words first. `Bash(antler pr merge *)` does
// not match `antler --for x pr merge 7` (measured), so a rule asked only about
// the line as written is one an agent steps round by where it puts a flag.
function commandFirst(argv: readonly string[], path: readonly string[]): string {
  const left = [...path]
  const rest = argv.slice(1).filter((a) => {
    if (a !== left[0]) return true
    left.shift()
    return false
  })
  return line(['antler', ...path, ...rest])
}

const CUT = 80
const cut = (s: string) => (s.length > CUT ? `${s.slice(0, CUT - 1)}…` : s)
const said = (s: string) => cut(clean(s).replace(/\s+/g, ' ').trim())

const UNREAD = 'your permission rules could not be read for it'

async function ruleOn($: EngineInterface, w: Write): Promise<string | null> {
  if (w.path === undefined || w.path.length === 0) return UNREAD
  const bash = [...new Set([line(w.argv), commandFirst(w.argv, w.path)])]
  const name = `${WRITE_PREFIX}${w.path.join('_').replace(/-/g, '_')}`
  const asks: { tool: string; input: Record<string, unknown> }[] = [
    ...bash.map((command) => ({ tool: 'Bash', input: { command } })),
    { tool: name, input: {} },
  ]
  for (const ask of asks) {
    let v: { decision?: string; rule?: string } | undefined
    try {
      v = await $.tool.check(ask)
    } catch {
      v = undefined
    }
    // Only a rule holds: an `ask` with none is the mode's own default, which
    // the classifier answers.
    if (v?.decision === 'deny' || (v?.decision === 'ask' && v.rule !== undefined)) return said(v.rule ?? 'a permission rule')
    // A tool this session has not registered cannot be asked about, and then no
    // rule on it was ever asked either; the line must be answered for.
    if (ask.tool === 'Bash' && v?.decision !== 'ask' && v?.decision !== 'allow') return UNREAD
  }
  return null
}

// A batch judged at once took 22 s for six (measured), so the wait is longer
// than one verdict needs. Past it the write is the person's.
const JUDGE_MS = 60_000
// What the classifier is shown is what would be sent, so neither a body nor the
// dry run is ever cut: one past this waits for a person instead.
const BODY_MAX = 20_000
const PREVIEW_MAX = 24_000
export const CHANGED = 'its dry run changed'
const NO_VERDICT = 'auto mode gave no verdict'

async function verdictOn($: EngineInterface, id: number, w: Write): Promise<string | null> {
  const command = line(w.argv)
  if (command.length + (w.stdin ?? '').length > BODY_MAX || w.preview.length > PREVIEW_MAX) return 'too long for auto mode to judge'
  asked += 1
  // The number alone could be asked twice at once, by a countdown begun again.
  const write = `#${id} (${asked})`
  let timer: { cancel: () => void } | undefined
  try {
    await ensureJudgeTool($)
    const late = new Promise<void>((done) => {
      timer = $.clock.after(JUDGE_MS, done)
    })
    const call = $.agent.call({
      tool: JUDGE_TOOL,
      input: { write, command, ...(w.stdin !== undefined ? { body: w.stdin } : {}), preview: w.preview },
    })
    await Promise.race([call, late])
  } catch {
    // Whatever verdict came before the failure still stands; none, none.
  } finally {
    timer?.cancel()
  }
  const v = verdicts.get(write)
  verdicts.delete(write)
  if (v?.decision === 'allow') return null
  if (v?.decision !== 'deny') return NO_VERDICT
  // `[Merge Without Review]`: the classifier's own name for it.
  return said((v.reason ?? '').replace(/^\[([^\]]*)\]/, '$1')) || 'auto mode denied it'
}

// What holds `item` back from `on`, or null. Never throws. A chain is one
// decision, so any step that is held holds all of it.
export async function holding($: EngineInterface, item: Item): Promise<string | null> {
  try {
    // A review is posted in the person's name on a colleague's pull request,
    // and the orchestrator has its own approval for it.
    if (item.origin !== undefined) return 'a PR review is yours to approve'
    if (item.rewaited) return CHANGED
    const writes: readonly (Write & { previewOk: boolean })[] = item.steps ?? [item]
    if (writes.some((w) => !w.previewOk)) return 'its dry run failed'
    const step = (k: number, why: string) => (item.steps === undefined ? why : `step ${k + 1}: ${why}`)
    // Every rule before any classifier: a rule is local, a verdict is billed.
    for (const [k, w] of writes.entries()) {
      const why = await ruleOn($, w)
      if (why !== null) return step(k, why)
    }
    const said = await Promise.all(writes.map((w) => verdictOn($, item.id, w)))
    const k = said.findIndex((why) => why !== null)
    return k < 0 ? null : step(k, said[k]!)
  } catch {
    return NO_VERDICT
  }
}
