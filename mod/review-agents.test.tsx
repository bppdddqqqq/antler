import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface, On } from 'claude-code'

import { AGENT_TIMEOUT_MS, PLACEHOLDERS, REVIEWER, VERIFIER, fillPrompt, readPrompt, registerAgentHooks, registerAgents, spawnAndWait, wakeAndWait } from './review/agents'
import { readSettings } from './review/settings'
import type { GateCtx } from './types'

// The routine's two agent types and the waits on them. The hooks are driven
// on an engine faked here, as the engine would call them: the spawn answers at
// once with the agent's id, and its answer is a later `turn.complete`.

const CTX: GateCtx = { clone: '/work/web', gitDir: '/work/web/.git', readRoots: ['/state/acme'], writeDir: '/state/acme/prs/web-7/round-1', writeFiles: [] }

type Hook = ($: EngineInterface, e: unknown, next: (e: unknown) => Promise<unknown>) => Promise<unknown>
const hooksOf = () => {
  const hooks: { event: string; matcher: Record<string, unknown> | undefined; hook: Hook }[] = []
  const on = ((event: string, a: unknown, b?: unknown) => {
    hooks.push({ event, matcher: typeof a === 'function' ? undefined : (a as Record<string, unknown>), hook: (typeof a === 'function' ? a : b) as Hook })
    return { catch: () => undefined }
  }) as unknown as On
  return { on, hooks }
}

// A matcher as the engine reads one: each key a string to equal or a pattern to match.
const matches = (m: Record<string, unknown> | undefined, e: Record<string, unknown>) =>
  m === undefined || Object.entries(m).every(([k, v]) => (v instanceof RegExp ? v.test(String(e[k])) : v === e[k]))

let seq = 0
function agentWorld(o: { deny?: string; delivered?: boolean } = {}) {
  const cells = new Map<string, { value: unknown; version: number }>()
  const keyOf = (r: { plugin: string; key: string; id?: string }) => `${r.plugin}/${r.key}/${r.id ?? ''}`
  const spawns: Record<string, unknown>[] = []
  const sends: Record<string, unknown>[] = []
  const registered: Record<string, unknown>[] = []
  const reads: string[] = []
  let now = 0
  const timers: { at: number; fn: () => void; live: boolean }[] = []
  const $ = {
    state: {
      get: async (r: { plugin: string; key: string; id?: string }) => cells.get(keyOf(r)) ?? { value: undefined, version: 0 },
      set: async (r: { plugin: string; key: string; id?: string }, value: unknown, so?: { ifVersion?: number }) => {
        const cur = cells.get(keyOf(r)) ?? { value: undefined, version: 0 }
        if (so?.ifVersion !== undefined && so.ifVersion !== cur.version) return { isSet: false, version: cur.version }
        cells.set(keyOf(r), { value, version: cur.version + 1 })
        return { isSet: true, version: cur.version + 1 }
      },
    },
    clock: {
      now: async () => now,
      after: (ms: number, fn: () => void) => {
        const t = { at: now + ms, fn, live: true }
        timers.push(t)
        return { cancel: () => { t.live = false } }
      },
    },
    agent: {
      spawn: async (args: Record<string, unknown>) => {
        spawns.push(args)
        if (o.deny) return { deny: o.deny }
        seq += 1
        return { model: 'opus', agentId: `agent-${seq}` }
      },
      register: async (spec: Record<string, unknown>) => {
        registered.push(spec)
        return { agent: `antler:${spec.name}` }
      },
    },
    session: {
      send: async (args: Record<string, unknown>) => {
        sends.push(args)
        return o.delivered === false ? { isDelivered: false, reason: 'no such agent' } : { isDelivered: true }
      },
    },
    fs: {
      read: async (p: string) => {
        reads.push(p)
        return `template of ${p}`
      },
    },
    plugin: { root: '/plugins/antler' },
  } as unknown as EngineInterface
  const { on, hooks } = hooksOf()
  registerAgentHooks(on)
  const fire = async (event: string, e: Record<string, unknown>) => {
    const h = hooks.filter((x) => x.event === event && matches(x.matcher, e))
    if (h.length === 0) return 'no hook'
    return h[0].hook($, e, async (x) => x)
  }
  const flush = async () => {
    for (let k = 0; k < 50; k++) await Promise.resolve()
  }
  const advance = async (ms: number) => {
    const end = now + ms
    for (;;) {
      await flush()
      const due = timers.filter((t) => t.live && t.at <= end).sort((a, b) => a.at - b.at)[0]
      if (due === undefined) break
      now = due.at
      due.live = false
      due.fn()
    }
    now = end
    await flush()
  }
  const done = (agentId: string, reason = 'answer') => fire('turn.complete', { agentId, reason, answer: 'batch.json written: 0 findings', durationMs: 1, isAborted: reason === 'aborted', turnId: 't' })
  const agents = () => (cells.get('antler/reviewAgents/')?.value ?? {}) as Record<string, GateCtx>
  return { $, hooks, fire, flush, advance, done, spawns, sends, registered, reads, agents }
}

// Whether a promise has settled, without waiting on it.
const settledOf = <T,>(p: Promise<T>) => {
  const s: { done: boolean; value?: T } = { done: false }
  void p.then((v) => {
    s.done = true
    s.value = v
  })
  return s
}

describe('the review agents', () => {
  test('both agent types are hidden from the model', async () => {
    const w = agentWorld()
    for (const agent of [`antler:${REVIEWER}`, `antler:${VERIFIER}`]) {
      expect(await w.fire('agent.offer', { agent, description: 'x', source: 'plugin', provider: { plugin: 'antler', tier: 'user' } })).toEqual({ isOffered: false })
    }
    // Another type is not this hook's to decide.
    expect(await w.fire('agent.offer', { agent: 'Explore', description: 'x', source: 'built-in', provider: { plugin: 'engine', tier: 'core' } })).toBe('no hook')
    // An offer to resume one of them is let through, so a wake can reach it.
    const resume = { agent: `antler:${REVIEWER}`, description: 'x', source: 'plugin', provider: { plugin: 'antler', tier: 'user' }, agentId: 'agent-x' }
    expect(await w.fire('agent.offer', resume)).toEqual(resume)
  })

  test('registerAgents registers both types from the settings, read-only and without CLAUDE.md', async () => {
    const w = agentWorld()
    const s = readSettings({ reviewerModel: 'opus', reviewerEffort: 'xhigh', verifierModel: 'sonnet', verifierEffort: 'medium', reviewSkills: 'antler:reviewing-a-pull-request, org:conventions' })
    await registerAgents(w.$, s)
    expect(w.registered.map((r) => [r.name, r.model, r.effort])).toEqual([[REVIEWER, 'opus', 'xhigh'], [VERIFIER, 'sonnet', 'medium']])
    // The defaults: the session's own model, and no effort named at all.
    const d = agentWorld()
    await registerAgents(d.$, readSettings({}))
    expect(d.registered.map((r) => [r.name, r.model, 'effort' in r])).toEqual([[REVIEWER, 'inherit', false], [VERIFIER, 'inherit', false]])
    for (const r of w.registered) {
      expect(r.permissionMode).toBe('dontAsk')
      expect(r.omitClaudeMd).toBe(true)
      expect(r.skills).toEqual(['antler:reviewing-a-pull-request', 'org:conventions'])
      expect(r.tools).toEqual(expect.arrayContaining(['Read', 'Grep', 'Glob', 'Bash', 'Write', 'mcp__plugin_antler_antler__antler_pr_diff']))
      expect((r.tools as string[]).some((t) => t.startsWith('mcp__antler__'))).toBe(false)
      expect(typeof r.prompt).toBe('string')
      expect(typeof r.description).toBe('string')
    }
  })

  test('spawnAndWait resolves on that agent’s turn.complete and not another’s', async () => {
    const w = agentWorld()
    const p = spawnAndWait(w.$, REVIEWER, 'review it', '/work/web/.git', CTX, AGENT_TIMEOUT_MS)
    const s = settledOf(p)
    await w.flush()
    expect(w.spawns).toEqual([{ subagentType: `antler:${REVIEWER}`, prompt: 'review it', description: expect.any(String), cwd: '/work/web/.git' }])
    const id = Object.keys(w.agents())[0]
    // The gate knows the agent before it is waited on.
    expect(w.agents()).toEqual({ [id]: CTX })
    await w.done('some-other-agent')
    await w.flush()
    expect(s.done).toBe(false)
    await w.done(id)
    expect(await p).toEqual({ agentId: id, reason: 'answer' })
  })

  test('spawnAndWait times out', async () => {
    const w = agentWorld()
    const p = spawnAndWait(w.$, VERIFIER, 'verify it', '/work/web/.git', CTX, AGENT_TIMEOUT_MS)
    const s = settledOf(p)
    await w.advance(AGENT_TIMEOUT_MS - 1)
    expect(s.done).toBe(false)
    await w.advance(1)
    // Named, so the routine can let go of an agent that started and never answered.
    expect(await p).toEqual({ error: expect.stringContaining('45'), agentId: expect.any(String) })
    expect(AGENT_TIMEOUT_MS).toBe(45 * 60_000)
  })

  // In the clone's git directory, not its working tree: there a read with no
  // commit (`git grep x`, `git diff`) fails rather than reading the person's
  // working copy.
  test('spawnAndWait starts an agent only in its clone’s git directory', async () => {
    const w = agentWorld()
    for (const cwd of ['/work/other', '/work/web', '/work/web/src']) {
      expect(await spawnAndWait(w.$, REVIEWER, 'x', cwd, CTX, AGENT_TIMEOUT_MS)).toEqual({ error: expect.stringContaining('/work/web/.git') })
    }
    expect(await spawnAndWait(w.$, REVIEWER, 'x', '', { ...CTX, gitDir: '' }, AGENT_TIMEOUT_MS)).toEqual({ error: expect.any(String) })
    expect(w.spawns).toEqual([])
    expect(w.agents()).toEqual({})
  })

  test('spawnAndWait says why a spawn was refused', async () => {
    const w = agentWorld({ deny: 'past the depth cap' })
    expect(await spawnAndWait(w.$, REVIEWER, 'x', '/work/web/.git', CTX, AGENT_TIMEOUT_MS)).toEqual({ error: 'past the depth cap' })
    expect(w.agents()).toEqual({})
  })

  test('a turn that ends before its wait is still its answer', async () => {
    const w = agentWorld()
    // The engine's answer arrives while the gate's context is being written.
    const p = spawnAndWait(w.$, REVIEWER, 'x', '/work/web/.git', CTX, AGENT_TIMEOUT_MS)
    await Promise.resolve()
    await w.done(`agent-${seq}`, 'error')
    expect(await p).toEqual({ agentId: `agent-${seq}`, reason: 'error' })
  })

  test('wakeAndWait sends to the agent and resolves on its next turn', async () => {
    const w = agentWorld()
    const p = wakeAndWait(w.$, 'agent-old', 'Rework needed: x', AGENT_TIMEOUT_MS)
    const s = settledOf(p)
    await w.flush()
    expect(w.sends).toEqual([{ to: { agentId: 'agent-old' }, text: 'Rework needed: x' }])
    await w.done('agent-else')
    await w.flush()
    expect(s.done).toBe(false)
    await w.done('agent-old')
    expect(await p).toEqual({ reason: 'answer' })
  })

  test('wakeAndWait says when the message was not delivered, and times out', async () => {
    expect(await wakeAndWait(agentWorld({ delivered: false }).$, 'agent-gone', 'x', AGENT_TIMEOUT_MS)).toEqual({ error: 'no such agent' })
    const w = agentWorld()
    const p = wakeAndWait(w.$, 'agent-slow', 'x', 1000)
    await w.advance(1000)
    expect(await p).toEqual({ error: expect.any(String) })
  })

  test('fillPrompt fills every placeholder and leaves none', () => {
    const template = PLACEHOLDERS.map((p) => `${p}: {{${p}}}`).join('\n')
    const vars = Object.fromEntries(PLACEHOLDERS.map((p) => [p, `<${p}>`]))
    const out = fillPrompt(template, vars)
    expect(out).not.toContain('{{')
    expect(out).not.toContain('}}')
    for (const p of PLACEHOLDERS) expect(out).toContain(`${p}: <${p}>`)
    // A value is not read again as a template.
    expect(fillPrompt('{{repo}}', { repo: '{{me}}' })).toBe('{{me}}')
    // A placeholder with no value is an error, never left in the prompt.
    expect(() => fillPrompt('{{repo}} {{nope}}', { repo: 'r' })).toThrow('{{nope}}')
    expect(PLACEHOLDERS).toEqual(expect.arrayContaining(['repo', 'id', 'me', 'mode', 'round', 'roundDir', 'prDir', 'sharedDir', 'notesFile', 'head', 'base']))
  })

  test('readPrompt reads the prompt the plugin ships for each type', async () => {
    const w = agentWorld()
    expect(await readPrompt(w.$, REVIEWER)).toBe('template of /plugins/antler/mod/review/prompts/reviewer.md')
    expect(await readPrompt(w.$, VERIFIER)).toBe('template of /plugins/antler/mod/review/prompts/verifier.md')
  })
})
