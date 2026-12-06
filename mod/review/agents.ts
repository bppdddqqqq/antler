import type { EngineInterface, On } from 'claude-code'

import type { GateCtx } from '../types'
import { setReviewAgent } from './model'
import type { Settings } from './settings'
import type { Ran } from './store'

// The PR review routine's two agent types, registered by the mod and spawned
// only by its code: a reviewer that writes a batch of findings, and a
// verifier that tries to refute it. Both are hidden from the model, and the
// gate (`gate.ts`) holds each spawned agent to reading.
//
// A spawned agent's answer is its `turn.complete`, matched by its agent id.
// The waits are a module map of resolve callbacks: never `$`, which the
// engine's hooks scan refuses to see passed to a stored function. A reload
// loses them (the routine discards the round it was in).

export const PLUGIN = 'antler'
export const REVIEWER = 'pr-reviewer'
export const VERIFIER = 'pr-verifier'
type Role = typeof REVIEWER | typeof VERIFIER
// The types as the engine names them, `<plugin>:<name>`.
export const AGENT_TYPES: readonly string[] = [`${PLUGIN}:${REVIEWER}`, `${PLUGIN}:${VERIFIER}`]

// How long one agent turn may take before the routine gives up on it.
export const AGENT_TIMEOUT_MS = 45 * 60_000

// antler's MCP server (`.claude-plugin/mcp.json`, server `antler` in plugin
// `antler`) serves reads only; these are the ones a review needs: the pull
// request, its threads and checks, the open PRs, the ticket behind it and the
// wiki that holds a contract. The attachment downloads are left out: they
// write a file outside the agent's bucket.
const ANTLER_MCP = 'mcp__plugin_antler_antler__antler_'
export const ANTLER_READ_TOOLS: readonly string[] = [
  'pr', 'pr_diff', 'pr_comments', 'pr_activity', 'pr_commits', 'pr_checks', 'pr_list',
  'issue', 'issue_comments', 'issue_query', 'page', 'cql', 'show',
].map((t) => `${ANTLER_MCP}${t}`)

// What an agent may call at all; the gate narrows Bash to read-only git,
// Read/Grep/Glob to its read roots and Write to its own files. ToolSearch
// loads a deferred MCP tool's schema, and nothing else.
const TOOLS: readonly string[] = ['Read', 'Grep', 'Glob', 'Bash', 'Write', 'ToolSearch', ...ANTLER_READ_TOOLS]

// Enough for a large pull request read file by file; a loop past it stops
// rather than running on after the routine stopped waiting.
const MAX_TURNS = 250

// Every `{{name}}` the prompt files may use; the code that spawns an agent
// fills each one (`fillPrompt` refuses a gap). `tests/test_mod_review_prompts.py`
// holds the prompt files to this list.
export const PLACEHOLDERS = ['repo', 'id', 'me', 'org', 'mode', 'round', 'roundDir', 'prDir', 'sharedDir', 'notesFile', 'memoryDirs', 'head', 'base'] as const

const PROMPT_FILES: Record<Role, string> = { [REVIEWER]: 'reviewer.md', [VERIFIER]: 'verifier.md' }

// The registered system prompts say only who the agent is; the task message,
// the filled prompt file, carries the rules, the inputs and what to write,
// because those name one pull request and its bucket.
const SYSTEM: Record<Role, string> = {
  [REVIEWER]: [
    'You review one pull request for a person who decides what is posted, under their own name.',
    'You are read-only: you change nothing in the clone, its refs, its working copy or on any server, and every tool call you make is checked.',
    'Your task message holds your inputs, your rules and the only files you may write. Follow it exactly.',
  ].join(' '),
  [VERIFIER]: [
    'You verify one draft pull-request review for a person who decides what is posted, under their own name.',
    'You are read-only: you change nothing in the clone, its refs, its working copy or on any server, and every tool call you make is checked.',
    'Your task message holds your inputs, your rules and the only file you may write. Follow it exactly.',
  ].join(' '),
}

const DESCRIPTION: Record<Role, string> = {
  [REVIEWER]: 'Reviews one pull request for the PR review routine; spawned by its code, never offered to the model.',
  [VERIFIER]: 'Verifies a draft pull-request review for the PR review routine; spawned by its code, never offered to the model.',
}

const TASK: Record<Role, string> = { [REVIEWER]: 'Review a pull request', [VERIFIER]: 'Verify a pull-request review' }

const asText = (e: unknown) => (e instanceof Error ? e.message : String(e))
const isRole = (t: string): t is Role => t === REVIEWER || t === VERIFIER

// `$.agent.register` refuses until the session binds, so this is called from
// a session-time hook, not from `register`. Registering again replaces both.
export async function registerAgents($: EngineInterface, s: Settings): Promise<void> {
  for (const [name, role] of [[REVIEWER, s.reviewer], [VERIFIER, s.verifier]] as const) {
    await $.agent.register({
      name,
      description: DESCRIPTION[name],
      prompt: SYSTEM[name],
      tools: TOOLS,
      // An alias, an id, or `inherit`: the session's own model.
      model: role.model,
      // A level, as the settings validated it; whether a limit lowers it shows
      // only at run time. None named: what Claude Code gives an agent that
      // names none.
      ...(role.effort !== undefined ? { effort: role.effort } : {}),
      permissionMode: 'dontAsk',
      omitClaudeMd: true,
      skills: s.skills,
      maxTurns: MAX_TURNS,
    })
  }
}

// The prompt file the plugin ships for an agent type, as a template.
export function readPrompt($: EngineInterface, type: string): Promise<string> {
  if (!isRole(type)) return Promise.reject(new Error(`no prompt for agent type ${type}`))
  return $.fs.read(`${$.plugin.root}/mod/review/prompts/${PROMPT_FILES[type]}`) as Promise<string>
}

// One pass over the template: a value is never read again as a template, so
// text from a server cannot add a placeholder. A placeholder with no value
// throws rather than reaching the agent as `{{name}}`.
export function fillPrompt(template: string, vars: Record<string, string>): string {
  const missing: string[] = []
  const out = template.replace(/\{\{(\w+)\}\}/g, (whole, name: string) => {
    if (Object.prototype.hasOwnProperty.call(vars, name)) return vars[name] as string
    if (!missing.includes(name)) missing.push(name)
    return whole
  })
  if (missing.length > 0) throw new Error(`no value for ${missing.map((n) => `{{${n}}}`).join(', ')}`)
  return out
}

type Answer = { reason: string } | { error: string }

// The waits, by agent id. `early`: a turn that ended before anyone waited
// on it (an agent that failed while the spawn was still recording its gate
// context), kept a little while so its wait still finds it.
const waiters = new Map<string, (a: Answer) => void>()
const early = new Map<string, string>()
const EARLY_KEPT = 64

function turnEnded(agentId: string, reason: string): void {
  const w = waiters.get(agentId)
  if (w !== undefined) {
    w({ reason })
    return
  }
  early.delete(agentId)
  early.set(agentId, reason)
  if (early.size > EARLY_KEPT) early.delete(early.keys().next().value as string)
}

// Resolves on the agent's next `turn.complete`, or with an error once
// `timeoutMs` has passed. A second wait on one agent ends the first.
function waitFor($: EngineInterface, agentId: string, timeoutMs: number): Promise<Answer> {
  const ended = early.get(agentId)
  if (ended !== undefined) {
    early.delete(agentId)
    return Promise.resolve({ reason: ended })
  }
  return new Promise<Answer>((resolve) => {
    let cancel = () => undefined as void
    const done = (a: Answer) => {
      if (waiters.get(agentId) === done) waiters.delete(agentId)
      cancel()
      resolve(a)
    }
    waiters.get(agentId)?.({ error: 'another wait on this agent took its place' })
    waiters.set(agentId, done)
    const timer = $.clock.after(timeoutMs, () => done({ error: `no answer within ${Math.round(timeoutMs / 60_000)} min` }))
    cancel = () => timer.cancel()
  })
}

// Hidden from the model: listed for it and named by it at dispatch alike.
// An offer to resume one (`agentId` set) passes, so a wake can reach it.
export function registerAgentHooks(on: On): void {
  on('agent.offer', { agent: /^antler:pr-(?:reviewer|verifier)$/ }, async ($, e, next) => (e.agentId !== undefined ? next(e) : { isOffered: false }))

  // Every agent's end reaches here; only a waited-on one (or one about to be)
  // is anybody's business.
  on('turn.complete', async ($, e, next) => {
    if (e.agentId !== undefined) turnEnded(e.agentId, e.reason)
    return next(e)
  })
}

// Starts a fresh agent of `type` in `cwd`, which must be `ctx.gitDir`, the
// clone's git directory, with the filled prompt, records its gate context before waiting, and resolves
// on its answer. An error with an `agentId` is one that started and gave no
// answer in time (it may still run); one without never started. The gate refuses every call of a review agent whose
// context is not recorded yet, so the moment between its start and the
// record leaves no gap.
export async function spawnAndWait(
  $: EngineInterface,
  type: string,
  prompt: string,
  cwd: string,
  ctx: GateCtx,
  timeoutMs: number,
): Promise<{ agentId: string; reason: string } | { error: string; agentId?: string }> {
  // The gate's git rules hold for a command run in the clone's git directory,
  // nowhere else: in its working tree, `git grep x` or `git diff` with no
  // commit would read the person's working copy.
  if (!ctx.gitDir.startsWith('/')) return { error: `a review agent runs in its clone's git directory, and none is known for ${ctx.clone}` }
  if (cwd !== ctx.gitDir) return { error: `a review agent runs in its clone's git directory, ${ctx.gitDir}, not in ${cwd}` }
  let agentId: string
  try {
    const r = await $.agent.spawn({ subagentType: `${PLUGIN}:${type}`, prompt, description: isRole(type) ? TASK[type] : type, cwd })
    if (r.deny !== undefined) return { error: r.deny }
    if (r.agentId === undefined) return { error: 'the agent started with no id to wait on' }
    agentId = r.agentId
  } catch (e) {
    return { error: asText(e) }
  }
  try {
    await setReviewAgent($, agentId, ctx)
  } catch (e) {
    // Its calls are all refused without a context; it cannot review.
    return { error: `the gate could not record the agent: ${asText(e)}` }
  }
  const a = await waitFor($, agentId, timeoutMs)
  return 'error' in a ? { error: a.error, agentId } : { agentId, reason: a.reason }
}

// The model and effort an agent ran at, as the engine lists it: its last
// request's (what was sent, past any cap or fallback), else what it was set
// to. Undefined where the engine names no model; never throws, since only
// `status` reads it.
export async function ranOf($: EngineInterface, agentId: string): Promise<Ran | undefined> {
  try {
    const a = (await $.agent.list()).find((x) => x.id === agentId)
    const model = a?.lastRequest?.model ?? a?.model
    if (typeof model !== 'string' || model === '') return undefined
    const effort = a?.lastRequest?.effort ?? a?.effort
    return effort === undefined ? { model } : { model, effort: String(effort) }
  } catch {
    return undefined
  }
}

// Wakes an idle agent with a message (a rework) and resolves on the turn it
// starts. The wait is in place before the message goes, so a quick answer is
// not missed; an agent still mid-turn answers with that turn instead.
export async function wakeAndWait($: EngineInterface, agentId: string, text: string, timeoutMs: number): Promise<{ reason: string } | { error: string }> {
  early.delete(agentId)
  const answer = waitFor($, agentId, timeoutMs)
  let error: string | null = null
  try {
    const sent = await $.session.send({ to: { agentId }, text })
    if (!sent.isDelivered) error = sent.reason ?? 'the message was not delivered'
  } catch (e) {
    error = asText(e)
  }
  if (error !== null) {
    waiters.get(agentId)?.({ error })
    return { error }
  }
  return answer
}
