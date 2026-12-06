import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface, On } from 'claude-code'

import { judge, memoryRoots, registerGate } from './review/gate'
import type { GateCtx } from './types'

// The gate holds the routine's reviewer and verifier to reading: `judge` is
// the rule on paths already resolved, `registerGate` the hooks that resolve
// them and judge only the agents the routine registered. The tool calls here
// are what a review agent's model would make.

const HOME = '/home/u'
const CLONE = '/work/web'
const ORG = `${HOME}/.local/state/antler/review/acme`
const ROUND = `${ORG}/prs/web-7/round-1`
const NOTES = `${ORG}/shared/notes/web-7.md`
const SKILL = `${HOME}/.claude/plugins/cache/antler/skills/reviewing-a-pull-request`
const MEMORY = `${HOME}/.claude/projects/-work-web/memory`
const CTX: GateCtx = { clone: CLONE, readRoots: [ORG, SKILL, MEMORY], writeDir: ROUND, writeFiles: [NOTES] }

const bash = (command: string) => judge('Bash', { command }, CTX)
const allowed = { allow: true }
const denied = { deny: expect.any(String) }

describe('judge', () => {
  test('a read-only git command, alone, is allowed', () => {
    for (const command of [
      'git show abc:src/a.ts',
      'git log --oneline abc..def',
      'git diff abc...def -- src/a.ts',
      "git grep -n 'foo bar' abc -- src",
      'git grep -n -e "x y" abc',
      'git merge-base abc def',
      "git rev-parse 'HEAD~2'",
      "git log --oneline 'HEAD~3..HEAD'",
      'git diff abc..def',
      'git ls-tree -r --name-only abc',
      'git cat-file -p abc:src/a.ts',
      "  git show   'abc^'  ",
      // A pattern or pathspec that starts with `/` reads nothing from disk.
      "git grep -n '/api/users' abc -- src",
      'git log -S/api --oneline abc..def',
      'git grep --files-with-matches -F -e x abc',
      'git grep -e foo abc -- src',
      // `=` only as a leading `--name=`; a quoted `=` is inert and passes.
      "git log --format='%H %s' -1 abc",
      'git diff --unified=3 a b',
      'git log --exclude=x a',
      "git grep -e 'a = b' abc",
    ]) expect({ command, v: bash(command) }).toEqual({ command, v: allowed })
  })

  // The agents run in the clone's git directory, where a read with no commit
  // fails ("must be run in a work tree"); the index is still there, and holds
  // what the person staged, so it is refused by name.
  test('a read of the index is denied', () => {
    for (const command of [
      'git diff --cached',
      'git diff --staged abc',
      'git diff --cach',
      'git grep --cached x',
      'git grep --ca x',
      'git grep -n --cached -e x',
      'git show :src/a.ts',
      "git show ':src/a.ts'",
      'git cat-file -p :0:src/a.ts',
      'git rev-parse :a.txt',
      'git diff abc -- :a.txt',
    ]) expect({ command, v: bash(command) }).toEqual({ command, v: denied })
    expect(bash('git diff --cached')).toEqual({ deny: expect.stringContaining('index') })
    // A revision before the colon reads a commit, and `:/text` names one by its message.
    for (const command of ['git show abc:src/a.ts', "git log --oneline -1 ':/fix the thing'", 'git diff --stat abc def', 'git log --oneline --stat abc']) {
      expect({ command, v: bash(command) }).toEqual({ command, v: allowed })
    }
  })

  test('anything else in Bash is denied', () => {
    for (const command of [
      'git checkout x',
      'git show x > f',
      'git -c a=b show',
      'rm -rf /',
      'antler pr comment 7 -m x',
      'git log | head',
      'git show abc; rm x',
      'git show abc && rm x',
      'git show abc & rm x',
      'git show $(whoami)',
      'git show `whoami`',
      'git show "$HOME"',
      'git show abc\nrm x',
      'git show < f',
      'GIT_DIR=/x git show abc',
      'git',
      '',
      // The shell would turn each of these into `--output=/tmp/x`.
      'git show --out"put"=/tmp/x abc',
      "git show --out'put'=/tmp/x abc",
      'git show --out\\put=/tmp/x abc',
      'git show --out{put,}=/tmp/x abc',
      'git show --out*=/tmp/x abc',
      // `gitRead`'s own refusals, taken from it.
      'git grep -nOecho x',
      'git grep --open=echo x',
      'git log --format=%G? -1 abc',
      'git diff --ext-diff abc def',
      // A file outside the repository, read by `diff --no-index` asked for or implied.
      'git diff --no-index /etc/passwd /dev/null',
      'git diff --no-i a b',
      'git diff /dev/null x',
      'git diff ~/.ssh/id_rsa x',
      'git diff ../../x y',
      'git grep -f /etc/passwd abc',
      'git grep --file=/etc/passwd abc',
      'git grep -f/etc/passwd abc',
      'git grep -nf pats abc',
      'git grep --fil=pats abc',
      'git grep --no-index x',
      'git show =ls',
      "git show 'unclosed",
      // Implicit `--no-index`: git normalises `..` lexically, so each of these
      // names a file outside the repository and prints it.
      'git diff ./../outside/a.txt ./../outside/b.txt',
      'git diff src/../../outside/a.txt src/../../outside/b.txt',
      'git diff inside.txt ./../outside/a.txt',
      'git log abc -- src/../../x',
      'git diff abc def -- -x/../../y',
      'git diff --no-index a b',
      // `--end-of-options` makes a `-`-named path of what reads as an option.
      'git diff --end-of-options src/a.txt -d/../../outside/a.txt',
      'git diff --end-of src/a.txt b',
      'git diff --relative=../x a b',
      // `-e` takes `--` as its pattern, so the `-f` after it is still grep's.
      'git grep -e -- -f /etc/passwd abc',
      'git grep -e -- -nf /etc/passwd abc',
      // zsh's equals expansion: `''=ls` is `/bin/ls`, read by implicit `--no-index`.
      "git diff src/a.txt ''=ls",
      'git diff a ""=ls',
      "git diff a ''''=ls",
      'git show x=y',
      "git log '--format'=x",
      'git log --format==ls',
      // Files git does not track, ignored ones (`.env`) included.
      'git grep --untracked --no-exclude-standard x',
      'git grep --untracked x',
      'git grep --no-exclude-standard x',
      'git grep --untr x',
      'git grep --no-exclude x',
      // Glob operators under zsh's EXTENDED_GLOB: `^` and a mid-word `~`.
      'git grep x ^nomatch',
      'git rev-parse HEAD~2',
      'git show abc^',
      // Anything around git, or git told to look elsewhere.
      'git show x || rm y',
      'git show x 2> f',
      '/usr/bin/git show x',
      'env git show x',
      'cd x',
      'git -C /x show y',
      'git --git-dir=x show y',
      'git --work-tree=x show y',
    ]) expect({ command, v: bash(command) }).toEqual({ command, v: denied })
  })

  test('Read, Grep and Glob reach the read roots and never the clone', () => {
    expect(judge('Read', { file_path: `${ROUND}/pr.json` }, CTX)).toEqual(allowed)
    expect(judge('Read', { file_path: `${ORG}/prs/web-7/history.jsonl` }, CTX)).toEqual(allowed)
    expect(judge('Read', { file_path: `${SKILL}/references/worked-examples.md` }, CTX)).toEqual(allowed)
    expect(judge('Read', { file_path: `${MEMORY}/MEMORY.md` }, CTX)).toEqual(allowed)
    // Review Focus 2: the working copy is not the pull request.
    expect(judge('Read', { file_path: `${CLONE}/src/a.ts` }, CTX)).toEqual(denied)
    expect(judge('Read', { file_path: '/etc/passwd' }, CTX)).toEqual(denied)
    expect(judge('Read', { file_path: `${ORG}x/secret` }, CTX)).toEqual(denied)
    expect(judge('Read', {}, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'x', path: ROUND }, CTX)).toEqual(allowed)
    expect(judge('Grep', { pattern: 'x', path: MEMORY, glob: '*.md' }, CTX)).toEqual(allowed)
    // No path is the agent's directory, which is the clone.
    expect(judge('Grep', { pattern: 'x' }, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'x', path: CLONE }, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'x', path: ROUND, glob: '../../*' }, CTX)).toEqual(denied)
    expect(judge('Glob', { pattern: '**/*.json', path: ORG }, CTX)).toEqual(allowed)
    expect(judge('Glob', { pattern: '**/*.ts' }, CTX)).toEqual(denied)
    expect(judge('Glob', { pattern: '/etc/*', path: ORG }, CTX)).toEqual(denied)
    expect(judge('Glob', { pattern: '../../**', path: ORG }, CTX)).toEqual(denied)
    expect(judge('Glob', { pattern: '~/**', path: ORG }, CTX)).toEqual(denied)
    // A brace alternation could carry what the checks above look for.
    expect(judge('Glob', { pattern: '{../../x,y}', path: ORG }, CTX)).toEqual(denied)
    expect(judge('Glob', { pattern: '*.json', path: `${ORG}/{a,b}` }, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'x', path: ROUND, glob: '{../*,y}' }, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'a{2}', path: ROUND }, CTX)).toEqual(denied)
    expect(judge('Grep', { pattern: 'x', path: `${ROUND}}` }, CTX)).toEqual(denied)
  })

  test('a context with no clone denies every call', () => {
    const ctx = { ...CTX, clone: '' }
    expect(judge('Read', { file_path: `${ROUND}/pr.json` }, ctx)).toEqual(denied)
    expect(judge('Bash', { command: 'git show abc:a' }, ctx)).toEqual(denied)
    expect(judge('Write', { file_path: `${ROUND}/batch.json`, content: '{}' }, ctx)).toEqual(denied)
    expect(judge('mcp__plugin_antler_antler__antler_pr', {}, ctx)).toEqual(denied)
    expect(judge('ToolSearch', {}, ctx)).toEqual(denied)
  })

  test('a read root inside the clone does not open the clone', () => {
    const ctx = { ...CTX, readRoots: [...CTX.readRoots, `${CLONE}/skills/x`] }
    expect(judge('Read', { file_path: `${CLONE}/skills/x/SKILL.md` }, ctx)).toEqual(denied)
  })

  test('Write reaches the round directory and the PR’s own notes, nothing else', () => {
    expect(judge('Write', { file_path: `${ROUND}/batch.json`, content: '{}' }, CTX)).toEqual(allowed)
    expect(judge('Write', { file_path: NOTES, content: 'x' }, CTX)).toEqual(allowed)
    expect(judge('Write', { file_path: `${ORG}/prs/web-8/round-1/batch.json`, content: '{}' }, CTX)).toEqual(denied)
    expect(judge('Write', { file_path: `${ORG}/shared/notes/web-8.md`, content: 'x' }, CTX)).toEqual(denied)
    expect(judge('Write', { file_path: `${ROUND}/deeper/batch.json`, content: '{}' }, CTX)).toEqual(denied)
    expect(judge('Write', { file_path: ROUND, content: '{}' }, CTX)).toEqual(denied)
    expect(judge('Write', { file_path: `${ORG}/state.json`, content: '{}' }, CTX)).toEqual(denied)
    expect(judge('Write', { file_path: `${CLONE}/src/a.ts`, content: '' }, CTX)).toEqual(denied)
    // No round directory: only the files named.
    expect(judge('Write', { file_path: `${ROUND}/batch.json`, content: '{}' }, { ...CTX, writeDir: '' })).toEqual(denied)
  })

  test('antler’s read tools pass; its writes and every other tool are denied', () => {
    for (const tool of ['mcp__plugin_antler_antler__antler_pr_diff', 'mcp__plugin_antler_antler__antler_pr_comments', 'mcp__plugin_antler_antler__antler_pr', 'ToolSearch']) {
      expect({ tool, v: judge(tool, {}, CTX) }).toEqual({ tool, v: allowed })
    }
    for (const tool of ['mcp__antler__pr_comment', 'mcp__antler__request_writes', 'mcp__plugin_antler_antler__antler_issue_attachment_get', 'mcp__plugin_antler_antler__antler_page_attachment_get', 'Edit', 'MultiEdit', 'NotebookEdit', 'WebFetch', 'WebSearch', 'Agent', 'Task', 'SendMessage']) {
      expect({ tool, v: judge(tool, {}, CTX) }).toEqual({ tool, v: denied })
    }
  })

  test('a deny names what is allowed', () => {
    const v = judge('Edit', { file_path: `${CLONE}/a.ts` }, CTX) as { deny: string }
    expect(v.deny).toContain('git show')
    expect(v.deny).toContain(ROUND)
    expect(v.deny).toContain(NOTES)
    expect((bash('git checkout x') as { deny: string }).deny).toContain('git checkout x')
    // `..` is refused in an option's value too, and says so.
    expect((bash('git diff --relative=../x a b') as { deny: string }).deny).toContain("option's value")
  })
})

test('memoryRoots names the memory folder of the clone and of each folder above it', () => {
  const roots = memoryRoots('/Users/p/work.d/my_repo', '/Users/p')
  expect(roots.slice(0, 2)).toEqual(['/Users/p/.claude/projects/-Users-p-work-d-my_repo/memory', '/Users/p/.claude/projects/-Users-p-work-d-my-repo/memory'])
  expect(roots).toContain('/Users/p/.claude/projects/-Users-p-work-d/memory')
  expect(roots).toContain('/Users/p/.claude/projects/-Users-p/memory')
  expect(roots).toContain('/Users/p/.claude/projects/-Users/memory')
  expect(new Set(roots).size).toBe(roots.length)
  expect(roots.every((r) => r.endsWith('/memory'))).toBe(true)
})

// The hooks, on an engine faked here: its state holds the routine's agents,
// its file system resolves a link, and, as the engine does before a loop's
// first request and at each call, it offers the tool to the agent's loop
// naming the agent's type.
type Hook = ($: EngineInterface, e: unknown, next: (e: unknown) => Promise<unknown>) => Promise<unknown>
const hooksOf = () => {
  const hooks: { event: string; matcher?: Record<string, unknown>; hook: Hook; onError?: Hook }[] = []
  const on = ((event: string, a: unknown, b?: unknown) => {
    const entry: (typeof hooks)[number] = { event, matcher: typeof a === 'function' ? undefined : (a as Record<string, unknown>), hook: (typeof a === 'function' ? a : b) as Hook }
    hooks.push(entry)
    return {
      catch: (h: Hook) => {
        entry.onError = h
      },
    }
  }) as unknown as On
  return { on, hooks }
}

const PASSED = { result: 'next ran' }

// A matcher as the engine reads one: a scalar by `===`, a RegExp against the
// value as a string (an absent key is the string `undefined`).
const matches = (m: Record<string, unknown> | undefined, e: Record<string, unknown>) =>
  m === undefined || Object.entries(m).every(([k, v]) => (v instanceof RegExp ? v.test(String(e[k])) : v === e[k]))

function gateWorld(o: { agents?: Record<string, GateCtx>; types?: Record<string, string>; links?: Record<string, string> } = {}) {
  const cells = new Map<string, { value: unknown; version: number }>()
  const keyOf = (r: { plugin: string; key: string; id?: string }) => `${r.plugin}/${r.key}/${r.id ?? ''}`
  if (o.agents) cells.set('antler/reviewAgents/', { value: o.agents, version: 1 })
  // What exists on disk: the round, the read roots, the clone's file and the
  // clone itself; a link resolves by its prefix.
  const files = [`${ROUND}/pr.json`, NOTES.replace(/\/[^/]+$/, ''), SKILL, MEMORY, `${CLONE}/src/a.ts`]
  const real = (p: string) => {
    for (const [from, to] of Object.entries(o.links ?? {})) if (p === from || p.startsWith(`${from}/`)) return to + p.slice(from.length)
    return p
  }
  const $ = {
    state: {
      get: async (r: { plugin: string; key: string; id?: string }) => cells.get(keyOf(r)) ?? { value: undefined, version: 0 },
      set: async (r: { plugin: string; key: string; id?: string }, value: unknown) => {
        const cur = cells.get(keyOf(r)) ?? { value: undefined, version: 0 }
        cells.set(keyOf(r), { value, version: cur.version + 1 })
        return { isSet: true, version: cur.version + 1 }
      },
    },
    fs: {
      stat: async (p: string, so?: { resolve?: boolean }) => {
        const r = real(p)
        if (r !== '/' && !files.some((f) => f === r || f.startsWith(`${r}/`))) throw new Error(`ENOENT: no such file or directory, stat '${p}'`)
        return { kind: files.includes(r) ? 'file' : 'directory', size: 0, mtimeMs: 0, isLink: r !== p, ...(so?.resolve ? { realPath: r } : {}) }
      },
    },
  } as unknown as EngineInterface
  const { on, hooks } = hooksOf()
  registerGate(on)
  const fire = async (event: string, e: Record<string, unknown>) => {
    const h = hooks.find((x) => x.event === event)
    if (!h) throw new Error(`no ${event} hook`)
    // Not matched: the engine goes on beneath, as the gate's next would.
    if (!matches(h.matcher, e)) return event === 'tool.check' ? { decision: 'ask' } : event === 'tool.offer' ? { isOffered: true } : PASSED
    let called = false
    const next = Object.defineProperty(async () => {
      called = true
      return event === 'tool.check' ? { decision: 'ask' } : event === 'tool.offer' ? { isOffered: true } : PASSED
    }, 'called', { get: () => called })
    try {
      return await h.hook($, e, next as never)
    } catch (err) {
      if (!h.onError) throw err
      return h.onError($, e, next as never)
    }
  }
  const offer = async (e: Record<string, unknown>) => {
    const agentId = e.agentId as string | undefined
    const subagentType = agentId === undefined ? undefined : o.types?.[agentId]
    return fire('tool.offer', { tool: e.tool, provider: { plugin: 'engine', tier: 'core' }, ...(agentId !== undefined ? { agentId, subagentType } : {}) })
  }
  return {
    $,
    fire,
    offer,
    call: async (e: Record<string, unknown>) => {
      await offer(e)
      return fire('tool.call', e)
    },
    check: async (e: Record<string, unknown>) => {
      await offer(e)
      return fire('tool.check', e)
    },
  }
}

describe('the gate’s hooks', () => {
  test('the main conversation’s calls never enter the gate', async () => {
    const w = gateWorld({ agents: { a1: CTX } })
    expect(await w.call({ tool: 'Bash', command: 'rm -rf /' })).toEqual(PASSED)
    expect(await w.check({ tool: 'Bash', input: { command: 'rm -rf /' } })).toEqual({ decision: 'ask' })
  })

  test('an agent not in reviewAgents is not judged', async () => {
    const w = gateWorld({ agents: { a1: CTX }, types: { a1: 'antler:pr-reviewer', x9: 'general-purpose' } })
    expect(await w.call({ tool: 'Bash', command: 'rm -rf /', agentId: 'x9' })).toEqual(PASSED)
    expect(await w.call({ tool: 'Bash', command: 'rm -rf /' })).toEqual(PASSED)
    expect(await w.check({ tool: 'Bash', input: { command: 'rm -rf /' }, agentId: 'x9' })).toEqual({ decision: 'ask' })
  })

  test('a registered agent is held to reading', async () => {
    const w = gateWorld({ agents: { a1: CTX }, types: { a1: 'antler:pr-reviewer' } })
    expect(await w.call({ tool: 'Bash', command: 'git show abc:src/a.ts', agentId: 'a1' })).toEqual(PASSED)
    expect(await w.call({ tool: 'Bash', command: 'git checkout x', agentId: 'a1' })).toEqual(denied)
    expect(await w.call({ tool: 'Read', file_path: `${ROUND}/pr.json`, agentId: 'a1' })).toEqual(PASSED)
    expect(await w.call({ tool: 'Read', file_path: `${CLONE}/src/a.ts`, agentId: 'a1' })).toEqual(denied)
    // A file not written yet is placed under the folder that holds it.
    expect(await w.call({ tool: 'Write', file_path: `${ROUND}/batch.json`, content: '{}', agentId: 'a1' })).toEqual(PASSED)
    expect(await w.call({ tool: 'Write', file_path: NOTES, content: 'x', agentId: 'a1' })).toEqual(PASSED)
    expect(await w.call({ tool: 'Write', file_path: `${ORG}/prs/web-8/round-1/batch.json`, content: '{}', agentId: 'a1' })).toEqual(denied)
    expect(await w.call({ tool: 'mcp__antler__pr_comment', id: '7', message: 'x', agentId: 'a1' })).toEqual(denied)
  })

  test('a clone that cannot be resolved denies every call', async () => {
    for (const clone of ['work/web', '/work/./web', '/work/../work/web']) {
      const w = gateWorld({ agents: { a1: { ...CTX, clone } }, types: { a1: 'antler:pr-reviewer' } })
      expect({ clone, v: await w.call({ tool: 'Read', file_path: `${ROUND}/pr.json`, agentId: 'a1' }) }).toEqual({ clone, v: denied })
      expect({ clone, v: await w.call({ tool: 'Read', file_path: `${CLONE}/src/a.ts`, agentId: 'a1' }) }).toEqual({ clone, v: denied })
      expect({ clone, v: await w.call({ tool: 'Bash', command: 'git show abc:a', agentId: 'a1' }) }).toEqual({ clone, v: denied })
    }
  })

  test('paths are judged where they land: a link into the clone is the clone', async () => {
    const w = gateWorld({ agents: { a1: CTX }, types: { a1: 'antler:pr-reviewer' }, links: { [`${ORG}/peek`]: CLONE } })
    expect(await w.call({ tool: 'Read', file_path: `${ORG}/peek/src/a.ts`, agentId: 'a1' })).toEqual(denied)
    expect(await w.call({ tool: 'Grep', pattern: 'x', path: `${ORG}/peek`, agentId: 'a1' })).toEqual(denied)
    // A relative path or a climb cannot be placed, so it is denied.
    expect(await w.call({ tool: 'Read', file_path: 'src/a.ts', agentId: 'a1' })).toEqual(denied)
    expect(await w.call({ tool: 'Read', file_path: `${ROUND}/../../web-8/x`, agentId: 'a1' })).toEqual(denied)
  })

  test('tool.check allows what the gate allows, so nothing asks, and denies the rest', async () => {
    const w = gateWorld({ agents: { a1: CTX }, types: { a1: 'antler:pr-verifier' } })
    expect(await w.check({ tool: 'Bash', input: { command: 'git show abc:a' }, agentId: 'a1' })).toEqual({ decision: 'allow', reason: expect.any(String) })
    expect(await w.check({ tool: 'Read', input: { file_path: `${ROUND}/pr.json` }, agentId: 'a1' })).toEqual({ decision: 'allow', reason: expect.any(String) })
    expect(await w.check({ tool: 'Bash', input: { command: 'git checkout x' }, agentId: 'a1' })).toEqual({ decision: 'deny', reason: expect.any(String) })
    expect(await w.check({ tool: 'Read', input: { file_path: `${CLONE}/src/a.ts` }, agentId: 'a1' })).toEqual({ decision: 'deny', reason: expect.any(String) })
    // An organisation's block on a tool stands.
    expect(await w.check({ tool: 'mcp__plugin_antler_antler__antler_pr', input: {}, agentId: 'a1', ceiling: 'deny' })).toEqual({ decision: 'ask' })
  })

  test('a review agent with no gate context yet is refused everything', async () => {
    const w = gateWorld({ agents: {}, types: { a2: 'antler:pr-reviewer', a3: 'antler:pr-verifier' } })
    expect(await w.call({ tool: 'Bash', command: 'git show abc:a', agentId: 'a2' })).toEqual(denied)
    expect(await w.check({ tool: 'Bash', input: { command: 'git show abc:a' }, agentId: 'a2' })).toEqual({ decision: 'deny', reason: expect.any(String) })
    expect(await w.call({ tool: 'Read', file_path: `${ROUND}/pr.json`, agentId: 'a3' })).toEqual(denied)
  })

  test('the offer is only noted: the gate changes no tool’s offer', async () => {
    const w = gateWorld({ agents: { a1: CTX }, types: { a1: 'antler:pr-reviewer', x9: 'general-purpose' } })
    expect(await w.offer({ tool: 'Edit', agentId: 'a1' })).toEqual({ isOffered: true })
    expect(await w.offer({ tool: 'Edit', agentId: 'x9' })).toEqual({ isOffered: true })
    expect(await w.offer({ tool: 'Edit' })).toEqual({ isOffered: true })
  })
})
