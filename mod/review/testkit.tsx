import type { EngineInterface, On } from 'claude-code'

import { forgetBinary } from '../queue/cli'
import { setInteractive } from '../queue/gate'
import type { Item } from '../queue/model'
import { one, world, WRITE_TOOLS } from '../queue/testkit'
import type { World } from '../queue/testkit'
import type { GateCtx } from '../types'
import { PLACEHOLDERS, registerAgentHooks } from './agents'
import { registerGate } from './gate'
import { setOrchestrating } from './model'
import { logPath, markerPath, reviewRoot, roundDir, statePath } from './paths'
import { readSettings } from './settings'
import type { PrEntry, ReviewState } from './store'

// The PR review routine's test rig, shared by the tick's tests and the rework's:
// an engine faked here, beneath the routine. antler answers the reads as a
// server would (the queue's own runs fall through to the queue kit's `world`),
// git answers in the clone as a repository would, and an agent spawned, or
// woken with a message, writes its batch file to the fake disk and then ends
// its turn through the hook `registerAgentHooks` adds, as the engine would
// raise it. Nothing reaches a network, a server or a real agent. Not a
// `*.test` file, so the runner never loads it alone.

export const HOME = '/home/u'
export const ROOT = reviewRoot(HOME)
export const ORG = 'acme'
export const CLONE = '/work/web'
export const HERE = '/work/here'
export const ME = 'pat.sample'
export const H1 = 'aaaa1111'
export const H2 = 'bbbb2222'
export const H3 = 'cccc3333'
export const BASE = '0000aaaa'
export const MAIN = 'dddd4444'
export const MIN = 60_000
export const NOW = Date.parse('2026-11-26T10:00:00Z')
export const S = readSettings({ reviewClones: `web=${CLONE}` })
export const KEY = 'web#7'
export const PR_ARGV = ['antler', 'pr', '7', '--repo', 'web', '--for', ORG, '--json']
export const MEMORY = `${HOME}/.claude/projects/-work-web/memory`
export const SKILL = '/plugins/antler/skills/reviewing-a-pull-request'
export const LATEST = '2026-11-26T09:00:00Z'
export const round = (n: number) => roundDir(ROOT, ORG, 'web', '7', n)

export const BATCH = {
  summary: 'Looks mostly fine.',
  mergeOrder: null,
  findings: [
    { tag: 'blocker', side: false, file: 'src/a.ts', line: 3, lineType: 'ADDED', replyTo: null, text: '🚫[blocker] x', evidence: 'src/a.ts:3' },
    { tag: 'nit', side: false, file: null, line: null, lineType: null, replyTo: '41', text: '❕[nit] y', evidence: 'thread 41' },
  ],
  dropped: [],
}
export const NOTHING = { summary: null, mergeOrder: null, findings: [], dropped: [] }

// A row of `antler status --waiting --json`'s section of reviews waiting on me.
export const row = (repo: string, id: string, o: { quietMs?: number; sinceMs?: number } = {}) => ({
  key: `${ORG}/${repo}#${id}`,
  title: 'Fix the thing',
  detail: '',
  waiting: { on: 'me', quietMs: o.quietMs ?? 20 * MIN, since: new Date(o.sinceMs ?? 5 * MIN).toISOString() },
})

export const THREADS = [
  {
    id: 41, text: 'first', author: { name: ME }, created: '2026-11-25T10:00:00Z', resolved: false,
    replies: [{ id: 42, text: 'reply', author: { name: 'author' }, created: '2026-11-25T11:00:00Z' }],
  },
]

export const CHAIN_ITEM = (id: number, round: number, o: Partial<Item> = {}): Item =>
  one(id, { origin: { routine: 'pr-review', key: `${ORG}/web#7@${round}`, label: 'review #7 · 2' }, cwd: CLONE, ...o })

export const entryOf = (o: Partial<PrEntry>): PrEntry => ({ repo: 'web', id: '7', round: 0, failures: 0, reworks: 0, retries: 0, ...o })

// `deny`: the engine refuses to start it. `hold`: it answers only when released.
export type Act = { batch?: unknown; reason?: string; hold?: boolean; then?: () => void; deny?: string }
export type Opts = {
  rows?: Record<string, unknown>[]
  heads?: Record<string, string>
  repos?: Record<string, string>
  ancestors?: [string, string][]
  state?: ReviewState
  disk?: Record<string, string>
  queue?: Item[]
  agent?: (role: 'reviewer' | 'verifier', n: number) => Act
  // What an agent woken with a message (`$.session.send`) does: its nth wake,
  // and the text it was sent. Unset, it writes BATCH where its gate lets it.
  wake?: (n: number, text: string) => Act
  previewFor?: World['previewFor']
  // More of the queue kit's world, as a send that fails (`rejectRealAt`).
  world?: Partial<World>
  // The session this rig plays (unset, `sess`), which the marker names.
  session?: string
  // A write to the fake disk throws when this says so.
  failWrite?: (path: string, text: string) => boolean
  // A read of the fake disk throws when this says so.
  failRead?: (path: string) => boolean
  // Dropping an agent's gate context fails.
  failAgentDrop?: boolean
  // The working tree the clone's git config names (`core.worktree`, as every
  // submodule checkout's does), which git then finds from its git directory.
  workTree?: string
}

type Hook = ($: EngineInterface, e: unknown, next: (e: unknown) => Promise<unknown>) => Promise<unknown>

// Agent ids are unique across every rig: the agents module keeps its waits by id.
let agentSeq = 0

const resolveTool = (name: string, verb: string) => ({
  name, description: `WRITE: ${verb} a comment thread`, path: ['comment', verb], scope: 'shared',
  inputSchema: { type: 'object', properties: { id: { type: 'string' }, comment_id: { type: 'string' } }, required: ['id', 'comment_id'] },
})

export async function rig(on: On, o: Opts = {}) {
  forgetBinary()
  setInteractive(true)
  const w = world(on, {
    ...(o.world ?? {}),
    queue: o.queue,
    previewFor: o.previewFor,
    writeTools: { version: 1, tools: [...WRITE_TOOLS.tools, resolveTool('comment_resolve', 'resolve'), resolveTool('comment_unresolve', 'unresolve')] },
  })
  const server = {
    heads: { '7': H1, ...(o.heads ?? {}) } as Record<string, string>,
    repos: { '7': 'web', ...(o.repos ?? {}) } as Record<string, string>,
    rows: o.rows ?? [row('web', '7')],
    offline: false,
    // A pull request's state as antler normalises it (unset, `open`).
    states: {} as Record<string, string>,
    // The next n reads of a pull request (`antler pr <id>`) fail as a server error does.
    prFails: 0,
    // git cannot reach the server for a fetch this says so of.
    gitOffline: (_specs: string[]) => false,
    // PRs whose branch is not on origin, as a fork's is not.
    forks: new Set<string>(),
    comments: THREADS as unknown[],
    events: [{ when: '2026-11-26T08:00:00Z', kind: 'comment' }, { when: LATEST, kind: 'comment' }],
    // The role whose whoami row fails: antler still prints every row, then
    // exits 1 naming it (internal/cli/whoami.go).
    whoamiFails: '' as '' | 'issues' | 'code',
  }
  const ancestors = new Set((o.ancestors ?? []).map(([a, b]) => `${a}>${b}`))
  const disk: Record<string, string> = { ...(o.disk ?? {}) }
  const dirs = new Set([CLONE, HERE, MEMORY, SKILL])
  const template = PLACEHOLDERS.map((p) => `${p}={{${p}}}`).join('\n')
  disk['/plugins/antler/mod/review/prompts/reviewer.md'] = template
  disk['/plugins/antler/mod/review/prompts/verifier.md'] = template
  const session = o.session ?? 'sess'
  disk[markerPath(ROOT)] = JSON.stringify({ session, name: `here (${session})`, org: ORG, startedAt: 0, heartbeatAt: NOW })
  if (o.state) disk[statePath(ROOT, ORG)] = JSON.stringify(o.state)

  const reads: string[] = []
  const writes: string[] = []
  const gits: { argv: string[]; cwd?: string }[] = []
  const antlerReads: string[][] = []
  const refs: Record<string, string> = {}
  const notices: { text: string; title?: string }[] = []
  const toasts: string[] = []
  // What the routine said in the session's transcript (`$.ui.log`).
  const transcript: string[] = []
  const spawns: { role: 'reviewer' | 'verifier'; agentId: string; cwd?: string; prompt: string; vars: Record<string, string>; ctx?: GateCtx }[] = []
  // Every message sent to an agent, and the gate context it held as it read it.
  const sends: { agentId: string; text: string; ctx?: GateCtx }[] = []
  // Agents the engine no longer lists (their task dropped).
  const gone = new Set<string>()
  const held: (() => Promise<void>)[] = []

  const prJson = (id: string) => ({
    id: Number(id), title: 'Fix the thing', description: '', state: server.states[id] ?? 'open', draft: false, author: { name: 'author' },
    source: { display: `feature-${id}`, id: `refs/heads/feature-${id}`, commit: server.heads[id] },
    target: { display: 'main', id: 'refs/heads/main' },
  })
  const ok = (stdout: string, exitCode = 0) => ({ exitCode, stdout, stderr: '' })
  const json = (v: unknown) => ok(JSON.stringify(v))
  // The antler reads the routine makes, as antler classifies them: reads.
  const isRead = (rest: readonly string[]) =>
    !rest.includes('--dry-run') &&
    (rest[0] === 'status' || rest[0] === 'whoami' || (rest[0] === 'pr' && (/^\d+$/.test(rest[1] ?? '') || ['comments', 'activity', 'list'].includes(rest[1] ?? ''))))
  const answerRead = (args: readonly string[]) => {
    antlerReads.push(['antler', ...args])
    // antler's own words (pkg/transport) for a server it cannot reach: exit 3.
    if (server.offline) return { exitCode: 3, stdout: '', stderr: 'antler: host unreachable: code.example. Is the VPN up?\n' }
    if (args[0] === 'pr' && /^\d+$/.test(args[1] ?? '') && server.prFails > 0) {
      server.prFails -= 1
      return { exitCode: 1, stdout: '', stderr: 'antler: HTTP 500 from code.example: Internal Server Error\n' }
    }
    if (args[0] === 'status') return json([{ title: 'reviews waiting on me', rows: server.rows }])
    if (args[0] === 'whoami') {
      const fails = server.whoamiFails
      const rows = [{ status: 'OK', role: 'issues', login: 'someone' }, { status: 'OK', role: 'code', login: ME }].map((x) =>
        x.role === fails ? { ...x, status: 'FAIL', login: '', display: 'see error above' } : x)
      const doc = JSON.stringify({ organisation: ORG, rows })
      if (fails === '') return ok(doc)
      return { exitCode: 1, stdout: doc, stderr: `antler: HTTP 500 from ${fails}.example: down\nantler: 1 of 2 roles could not be checked: ${fails}; the error is above\n` }
    }
    if (args[1] === 'comments') return json(server.comments)
    if (args[1] === 'activity') return json({ events: server.events, cursor: '' })
    if (args[1] === 'list') {
      const byRepo: Record<string, unknown[]> = {}
      for (const id of Object.keys(server.heads)) (byRepo[server.repos[id] ?? 'web'] ??= []).push(prJson(id))
      return json(byRepo)
    }
    return json(prJson(args[1]!))
  }
  // `__write-argv` as the real binary maps the three write tools a chain uses
  // (the command words first, so the kit's classifier reads them).
  const writeArgv = (tool: string, a: Record<string, unknown>) => {
    const repo = (a.repo as string[])[0]!
    const where = ['--repo', repo, '--for', String(a.for)]
    if (tool === 'pr_comment') {
      const argv = [
        'pr', 'comment', String(a.id), ...where, '--message', '-',
        ...(a.file !== undefined ? ['--file', String(a.file), '--line', String(a.line), '--line-type', String(a.line_type)] : []),
        ...(a.reply !== undefined ? ['--reply', String(a.reply)] : []),
        ...(a.blocker ? ['--blocker'] : []),
      ]
      return json({ version: 1, argv, stdin: a.message })
    }
    const verb = tool === 'comment_resolve' ? 'resolve' : 'unresolve'
    return json({ version: 1, argv: ['comment', verb, String(a.id), String(a.comment_id), ...where], stdin: null })
  }
  const git = (args: string[], cwd?: string) => {
    gits.push({ argv: ['git', ...args], cwd })
    if (args[0] === 'fetch') {
      if (server.gitOffline(args.slice(4))) {
        return { exitCode: 128, stdout: '', stderr: "fatal: unable to access 'https://code.example/web.git/': Could not resolve host: code.example\n" }
      }
      for (const spec of args.slice(4)) {
        const [src, dst] = spec.replace(/^\+/, '').split(':') as [string, string]
        const branch = src.replace(/^refs\/heads\//, '')
        if (branch === 'main') refs[dst] = MAIN
        else {
          const id = branch.replace(/^feature-/, '')
          if (server.heads[id] === undefined || server.forks.has(id)) return { exitCode: 128, stdout: '', stderr: `fatal: couldn't find remote ref ${src}` }
          refs[dst] = server.heads[id]!
        }
      }
      return ok('')
    }
    // The clone's git directory, where the review agents run.
    if (args[0] === 'rev-parse' && args[1] === '--absolute-git-dir') return ok(`${cwd}/.git\n`)
    // From a git directory, a plain clone has no working tree (measured, git 2.55).
    if (args[0] === 'rev-parse' && args[1] === '--show-toplevel' && cwd?.endsWith('/.git')) {
      return o.workTree !== undefined ? ok(`${o.workTree}\n`) : { exitCode: 128, stdout: '', stderr: 'fatal: this operation must be run in a work tree\n' }
    }
    if (args[0] === 'rev-parse' && args.length === 2) return refs[args[1]!] ? ok(`${refs[args[1]!]}\n`) : ok('', 128)
    if (args[0] === 'merge-base' && args[1] === '--is-ancestor') return ok('', ancestors.has(`${args[2]}>${args[3]}`) ? 0 : 1)
    if (args[0] === 'merge-base') return ok(`${BASE}\n`)
    if (args[0] === 'diff' && args.includes('--name-only')) return ok('src/a.ts\n')
    if (args[0] === 'diff') {
      const revs = args.slice(1).filter((a) => !a.startsWith('-'))
      return ok(`diff ${revs[0]} ${revs[1]}\n`)
    }
    if (args[0] === 'update-ref') return ok('')
    return ok('', 128)
  }
  const proc = async (argv: readonly string[], init?: { cwd?: string; stdin?: string; env?: Record<string, string> }) => {
    const [cmd, ...args] = argv
    if (cmd === 'git') return git(args, init?.cwd)
    if (cmd === 'diff') return ok('--- old.patch\n+++ new.patch\n', 1)
    if (cmd === 'antler' && args[0] === '__classify' && isRead(args.slice(2))) {
      const rest = args.slice(2)
      return json({
        version: 1, path: /^\d+$/.test(rest[1] ?? '') ? ['pr'] : rest.slice(0, 2), scope: '', effectiveScope: '', dryRun: false, help: false,
        parseError: '', mutatingFlag: false, hasDryRun: false, hasYes: false, unknownFlag: false, inputFiles: [], short: 'a read',
      })
    }
    if (cmd === 'antler' && args[0] === '__write-argv') return writeArgv(args[1]!, JSON.parse(args[2]!) as Record<string, unknown>)
    if (cmd === 'antler' && isRead(args)) return answerRead(args)
    return w.process.run(argv, init)
  }

  let turnEnd: Hook | undefined
  registerAgentHooks(((event: string, a: unknown, b?: unknown) => {
    if (event === 'turn.complete') turnEnd = (typeof a === 'function' ? a : b) as Hook
    return { catch: () => undefined }
  }) as unknown as On)
  // The gate's own hooks, to ask what it lets an agent do.
  const gate: Record<string, Hook> = {}
  registerGate(((event: string, a: unknown, b?: unknown) => {
    gate[event] = (typeof a === 'function' ? a : b) as Hook
    return { catch: () => undefined }
  }) as unknown as On)
  // `$.clock.after` timers (an agent's time limit), fired by `expire`.
  const timers: { fn: () => void; live: boolean }[] = []
  const state = (w.engine as unknown as { state: { get: (r: unknown) => Promise<{ value: unknown; version: number }>; set: (r: unknown, v: unknown, o?: unknown) => Promise<unknown> } }).state
  const exists = (p: string) => p in disk || dirs.has(p) || Object.keys(disk).some((k) => k.startsWith(`${p}/`))
  const agentsHeld = async () => ((await state.get({ plugin: 'antler', key: 'reviewAgents' })).value ?? {}) as Record<string, GateCtx>
  // An agent's turn: what the gate holds it to now, its batch written where
  // the gate lets it write a batch (the file named for its role; else in the
  // round its prompt named), then its turn ended as the engine would end it.
  const turn = async (agentId: string, role: 'reviewer' | 'verifier', act: Act, held: { ctx?: GateCtx }, roundDir?: string) => {
    const name = role === 'reviewer' ? 'batch.json' : 'verified.json'
    for (let k = 0; k < 200 && held.ctx === undefined; k++) held.ctx = (await agentsHeld())[agentId]
    const file = held.ctx?.writeFiles.find((f) => f.endsWith(`/${name}`)) ?? (roundDir !== undefined ? `${roundDir}/${name}` : undefined)
    const batch = act.batch === undefined ? BATCH : act.batch
    if (batch !== null && file !== undefined) disk[file] = typeof batch === 'string' ? batch : JSON.stringify(batch)
    act.then?.()
    await turnEnd!(e, { agentId, reason: act.reason ?? 'answer' }, async (x) => x)
  }

  const e = {
    ...(w.engine as object),
    state: {
      get: state.get,
      set: async (ref: { key: string }, value: unknown, opt?: unknown) => {
        if (o.failAgentDrop && ref.key === 'reviewAgents') {
          const was = ((await state.get(ref)).value ?? {}) as Record<string, unknown>
          if (Object.keys(value as object).length < Object.keys(was).length) throw new Error('state write refused')
        }
        return state.set(ref, value, opt)
      },
    },
    process: { run: proc },
    env: { get: async (n: string) => (n === 'HOME' ? HOME : undefined) },
    plugin: { root: '/plugins/antler' },
    clock: {
      now: async () => NOW,
      after: (_ms: number, fn: () => void) => {
        const t = { fn, live: true }
        timers.push(t)
        return { cancel: () => { t.live = false } }
      },
      // The queue's delivery net; nothing here waits on it.
      every: () => ({ cancel: () => undefined }),
    },
    session: {
      id: async () => session,
      cwd: async () => HERE,
      // A message to an agent wakes it: it answers with a turn of its own.
      send: async (m: { to: { agentId?: string }; text: string }) => {
        const agentId = m.to.agentId ?? ''
        if (gone.has(agentId) || !spawns.some((s) => s.agentId === agentId)) return { isDelivered: false, reason: 'no such agent' }
        const sent: (typeof sends)[number] = { agentId, text: m.text }
        sends.push(sent)
        const act = o.wake?.(sends.length, m.text) ?? {}
        void Promise.resolve().then(() => turn(agentId, 'reviewer', act, sent))
        return { isDelivered: true }
      },
    },
    fs: {
      read: async (p: string) => {
        reads.push(p)
        if (o.failRead?.(p)) throw new Error(`EIO: i/o error, read '${p}'`)
        if (!(p in disk)) throw new Error(`ENOENT: no such file or directory, open '${p}'`)
        return disk[p]
      },
      // A file is written beside its target and renamed over it
      // (`store.ts`'s `writeText`): that write is the target's, for `failWrite`
      // and `writes` alike.
      write: async (p: string, t: string) => {
        const target = p.replace(/\.[0-9a-z]+-[0-9a-z]+\.tmp$/, '')
        if (o.failWrite?.(target, t)) throw new Error(`EIO: i/o error, write '${p}'`)
        writes.push(target)
        disk[p] = t
      },
      rename: async (from: string, to: string) => {
        if (!(from in disk)) throw new Error(`ENOENT: no such file or directory, rename '${from}'`)
        disk[to] = disk[from]!
        delete disk[from]
      },
      remove: async (p: string) => {
        if (!(p in disk)) throw new Error(`ENOENT: no such file or directory, unlink '${p}'`)
        delete disk[p]
      },
      exists: async (p: string) => exists(p),
      stat: async (p: string, so?: { resolve?: boolean }) => {
        if (!exists(p)) throw new Error(`ENOENT: no such file or directory, stat '${p}'`)
        return { kind: p in disk ? 'file' : 'dir', size: 0, mtimeMs: NOW, isLink: false, ...(so?.resolve ? { realPath: p } : {}) }
      },
      // The files directly in the folder, and the folders holding deeper ones.
      list: async (p: string) => {
        const out = new Map<string, { name: string; kind: 'file' | 'dir'; size: number; mtimeMs: number }>()
        for (const k of Object.keys(disk)) {
          if (!k.startsWith(`${p}/`)) continue
          const rest = k.slice(p.length + 1)
          const at = rest.indexOf('/')
          if (at < 0) out.set(rest, { name: rest, kind: 'file', size: disk[k]!.length, mtimeMs: NOW })
          else if (!out.has(rest.slice(0, at))) out.set(rest.slice(0, at), { name: rest.slice(0, at), kind: 'dir', size: 0, mtimeMs: NOW })
        }
        return [...out.values()]
      },
    },
    ui: {
      toast: (t: string) => {
        toasts.push(t)
      },
      notify: async (text: string, opt?: { title?: string }) => {
        notices.push({ text, title: opt?.title })
        return { isSent: true }
      },
      log: (t: string) => {
        transcript.push(t)
      },
    },
    command: { register: async ({ name }: { name: string }) => ({ command: name }) },
    agent: {
      register: async (spec: { name: string }) => ({ agent: `antler:${spec.name}` }),
      // Every agent spawned, idle between its turns, until the engine drops it.
      list: async () =>
        spawns.filter((s) => !gone.has(s.agentId)).map((s) => ({ id: s.agentId, type: `antler:pr-${s.role}`, description: s.role, status: 'idle' })),
      spawn: async (args: { subagentType: string; prompt: string; cwd?: string }) => {
        agentSeq += 1
        const agentId = `agent-${agentSeq}`
        const role = args.subagentType === 'antler:pr-reviewer' ? 'reviewer' : 'verifier'
        const vars = Object.fromEntries(args.prompt.split('\n').filter((l) => l.includes('=')).map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]))
        const spawned: (typeof spawns)[number] = { role, agentId, cwd: args.cwd, prompt: args.prompt, vars }
        spawns.push(spawned)
        const act = o.agent?.(role, spawns.filter((s) => s.role === role).length) ?? {}
        if (act.deny !== undefined) return { deny: act.deny }
        const finish = () => turn(agentId, role, act, spawned, vars.roundDir)
        if (act.hold) held.push(finish)
        else void Promise.resolve().then(finish)
        return { agentId, model: 'opus' }
      },
    },
  } as unknown as EngineInterface
  await setOrchestrating(e, true)

  const stateOf = (): ReviewState => JSON.parse(disk[statePath(ROOT, ORG)] ?? '{"prs":{}}') as ReviewState
  return {
    w, e, disk, server, reads, writes, gits, antlerReads, notices, toasts, transcript, spawns, sends,
    entry: () => stateOf().prs[KEY],
    file: (p: string) => JSON.parse(disk[p]!) as Record<string, unknown>,
    log: () => disk[logPath(ROOT, ORG)] ?? '',
    agents: agentsHeld,
    // The engine drops an agent's task: it is no longer listed, nor reachable.
    drop: (agentId: string) => {
      gone.add(agentId)
    },
    // Lets the oldest held agent finish its turn.
    release: async () => {
      await held.shift()?.()
    },
    // Every `$.clock.after` timer due now: an agent's time limit passes.
    expire: async () => {
      for (const t of timers.splice(0)) if (t.live) t.fn()
      for (let k = 0; k < 2000; k++) await Promise.resolve()
    },
    // What the gate answers an agent's call, as the engine raises it: the
    // offer first (each call is offered), then the call itself.
    gateCall: async (agentId: string, tool: string, input: Record<string, unknown>) => {
      await gate['tool.offer']!(e, { agentId, subagentType: 'antler:pr-reviewer', tool }, async (x) => x)
      return gate['tool.call']!(e, { tool, agentId, tool_use_id: 't', ...input }, async () => 'allowed')
    },
    // The tick goes on through microtasks alone; this lets it reach its next wait.
    settle: async () => {
      for (let k = 0; k < 2000; k++) await Promise.resolve()
    },
  }
}
