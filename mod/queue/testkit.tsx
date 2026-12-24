import { mock } from 'claude-code/testing'

import type { EngineInterface, On } from 'claude-code'

import { idle, resetForTests } from './decide'
import type { Item } from './model'
import type { Step } from '../types'

// The queue tests' kit, shared by every test file that drives the write
// queue: a faked engine beneath the plugin (`world`), the session and tool
// calls a test makes, the list's picks, and an engine the decide core runs
// on directly. Not a `*.test` file, so the runner never loads it alone.

const READY: readonly string[] = ['sent', 'failed', 'denied']

export type World = {
  placed?: boolean
  scope?: string
  dryRun?: boolean
  forFlag?: boolean
  bin?: boolean
  files?: Record<string, string>
  sendExit?: number
  sendOut?: string
  interactive?: boolean
  outbox?: Item[]
  // What a `queue-3` build left behind, under its own tag.
  legacyQueue?: unknown[]
  legacyOutbox?: unknown[]
  previewExit?: number
  cwdThrows?: boolean
  previewOut?: string
  previewDelay?: number
  // Whether the list's pane holds the keyboard, as the engine's record
  // (`$.ui.panes()`) says: one entry per surface it is open on; absent, not open.
  // `panesFail`: the engine cannot be asked.
  listFocused?: boolean | boolean[]
  panesFail?: boolean
  // `$.ui.open` answers not placed.
  notPlaced?: boolean
  // What every dialog answers (a label, text typed under Other, or 'dismiss'),
  // or a list answered in order, one entry per dialog, then dismissed.
  ask?: string | string[]
  queue?: Item[]
  latched?: boolean
  sendDelay?: number
  // The nth real run (1-based) rejects instead of answering.
  rejectRealAt?: number
  // What `__classify` says for parseError, for every argv; unset, a trailing `-m` is one.
  parseError?: string
  // `__classify` from a binary older than parseError.
  oldClassify?: boolean
  // The first n `$.prompt.submit` calls throw, as a submit that never entered.
  submitFails?: number
  // The first n `$.session.append` calls are refused (`{ deny }`), as an append
  // the engine did not take.
  appendFails?: number
  // Every appended row of these kinds is refused, as a hook above refuses one (`{ deny }`).
  appendDenies?: ('user' | 'system')[]
  // `__classify` from a binary older than effectiveScope (it still says parseError).
  noEffectiveScope?: boolean
  // `__snapshot` refuses a file named here with this message on stderr.
  snapshotRefuses?: Record<string, string>
  // What `antler-write-guard --list-writes` prints (unset: a failure, exit 1).
  guard?: Record<string, unknown>
  // `$.tool.list()` rejects.
  listThrows?: boolean
  // The `text` `__snapshot` reports for a file named here (absent: none, as for binary).
  snapshotText?: Record<string, string>
  // The output of each dry run in turn; the last repeats. Overrides previewOut.
  previewSeq?: string[]
  // `__snapshot --verify` fails: a copy changed after it was queued.
  snapshotSwapped?: boolean
  // What `__write-tools` prints; unset, WRITE_TOOLS. null: a binary without the
  // command, which exits non-zero.
  writeTools?: unknown
  // What `__write-argv` answers per tool, over the default mapping below.
  writeArgv?: Record<string, { argv: string[]; stdin?: string } | { error: string }>
  // What git answers in a directory (`rev-parse --git-dir --git-common-dir`,
  // `worktree list --porcelain`); unset, git fails there, as outside a repository.
  git?: Record<string, { gitDir: string; commonDir: string; list?: string }>
  // Directories that no longer exist: `$.fs.exists` says so, and nothing
  // starts in one (the engine rejects, as a spawn into a missing cwd does).
  gone?: string[]
  // A dry run's answer in one directory, over previewOut; `throws` rejects it.
  previewIn?: Record<string, { out?: string; exit?: number; throws?: string }>
  // A dry run's output for one argv in one directory, over the rest, exiting 0
  // unless given an exit code; undefined passes.
  previewFor?: (argv: readonly string[], cwd: string | undefined) => string | { out: string; exit: number } | undefined
  // The write counter as the engine hands it back at a resume: a value kept
  // with the conversation (`lasts: 'transcript'`) comes back as a `state.set`.
  seq?: number
  // The session's permission mode as the engine says it (unset, `auto`).
  mode?: string
  // What `$.tool.check` answers about a call: by default no rule matches and the
  // mode asks. `throws`: the check fails.
  rules?: (tool: string, command: string) => { decision: string; rule?: string } | 'throws'
  // Auto mode's classifier: its verdict on a write's command line; by default
  // it allows. `throws`: the call fails; `hangs`: it never answers.
  judge?: (command: string, input: Record<string, unknown>) => { decision: string; reason?: string } | 'throws' | 'hangs'
  // What stands in the prompt box; whether a prompt the person sends is dropped.
  draft?: string
  drop?: boolean
  // The test's own `$`, which the agent's calls are raised on.
  engine?: unknown
  // No classifier stands between the call and the tool, as in bypassPermissions.
  noClassifier?: boolean
}
export const CWD = '/work/web'

// One row the plugin appended to the conversation and the engine kept: its
// kind, its name, its text and its data.
export type Appended = { type: 'user' | 'system'; name?: string; text: string; data?: unknown }

type Known = {
  path: string[]
  scope: string
  effectiveScope?: string
  mutatingFlag?: boolean
  hasDryRun: boolean
  hasYes: boolean
  short: string
  inputFiles?: (rest: string[]) => string[]
}
// Measured with `antler __classify` on this branch.
const COMMANDS: Record<string, Known> = {
  'pr comment': { path: ['pr', 'comment'], scope: 'shared', hasDryRun: true, hasYes: true, short: 'WRITE: comment on a pull request' },
  'log watch': { path: ['log', 'watch'], scope: 'local', hasDryRun: false, hasYes: false, short: 'pin an entity in antler log (local state only)' },
  'config set': { path: ['config', 'set'], scope: 'config', hasDryRun: false, hasYes: false, short: 'set one key in your config.json, refused unless antler would load the result' },
  'issue attach': { path: ['issue', 'attach'], scope: 'shared', hasDryRun: true, hasYes: true, short: 'WRITE: attach files to an issue', inputFiles: (r) => r.slice(3).filter((x) => !x.startsWith('-')) },
  'pack add': { path: ['pack', 'add'], scope: 'config', hasDryRun: true, hasYes: true, short: 'install a pack from a git repository or a downloaded .zip/.tar.gz, after showing what it declares', inputFiles: (r) => r.slice(2, 3) },
  'profile import': { path: ['profile', 'import'], scope: 'config', hasDryRun: false, hasYes: false, short: 'validate a profile and install it under the name it declares', inputFiles: (r) => r.slice(2).filter((x) => !x.startsWith('-')) },
  'fields import': { path: ['fields', 'import'], scope: 'config', hasDryRun: false, hasYes: false, short: 'install a field-mapping fragment so this machine resolves those names', inputFiles: (r) => r.slice(2, 3) },
  'issue attachment-get': { path: ['issue', 'attachment-get'], scope: 'local', hasDryRun: false, hasYes: false, short: "download a Jira issue's attachments" },
  'auth remove': { path: ['auth', 'remove'], scope: 'config', hasDryRun: false, hasYes: false, short: 'delete a credential from the vault' },
  'log --seen': { path: ['log'], scope: '', effectiveScope: 'local', mutatingFlag: true, hasDryRun: false, hasYes: false, short: 'what changed since you last looked (my issues, my PRs, watched)' },
}

// The three write tools the fake binary lists unless a test says otherwise:
// a body on stdin, a local write with no dry run, and one that reads a file.
export const WRITE_TOOLS = {
  version: 1,
  tools: [
    {
      name: 'pr_comment', description: 'WRITE: comment on a pull request', path: ['pr', 'comment'], scope: 'shared', body: 'message',
      inputSchema: { type: 'object', properties: { project: { type: 'string' }, id: { type: 'string' }, message: { type: 'string' } }, required: ['id'] },
    },
    {
      name: 'log_watch', description: 'pin an entity in antler log (local state only)', path: ['log', 'watch'], scope: 'local',
      inputSchema: { type: 'object', properties: { project: { type: 'string' }, ref: { type: 'array', items: { type: 'string' } } }, required: ['ref'] },
    },
    {
      name: 'issue_attach', description: 'WRITE: attach files to an issue', path: ['issue', 'attach'], scope: 'shared',
      inputSchema: { type: 'object', properties: { project: { type: 'string' }, key: { type: 'string' }, file: { type: 'array', items: { type: 'string' } } }, required: ['file', 'key'] },
    },
  ],
}

// What the real `__write-argv` builds for the three tools above.
const defaultArgv = (tool: string, a: Record<string, unknown>): { argv: string[]; stdin?: string } | { error: string } => {
  const extra = Object.keys(a).find((k) => !['project', 'id', 'message', 'ref', 'key', 'file'].includes(k))
  if (extra !== undefined) return { error: `${tool}: no such argument "${extra}"` }
  const forFlag = typeof a.project === 'string' ? ['--for', a.project] : []
  if (tool === 'pr_comment') {
    return { argv: ['pr', 'comment', String(a.id), ...forFlag, ...(a.message !== undefined ? ['--message', '-'] : [])], ...(a.message !== undefined ? { stdin: String(a.message) } : {}) }
  }
  if (tool === 'log_watch') return { argv: ['log', 'watch', ...((a.ref as string[]) ?? []), ...forFlag] }
  if (tool === 'issue_attach') return { argv: ['issue', 'attach', String(a.key), ...((a.file as string[]) ?? []), ...forFlag] }
  return { error: `no such write tool: ${tool}` }
}

// The engine is faked beneath the plugin: every antler argv is answered by the
// role it plays (`__classify`, `context --json`, a dry run, a real run), and
// every real run is recorded, so a test can say nothing was sent.
export function world(on: On, w: World = {}) {
  const real: { argv: readonly string[]; stdin?: string; cwd?: string }[] = []
  // Every argv `__classify` was asked about.
  const classified: string[][] = []
  const dry: { argv: readonly string[]; stdin?: string; cwd?: string }[] = []
  // Every `__snapshot --dir` run, with the cwd it ran in, and every `--remove`.
  const snapshots: { argv: readonly string[]; cwd?: string }[] = []
  const removed: string[] = []
  // Every `__snapshot --verify` run.
  const verified: (readonly string[])[] = []
  const guardCalls: { argv: readonly string[]; stdin?: string; env?: Record<string, string> }[] = []
  // Every `__write-argv` call: the tool and the arguments it was handed.
  const argvCalls: { tool: string; args: Record<string, unknown>; cwd?: string }[] = []
  // Every git run, with the directory it ran in.
  const gitCalls: { argv: readonly string[]; cwd?: string }[] = []
  // The directory of every run that named one, started or not.
  const ranIn: string[] = []
  const clock = mock.clock(on, { now: 1_000_000 })
  mock.store(on)
  // The kit gives a test's `$` no state: keep atoms in memory, versioned.
  const cells = new Map<string, { value: unknown; version: number }>()
  // One store since `queue-4`: what the old tests called the outbox is the
  // ready items of the queue.
  if (w.queue || w.outbox) cells.set('antler/items/', { value: { shape: 'queue-4', value: [...(w.queue ?? []), ...(w.outbox ?? [])] }, version: 1 })
  if (w.latched) cells.set('antler/queueLatched/', { value: true, version: 1 })
  if (w.seq !== undefined) cells.set('antler/queueSeq/', { value: w.seq, version: 1 })
  // What the last write of each value asked to last as (`lasts`): the last
  // write decides whether a resume brings it back.
  const lasting = new Map<string, string | undefined>()
  const setMode = (mode: string) => { cells.set('engine/mode/', { value: mode, version: (cells.get('engine/mode/')?.version ?? 0) + 1 }) }
  setMode(w.mode ?? 'auto')
  // Every rule check asked, and every command line the classifier judged.
  const checked: { tool: string; command: string }[] = []
  const judged: string[] = []
  on('tool.check', async (_$, e, next) => {
    // Answered only for the mod's own question about a queued write. Any other
    // call, its dialog's included, is the engine's to check.
    if (next.origin.plugin !== 'antler' || (e.tool !== 'Bash' && !e.tool.startsWith('mcp__antler__'))) return next(e)
    const command = String((e.input as { command?: string } | undefined)?.command ?? '')
    checked.push({ tool: e.tool, command })
    const r = w.rules?.(e.tool, command) ?? { decision: 'ask' }
    if (r === 'throws') throw new Error('no answer')
    return r as never
  })
  on('tool.judge', async (_$, e) => {
    const input = e.input as Record<string, unknown>
    judged.push(String(input.command))
    const r = w.judge?.(String(input.command), input) ?? { decision: 'allow' }
    if (r === 'hangs') return new Promise(() => undefined) as never
    if (r === 'throws') throw new Error('no answer')
    return r as never
  })
  // The call the mod makes as the agent: judged, then run, as auto mode does it.
  on('agent.call', async (_$, e) => {
    const tool = (w.engine as unknown as { tool: { judge: (x: unknown) => Promise<{ decision: string; reason?: string }>; run: (x: unknown) => Promise<unknown> } }).tool
    const call = { tool: e.tool, input: e.input, tool_use_id: 'judge-1' }
    if (!w.noClassifier) {
      const v = await tool.judge(call)
      if (v.decision !== 'allow') return { deny: v.reason ?? 'denied' } as never
    }
    return { value: await tool.run({ tool: e.tool, ...(e.input as object), tool_use_id: 'judge-1' }) } as never
  })
  if (w.legacyQueue) cells.set('antler/queue/', { value: { shape: 'queue-3', value: w.legacyQueue }, version: 1 })
  if (w.legacyOutbox) cells.set('antler/outbox/', { value: { shape: 'queue-3', value: w.legacyOutbox }, version: 1 })
  const prompts: string[] = []
  const toasts: string[] = []
  const opens: { id: string; focus?: true }[] = []
  const asks: { header?: string; question: string; options?: string[] }[] = []
  const commands: string[] = []
  const commandSpecs: { name: string; immediate?: true }[] = []
  // The engine's own run of a slash command: what a held command never reaches.
  const ran: string[] = []
  on('command.run', async (_$, e) => {
    ran.push(e.command)
    return { text: 'ran' }
  })
  on('session.end', async (_$, e) => ({ sessionId: e.sessionId }))
  on('turn.complete', async () => ({ text: 'x' }))
  on('turn.start', async (_$, e) => ({ turnId: e.turnId }))
  const registered: string[] = []
  const resolved: string[] = []
  // Each registration as the plugin made it.
  const specs: { name: string; description: string; inputSchema?: { properties?: Record<string, unknown> }; isDeferred?: boolean }[] = []
  // What `$.tool.list()` answers: the tools the engine holds now. The engine
  // can drop a registered one (a permission-mode switch did, live), which a
  // test simulates by deleting it here.
  const listed = new Set<string>()
  on('tool.register', async (_$, e) => {
    registered.push(e.name)
    specs.push(e as never)
    resolved.push(`mcp__antler__${e.name}`)
    listed.add(`mcp__antler__${e.name}`)
    return { value: { tool: `mcp__antler__${e.name}` } } as never
  })
  on('tool.list', async () => {
    if (w.listThrows) throw new Error('tool.list refused')
    return { value: ['Bash', ...listed].map((name) => ({ name, description: name, mcp: name.startsWith('mcp__') })) } as never
  })
  on('ui.toast', async (_$, e) => {
    toasts.push(String(e.text))
    return { value: undefined } as never
  })
  on('ui.open', async (_$, e) => {
    opens.push({ id: e.id, focus: e.focus })
    if (w.notPlaced) return { value: { isPlaced: false, reason: 'too-narrow' } } as never
    return { value: { isPlaced: true } } as never
  })
  on('ui.panes', async () => {
    if (w.panesFail) throw new Error('no record')
    const f = w.listFocused
    const each = f === undefined ? [] : Array.isArray(f) ? f : [f]
    return { value: each.map((isFocused) => ({ id: 'antler-queue', title: 'antler queue', isShown: true, isFocused, isPlaced: true })) } as never
  })
  // The engine moving a focus ring: nothing beneath the plugins in a test.
  on('ui.focus', async () => ({ value: {} }) as never)
  on('command.register', async (_$, e) => {
    commands.push(e.name)
    commandSpecs.push(e as never)
    return { value: { command: e.name } } as never
  })
  on('tool.call', { tool: 'AskUserQuestion' }, async (_$, e) => {
    const q = (e as unknown as { questions: { question: string; header: string }[] }).questions[0]!
    const options = (e as unknown as { questions: { options?: { label: string }[] }[] }).questions[0]?.options?.map((o) => o.label)
    asks.push({ header: q.header, question: q.question, options })
    const a = Array.isArray(w.ask) ? w.ask.shift() : w.ask
    if (a === undefined || a === 'dismiss') return { deny: 'dismissed' } as never
    return { result: { questions: [], answers: { [q.question]: a } } } as never
  })
  // Every text the agent was told, by either route, in order: a prompt's, or
  // a `user` row's. `prompts` holds only the first kind, each of which starts
  // a turn of its own. The submit's own `wait` cannot be read here: the hook's
  // `e.wait` says whether the person queued the prompt (false for a plugin's),
  // so a test that needs it drives the decide core on `engine` below.
  const told: string[] = []
  on('prompt.read', async () => ({ value: { text: w.draft ?? '', cursor: 0 } }))
  on('prompt.submit', async (_$, e) => {
    if (e.origin?.kind === 'composer') return w.drop ? { drop: 'no' } : { text: e.text }
    if (w.submitFails) {
      w.submitFails--
      throw new Error('submit refused')
    }
    prompts.push(e.text)
    told.push(e.text)
    return { text: e.text } as never
  })
  // The rows the plugin appended and the engine kept, door `note` (a plugin's
  // own). One the engine did not take is not among them. A refusal is the one
  // failure this kit hands back to the plugin: a hook that throws here is
  // skipped and the row answered as stored (measured), which would pass a
  // lost row off as a told one. A call that rejects is `engine`'s to model.
  const appends: Appended[] = []
  on('session.append', { door: 'note' }, async (_$, e, next) => {
    const m = e.message
    if (w.appendFails) {
      w.appendFails--
      return { deny: `the ${m.type} row was refused` }
    }
    if ((w.appendDenies ?? []).includes(m.type as Appended['type'])) return { deny: `the ${m.type} row was refused` }
    const r = await next(e)
    const text = m.content.map((b) => (b.type === 'text' ? b.text : '')).join('')
    appends.push({ type: m.type as Appended['type'], ...(m.name !== undefined ? { name: m.name } : {}), text, ...(m.data !== undefined ? { data: m.data } : {}) })
    if (m.type === 'user') told.push(text)
    return r
  })
  let stateWrites = 0
  const keyOf = (e: { plugin: string; key: string; id?: string }) => `${e.plugin}/${e.key}/${e.id ?? ''}`
  const getCell = (ref: { plugin: string; key: string; id?: string }) => cells.get(keyOf(ref)) ?? { value: undefined, version: 0 }
  const setCell = (ref: { plugin: string; key: string; id?: string }, value: unknown, ifVersion?: number) => {
    const cur = getCell(ref)
    if (ifVersion !== undefined && ifVersion !== cur.version) return { isSet: false, version: cur.version }
    stateWrites++
    cells.set(keyOf(ref), { value, version: cur.version + 1 })
    return { isSet: true, version: cur.version + 1 }
  }
  on('state.get', async (_$, e) => ({ value: getCell(e) }) as never)
  on('state.set', async (_$, e) => {
    const r = setCell(e, (e as { value: unknown }).value, (e as { ifVersion?: number }).ifVersion)
    if (r.isSet) lasting.set(keyOf(e), (e as { lasts?: string }).lasts)
    return { value: r } as never
  })
  // A `$` over the same cells, for calling the model's store functions directly.
  const engine = {
    state: {
      get: async (ref: { plugin: string; key: string; id?: string }) => getCell(ref),
      set: async (ref: { plugin: string; key: string; id?: string }, value: unknown, o?: { ifVersion?: number; lasts?: string }) => {
        const r = setCell(ref, value, o?.ifVersion)
        if (r.isSet) lasting.set(keyOf(ref), o?.lasts)
        return r
      },
    },
  } as unknown as EngineInterface
  on('session.start', async (_$, e) => ({ cwd: e.cwd }))
  on('session.id', async () => ({ value: 'sess' }) as never)
  on('session.cwd', async () => {
    if (w.cwdThrows) throw new Error('cwd exploded')
    return { value: CWD }
  })
  on('fs.read', async (_$, e) => {
    const f = w.files?.[e.path]
    if (f === undefined) return { deny: 'ENOENT' } as never
    return { value: f } as never
  })
  on('fs.exists', async (_$, e) => ({ value: !(w.gone ?? []).includes(e.path) }) as never)
  // A rename and a remove over the same files a test's own `fs.write` hook
  // keeps: the review store writes a file beside its target and renames it over.
  on('fs.rename', async (_$, e) => {
    const f = w.files
    if (f === undefined || !(e.from in f)) return { deny: 'ENOENT' } as never
    f[e.to] = f[e.from]!
    delete f[e.from]
    return { value: undefined } as never
  })
  on('fs.remove', async (_$, e) => {
    if (w.files !== undefined) delete w.files[e.path]
    return { value: undefined } as never
  })
  on('tool.call', { tool: 'Bash' }, async () => ({
    result: { stdout: 'RAN', stderr: '', interrupted: false },
  }) as never)
  // Every process the plugin runs, answered here. A test that calls a queue
  // function itself holds an engine with no `process` (the kit gives a test's
  // `$` none), so the same answers are its `process.run` too (`process` below).
  const answer = async (e: { argv: readonly string[]; init?: { cwd?: string; stdin?: string; env?: Record<string, string> } }) => {
    const [cmd, ...args] = e.argv
    const at = (e as { init?: { cwd?: string } }).init?.cwd
    if (at !== undefined) ranIn.push(at)
    if (at !== undefined && (w.gone ?? []).includes(at)) throw new Error(`ENOENT: no such file or directory, uv_spawn '${cmd}' in ${at}`)
    if (cmd?.endsWith('/hooks/antler-write-guard')) {
      const init = (e as { init?: { stdin?: string; env?: Record<string, string> } }).init
      guardCalls.push({ argv: e.argv, stdin: init?.stdin, env: init?.env })
      if (!w.guard) return { value: { exitCode: 1, stdout: '', stderr: 'boom' } } as never
      return { value: { exitCode: 0, stdout: JSON.stringify({ version: 1, ...w.guard }), stderr: '' } } as never
    }
    const ok = (out: string, exitCode = 0) => ({ value: { exitCode, stdout: out, stderr: '' } }) as never
    if (cmd === 'git') {
      gitCalls.push({ argv: e.argv, cwd: at })
      const g = at === undefined ? undefined : w.git?.[at]
      if (!g) return ok('', 128)
      if (args[0] === 'rev-parse' && args.includes('--git-dir') && args.includes('--git-common-dir')) return ok(`${g.gitDir}\n${g.commonDir}\n`)
      if (args[0] === 'worktree' && args[1] === 'list' && args.includes('--porcelain')) return ok(g.list ?? '')
      return ok('', 1)
    }
    if (cmd !== 'antler' && cmd !== '/opt/antler') return ok('', 127)
    if (w.bin === false) return ok('', 127)
    if (args[0] === '__classify') {
      classified.push(args.slice(2))
      // As pflag reads it: `-m --dry-run` is a message, and a trailing `-m` is a
      // flag missing its value (a parse error). A World value overrides either.
      const rest = args.slice(2)
      const end = rest.indexOf('--') < 0 ? rest.length : rest.indexOf('--')
      const at = rest.slice(0, end).indexOf('--dry-run')
      const dryRun = w.dryRun ?? (at >= 0 && rest[at - 1] !== '-m')
      const parseError = w.parseError ?? (rest[end - 1] === '-m' ? "flag needs an argument: 'm' in -m" : '')
      // What the command table says about the commands these tests name, as
      // the real `__classify` reports them; anything else is a shared write.
      const key = rest.slice(0, 2).join(' ')
      const known = COMMANDS[key] ?? (rest[0] === 'log' && rest.includes('--seen') ? COMMANDS['log --seen'] : undefined)
      const scope = known?.scope ?? w.scope ?? 'shared'
      const effectiveScope = known?.effectiveScope ?? scope
      const hasDryRun = known?.hasDryRun ?? true
      const hasYes = known?.hasYes ?? true
      // A flag the command does not define is one cobra refuses.
      const flags = rest.slice(0, end)
      const unknownFlag = (!hasYes && flags.includes('--yes')) || (!hasDryRun && flags.includes('--dry-run'))
      const fields = w.oldClassify
        ? {}
        : {
            parseError,
            ...(w.noEffectiveScope
              ? {}
              : {
                  effectiveScope,
                  mutatingFlag: known?.mutatingFlag ?? false,
                  hasDryRun,
                  hasYes,
                  unknownFlag,
                  inputFiles: known?.inputFiles?.(rest) ?? [],
                  short: known?.short ?? 'WRITE: comment on a pull request',
                }),
          }
      return ok(JSON.stringify({ version: 1, path: known?.path ?? args.slice(2, 4), scope, dryRun, help: false, for: w.forFlag ?? false, ...fields }))
    }
    if (args[0] === '__write-tools') {
      if (w.writeTools === null) return { value: { exitCode: 2, stdout: '', stderr: 'Error: unknown command "__write-tools"' } } as never
      return ok(JSON.stringify(w.writeTools ?? WRITE_TOOLS))
    }
    if (args[0] === '__write-argv') {
      const tool = args[1] ?? ''
      const given = JSON.parse(args[2] ?? '{}') as Record<string, unknown>
      argvCalls.push({ tool, args: given, cwd: (e as { init?: { cwd?: string } }).init?.cwd })
      const a = w.writeArgv?.[tool] ?? defaultArgv(tool, given)
      if ('error' in a) return { value: { exitCode: 2, stdout: '', stderr: `antler __write-argv: error: ${a.error}` } } as never
      return ok(JSON.stringify({ version: 1, argv: a.argv, stdin: a.stdin ?? null }))
    }
    if (args[0] === '__snapshot') {
      if (args[1] === '--remove') {
        removed.push(args[2] ?? '')
        return ok('')
      }
      if (args[1] === '--verify') {
        verified.push(args)
        if (w.snapshotSwapped) return { value: { exitCode: 1, stdout: '', stderr: `antler: ${args[4]?.split('=')[1]} changed after it was queued` } } as never
        return ok('')
      }
      snapshots.push({ argv: args, cwd: (e as { init?: { cwd?: string } }).init?.cwd })
      const name = args[2] ?? ''
      const files = args.slice(4)
      const bad = files.find((f) => w.snapshotRefuses?.[f] !== undefined)
      if (bad !== undefined) return { value: { exitCode: 1, stdout: '', stderr: `antler: ${w.snapshotRefuses?.[bad]}` } } as never
      const abs = (f: string) => (f.startsWith('/') ? f : `${(e as { init?: { cwd?: string } }).init?.cwd}/${f.replace(/^\.\//, '')}`)
      return ok(JSON.stringify({
        version: 1,
        files: files.map((f, i) => ({
          from: abs(f),
          to: `/state/antler/queue/${name}/${i}/${f.split('/').pop()}`,
          sha256: String(i).padStart(64, 'a'),
          ...(w.snapshotText?.[f] !== undefined ? { text: w.snapshotText[f] } : {}),
        })),
      }))
    }
    if (args[0] === 'context') return ok(JSON.stringify({ placed: w.placed ?? true }))
    if (args.includes('--dry-run')) {
      if (w.previewDelay) await clock.sleep(w.previewDelay)
      if (w.previewExit) return ok('', w.previewExit)
      dry.push({ argv: e.argv, stdin: (e as { init?: { stdin?: string } }).init?.stdin, cwd: at })
      const own = w.previewFor?.(e.argv, at)
      if (typeof own === 'string') return ok(own)
      if (own !== undefined) return ok(own.out, own.exit)
      const here = at === undefined ? undefined : w.previewIn?.[at]
      if (here?.throws !== undefined) throw new Error(here.throws)
      if (here) return ok(here.out ?? w.previewOut ?? 'would comment', here.exit ?? 0)
      if (w.previewSeq) return ok(w.previewSeq[Math.min(dry.length, w.previewSeq.length) - 1] ?? '')
      return ok(w.previewOut ?? 'would comment')
    }
    if (w.sendDelay) await clock.sleep(w.sendDelay)
    real.push({ argv: e.argv, stdin: (e as { init?: { stdin?: string } }).init?.stdin, cwd: at })
    if (w.rejectRealAt === real.length) throw new Error('connection reset')
    return ok(w.sendOut ?? 'done', w.sendExit ?? 0)
  }
  on('process.run', async (_$, e) => answer(e))
  type Ran = { exitCode: number; stdout: string; stderr: string }
  const processes = {
    run: async (argv: readonly string[], init?: { cwd?: string; stdin?: string; env?: Record<string, string> }): Promise<Ran> =>
      ((await answer({ argv, ...(init ? { init } : {}) })) as unknown as { value: Ran }).value,
  }
  // What an atom holds, read from the memory above (a test's `$` has no `state`).
  const held = <T,>(a: { plugin: string; key: string }, initial: T): T => {
    const v = cells.get(`${a.plugin}/${a.key}/`)?.value as { value?: T } | T | undefined
    if (v === undefined) return initial
    return (v !== null && typeof v === 'object' && 'shape' in (v as object) ? (v as { value: T }).value : v) as T
  }
  return {
    clock,
    checked,
    judged,
    setMode,
    prompts,
    told,
    appends,
    toasts,
    opens,
    asks,
    commands,
    commandSpecs,
    ran,
    registered,
    resolved,
    specs,
    argvCalls,
    gitCalls,
    ranIn,
    listed,
    engine,
    process: processes,
    // The ready items (sent, failed, denied), not yet reported.
    outbox: () => held({ plugin: 'antler', key: 'items' }, [] as Item[]).filter((i) => READY.includes(i.status)),
    real,
    dry,
    classified,
    snapshots,
    removed,
    verified,
    guardCalls,
    opts: w,
    // The items not yet decided or still sending.
    queue: () => held({ plugin: 'antler', key: 'items' }, [] as Item[]).filter((i) => !READY.includes(i.status)),
    // Everything the one store holds, ready items included.
    store: () => held({ plugin: 'antler', key: 'items' }, [] as Item[]),
    legacyOutbox: () => held({ plugin: 'antler', key: 'outbox' }, [] as unknown[]),
    legacyQueue: () => held({ plugin: 'antler', key: 'queue' }, [] as unknown[]),
    tag: (key: string) => (cells.get(`antler/${key}/`)?.value as { shape?: string } | undefined)?.shape,
    latched: () => held({ plugin: 'antler', key: 'queueLatched' }, false),
    // How many state writes went in so far.
    stateWrites: () => stateWrites,
    // What the last write of a value asked to last as.
    lasts: (key: string) => lasting.get(`antler/${key}/`),
  }
}

export const start = ($: unknown, interactive = true) =>
  ($ as unknown as { session: { start: (x: unknown) => Promise<unknown> } }).session.start({ cwd: CWD, surface: 'terminal', isInteractive: interactive })
// Where a slash command came from, as the engine stamps it: `composer` is the
// person's Enter at the prompt. A test's `$.command.run` stamps nothing, so
// every command a test means as the person's says so.
export const TYPED = { kind: 'composer' } as const
// A slash command run as `origin` sends it: the person typing it, unless
// another origin is given; `null`, no origin at all.
export const typed = ($: unknown, command: string, args = '', origin: unknown = TYPED) =>
  ($ as unknown as { command: { run: (x: unknown) => Promise<{ text?: string }> } }).command.run({ command, args, ...(origin === null ? {} : { origin }) })
export const bash = ($: unknown, command: string, agentId?: string) =>
  ($ as unknown as { tool: { call: (x: unknown) => Promise<{ result?: { stdout: string }; deny?: string }> } }).tool.call({ tool: 'Bash', command, agentId })

// The list's menu, as a drawing of the pane picks from it: an item's id, or
// `all` for Approve all waiting.
type Picks = { select: (t: { key: string; value: string }) => Promise<unknown> }
export const pickIn = (ui: Picks, value: number | 'all') => ui.select({ key: 'queue', value: String(value) })
// Picks an item and answers its dialog Approve.
export const approveIn = async (w: { opts: World }, ui: Picks, id: number) => {
  w.opts.ask = [`Approve #${id}`]
  await pickIn(ui, id)
}
// Picks an item and asks for its details, which are drawn under the menu.
export const detailsIn = async (w: { opts: World }, ui: Picks, id: number) => {
  w.opts.ask = [`Show details #${id}`]
  await pickIn(ui, id)
}

export const one = (id: number, o: Partial<Item> = {}): Item => ({
  id, command: `antler pr comment ${id} -m x`, bin: '/opt/antler', argv: ['antler', 'pr', 'comment', String(id), '-m', 'x'],
  cwd: CWD, preview: 'would comment', previewOk: true, previewAt: 1, createdAt: 1, scope: 'shared', confirms: true, previewKind: 'dry-run',
  status: 'waiting', ...o,
})
export const step = (n: number, o: Partial<Step> = {}): Step => ({
  n, command: `antler pr comment 7 -m s${n}`, argv: ['antler', 'pr', 'comment', '7', '-m', `s${n}`], confirms: true, previewKind: 'dry-run',
  preview: 'would comment', previewOk: true, previewAt: 1, status: 'waiting', ...o,
})
// Lets every pending promise chain run to rest.
export const flush = async () => {
  for (let k = 0; k < 400; k++) await Promise.resolve()
}

// An engine the decide core runs on, over the world's in-memory store: the
// host lets a test module's own engine reach only the nouns its hooks use,
// so process, clock, prompt and toast are faked here. A real send can be
// held until the test lets it go, to see what runs while one is out.
type Opts = {
  hold?: boolean; previewSeq?: string[]; notDry?: boolean; rejectRealAt?: number
  // Every dry run exits with this (unset, 0).
  previewExit?: number
  // The first store write that makes an item hold this status throws, once.
  failWriteOf?: 'inflight' | 'sent'
  // `$.clock.after` throws, as against a torn-down engine.
  afterThrows?: boolean
  // The first store read after this many dry runs throws, once.
  failReadAfterDry?: number
  // The pull request read a preflight makes (`antler pr <id> … --json`): the
  // head it answers (unset, `abc123`), or, `readFails`, this on stderr with
  // exit 1. `holdRead`: it waits, as a held send does, until `release`.
  head?: string
  readFails?: string
  holdRead?: boolean
  // An engine with no `$.session.append` (an older one); the first n appends
  // throw; every row of these kinds is refused (`{ deny }`), or never answers;
  // every append answers nothing at all, storing nothing.
  noAppend?: boolean
  appendFails?: number
  appendDenies?: ('user' | 'system')[]
  appendHangs?: ('user' | 'system')[]
  appendSilent?: boolean
}
// `antler pr <id> …`: the pull request read, which antler classifies as a read.
const isPrRead = (args: readonly string[]) => args[0] === 'pr' && /^\d+$/.test(args[1] ?? '')
export const engine = (w: { engine: EngineInterface }, o: Opts = {}) => {
  // Each real send as it started and as it finished: the item's id, or the step's body.
  const started: string[] = []
  const real: string[] = []
  // Every pull request read, as run; and every read, dry run and send in the
  // order they ran (`read`, `dry s1`, `send s1`).
  const reads: (readonly string[])[] = []
  const log: string[] = []
  const prompts: string[] = []
  // Each submit as it was called, its `wait` included; each row appended and
  // kept; every text the agent was told, by either route, in order.
  const submits: { text: string; wait?: boolean }[] = []
  const appends: Appended[] = []
  const told: string[] = []
  let appendFails = o.appendFails ?? 0
  const held: (() => void)[] = []
  const timers: { fn: () => void; live: boolean }[] = []
  // Time this engine's clock has been moved on by, for the gate's hold.
  let elapsed = 0
  let dry = 0
  let active = 0
  let most = 0
  const ok = (stdout: string, exitCode = 0) => ({ exitCode, stdout, stderr: '' })
  const label = (argv: readonly string[]) => (argv[5] === 'x' ? argv[3]! : argv[5]!)
  let failedWrite = false
  let failedRead = false
  const e = {
    state: {
      get: async (ref: never) => {
        if (o.failReadAfterDry !== undefined && dry === o.failReadAfterDry && !failedRead) {
          failedRead = true
          throw new Error('store read failed')
        }
        return w.engine.state.get(ref)
      },
      set: async (ref: never, value: unknown, opt: never) => {
        if (o.failWriteOf && !failedWrite && JSON.stringify(value).includes(`"status":"${o.failWriteOf}"`)) {
          failedWrite = true
          throw new Error('store write failed')
        }
        return w.engine.state.set(ref, value as never, opt)
      },
    },
    process: {
      run: async (argv: readonly string[]) => {
        const args = argv.slice(1)
        if (args[0] === '__classify') {
          const rest = args.slice(2)
          if (isPrRead(rest)) {
            return ok(JSON.stringify({
              version: 1, path: ['pr'], scope: '', effectiveScope: '', dryRun: false, help: false, parseError: '',
              mutatingFlag: false, hasDryRun: false, hasYes: false, unknownFlag: false, inputFiles: [], short: 'fetch a pull request',
            }))
          }
          return ok(JSON.stringify({
            version: 1, path: rest.slice(0, 2), scope: 'shared', effectiveScope: 'shared', dryRun: !o.notDry && rest.includes('--dry-run'),
            help: false, parseError: '', mutatingFlag: false, hasDryRun: true, hasYes: true, unknownFlag: false, inputFiles: [], short: 'x',
          }))
        }
        if (isPrRead(args)) {
          reads.push(argv)
          log.push('read')
          if (o.holdRead) await new Promise<void>((r) => held.push(r))
          if (o.readFails !== undefined) return { exitCode: 1, stdout: '', stderr: o.readFails }
          return ok(JSON.stringify({ id: 7, source: { display: 'feature', id: 'refs/heads/feature', commit: o.head ?? 'abc123' } }))
        }
        if (args.includes('--dry-run')) {
          dry += 1
          log.push(`dry ${label(argv)}`)
          return ok(o.previewSeq ? o.previewSeq[Math.min(dry, o.previewSeq.length) - 1]! : 'would comment', o.previewExit ?? 0)
        }
        log.push(`send ${label(argv)}`)
        started.push(label(argv))
        active += 1
        most = Math.max(most, active)
        try {
          if (o.hold) await new Promise<void>((r) => held.push(r))
        } finally {
          active -= 1
        }
        real.push(label(argv))
        if (o.rejectRealAt === real.length) throw new Error('connection reset')
        return ok('done')
      },
    },
    clock: {
      now: async () => 2 + elapsed,
      after: (_ms: number, fn: () => void) => {
        if (o.afterThrows) throw new Error('engine gone')
        const t = { fn, live: true }
        timers.push(t)
        return { cancel: () => { t.live = false } }
      },
    },
    prompt: {
      submit: async (args: { text: string; wait?: boolean }) => {
        submits.push({ ...args })
        prompts.push(args.text)
        told.push(args.text)
        return { text: args.text }
      },
    },
    ...(o.noAppend
      ? {}
      : {
          session: {
            append: async ({ message: m }: { message: { type: Appended['type']; name?: string; content: { type: string; text?: string }[]; data?: unknown } }) => {
              if (appendFails > 0) {
                appendFails -= 1
                throw new Error('append refused')
              }
              if ((o.appendDenies ?? []).includes(m.type)) return { deny: `the ${m.type} row was refused` }
              if ((o.appendHangs ?? []).includes(m.type)) return new Promise(() => undefined)
              if (o.appendSilent) return undefined
              const text = m.content.map((b) => b.text ?? '').join('')
              appends.push({ type: m.type, ...(m.name !== undefined ? { name: m.name } : {}), text, ...(m.data !== undefined ? { data: m.data } : {}) })
              if (m.type === 'user') told.push(text)
              return { message: m, uuid: `row-${appends.length}` }
            },
          },
        }),
    ui: { toast: () => undefined },
  } as unknown as EngineInterface
  return {
    e,
    started,
    real,
    reads,
    log,
    prompts,
    submits,
    appends,
    told,
    most: () => most,
    // Moves `clock.now` on; a timer still fires only through `tick`.
    pass: (ms: number) => { elapsed += ms },
    // Lets the oldest held send finish.
    release: async () => {
      await flush()
      held.shift()?.()
      await flush()
    },
    // Runs the timers that are due (the gate's offer), as the clock would.
    tick: async () => {
      await flush()
      for (const t of timers.splice(0)) if (t.live) t.fn()
      await flush()
    },
  }
}
// The decide module's state is shared by every test in a file: each
// starts from a fresh one.
export const fresh = async (w: { engine: EngineInterface }, o: Opts = {}) => {
  await resetForTests()
  return engine(w, o)
}
// Every approved write has run, and the gate has been asked.
export const settled = async (f: { tick: () => Promise<void> }) => {
  await idle()
  await f.tick()
}
