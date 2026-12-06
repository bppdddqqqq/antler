import type { CardStep, Field } from '../types'
import type { WriteTool } from './cli'
import { parseCommand } from './command'
import { clean } from './outcome'
import { WRITE_PREFIX } from './toolwrite'
import type { ToolEntry } from './toolwrite'

export type { Field }

// Keys the harness or the mod adds to a call; they are not part of what the
// write says. `for`/`repo` are only dropped when empty: typed, they matter.
const HOUSEKEEPING = new Set(['tool', 'tool_use_id', 'consent', 'agentId', 'requestMeta', 'wait'])
const OPTIONAL = new Set(['for', 'repo'])

const capital = (s: string) => (s === '' ? s : s[0]!.toUpperCase() + s.slice(1))
const label = (key: string) => capital(clean(key).replace(/[_-]/g, ' '))

function show(v: unknown): string {
  if (typeof v === 'string') return clean(v)
  if (typeof v === 'boolean') return v ? 'yes' : 'no'
  if (Array.isArray(v)) return v.map(show).join(', ')
  if (v !== null && typeof v === 'object') return clean(JSON.stringify(v))
  return clean(String(v))
}

// A write tool call's arguments, as the person reads them: server-side keys
// dropped, order kept, every value cleaned (an agent wrote it).
export function fieldsFromInput(input: Record<string, unknown>): Field[] {
  const out: Field[] = []
  for (const [k, v] of Object.entries(input)) {
    if (HOUSEKEEPING.has(k) || v === undefined || v === null) continue
    if (OPTIONAL.has(k) && v === '') continue
    out.push({ label: label(k), value: show(v) })
  }
  return out
}

// A queued command line read back as fields. The registry's names for the
// positionals and one-letter flags come from `tool`; without it the flag is
// shown as written, never guessed at. `stdin`: the body the line feeds in,
// shown as the value of a flag given `-`.
export function fieldsFromArgv(argv: string[], tool: WriteTool | undefined, stdin?: string): { title: string; fields: Field[] } {
  const words = argv.slice(1)
  const fields: Field[] = []
  let i = 0
  // `--for` comes before the path (the registry's argv puts it first, and an
  // agent's line may): it is typed, so it is kept, and it is not the path.
  while (i < words.length && (words[i] === '--for' || words[i]!.startsWith('--for='))) {
    const w = words[i]!
    if (w === '--for') {
      if (i + 1 >= words.length) break
      fields.push({ label: 'For', value: clean(words[i + 1]!) })
      i += 2
    } else {
      fields.push({ label: 'For', value: clean(w.slice(6)) })
      i++
    }
  }
  const start = i
  if (tool) {
    i += tool.path.length
  } else {
    while (i < words.length && !words[i]!.startsWith('-')) i++
  }
  const title = clean(words.slice(start, i).join(' '))
  let positional = 0
  const pos = (v: string) => {
    fields.push({ label: tool?.args?.[positional] ? label(tool.args[positional]!) : `Arg ${positional + 1}`, value: clean(v) })
    positional++
  }
  const props = (tool?.inputSchema as { properties?: Record<string, { type?: unknown } | undefined> } | undefined)?.properties ?? {}
  // Whether the flag for `param` takes the word after it. With the tool known
  // its schema decides, as pflag does: a non-boolean flag takes the next word
  // even when it starts with a dash (`-m '- fix A'`, `--line -5`), a boolean
  // takes none, and a flag the schema does not list (`--json`, `--yes`, the
  // ones the registry drops are all booleans) takes none. `--for` is the global
  // one that always has a value. Without the tool, a word starting with a dash
  // is taken for another flag; a lone `-` (stdin) is a value.
  const takes = (param: string | undefined, n: number) => {
    if (n >= words.length) return false
    if (param === 'for') return true
    if (tool) return param !== undefined && Object.prototype.hasOwnProperty.call(props, param) && props[param]?.type !== 'boolean'
    return words[n] === '-' || !words[n]!.startsWith('-')
  }
  // A `-` value is the body on stdin, when the line has one.
  const value = (v: string) => clean(v === '-' && stdin !== undefined ? stdin.replace(/\n+$/, '') : v)
  for (; i < words.length; i++) {
    const w = words[i]!
    if (w === '--') {
      for (i++; i < words.length; i++) pos(words[i]!)
      break
    }
    if (w.startsWith('--')) {
      const eq = w.indexOf('=')
      if (eq > 0) {
        fields.push({ label: label(w.slice(2, eq)), value: value(w.slice(eq + 1)) })
      } else if (takes(w.slice(2).replace(/-/g, '_'), i + 1)) {
        fields.push({ label: label(w.slice(2)), value: value(words[++i]!) })
      } else {
        fields.push({ label: label(w.slice(2)), value: 'yes' })
      }
    } else if (w.startsWith('-') && w.length > 1) {
      const letter = w.slice(1)
      const name = tool?.short?.[letter]
      const lab = name ? label(name) : clean(w)
      if (takes(name, i + 1)) fields.push({ label: lab, value: value(words[++i]!) })
      else fields.push({ label: lab, value: 'yes' })
    } else {
      pos(w)
    }
  }
  return { title, fields }
}

// At most three lines of a long value unless it is expanded, each cut at
// LONG characters: one paragraph with no newline would otherwise wrap over
// dozens of rows. A cut line is still one of the three.
const LONG = 300
export function clip(value: string, expanded: boolean): string[] {
  const lines = value.split('\n')
  if (expanded) return lines
  const cut = lines.slice(0, 3).map((l) => (l.length > LONG ? `${l.slice(0, LONG)}…` : l))
  return lines.length <= 3 ? cut : [...cut, `(+${lines.length - 3} lines)`]
}

// The write tool a queued line names: the longest path its words start with,
// after any leading `--for <v>` (an agent's line may put it first), never a
// guess from the shape.
function toolOf(tools: readonly WriteTool[], argv: string[]): WriteTool | undefined {
  const w = argv.slice(1)
  let i = 0
  while (i < w.length && (w[i] === '--for' || w[i]!.startsWith('--for='))) i += w[i] === '--for' ? 2 : 1
  return tools.filter((t) => t.path.every((p, k) => w[i + k] === p)).sort((a, b) => b.path.length - a.path.length)[0]
}

// A queued line (a `request_writes` entry, a chain step) as fields, read from
// the agent's own words: `argv` is what was staged, where an input file names
// its snapshot copy, so it is only the fallback for a line `parseCommand`
// cannot read. A `-` value shows the body: the line's heredoc, its `< file`,
// or else the staged `stdin`. `name`: the write tool's name, or the path's
// words as one, for a title.
export function lineFields(command: string, argv: string[] | undefined, stdin: string | undefined, tools: readonly WriteTool[]): { name: string; title: string; fields: Field[] } {
  const p = parseCommand(command)
  const words = p?.argv ?? argv
  if (!words) return { name: '', title: clean(command), fields: [] }
  const body = p?.stdin ? (p.stdin.kind === 'heredoc' ? p.stdin.text : `(from ${p.stdin.path})`) : stdin
  const tool = toolOf(tools, words)
  const read = fieldsFromArgv(words, tool, body)
  return { name: tool?.name ?? read.title.replace(/[ -]/g, '_'), ...read }
}

// A `request_writes` entry given as `{tool, args}`, read as that write tool's
// own call is: its arguments as fields, as the agent wrote them.
function callFields(call: ToolEntry): { name: string; title: string; fields: Field[] } {
  const name = clean(call.tool.startsWith(WRITE_PREFIX) ? call.tool.slice(WRITE_PREFIX.length) : call.tool)
  const fields = fieldsFromInput(call.args)
  return { name, title: toolTitle(name, fields), fields }
}

// What a `request_writes` card holds: one entry is titled as its write tool's
// call would be; several are a chain, a step each. An entry is a line
// (`command`) or a write tool's call (`call`).
export function requestContent(lines: { n: number; command?: string; call?: ToolEntry; argv?: string[]; stdin?: string }[], tools: readonly WriteTool[]): { title: string; fields: Field[]; steps?: CardStep[] } {
  const read = lines.map((l) => ({ n: l.n, ...(l.call ? callFields(l.call) : lineFields(l.command ?? '', l.argv, l.stdin, tools)) }))
  if (read.length === 1) {
    const r = read[0]!
    return { title: r.name === '' ? r.title : toolTitle(r.name, r.fields), fields: r.fields }
  }
  return { title: `Chain of ${read.length} writes`, fields: [], steps: read.map((r) => ({ n: r.n, title: r.title, fields: r.fields })) }
}

// `issue_create` → `Issue create`, with the id or key the call names.
export function toolTitle(name: string, fields: Field[]): string {
  const base = capital(name.replace(/_/g, ' '))
  const id = fields.find((f) => f.label === 'Id' || f.label === 'Key')
  return id ? `${base} ${id.value}` : base
}
