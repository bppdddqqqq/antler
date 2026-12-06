import type { EngineInterface } from 'claude-code'

import { removeSnapshot, resolveBinary, writeTools } from './cli'
import type { Item } from '../types'
import { isInteractive } from './gate'
import { enqueue, latch } from './model'
import { announce } from './open'
import { queuedAnswer } from './outcome'
import { checkWrite, stageWrite } from './prepare'
import { ensureRequestTool } from './request'
import { IGNORED, THEN_SCHEMA, WRITE_PREFIX, buildToolWrite, otherCommand, servable, thenOf } from './toolwrite'

// Every antler write command as a tool of its own (`mcp__antler__pr_comment`),
// so a write is a typed call rather than a Bash line. A call is a Bash line
// without the shell: antler turns its arguments into the argv and stdin
// (`buildToolWrite`, which a `request_writes` entry given as `{tool, args}`
// builds through too), and from there it is the intercept's path exactly:
// `checkWrite`, `stageWrite`, `enqueue`, the queued answer. Nothing here
// sends; the item waits for a press.

const SUFFIX =
  'Queued for the person to approve; nothing is sent until they do, and the call never waits. A sent write\'s outcome reaches you with your next request, or as a message when `then` is set; a failure or denial always arrives as a message.'

// The short names registered in this session, forgotten at session.start.
let registered = new Set<string>()

export function forgetWriteTools(): void {
  registered = new Set()
}

// As `ensureRequestTool`: the engine can drop a registered tool with no event
// a mod sees, so the tools it holds are asked for and a missing one is
// registered again. When the list cannot be had the flag is trusted. The caller
// decides whether the queue is wanted here (D8, C4). Never throws: a missing
// tool costs the agent a convenience, never a write, since Bash still queues.
export async function ensureWriteTools($: EngineInterface): Promise<void> {
  try {
    const bin = await resolveBinary($)
    if (!bin) return
    const tools = await writeTools($, bin)
    if (!tools) return
    let held: Set<string> | null = null
    if (registered.size > 0) {
      try {
        held = new Set((await $.tool.list()).map((t) => t.name))
      } catch {
        held = null
      }
    }
    for (const t of tools) {
      if (!servable(t.name)) continue
      const full = `${WRITE_PREFIX}${t.name}`
      if (registered.has(t.name) && (held === null || held.has(full))) continue
      try {
        const props = (t.inputSchema.properties ?? {}) as Record<string, unknown>
        const r = await $.tool.register({
          name: t.name,
          description: `${t.description} (${t.scope} write) ${SUFFIX}`,
          inputSchema: { ...t.inputSchema, properties: { ...props, then: THEN_SCHEMA } },
          // About forty of them: behind ToolSearch they cost no prompt space
          // until used. The few agents write most are in view from the start,
          // so their arguments are read from the schema, not `--help`.
          isDeferred: !EAGER.has(t.name),
        })
        // The hook is matched on this name; any other and no call would be answered.
        if (r.tool === full) registered.add(t.name)
        else registered.delete(t.name)
      } catch {
        // Retried at the next trigger.
      }
    }
  } catch {
    // Retried at the next trigger.
  }
}

// The writes agents most often looked up with `--help` (transcripts, 2026-10
// to 2026-11), registered undeferred. Each costs its schema in every prompt,
// so the list stays short; the rest are a ToolSearch away.
export const EAGER: ReadonlySet<string> = new Set(['pr_comment', 'pr_create', 'issue_comment', 'issue_create', 'issue_transition', 'issue_assign'])

const refuse = (name: string, why: string) => ({ deny: `antler ${name} refused; nothing was queued.\n${why}` })

export async function writeToolCall(
  $: EngineInterface,
  e: Record<string, unknown> & { tool: string; agentId?: string },
): Promise<{ deny: string } | { result: string; item: Item }> {
  const name = e.tool.startsWith(WRITE_PREFIX) ? e.tool.slice(WRITE_PREFIX.length) : e.tool
  if (!isInteractive()) return refuse(name, 'No one can answer in this session.')
  const bin = await resolveBinary($)
  if (!bin) return refuse(name, 'antler could not be found, or is too old to classify commands.')
  const cwd = await $.session.cwd()
  const built = await buildToolWrite($, bin, e.tool, e, cwd)
  if ('noTool' in built) return refuse(name, `${built.error}. Run the write with Bash instead: it is queued for the person.`)
  if ('error' in built) return refuse(name, built.error)
  const { tool, parsed } = built
  const v = await checkWrite($, bin, parsed.argv, cwd)
  if (!v.ok) return refuse(name, v.answer ?? v.why)
  const other = otherCommand(tool, v.c)
  if (other !== null) return refuse(name, other)
  const staged = await stageWrite($, bin, cwd, v.c, parsed, e.agentId)
  // There is no guard prompt behind a tool call to pass to: a `pass` refuses.
  if ('pass' in staged) return refuse(name, `${staged.pass}. Run it with Bash instead, where the person is asked.`)
  if ('refuse' in staged) return refuse(name, staged.refuse)
  const then = thenOf(e.then, e.agentId)
  const ready = then === undefined ? staged.item : { ...staged.item, then }
  let item: typeof ready
  try {
    // As the Bash intercept: latched before the enqueue, so a failure after it
    // never leaves an item pending while the agent is told nothing was queued.
    await latch($)
    await ensureRequestTool($)
    await ensureWriteTools($)
    item = await enqueue($, ready.id, () => ready)
  } catch (err) {
    if (ready.snapshot) await removeSnapshot($, bin, ready.snapshot)
    throw err
  }
  await announce($, item)
  const answer = queuedAnswer(item)
  const result = e[IGNORED] === undefined ? answer : `${answer}\n\nWrite tools no longer wait: \`wait\` was ignored, and the outcome reaches you as the answer above says.`
  return { result, item }
}
