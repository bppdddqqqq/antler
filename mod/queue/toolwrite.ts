import type { EngineInterface } from 'claude-code'

import { writeArgv, writeTools } from './cli'
import type { Classified, WriteTool } from './cli'
import type { Parsed } from './command'
import { clean } from './outcome'
import { REMOVE_TOOL } from './remove'

// A write tool's call (`mcp__antler__pr_comment` with its arguments) turned
// into what a Bash line would have given the queue: the argv and the stdin
// antler builds from the registry its CLI parses with (`__write-argv`), never a
// mapping here. The write tools (`tools.ts`) and a `{tool, args}` entry of
// `request_writes` (`request.ts`) both build through this one module, so
// neither keeps its own rules for which names are write tools or which keys
// are arguments; it imports neither of them, so both may import it. It only
// builds: it sends nothing and queues nothing.

// The engine's name for a tool this plugin registers. Never the read-only
// server's `mcp__plugin_antler_antler__`, which the write guard auto-approves.
export const WRITE_PREFIX = 'mcp__antler__'

// The name the engine gives `request_writes`, which the write guard's tests
// also rely on: it must stay outside the read-only MCP prefix that guard
// auto-approves.
export const REQUEST_TOOL = `${WRITE_PREFIX}request_writes`

// What the mod owns rather than the tool's arguments: the engine's envelope.
// None of it may reach `__write-argv`, which refuses an argument it does not know.
const NOT_ARGUMENTS = ['tool', 'tool_use_id', 'consent', 'agentId', 'requestMeta']
// A `wait` an older prompt or habit still passes: not an argument, and no
// longer in any schema. The write is queued as without it.
export const IGNORED = 'wait'
// `then` is the mod's own argument, on every write tool and on `request_writes`:
// what the agent will do once the write is sent. antler's registry does not
// know it, so it never reaches `__write-argv` (which refuses an unknown
// argument), and it is read by `thenOf` alone.
const THEN = 'then'

export const THEN_SCHEMA = {
  type: 'string',
  description:
    'What you will do once this is sent, when your next step needs its result (a new ticket\'s key, a PR\'s id). ' +
    'Leave it out when nothing waits on it: its outcome then reaches you with your next request, without a turn of its own.',
}

// The one normaliser of an agent's `then`: a string only, cleaned (the agent
// wrote it and it is drawn and sent back), folded to one line and cut at 200.
// A subagent's is dropped: it may be gone by the time the outcome arrives, and
// its plan quoted into the main conversation would read as the main agent's own.
export function thenOf(input: unknown, agent: string | undefined): string | undefined {
  if (agent !== undefined || typeof input !== 'string') return undefined
  const t = clean(input).replace(/\s+/g, ' ').trim().slice(0, 200)
  return t === '' ? undefined : t
}

// A name the write tools' hook serves and the engine accepts. `request_writes`
// and `queue_remove` are never one: registering either again would replace the
// queue's own tool with a write, and building either would queue a write under
// the queue's own name.
export const servable = (name: string) =>
  /^[a-z][a-z0-9_]*$/.test(name) && `${WRITE_PREFIX}${name}` !== REQUEST_TOOL && `${WRITE_PREFIX}${name}` !== REMOVE_TOOL

export const isWriteTool = (name: string): boolean =>
  name.startsWith(WRITE_PREFIX) && name !== REQUEST_TOOL && name !== REMOVE_TOOL && servable(name.slice(WRITE_PREFIX.length))

// A `request_writes` entry naming a write tool: `{tool, args}` and nothing
// else, so a flattened call (`{tool, id, message}`) or a stray key is refused
// rather than half read. Its card reads it with the same test.
export type ToolEntry = { tool: string; args: Record<string, unknown> }

const isRecord = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v)

export const isToolEntry = (v: unknown): v is ToolEntry =>
  isRecord(v) && typeof v.tool === 'string' && isRecord(v.args) && Object.keys(v).every((k) => k === 'tool' || k === 'args')

// `noTool`: the binary lists no write tool by that name now, so there is no
// mapping antler would vouch for. `error`: antler refused the arguments, in its
// own words, cleaned.
export type ToolWrite = { tool: WriteTool; parsed: Parsed } | { error: string; noTool?: true }

// `full`: the tool's full name (`mcp__antler__pr_comment`). `input`: the
// call's own keys, of which the envelope and `wait` and `then` are dropped before antler
// sees them.
export async function buildToolWrite(
  $: EngineInterface,
  bin: string,
  full: string,
  input: Record<string, unknown>,
  cwd: string,
): Promise<ToolWrite> {
  const short = full.slice(WRITE_PREFIX.length)
  // Only a name the binary lists now: a tool registered by an older binary, or
  // a name the agent made up, has no mapping antler would vouch for.
  const tool = isWriteTool(full) ? (await writeTools($, bin))?.find((t) => t.name === short) : undefined
  if (!tool) return { error: 'antler has no write tool by that name', noTool: true }
  const args: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(input)) if (!NOT_ARGUMENTS.includes(k) && k !== IGNORED && k !== THEN) args[k] = v
  const built = await writeArgv($, bin, short, args, cwd)
  if ('error' in built) return { error: clean(built.error) }
  // A body comes back on stdin, and goes on exactly as a quoted heredoc's
  // would: out of the command line the row, the answer and the outcome show.
  return { tool, parsed: { argv: built.argv, ...(built.stdin !== undefined ? { stdin: { kind: 'heredoc', text: built.stdin } } : {}) } }
}

// A tool queues its own command and no other, whatever antler built: null when
// `__classify` read the built argv as that tool's command, else why not.
export function otherCommand(tool: WriteTool, c: Classified): string | null {
  const path = (c.path ?? []).join(' ')
  return path === tool.path.join(' ') ? null : `antler built a different command (${clean(path)}).`
}
