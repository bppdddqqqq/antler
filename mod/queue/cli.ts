import type { EngineInterface } from 'claude-code'

// The mod's one client for the antler CLI: which binary, what an argv would do
// (`__classify`), whether the working directory is placed (`context --json`),
// one field of a read's answer (`readField`), and running a command.
// `withFlag` inserts any flag; only `send` passes `--yes`, and it is the one
// place that does, and only to a command that defines it.

export type Classified = {
  scope: 'shared' | 'config' | 'local' | ''
  dryRun: boolean
  help: boolean
  path: string[] | null
  // pflag's refusal, '' when the argv parsed cleanly; null from a binary too
  // old to say, which every check here reads as "not clean".
  parseError: string | null
  // What the argv as a whole does, a mutating flag (`log --seen`) and an
  // output-only command (`fields export` without `-o`) folded in: '' is a read.
  effectiveScope: 'shared' | 'config' | 'local' | ''
  mutatingFlag: boolean
  // Whether the resolved command defines `--dry-run` / `--yes`: a flag it does
  // not define makes cobra refuse the whole command.
  hasDryRun: boolean
  hasYes: boolean
  // The argv names a flag the command does not define: the real run would refuse it.
  unknownFlag: boolean
  inputFiles: string[]
  // The command's one-line description, for a row that has no dry run to show.
  short: string
}

const SCOPES = ['shared', 'config', 'local', ''] as const
const isScope = (v: unknown): v is Classified['effectiveScope'] => (SCOPES as readonly unknown[]).includes(v)

const PROBE_TIMEOUT = 5000
const RUN_TIMEOUT = 60_000
// `--list-writes` asks `__classify` once per antler segment, each with the
// guard's own 10 s bound: a probe's 5 s would cut a slow line off and drop it
// to the guard's prompt.
const LIST_TIMEOUT = 30_000

// Memoised for the session: asked once, forgotten by `forgetBinary` at
// session.start and by a reload. A module variable rather than a WeakMap keyed
// by the engine handle, because a hooks module may not pass `$` to anything
// but its own functions and the engine's.
let pinned: Promise<string | null> | undefined

export function forgetBinary(): void {
  pinned = undefined
  toolsOf = undefined
}

const asText = (e: unknown) => (e instanceof Error ? e.message : String(e))

async function answers($: EngineInterface, bin: string): Promise<boolean> {
  try {
    const r = await $.process.run([bin, '__classify', '--', 'pr', 'list'], { timeoutMs: PROBE_TIMEOUT })
    return r.exitCode === 0
  } catch {
    return false
  }
}

// Every antler the plugin may run, in the order each of its parts resolves one
// -- the write guard's front (hooks/antler-write-guard), the MCP server's
// launcher (.claude-plugin/antler-mcp), the queue (`find`) and the session's
// version check (binary.ts): $ANTLER_WRITE_GUARD_BIN, then PATH (a bare
// `antler`), then the plugin's own bin/antler.
export async function candidates($: EngineInterface): Promise<string[]> {
  // The name must stay a string literal: `claude plugin validate` reads it.
  const override = await $.env.get('ANTLER_WRITE_GUARD_BIN').catch(() => undefined)
  const out: string[] = []
  if (override) out.push(override)
  out.push('antler')
  if ($.plugin.root) out.push(`${$.plugin.root}/bin/antler`)
  return out
}

async function find($: EngineInterface): Promise<string | null> {
  for (const bin of await candidates($)) if (await answers($, bin)) return bin
  return null
}

// What `<bin> --version` says it is: its version word ('2.35.0' from `antler
// 2.35.0 (abc1234, 2026-12-03)`), '' from one that ran and said anything else,
// and null from one that is not there -- the engine rejects a command that
// cannot start, and 127 is a shell's "not found".
export async function versionOf($: EngineInterface, bin: string): Promise<string | null> {
  let r: { exitCode: number; stdout: string }
  try {
    r = await $.process.run([bin, '--version'], { timeoutMs: PROBE_TIMEOUT })
  } catch {
    return null
  }
  if (r.exitCode === 127) return null
  if (r.exitCode !== 0) return ''
  return /^antler\s+(\S+)/m.exec(r.stdout)?.[1] ?? ''
}

export function resolveBinary($: EngineInterface): Promise<string | null> {
  pinned ??= find($)
  return pinned
}

export async function classify($: EngineInterface, bin: string, argv: string[], cwd: string): Promise<Classified | null> {
  try {
    const r = await $.process.run([bin, '__classify', '--', ...argv.slice(1)], { cwd, timeoutMs: PROBE_TIMEOUT })
    if (r.exitCode !== 0) return null
    const j = JSON.parse(r.stdout)
    if (!j || typeof j !== 'object') return null
    // A binary older than `effectiveScope` cannot say what a mutating flag or a
    // missing `--yes` means, so nothing it classifies is queued (D8).
    if (!isScope(j.effectiveScope)) return null
    return {
      scope: j.scope ?? '',
      dryRun: j.dryRun === true,
      help: j.help === true,
      path: Array.isArray(j.path) ? j.path : null,
      parseError: typeof j.parseError === 'string' ? j.parseError : null,
      effectiveScope: j.effectiveScope,
      mutatingFlag: j.mutatingFlag === true,
      hasDryRun: j.hasDryRun === true,
      hasYes: j.hasYes === true,
      // Absent reads as unknown: the safe direction is not to queue it.
      unknownFlag: j.unknownFlag !== false,
      inputFiles: Array.isArray(j.inputFiles) ? j.inputFiles.filter((f: unknown): f is string => typeof f === 'string') : [],
      short: typeof j.short === 'string' ? j.short : '',
    }
  } catch {
    return null
  }
}

// The gate every antler read run for a routine passes before it runs
// (`readField`, and the routine's other reads): antler itself must read the
// argv as a read (`effectiveScope` '' folds in a flag that writes, and a
// command that writes only with a flag not given), resolved to a command,
// parsed cleanly with every flag defined, and not asking for help. Never the
// terminal browser: antler reads `tui` as a read, but it waits for keystrokes
// and can write. null: it may run; else why not, and nothing else has run.
async function refuseUnlessRead($: EngineInterface, bin: string, argv: string[], cwd: string): Promise<string | null> {
  const c = await classify($, bin, argv, cwd)
  if (!c) return 'antler could not classify it'
  if (c.effectiveScope !== '') return `antler reads it as a ${c.effectiveScope} write, not a read`
  if (c.path === null) return 'antler does not know the command'
  if (c.help) return 'it asks for help'
  if (c.parseError !== '') return `antler cannot parse it${c.parseError ? `: ${c.parseError}` : ''}`
  if (c.unknownFlag) return 'it names a flag the command does not define'
  if (c.path[0] === 'tui') return 'the terminal browser is never run from here'
  return null
}

export type ReadErr = { error: string; offline?: true }

// "The server is not reachable", told only by the failing program's own
// words for it, never by what else it printed: an antler refusal lists the
// changed paths, line numbers and the pull request's number, and a git error
// names the branch, any of which can spell `tls`, `proxy` or `401`. The
// routine treats such a round as not having happened, not as a failure of the
// pull request.
//
// antler's (pkg/transport, printed as `antler: <error>`): any failure to
// connect, resolve or hear back in time is `host unreachable: <host>. Is the
// VPN up?`, exit 3; a 401 is `the token was rejected`; a 403 is `HTTP 403
// from <host>`; an SSO portal answering for the API is `<host> answered with
// HTML, not the API`. Only on antler's own error line.
const ANTLER_OFFLINE = /^antler: .*(?:host unreachable: |the token was rejected: |HTTP 40[13] from |answered with HTML, not the API)/m
export function isAntlerOffline(exitCode: number, stderr: string): boolean {
  return exitCode === 3 || ANTLER_OFFLINE.test(stderr)
}

// git's (a fetch): the lines curl and ssh print for a network they cannot
// reach, as git 2.55 shows them (`Could not resolve host`, ssh's `Could not
// resolve hostname`, `Connection refused`, `Connection timed out` and macOS
// ssh's `Operation timed out`, `Network is unreachable`, curl's `Couldn't
// connect to server`). Each has a space, so no ref name can carry it.
// `Could not read from remote repository` alone is not one: git ends a
// remote that is not a repository, a host key it refuses and an ssh setup
// it cannot use the same way.
const GIT_OFFLINE = /could not resolve host|connection refused|connection timed out|operation timed out|network is unreachable|couldn't connect to server/i
export function isGitOffline(out: string): boolean {
  return GIT_OFFLINE.test(out)
}

// The engine killed the run at its time limit: told by the rejection's text
// or by the time it took, as `run` tells it.
const killedAt = (e: unknown, t0: number, now: () => number) => /time(d)?[ -]?out/i.test(asText(e)) || now() - t0 >= RUN_TIMEOUT * 0.95

const readErr = (error: string, offline: boolean): ReadErr => (offline ? { error, offline: true } : { error })

// antler's own words are its first line; any after it are hints.
function antlerWords(stderr: string, exitCode: number): string {
  const first = stderr.split('\n').find((l) => l.trim() !== '')
  return first?.trim().replace(/^antler: (error: )?/, '') || `exit ${exitCode}`
}

// An antler read's `--json` answer, parsed. A READ, and refused before
// anything runs unless `refuseUnlessRead` passes it (the one gate `readField`
// uses). Never throws.
export async function antlerJson(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  now: () => number = Date.now,
): Promise<unknown | ReadErr> {
  const r = await runRead($, bin, argv, cwd, now)
  return r.ok ? r.value : r.err
}

// A read that failed, with the document it printed before it exited, when
// it printed one.
export type PartialRead = ReadErr & { partial?: unknown }

// antlerJson for a read that prints its whole document and then exits
// non-zero over part of it: `antler whoami` prints every row and exits 1, or
// 3, when one failed. Its failure carries that document as `partial`, for a
// caller that needs only a row that did not fail. Kept apart from antlerJson,
// whose callers tell a failure by its keys alone.
export async function antlerJsonWithPartial(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  now: () => number = Date.now,
): Promise<unknown | PartialRead> {
  const r = await runRead($, bin, argv, cwd, now)
  if (r.ok) return r.value
  if (r.stdout.trim() === '') return r.err
  try {
    return { ...r.err, partial: JSON.parse(r.stdout) as unknown }
  } catch {
    return r.err
  }
}

async function runRead(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  now: () => number,
): Promise<{ ok: true; value: unknown } | { ok: false; err: ReadErr; stdout: string }> {
  const refused = await refuseUnlessRead($, bin, argv, cwd)
  if (refused !== null) return { ok: false, err: { error: `${refused}, so it was not run` }, stdout: '' }
  const t0 = now()
  let r: { exitCode: number; stdout: string; stderr: string }
  try {
    r = await $.process.run([bin, ...argv.slice(1)], { cwd, timeoutMs: RUN_TIMEOUT })
  } catch (e) {
    return { ok: false, err: readErr(asText(e), killedAt(e, t0, now)), stdout: '' }
  }
  if (r.exitCode !== 0) {
    const timedOut = now() - t0 >= RUN_TIMEOUT * 0.95
    return { ok: false, err: readErr(antlerWords(r.stderr, r.exitCode), timedOut || isAntlerOffline(r.exitCode, r.stderr)), stdout: r.stdout }
  }
  try {
    return { ok: true, value: JSON.parse(r.stdout) }
  } catch {
    return { ok: false, err: { error: 'its answer is not JSON' }, stdout: '' }
  }
}

// What the routine may ask git in the person's clone: reads only. `-c` would
// set any config (`core.pager`, `diff.external`), and the others run a program
// or write a file, so they are refused anywhere in the argv.
export const GIT_READS = ['diff', 'show', 'log', 'grep', 'merge-base', 'rev-parse', 'ls-tree', 'cat-file'] as const
// Git's option parser takes any unambiguous abbreviation of a long option
// (`--open=echo` is `--open-files-in-pager=echo`), so matching names or fixed
// prefixes cannot close this: a long option is refused when its name, before
// any `=`, is a non-empty prefix of a refused one (a bare `--` is not an option), or starts with
// one in full. Short options bundle (`-nOecho` is `-n -O echo`, grep's pager),
// so a single-dash argument with an `O` anywhere in it is refused: that also
// refuses diff's harmless `-O<orderfile>` and a glued pattern such as `-eFOO`
// (`-e FOO`, as two arguments, still runs). Verifying a signature runs
// `gpg.program` on whatever signature a pull request's author pushed, and it is
// asked for by `--show-signature` or by any `%G` placeholder of a format, so an
// argument containing `%G` is refused wherever it stands; `cat-file --filters`
// runs the clone's smudge filters. Three more are refused for what they read,
// not what they run: `--end-of-options` ends option parsing, so a `-`-named
// path after it reads as the option it looks like; `--untracked` and
// `--no-exclude-standard` reach files git does not track, ignored ones such as
// `.env` included.
const GIT_REFUSED_LONG = ['--open-files-in-pager', '--output', '--ext-diff', '--textconv', '--exec', '--upload-pack', '--config-env', '--show-signature', '--filters', '--end-of-options', '--untracked', '--no-exclude-standard']
const RUNS = 'it can run a program or write a file'
const WHY_LONG: Record<string, string> = {
  '--end-of-options': 'it ends option parsing',
  '--untracked': 'it reads files git does not track',
  '--no-exclude-standard': 'it reads files git does not track',
}

// Why one argument is refused, or null.
function refusedWhy(a: string): string | null {
  if (a === '-c' || a.includes('%G')) return RUNS
  if (a.startsWith('-') && !a.startsWith('--')) return a.includes('O') ? RUNS : null
  if (!a.startsWith('--')) return null
  const name = a.split('=')[0] ?? ''
  const hit = GIT_REFUSED_LONG.find((r) => a.startsWith(r) || (name.length > 2 && r.startsWith(name)))
  return hit === undefined ? null : (WHY_LONG[hit] ?? RUNS)
}

// Why git's argv (after `git`) is not a read the routine may run, or null when
// it is. The one rule for `gitRead` and for the review agents' gate
// (`review/gate.ts`), so a refusal added here holds for both.
export function gitArgsRefusal(args: readonly string[]): string | null {
  if (!(GIT_READS as readonly string[]).includes(args[0] ?? '')) return `git ${args[0] ?? ''} is not a read the routine may run`
  for (const a of args) {
    const why = refusedWhy(a)
    if (why !== null) return `git ${a} is refused: ${why}`
  }
  return null
}

export async function gitRead(
  $: EngineInterface,
  clone: string,
  args: string[],
  now: () => number = Date.now,
): Promise<{ exitCode: number; out: string } | ReadErr> {
  const refused = gitArgsRefusal(args)
  if (refused !== null) return { error: refused }
  const t0 = now()
  try {
    const r = await $.process.run(['git', ...args], { cwd: clone, timeoutMs: RUN_TIMEOUT })
    return { exitCode: r.exitCode, out: r.stdout }
  } catch (e) {
    return readErr(asText(e), killedAt(e, t0, now))
  }
}

// `git fetch --quiet --no-tags origin <refspecs>` into the person's clone. It writes
// the clone's remote-tracking refs and nothing of its working copy, so every
// refspec must name a destination under refs/remotes/ (a bare source, or a
// destination such as refs/heads/*, would move a branch).
export async function gitFetch($: EngineInterface, clone: string, refspecs: string[]): Promise<{ ok: true } | ReadErr> {
  if (refspecs.length === 0) return { error: 'no refspec to fetch' }
  for (const spec of refspecs) {
    const dst = spec.replace(/^\+/, '').split(':')[1]
    if (spec.startsWith('-') || spec.split(':').length !== 2 || !dst || !dst.startsWith('refs/remotes/') || dst.includes('..')) {
      return { error: `refspec ${spec} may only write under refs/remotes/` }
    }
  }
  const t0 = Date.now()
  try {
    const r = await $.process.run(['git', 'fetch', '--quiet', '--no-tags', 'origin', ...refspecs], { cwd: clone, timeoutMs: RUN_TIMEOUT })
    if (r.exitCode === 0) return { ok: true }
    const out = r.stderr + r.stdout
    return readErr(out.split('\n').find((l) => l.trim() !== '')?.trim() || `exit ${r.exitCode}`, Date.now() - t0 >= RUN_TIMEOUT * 0.95 || isGitOffline(out))
  } catch (e) {
    return readErr(asText(e), killedAt(e, t0, Date.now))
  }
}

// The one ref the routine writes in the person's clone: `refs/pr-review/<id>`,
// the head it reviewed, kept local and never pushed. Throws on a malformed
// id or sha, or when git refuses.
export async function pinReviewed($: EngineInterface, clone: string, id: string, sha: string): Promise<void> {
  if (!/^[A-Za-z0-9._-]+$/.test(id) || id.startsWith('.')) throw new Error(`not a pull request id: ${id}`)
  if (!/^[0-9a-f]{7,64}$/i.test(sha)) throw new Error(`not a commit: ${sha}`)
  const r = await $.process.run(['git', 'update-ref', `refs/pr-review/${id}`, sha], { cwd: clone, timeoutMs: RUN_TIMEOUT })
  if (r.exitCode !== 0) throw new Error(r.stderr.trim() || `git update-ref exit ${r.exitCode}`)
}

// The difference between two patch files in `dir`. `diff` exits 1 when they
// differ, which is the answer; 2 or more is trouble.
export async function interdiff($: EngineInterface, dir: string, oldName: string, newName: string): Promise<string> {
  if (oldName.startsWith('-') || newName.startsWith('-')) throw new Error('a file name may not start with -')
  const r = await $.process.run(['diff', '-u', oldName, newName], { cwd: dir, timeoutMs: RUN_TIMEOUT })
  if (r.exitCode !== 0 && r.exitCode !== 1) throw new Error(r.stderr.trim() || `diff exit ${r.exitCode}`)
  return r.stdout
}

// One field of an antler read's `--json` answer, at a dotted path of object
// keys (`source.commit`): what a routine chain's preflight checks before any
// of its steps is sent. A READ through `antlerJson`'s gate. Never throws. The
// value must be text: an absent field (a source ref omits `commit` when the
// server gave none) is an error, never a match. `offline`: as `antlerJson`.
export async function readField(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  field: string,
  now: () => number = Date.now,
): Promise<{ value: string } | ReadErr> {
  let v = await antlerJson($, bin, argv, cwd, now)
  if (v !== null && typeof v === 'object' && !Array.isArray(v) && Object.keys(v).every((k) => k === 'error' || k === 'offline') && typeof (v as ReadErr).error === 'string') {
    return v as ReadErr
  }
  for (const key of field.split('.')) {
    // Only the answer's own keys are its fields, so an inherited one
    // (`constructor`) is told as absent rather than as a value that is not
    // text. Neither can match: the walk stops at anything not a plain object.
    if (v === null || typeof v !== 'object' || Array.isArray(v) || !Object.prototype.hasOwnProperty.call(v, key)) {
      return { error: `its answer has no ${field}` }
    }
    v = (v as Record<string, unknown>)[key]
  }
  return typeof v === 'string' ? { value: v } : { error: `its answer has no text at ${field}` }
}

export type Writes = { unreadable: boolean; writes: { argv: string[]; path: string[]; scope: string }[] }

// Every antler write a compound line holds, as the write guard reads the line
// (one shell reading, not a second parser here). This is a READ: it prints what
// it found and sends nothing, so it is not one of the sites that runs a write.
// null on any failure: the caller falls back to the guard's own prompt.
export async function listWrites(
  $: EngineInterface,
  bin: string,
  payload: { command: string; cwd: string },
): Promise<Writes | null> {
  if (!$.plugin.root) return null
  try {
    const r = await $.process.run([`${$.plugin.root}/hooks/antler-write-guard`, '--list-writes'], {
      cwd: payload.cwd,
      env: { ANTLER_WRITE_GUARD_BIN: bin },
      stdin: JSON.stringify({ tool_name: 'Bash', tool_input: { command: payload.command }, cwd: payload.cwd }),
      timeoutMs: LIST_TIMEOUT,
    })
    if (r.exitCode !== 0) return null
    const j = JSON.parse(r.stdout)
    if (j?.version !== 1 || typeof j.unreadable !== 'boolean' || !Array.isArray(j.writes)) return null
    const strs = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === 'string')
    const writes: Writes['writes'] = []
    for (const w of j.writes) {
      if (!w || !strs(w.argv) || !strs(w.path) || typeof w.scope !== 'string') return null
      writes.push({ argv: w.argv, path: w.path, scope: w.scope })
    }
    return { unreadable: j.unreadable, writes }
  } catch {
    return null
  }
}

// One write command as a typed tool (`antler __write-tools`): the registry's
// own schema, so the mod never maps an argument to a flag itself. `body` names
// the parameter that travels on stdin, when the command takes one.
export type WriteTool = {
  name: string
  description: string
  inputSchema: Record<string, unknown>
  path: string[]
  scope: 'shared' | 'config' | 'local'
  body?: string
  // The positionals' names in order, and a one-letter flag's parameter: what a
  // queued command line needs to be read back as labelled fields.
  args?: string[]
  short?: Record<string, string>
}

const WRITE_SCOPES = ['shared', 'config', 'local'] as const

// Memoised with the binary, and forgotten with it: the list is a pure function
// of the binary, and a reload or session.start may have found another one.
let toolsOf: { bin: string; tools: Promise<WriteTool[] | null> } | undefined

// A READ: it prints the write tools and sends nothing. null on any failure, or
// from a binary whose answer is not version 1: then no write tool is offered,
// and the Bash route queues as before.
export function writeTools($: EngineInterface, bin: string): Promise<WriteTool[] | null> {
  if (toolsOf?.bin !== bin) toolsOf = { bin, tools: askWriteTools($, bin) }
  return toolsOf.tools
}

function isStringMap(v: unknown): v is Record<string, string> {
  return !!v && typeof v === 'object' && !Array.isArray(v) && Object.values(v).every((x) => typeof x === 'string')
}

async function askWriteTools($: EngineInterface, bin: string): Promise<WriteTool[] | null> {
  try {
    const r = await $.process.run([bin, '__write-tools'], { timeoutMs: PROBE_TIMEOUT })
    if (r.exitCode !== 0) return null
    const j = JSON.parse(r.stdout)
    if (j?.version !== 1 || !Array.isArray(j.tools)) return null
    const out: WriteTool[] = []
    for (const t of j.tools) {
      if (!t || typeof t.name !== 'string' || typeof t.description !== 'string') return null
      if (!t.inputSchema || typeof t.inputSchema !== 'object' || Array.isArray(t.inputSchema)) return null
      if (!Array.isArray(t.path) || !t.path.every((p: unknown) => typeof p === 'string')) return null
      if (!(WRITE_SCOPES as readonly unknown[]).includes(t.scope)) return null
      out.push({
        name: t.name,
        description: t.description,
        inputSchema: t.inputSchema,
        path: t.path,
        scope: t.scope,
        ...(typeof t.body === 'string' ? { body: t.body } : {}),
        ...(Array.isArray(t.args) && t.args.every((a: unknown) => typeof a === 'string') ? { args: t.args } : {}),
        ...(isStringMap(t.short) ? { short: t.short } : {}),
      })
    }
    return out
  } catch {
    return null
  }
}

// A READ: what a write tool's arguments mean as an antler command line, which
// antler builds from the same registry its CLI parses with; it sends nothing.
// `argv` gains the leading 'antler', the shape `Parsed.argv` has, so the call
// goes on through `checkWrite` and `stageWrite` exactly as a Bash line does.
export async function writeArgv(
  $: EngineInterface,
  bin: string,
  tool: string,
  args: Record<string, unknown>,
  cwd: string,
): Promise<{ argv: string[]; stdin?: string } | { error: string }> {
  let r: { exitCode: number; stdout: string; stderr: string }
  try {
    r = await $.process.run([bin, '__write-argv', tool, JSON.stringify(args)], { cwd, timeoutMs: PROBE_TIMEOUT })
  } catch (e) {
    return { error: asText(e) }
  }
  if (r.exitCode !== 0) {
    const error = r.stderr.trim().split('\n').at(-1)?.replace(/^antler( __write-argv)?: (error: )?/, '') || `exit ${r.exitCode}`
    return { error }
  }
  try {
    const j = JSON.parse(r.stdout)
    const argv: unknown = j?.argv
    if (j?.version !== 1 || !Array.isArray(argv) || argv.length === 0 || !argv.every((a) => typeof a === 'string')) {
      return { error: 'antler __write-argv gave an answer the queue cannot read' }
    }
    if (j.stdin !== null && j.stdin !== undefined && typeof j.stdin !== 'string') {
      return { error: 'antler __write-argv gave an answer the queue cannot read' }
    }
    return { argv: ['antler', ...(argv as string[])], ...(typeof j.stdin === 'string' ? { stdin: j.stdin } : {}) }
  } catch {
    return { error: 'antler __write-argv gave an answer the queue cannot read' }
  }
}

// The repository's main working tree, when `cwd` is inside a linked worktree
// (`git worktree add`) rather than the main one: the first entry `git worktree
// list` names, unless that entry is a bare repository or its directory is not
// there. null otherwise (the main working tree, no repository, a git too old
// for `--path-format`) and on any failure. Both runs are READS: git prints
// and changes nothing, and neither reaches a server.
export async function mainWorktree($: EngineInterface, cwd: string): Promise<string | null> {
  try {
    // A linked worktree's git directory is one under the common directory; the
    // main working tree's is the common directory itself.
    const dirs = await $.process.run(['git', 'rev-parse', '--path-format=absolute', '--git-dir', '--git-common-dir'], { cwd, timeoutMs: PROBE_TIMEOUT })
    if (dirs.exitCode !== 0) return null
    const [gitDir, common] = dirs.stdout.split(/\r?\n/)
    if (!gitDir || !common || gitDir === common) return null
    const list = await $.process.run(['git', 'worktree', 'list', '--porcelain'], { cwd, timeoutMs: PROBE_TIMEOUT })
    if (list.exitCode !== 0) return null
    const lines = list.stdout.split(/\r?\n/)
    const end = lines.indexOf('')
    const first = end < 0 ? lines : lines.slice(0, end)
    const head = first[0] ?? ''
    if (!head.startsWith('worktree ') || first.includes('bare')) return null
    const main = head.slice('worktree '.length)
    if (!main.startsWith('/') || main === cwd) return null
    return (await $.fs.exists(main)) ? main : null
  } catch {
    return null
  }
}

export async function placed($: EngineInterface, bin: string | null, cwd: string): Promise<boolean> {
  if (!bin) return false
  try {
    const r = await $.process.run([bin, 'context', '--json'], { cwd, timeoutMs: PROBE_TIMEOUT })
    if (r.exitCode !== 0) return false
    return JSON.parse(r.stdout)?.placed === true
  } catch {
    return false
  }
}

// A write that reads a local file when it runs (`issue attach`, `fields
// import`, `profile import`, `pack add <archive>`) is sent with a copy taken
// now, so what is uploaded or installed is what the person saw (C1 rule 4).
// `__snapshot` makes the copy because the mod's own file API caps the size and
// writes text only; it writes under antler's state directory alone, and
// reports each copy's sha256, which `send` has it check before the write runs. This file is the only
// one that runs it (tests/test_mod_send_site.py pins that).
//
// Returns each file as given (the exact string `__classify` returned) mapped to
// its copy, and the copy's text when antler gave it (small UTF-8 only). `notAFile`: antler refused a file that is not a regular file (a
// directory), which the caller passes to the guard instead (Task 6's call).
export type Copy = { to: string; sha256: string; text?: string }

export async function snapshot(
  $: EngineInterface,
  bin: string,
  cwd: string,
  name: string,
  files: string[],
): Promise<Map<string, Copy> | { error: string; notAFile?: true }> {
  let r: { exitCode: number; stdout: string; stderr: string }
  try {
    r = await $.process.run([bin, '__snapshot', '--dir', name, '--', ...files], { cwd, timeoutMs: RUN_TIMEOUT })
  } catch (e) {
    return { error: asText(e) }
  }
  if (r.exitCode !== 0) {
    const error = r.stderr.trim().split('\n').at(-1)?.replace(/^antler: /, '') || `exit ${r.exitCode}`
    return /is not a regular file$/.test(error) ? { error, notAFile: true } : { error }
  }
  try {
    const j = JSON.parse(r.stdout)
    const got: unknown[] = Array.isArray(j?.files) ? j.files : []
    if (j?.version !== 1 || got.length !== files.length) return { error: 'antler __snapshot gave an answer the queue cannot read' }
    const out = new Map<string, Copy>()
    for (const [k, f] of files.entries()) {
      const entry = got[k] as { to?: unknown; sha256?: unknown; text?: unknown } | null
      const to = entry?.to
      const sha256 = entry?.sha256
      // No digest, nothing to check the copy against before the send.
      if (typeof sha256 !== 'string' || !/^[0-9a-f]{64}$/.test(sha256)) {
        return { error: 'antler __snapshot gave an answer the queue cannot read' }
      }
      // Only a copy inside this item's own directory is used: anything else
      // would send a file nobody snapshotted.
      if (typeof to !== 'string' || !to.startsWith('/') || !to.includes(`/queue/${name}/`) || to.split('/').includes('..')) {
        return { error: 'antler __snapshot gave an answer the queue cannot read' }
      }
      out.set(f, typeof entry?.text === 'string' ? { to, sha256, text: entry.text } : { to, sha256 })
    }
    return out
  } catch {
    return { error: 'antler __snapshot gave an answer the queue cannot read' }
  }
}

// Whether every copy still has the digest it had when it was queued: null when
// it does, else why not. Any failure to ask is a "no": `send` sends nothing then.
export async function verifySnapshot(
  $: EngineInterface,
  bin: string,
  name: string,
  copies: readonly { to: string; sha256: string }[],
): Promise<string | null> {
  try {
    const r = await $.process.run([bin, '__snapshot', '--verify', name, '--', ...copies.map((c) => `${c.sha256}=${c.to}`)], { timeoutMs: RUN_TIMEOUT })
    if (r.exitCode === 0) return null
    return r.stderr.trim().split('\n').at(-1)?.replace(/^antler: /, '') || `exit ${r.exitCode}`
  } catch (e) {
    return asText(e)
  }
}

// Never throws: a copy left behind is bookkeeping, and no outcome or decision
// may wait on it.
export async function removeSnapshot($: EngineInterface, bin: string, name: string): Promise<void> {
  try {
    await $.process.run([bin, '__snapshot', '--remove', name], { timeoutMs: PROBE_TIMEOUT })
  } catch {
    // Nothing to do: see above.
  }
}

// Words after `--` are literal, so a `--yes` or a `--dry-run` there is not a flag.
const flagEnd = (argv: string[]) => {
  const i = argv.indexOf('--')
  return i < 0 ? argv.length : i
}

// One helper for both, so the argv that is sent is the argv that was previewed.
export const withFlag = (argv: string[], flag: string) => {
  const end = flagEnd(argv)
  return [...argv.slice(0, end), flag, ...argv.slice(end)]
}

export const withDryRun = (argv: string[]) => withFlag(argv, '--dry-run')

// Appending `--dry-run` does not make an argv a dry run: after a flag that
// wants a value (`-m`), pflag takes `--dry-run` as that value, and the
// "preview" is the write itself. So the preview argv is classified first, and
// run only when antler reads it as a clean dry run. null: not run.
export async function runPreview(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  stdin?: string,
): Promise<{ exitCode: number; out: string; timedOut: boolean } | null> {
  const dry = withDryRun(argv)
  const c = await classify($, bin, dry, cwd)
  if (!c || !c.dryRun || c.parseError !== '') return null
  return run($, bin, dry, cwd, stdin)
}

export async function run(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  stdin?: string,
  now: () => number = Date.now,
): Promise<{ exitCode: number; out: string; timedOut: boolean }> {
  const t0 = now()
  try {
    const r = await $.process.run([bin, ...argv.slice(1)], { cwd, stdin, timeoutMs: RUN_TIMEOUT })
    // A kill may also resolve as a non-zero exit (signal, 124, 137); a failure
    // that took nearly the whole limit is read as a timeout, the safe direction.
    const timedOut = r.exitCode !== 0 && now() - t0 >= RUN_TIMEOUT * 0.95
    return { exitCode: r.exitCode, out: r.stdout + (r.stderr ? (r.stdout ? '\n' : '') + r.stderr : ''), timedOut }
  } catch (e) {
    // The engine rejects when the timeout kills the child, and a killed child
    // may already have reached the server. The rejection's text is not a
    // documented shape, so the elapsed time counts too; wrongly saying "may
    // have been sent" costs a check, wrongly saying "not sent" costs a repeat.
    const out = asText(e)
    const timedOut = /time(d)?[ -]?out/i.test(out) || now() - t0 >= RUN_TIMEOUT * 0.95
    return { exitCode: 1, out, timedOut }
  }
}
