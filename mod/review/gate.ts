import type { EngineInterface, On } from 'claude-code'

import { GIT_READS, gitArgsRefusal } from '../queue/cli'
import type { GateCtx } from '../types'
import { AGENT_TYPES, ANTLER_READ_TOOLS } from './agents'
import { readReviewAgents } from './model'

export type { GateCtx } from '../types'

// The gate: the PR review routine's agents may read and may write their own
// bucket, nothing else. An agent's `tools` list cannot narrow Bash to `git
// show`, so the mod's own tool hooks, matched on the agent ids the routine
// recorded (`reviewAgents`), do: `tool.call` refuses, and `tool.check` allows
// what the gate allows, so a `dontAsk` agent is never refused a read nor anyone
// asked. Allow-listed throughout: a path, a command or a tool the rules below
// do not name is denied, with a reason naming what is allowed.
//
// It is `registerGate`'s place in `register` that makes it hold: a plugin's
// hooks nest in registration order, first outermost, so it is registered
// before the queue's, whose Bash hook would otherwise queue an agent's
// `antler` write for the person instead of refusing it.

type Verdict = { allow: true } | { deny: string }
const ALLOW: Verdict = { allow: true }

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const under = (p: string, root: string) => root !== '' && (p === root || p.startsWith(root.endsWith('/') ? root : `${root}/`))
const dirOf = (p: string) => p.slice(0, p.lastIndexOf('/')) || '/'

// --- the rule, on paths already resolved ---------------------------------

function allowedText(ctx: GateCtx): string {
  const writes = [...(ctx.writeDir !== '' ? [`a file directly in ${ctx.writeDir}`] : []), ...ctx.writeFiles].join(' or ')
  return [
    'A review agent may only:',
    `Read, Grep or Glob under ${ctx.readRoots.join(', ') || 'no folder'}, with an absolute path (never in the clone ${ctx.clone}: read its code with git at a commit, e.g. git show <commit>:<path>);`,
    `run one read-only git command in Bash (git ${GIT_READS.join(', ')}), in the clone's git directory, where there is no working copy (name a commit: git grep <pattern> <commit>, git diff <commit> <commit>), with no read of the index (--cached, --staged, :<path>), no pipes, redirects, ;, &, $, backquotes, unquoted globs, unquoted ^ or ~ (quote a revision: 'HEAD~2', 'abc^'), an unquoted = only in a leading --option=, no .. part in a path or an option's value, and no file outside the repository;`,
    "call antler's read tools;",
    `and Write ${writes || 'nothing'}.`,
  ].join(' ')
}

const deny = (what: string, why: string, ctx: GateCtx): Verdict => ({ deny: `${what}: ${why}. ${allowedText(ctx)}` })

// A path a review agent may read: under a read root and not in the clone.
function readable(p: unknown, what: string, ctx: GateCtx): Verdict {
  if (typeof p !== 'string' || !p.startsWith('/')) return deny(what, 'it needs an absolute path', ctx)
  if (under(p, ctx.clone)) return deny(what, 'the working copy is not the pull request', ctx)
  if (!ctx.readRoots.some((r) => under(p, r))) return deny(what, `${p} is outside the folders a review reads`, ctx)
  return ALLOW
}

// A glob that could reach past the folder it is searched from.
const escapes = (g: unknown) => typeof g === 'string' && (g.startsWith('/') || g.startsWith('~') || /(^|\/)\.\.(\/|$)/.test(g))

function writable(p: unknown, ctx: GateCtx): Verdict {
  if (typeof p !== 'string' || !p.startsWith('/')) return deny('Write', 'it needs an absolute path', ctx)
  if (under(p, ctx.clone)) return deny('Write', 'nothing in the clone is written', ctx)
  if (ctx.writeFiles.includes(p)) return ALLOW
  if (ctx.writeDir !== '' && dirOf(p) === ctx.writeDir.replace(/\/$/, '') && p !== ctx.writeDir) return ALLOW
  return deny('Write', `${p} is not this review's to write`, ctx)
}

// The command as the shell would split it, or why it is not judged at all.
// Only what can be read exactly is accepted: outside quotes, letters, digits
// and `-_./:=@,+%`; inside single quotes anything printable; inside double
// quotes no `$`, backquote, backslash or `!`. So no pipe, list, redirect,
// substitution, expansion or glob reaches the shell, and a word is the
// argument git receives (`--out"put"` is `--output`, and is judged as such).
// `^` and `~` are glob operators under zsh's EXTENDED_GLOB (`^x` expands to
// the directory's other names, a mid-word `~` excludes), so they pass only
// quoted: `'HEAD~2'`, `'abc^'`. An unquoted `=` is zsh's equals expansion
// (`=ls`, and `''=ls` too, is `/bin/ls`; with MAGIC_EQUAL_SUBST, so is the
// value of `--x==ls`), so it passes only as the one `=` of a word that opens,
// unquoted, with `--<name>=`. A quoted `=` is inert and passes.
function shellWords(command: string): string[] | { error: string } {
  const words: string[] = []
  let word: string | null = null
  // The word so far has a quoted part.
  let quoted = false
  const add = (s: string) => {
    word = (word ?? '') + s
  }
  for (let i = 0; i < command.length; i++) {
    const c = command.charAt(i)
    if (c === ' ' || c === '\t') {
      if (word !== null) words.push(word)
      word = null
      quoted = false
      continue
    }
    if (c === "'" || c === '"') {
      const end = command.indexOf(c, i + 1)
      if (end < 0) return { error: 'an unclosed quote' }
      const inside = command.slice(i + 1, end)
      if (/[\u0000-\u001f\u007f]/.test(inside)) return { error: 'a control character' }
      if (c === '"' && /[$`\\!]/.test(inside)) return { error: 'a $, backquote, backslash or ! inside double quotes' }
      add(inside)
      quoted = true
      i = end
      continue
    }
    if (!/[A-Za-z0-9_\-./:=@,+%]/.test(c)) return { error: `the character ${JSON.stringify(c)} outside quotes${c === '^' || c === '~' ? " (quote a revision: 'HEAD~2', 'abc^')" : ''}` }
    // The word so far must be exactly `--<name>`, so a second `=` fails too.
    if (c === '=' && (quoted || !/^--[a-z][a-z0-9-]*$/.test(word ?? ''))) return { error: 'an unquoted = that is not a leading --option=, which the shell could expand' }
    add(c)
  }
  if (word !== null) words.push(word)
  return words
}

// What the gate refuses on top of `gitRead`'s rule (which refuses
// `--end-of-options`): a read of the disk rather than the repository.
// - `--no-index`, or any abbreviation of it, anywhere.
// - A `..` part anywhere: in an argument, in an option's value after `=`, or
//   in a short option's glued value. `git diff` with two paths, one outside
//   the work tree, reads files as `--no-index` would, and git normalises
//   `./../x` and `src/../../x` lexically before it decides; whether an
//   argument is a path is not the gate's to guess, so options are checked too.
//   A revision range (`a..b`, `a...b`) has no `..` part and passes.
// - grep's `-f`/`--file` (and abbreviations), which reads patterns from a file,
//   wherever it stands: `-e` takes the next argument as its pattern, `--`
//   included, so a `-f` after a `--` may still be grep's. A single-dash
//   argument with an `f` anywhere in it, since short options bundle.
// - A `git diff` path (an argument that is not an option, or any after `--`)
//   that is absolute or starts with `~`.
// - A read of the index: `--cached` or `--staged` (and abbreviations: grep
//   takes `--ca`), and an argument opening with `:` (`:path`, `:0:path`, a
//   pathspec's magic), which names the index's copy when no revision stands
//   before the colon. The agents run in the clone's git directory, where git
//   has no working copy, yet the index is there, holding what the person
//   staged. `:/text` names a commit by its message and passes.
// A grep pattern that starts with `/` reads nothing from disk and passes.
const CLIMBS = /(^|\/)\.\.(\/|$)/
const INDEX_LONG = ['--cached', '--staged']

function gateRefusal(args: readonly string[]): string | null {
  const sub = args[0]
  let paths = false
  for (const a of args.slice(1)) {
    const long = a.startsWith('--')
    const short = !long && a.startsWith('-')
    const name = a.split('=')[0] ?? ''
    if (a.startsWith('--no-index') || (long && name.length > 2 && '--no-index'.startsWith(name))) return `git ${a} reads files outside the repository`
    if (long && INDEX_LONG.some((r) => a.startsWith(r) || (name.length > 2 && r.startsWith(name)))) return `git ${sub} ${a} reads the index, what the person staged, not the pull request`
    if (a.startsWith(':') && !a.startsWith(':/')) return `git ${sub} ${a} reads the index, what the person staged, not the pull request: name a commit before the colon`
    if (sub === 'grep' && (long ? name === '--file' || (name.length > 2 && '--file'.startsWith(name)) : short && a.includes('f'))) return `git grep ${a} reads its patterns from a file`
    const values = [a, ...(long && a.includes('=') ? [a.slice(a.indexOf('=') + 1)] : []), ...(short && a.length > 2 ? [a.slice(2)] : [])]
    if (values.some((v) => CLIMBS.test(v))) return `git ${sub} ${a} has a .. part, which can name a file outside the repository`
    if (!paths && a === '--') {
      paths = true
      continue
    }
    if (sub === 'diff' && (paths || !a.startsWith('-')) && (a.startsWith('/') || a.startsWith('~'))) return `git diff ${a} names a path outside the repository`
  }
  return null
}

function gitCommand(command: unknown, ctx: GateCtx): Verdict {
  const shown = typeof command === 'string' ? command.trim().replace(/\s+/g, ' ').slice(0, 120) : ''
  const what = `Bash ${JSON.stringify(shown)}`
  if (typeof command !== 'string') return deny(what, 'no command', ctx)
  const words = shellWords(command)
  if ('error' in words) return deny(what, `it has ${words.error}`, ctx)
  if (words[0] !== 'git' || words.length < 2) return deny(what, 'only git is run', ctx)
  const refused = gitArgsRefusal(words.slice(1)) ?? gateRefusal(words.slice(1))
  return refused === null ? ALLOW : deny(what, refused, ctx)
}

// The rule. Every path in `input` and `ctx` is absolute and resolved (where
// it lands, links followed): the hook below resolves them first.
export function judge(tool: string, input: Record<string, unknown>, ctx: GateCtx): Verdict {
  // With no clone, nothing can be told apart from it: nothing passes.
  if (ctx.clone === '') return deny(tool, 'this review has no clone recorded', ctx)
  if ((tool === 'Grep' || tool === 'Glob') && [input.pattern, input.glob, input.path].some((v) => typeof v === 'string' && /[{}]/.test(v))) {
    // A brace alternation could carry what the checks below look for.
    return deny(tool, 'its pattern, glob or path has a { or }', ctx)
  }
  switch (tool) {
    case 'Read':
      return readable(input.file_path, 'Read', ctx)
    case 'Grep':
      if (escapes(input.glob)) return deny('Grep', 'its glob reaches outside the folder searched', ctx)
      // With no path, Grep searches the agent's directory: the clone.
      return readable(input.path, 'Grep', ctx)
    case 'Glob':
      if (escapes(input.pattern)) return deny('Glob', 'its pattern reaches outside the folder searched', ctx)
      return readable(input.path, 'Glob', ctx)
    case 'Write':
      return writable(input.file_path, ctx)
    case 'Bash':
      return gitCommand(input.command, ctx)
    case 'ToolSearch':
      return ALLOW
    default:
      return ANTLER_READ_TOOLS.includes(tool) ? ALLOW : deny(tool, 'it is not a read', ctx)
  }
}

// The person's Claude memory folders for the clone's project, by Claude
// Code's naming of a project folder: the clone and each folder above it,
// spelled with every `/` and `.` as `-`, and, as Claude Code itself spells a
// name, every character that is not a letter or digit as `-`. Whether each
// exists is the caller's to check.
export function memoryRoots(clone: string, home: string): string[] {
  const out: string[] = []
  const parts = clone.split('/').filter((x) => x !== '')
  for (let n = parts.length; n >= 1; n--) {
    const dir = `/${parts.slice(0, n).join('/')}`
    for (const name of [dir.replace(/[/.]/g, '-'), dir.replace(/[^A-Za-z0-9]/g, '-')]) {
      const p = `${home}/.claude/projects/${name}/memory`
      if (!out.includes(p)) out.push(p)
    }
  }
  return out
}

// --- the hooks -----------------------------------------------------------

// Where an absolute path lands, links followed; a path not there yet lands
// under the nearest folder above it that is, as spelled from there. Undefined
// when it cannot be placed: relative, a `.` or `..` part, or leading nowhere.
async function placed($: EngineInterface, path: string): Promise<string | undefined> {
  if (!path.startsWith('/')) return undefined
  const parts = path.split('/').filter((x) => x !== '')
  if (parts.some((x) => x === '.' || x === '..')) return undefined
  for (let n = parts.length; n >= 0; n--) {
    const head = `/${parts.slice(0, n).join('/')}`
    let real: string | undefined
    try {
      real = (await $.fs.stat(head, { resolve: true })).realPath
    } catch {
      continue
    }
    if (real === undefined) return undefined
    const rest = parts.slice(n).join('/')
    return rest === '' ? real : `${real.replace(/\/$/, '')}/${rest}`
  }
  return undefined
}

async function resolveCtx($: EngineInterface, ctx: GateCtx): Promise<GateCtx> {
  const one = async (p: string) => (p === '' ? '' : ((await placed($, p)) ?? ''))
  const readRoots: string[] = []
  for (const r of ctx.readRoots) {
    const p = await one(r)
    if (p !== '') readRoots.push(p)
  }
  const writeFiles: string[] = []
  for (const f of ctx.writeFiles) {
    const p = await one(f)
    if (p !== '') writeFiles.push(p)
  }
  // A clone that cannot be placed (relative, a `.` or `..` part) is no clone:
  // `judge` then denies every call, as `under` could never match it. The git
  // directory is where the agent was started, which no rule here reads: kept
  // as recorded (absent from a context recorded before it was).
  return { clone: await one(ctx.clone), gitDir: typeof ctx.gitDir === 'string' ? ctx.gitDir : '', readRoots, writeFiles, writeDir: await one(ctx.writeDir) }
}

const PATH_KEYS: Record<string, string[]> = { Read: ['file_path'], Grep: ['path'], Glob: ['path'], Write: ['file_path'] }

async function resolveInput($: EngineInterface, tool: string, input: Record<string, unknown>): Promise<Record<string, unknown> | { unplaced: string }> {
  const out = { ...input }
  for (const key of PATH_KEYS[tool] ?? []) {
    const p = input[key]
    if (typeof p !== 'string') continue
    const real = await placed($, p)
    if (real === undefined) return { unplaced: p }
    out[key] = real
  }
  return out
}

// The routine's agents this module has seen offered a tool. `tool.offer`
// names a loop's agent type before its first request and again at each call,
// so an agent of the routine's types is known here before it can call
// anything, whether or not its context is recorded yet. A reload empties it;
// the next offer fills it again.
const offered = new Set<string>()

const NOT_READY = 'This review agent has no gate context recorded yet, so every call is refused; try the call again in a moment.'

// The verdict on one call of a subagent: null when it is none of the
// routine's. One of its agents with no recorded context (the moment after its
// spawn, or a context already dropped) is refused everything.
async function verdict($: EngineInterface, agentId: string, tool: string, input: Record<string, unknown>): Promise<Verdict | null> {
  const agents = await readReviewAgents($)
  const ctx = Object.prototype.hasOwnProperty.call(agents, agentId) ? agents[agentId] : undefined
  if (ctx === undefined) return offered.has(agentId) ? { deny: NOT_READY } : null
  const real = await resolveCtx($, ctx)
  const resolved = await resolveInput($, tool, input)
  if ('unplaced' in resolved) return deny(tool, `${String(resolved.unplaced)} cannot be placed: name an absolute path with no . or .. in it`, real)
  return judge(tool, resolved, real)
}

const FAILED = 'The PR review gate could not judge this call, so it is refused.'

// A tool.call input carries the call's own keys beside the tool's arguments.
function argsOf(e: Record<string, unknown>): Record<string, unknown> {
  const { tool: _t, tool_use_id: _u, agentId: _a, requestMeta: _r, consent: _c, ...args } = e
  return args
}

// Calls in a subagent's loop only: the main conversation's calls never enter
// the gate, so its hooks change nothing of how the queue's own hooks settle
// them. A RegExp matcher reads an absent key as the string `undefined`.
const IN_AN_AGENT = { agentId: /^(?!undefined$)./ }

export function registerGate(on: On): void {
  // Only notes who is who; what is offered is not this hook's to decide.
  on('tool.offer', IN_AN_AGENT, async ($, e, next) => {
    if (e.agentId !== undefined && e.subagentType !== undefined && AGENT_TYPES.includes(e.subagentType)) offered.add(e.agentId)
    return next(e)
  })

  on('tool.call', IN_AN_AGENT, async ($, e, next) => {
    if (e.agentId === undefined) return next(e)
    const v = await verdict($, e.agentId, e.tool, argsOf(e as unknown as Record<string, unknown>))
    if (v === null || 'allow' in v) return next(e)
    return { deny: v.deny }
  }).catch(async ($, e, next) => {
    // Judged before `next`: a failure before it refuses. One after it is the
    // chain beneath failing on a call already let through; what that settled
    // to stands, and a failure there refuses too rather than letting it run.
    if (!next.called) return { deny: FAILED }
    try {
      return await next(e)
    } catch {
      return { deny: FAILED }
    }
  })

  on('tool.check', IN_AN_AGENT, async ($, e, next) => {
    if (e.agentId === undefined) return next(e)
    const v = await verdict($, e.agentId, e.tool, isObj(e.input) ? e.input : {})
    if (v === null) return next(e)
    if ('deny' in v) return { decision: 'deny', reason: v.deny }
    // An organisation's block on the tool stands over the gate's allow.
    if (e.ceiling === 'deny') return next(e)
    return { decision: 'allow', reason: 'The PR review gate allows this read.' }
  }).catch(() => ({ decision: 'deny', reason: FAILED }))
}
