import type { EngineInterface } from 'claude-code'

import { classify, removeSnapshot, resolveBinary, withDryRun } from './cli'
import type { Classified, WriteTool } from './cli'
import { parseCommand } from './command'
import type { Parsed } from './command'
import { isInteractive, queueActive } from './gate'
import { enqueue, latch } from './model'
import type { Item, Step } from './model'
import { announce } from './open'
import { chainAnswer, clean, queuedAnswer } from './outcome'
import { checkWrite, stageWrite } from './prepare'
import { REMOVE_DESCRIPTION, REMOVE_NAME, REMOVE_SCHEMA, REMOVE_TOOL } from './remove'
import { REQUEST_TOOL, THEN_SCHEMA, WRITE_PREFIX, buildToolWrite, isToolEntry, otherCommand, thenOf } from './toolwrite'

// `request_writes`: the agent hands over antler writes that must not happen
// apart, all known now. The call queues them as one chain item and returns at
// once; the person decides the chain whole, and the outcome reaches the agent
// as the answer says. Nothing here sends and nothing here mints a Decision.

const TOOL = 'request_writes'

const DESCRIPTION =
  'Queue a batch of antler write commands that must not happen apart, all known now (a reply, then resolving its thread): ' +
  'they are queued as one chain and the call returns at once, never waiting. The person approves or denies the chain whole; ' +
  'approved commands run in order and the first failure stops the rest, and the outcome reaches you with your next request, or as an [antler-queue] message when `then` is set; a failure or denial always arrives as a message. ' +
  'A write that needs an earlier write\'s output (the key of a created ticket, the id of a new PR) cannot be in the same chain: ' +
  'queue the earlier one on its own (its write tool, or a one-entry request_writes) with `then`, and queue it after that outcome has arrived. A single independent write needs no chain: just run the antler command. ' +
  'Each entry is either one plain `antler ...` command line, as the Bash tool would take it, or ' +
  '{"tool": "<write tool name without mcp__antler__, e.g. pr_comment>", "args": {...}}, whose args are that write tool\'s own ' +
  'arguments as its input schema names them (load it with ToolSearch, e.g. "select:mcp__antler__pr_comment"), so --help is never needed. ' +
  'In an object entry a body (a message, a description) goes in its argument as plain text and reaches antler on stdin: ' +
  'no heredoc and no shell quoting. The two forms may be mixed. ' +
  'The answer shows each write\'s dry run without its request body, so none needs --dry-run first unless you need to read that body.'

const INPUT_SCHEMA = {
  type: 'object',
  properties: {
    commands: {
      type: 'array',
      items: {
        anyOf: [
          { type: 'string', description: 'one plain `antler ...` command line' },
          {
            type: 'object',
            properties: {
              tool: { type: 'string', description: 'a write tool\'s name without the mcp__antler__ prefix, e.g. pr_comment' },
              args: { type: 'object', description: 'that write tool\'s own arguments, as its input schema names them; a body as plain text' },
            },
            required: ['tool', 'args'],
            additionalProperties: false,
          },
        ],
      },
      minItems: 1,
      description: 'the writes, run in this order: antler command lines, or write tool calls as {tool, args}',
    },
    why: { type: 'string', description: 'One sentence shown above the list' },
    then: THEN_SCHEMA,
  },
  required: ['commands'],
}

// Registered once per session and only where the queue's UI exists (D8, C4);
// the caller checks that. Idempotent, so the latch and session.start may both
// ask. `queue_remove` comes with it: wherever an agent can queue a batch it can
// take back one it queued by mistake.
const OWN = [
  { name: TOOL, full: REQUEST_TOOL, description: DESCRIPTION, inputSchema: INPUT_SCHEMA },
  { name: REMOVE_NAME, full: REMOVE_TOOL, description: REMOVE_DESCRIPTION, inputSchema: REMOVE_SCHEMA },
]
// The full names registered in this session.
const registered = new Set<string>()

export function forgetRequestTool(): void {
  registered.clear()
}

// The engine can drop a registered tool with no event a mod sees: a switch to
// bypass permissions removed this one ("MCP server removed from the
// configuration") and no session.start followed, so the flag alone kept it
// gone. The engine is asked instead (`$.tool.list()`: "the tools the model can
// call now ... MCP alike"), and a missing tool is registered again, which the
// API documents as replacing it. When the list cannot be had the flag is
// trusted (null): registering blindly could change the tool list the model was sent.
async function listedNames($: EngineInterface): Promise<Set<string> | null> {
  try {
    return new Set((await $.tool.list()).map((t) => t.name))
  } catch {
    return null
  }
}

export async function ensureRequestTool($: EngineInterface): Promise<void> {
  let held: Set<string> | null | undefined
  for (const t of OWN) {
    if (registered.has(t.full)) {
      if (held === undefined) held = await listedNames($)
      if (held === null || held.has(t.full)) continue
    }
    try {
      const r = await $.tool.register({ name: t.name, description: t.description, inputSchema: t.inputSchema, isDeferred: false })
      // The hook that serves it is matched on this name; any other and no call would be answered.
      if (r.tool === t.full) registered.add(t.full)
      else registered.delete(t.full)
    } catch {
      // Retried at the next trigger; no tool costs the agent a convenience, never a write.
    }
  }
}

const refuse = (lines: string[]) => ({
  deny: ['antler request_writes refused; nothing was run or asked.', ...lines].join('\n'),
})

const CLIP = 200
const clip = (s: string) => (s.length > CLIP ? `${s.slice(0, CLIP)}…` : s)

// How an entry is named in a refusal: a line as written; a tool entry as a
// call, `pr_comment({"id":"7"})`, its arguments cut short (a body may be long);
// anything else as its JSON. Cleaned: the agent wrote it, and it is drawn.
function shown(entry: unknown): string {
  if (typeof entry === 'string') return entry
  if (isToolEntry(entry)) return `${clean(entry.tool)}(${clean(clip(JSON.stringify(entry.args)))})`
  return clean(clip(JSON.stringify(entry) ?? String(entry)))
}

const NOT_A_TOOL_ENTRY = 'an object entry is {"tool": "<write tool name>", "args": {<its arguments>}}, and nothing else'

// A `then` set in an object entry's args, as every write tool's schema offers
// it, when the call gives none of its own: the first that `thenOf` keeps. It is
// the chain's, as the call's would be. Dropped, it would leave an agent that
// asked to be woken waiting for a message that never comes; `buildToolWrite`
// keeps it out of the argv either way.
function entryThen(commands: readonly unknown[], agent: string | undefined): string | undefined {
  for (const e of commands) {
    const t = isToolEntry(e) ? thenOf(e.args.then, agent) : undefined
    if (t !== undefined) return t
  }
  return undefined
}

// Staged writes as one chain item, however many: the item's own fields are its
// first step's, and each step keeps what it was staged with. A routine's
// writes are a chain even when there is one (`routine.ts`); an agent's are
// one only when there are several (`assembleChain`).
// Every step of a chain runs in the chain's one directory. A step staged from
// a linked worktree moves to the main working tree only when its dry run read
// the same there (`lastingCwd`); the chain moves only when every step did, else
// it stays where it was queued (`cwd`), where each stored preview was made.
export function chainOf(staged: readonly Item[], why: string | undefined, cwd: string): Item {
  const first = staged[0]!
  const at = staged.every((p) => p.cwd === first.cwd) ? first.cwd : cwd
  const { snapshot, copies, ...head } = first
  void [snapshot, copies]
  return {
    ...head,
    cwd: at,
    ...(why ? { why } : {}),
    steps: staged.map((p, k): Step => ({
      n: k + 1,
      command: p.command,
      argv: p.argv,
      ...(p.path !== undefined ? { path: p.path } : {}),
      confirms: p.confirms,
      previewKind: p.previewKind,
      ...(p.snapshot !== undefined ? { snapshot: p.snapshot } : {}),
      ...(p.copies !== undefined ? { copies: p.copies } : {}),
      ...(p.stdin !== undefined ? { stdin: p.stdin } : {}),
      preview: p.preview,
      previewOk: p.previewOk,
      previewAt: p.previewAt,
      status: 'waiting',
    })),
  }
}

// What `request_writes` queues: one write is a plain item, several are one chain.
export function assembleChain(staged: readonly Item[], why: string | undefined, cwd: string, then?: string): Item {
  const first = staged[0]!
  const item = staged.length === 1 ? { ...first, ...(why ? { why } : {}) } : chainOf(staged, why, cwd)
  return then === undefined ? item : { ...item, then }
}

export async function requestWrites($: EngineInterface, input: Record<string, unknown>): Promise<{ deny: string } | { result: string; item: Item }> {
  if (!isInteractive()) return refuse(['No one can answer in this session.'])
  // The tool cannot be unregistered, so it is refused where the queue is not wanted (C4).
  if (!(await queueActive($))) return refuse(['antler is not configured for this directory and no write has been queued in this session, so writes cannot be requested here. Run each write with Bash: it is queued for the person.'])
  const commands = input.commands
  if (!Array.isArray(commands) || commands.length === 0) {
    return refuse(['`commands` must be a non-empty list of command lines or {"tool", "args"} entries.'])
  }
  const why = typeof input.why === 'string' ? clean(input.why).replace(/\s+/g, ' ').trim().slice(0, 200) : ''
  const bin = await resolveBinary($)
  if (!bin) return refuse(['antler could not be found, or is too old to classify commands.'])
  const cwd = await $.session.cwd()
  // Which agent queued it, as the Bash intercept records: the outcome names it,
  // and only that agent may take it back (`queue_remove`).
  const agent = typeof input.agentId === 'string' && input.agentId !== '' ? input.agentId : undefined

  // Every entry is checked before anything runs, even a preview. The rules are
  // the queue's own (checkWrite): what the Bash intercept would queue is what
  // is accepted here, every scope but `auth` (I3).
  // An object entry is built as its write tool's call would be (`buildToolWrite`),
  // then checked exactly as a line is, and as the tool call is: it queues its
  // own command and no other.
  const problems: string[] = []
  const checked: { text: string; parsed: Parsed; c: Classified }[] = []
  for (const [k, entry] of (commands as unknown[]).entries()) {
    const n = k + 1
    const text = shown(entry)
    let parsed: Parsed | null
    let tool: WriteTool | undefined
    if (typeof entry === 'string') {
      parsed = parseCommand(entry)
      if (!parsed) {
        problems.push(`${n}. ${text}\n   not one plain \`antler ...\` command line (no shell syntax beyond quotes, a quoted heredoc or one \`< file\`)`)
        continue
      }
    } else {
      if (!isToolEntry(entry)) {
        problems.push(`${n}. ${text}\n   ${NOT_A_TOOL_ENTRY}`)
        continue
      }
      // The name as ToolSearch shows it is taken too: the prefix is the engine's, not the tool's.
      const name = entry.tool.startsWith(WRITE_PREFIX) ? entry.tool : `${WRITE_PREFIX}${entry.tool}`
      const built = await buildToolWrite($, bin, name, entry.args, cwd)
      if ('error' in built) {
        problems.push(`${n}. ${text}\n   ${built.error}${built.noTool ? ': give a write tool\'s name without the mcp__antler__ prefix (pr_comment), or write the command line' : ''}`)
        continue
      }
      parsed = built.parsed
      tool = built.tool
    }
    const v = await checkWrite($, bin, parsed.argv, cwd)
    if (!v.ok) {
      problems.push(`${n}. ${text}\n   ${v.why}`)
      continue
    }
    const other = tool ? otherCommand(tool, v.c) : null
    if (other !== null) {
      problems.push(`${n}. ${text}\n   ${other}`)
      continue
    }
    // The preview appends `--dry-run`; after a flag that wants a value that is
    // the value, and the "preview" would be the write. Checked before anything runs.
    if (v.c.hasDryRun) {
      const dry = await classify($, bin, withDryRun(parsed.argv), cwd)
      if (!dry || !dry.dryRun || dry.parseError !== '') {
        problems.push(`${n}. ${text}\n   antler does not read it with --dry-run appended as a dry run, so it cannot be previewed (does a flag at the end lack its value?)`)
        continue
      }
    }
    checked.push({ text, parsed, c: v.c })
  }
  if (problems.length > 0) return refuse(['These entries failed:', ...problems])

  // Staged as the queue stages a write: stdin read, input files copied, the
  // preview made. The copies belong to the queued item once it exists; until
  // then a refusal, or a failure, removes them.
  const prepared: Item[] = []
  const forget = async () => {
    for (const i of prepared) if (i.snapshot) await removeSnapshot($, bin, i.snapshot)
  }
  let queued = false
  try {
    for (const [k, e] of checked.entries()) {
      const s = await stageWrite($, bin, cwd, e.c, e.parsed, agent)
      if ('pass' in s) return refuse([`${k + 1}. ${e.text}\n   ${s.pass}`])
      if ('refuse' in s) return refuse([`${k + 1}. ${e.text}\n   ${s.refuse.replace(/\n/g, '\n   ')}`])
      prepared.push(s.item)
    }
    const item = assembleChain(prepared, why, cwd, thenOf(input.then, agent) ?? entryThen(commands, agent))
    // As the Bash intercept: latched before the enqueue, so a failure after it
    // never leaves an item waiting while the agent is told nothing was queued.
    await latch($)
    await ensureRequestTool($)
    const stored = await enqueue($, item.id, () => item)
    queued = true
    await announce($, stored)
    return { result: stored.steps ? chainAnswer(stored) : queuedAnswer(stored), item: stored }
  } finally {
    if (!queued) await forget()
  }
}
