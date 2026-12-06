import type { EngineInterface } from 'claude-code'
import { describe, expect, test } from 'claude-code/testing'

import { holdInFlight, releaseInFlight } from './queue/model'
import { bash, start, world } from './queue/testkit'
import { hhmm, reviewLineText } from './review/line'
import { setNextTick } from './review/model'
import { markerPath, notesPath, prDir, sharedDir, statePath } from './review/paths'
import { prReviewRoutine } from './review/routine'
import {
  BASE, BATCH, CHAIN_ITEM, CLONE, H1, H2, H3, HERE, KEY, LATEST, ME, MEMORY, MIN, NOTHING, NOW, ORG, PR_ARGV, ROOT, S, SKILL, THREADS,
  entryOf, rig, round, row,
} from './review/testkit'
import { readSettings } from './review/settings'
import { tick } from './review/tick'
import type { GateCtx } from './types'

// One tick of the PR review routine, driven on the engine `review/testkit`
// fakes: antler answers the reads as a server would, git answers in the clone
// as a repository would, and an agent spawned writes its batch file to the
// fake disk and then ends its turn as the engine would raise it. Nothing
// reaches a network, a server or a real agent.

// A dry run made as the VPN drops: antler's own words, and every read from
// now on fails the same way.
const unreachable = (r: { server: { offline: boolean } }) => {
  r.server.offline = true
  return { out: 'antler: host unreachable: code.example. Is the VPN up?', exit: 3 }
}

// The routine's line as the person reads it.
const lineOf = async (e: EngineInterface) => {
  const v = await prReviewRoutine(e, S).line()
  return v === null ? null : reviewLineText(v, 500)
}

describe('one tick', () => {
  test('a waiting PR is reviewed, verified and queued as one chain in order', async (_$, on) => {
    const r = await rig(on)
    await tick(r.e, S, ORG)

    // A reviewer, then a verifier, each fresh and each in the clone.
    // Each in the clone's git directory, where a read with no commit fails.
    expect(r.spawns.map((s) => [s.role, s.cwd])).toEqual([['reviewer', `${CLONE}/.git`], ['verifier', `${CLONE}/.git`]])
    const [reviewer, verifier] = r.spawns
    expect(reviewer!.vars).toEqual({
      repo: 'web', id: '7', me: ME, org: ORG, mode: 'full', round: '1', roundDir: round(1), prDir: prDir(ROOT, ORG, 'web', '7'),
      sharedDir: sharedDir(ROOT, ORG), notesFile: notesPath(ROOT, ORG, 'web', '7'), memoryDirs: MEMORY, head: H1, base: BASE,
    })
    // The branches named by the PR, fetched into remote-tracking refs only.
    expect(r.gits.find((g) => g.argv[1] === 'fetch')).toEqual({
      argv: ['git', 'fetch', '--quiet', '--no-tags', 'origin', '+refs/heads/main:refs/remotes/origin/main', '+refs/heads/feature-7:refs/remotes/pr/7'],
      cwd: CLONE,
    })
    // The round's inputs, the cursor taken from the latest activity.
    expect(r.file(`${round(1)}/range.json`)).toEqual({ pr: '7', repo: 'web', head: H1, base: BASE, mode: 'full', cursor: LATEST, files: ['src/a.ts'], overlap: [] })
    expect(r.file(`${round(1)}/pr.json`)).toMatchObject({ id: 7, source: { commit: H1 } })
    expect(JSON.parse(r.disk[`${round(1)}/comments.json`]!)).toEqual(THREADS)
    expect(JSON.parse(r.disk[`${round(1)}/steps.json`]!)).toEqual([
      { entry: 0, finding: 'summary', role: 'summary' },
      { entry: 1, finding: 1, role: 'reply' },
      { entry: 2, finding: 0, role: 'inline' },
    ])

    // One chain: summary, reply, inline; checked against the head before any step goes.
    const queued = r.w.queue()
    expect(queued.length).toBe(1)
    const item = queued[0]!
    expect(item.origin).toEqual({ routine: 'pr-review', key: `${ORG}/web#7@1`, label: 'review #7 · 3' })
    expect(item.preflight).toEqual({ argv: PR_ARGV, field: 'source.commit', expect: H1 })
    expect(item.cwd).toBe(CLONE)
    expect(item.agent).toBeUndefined()
    expect(item.steps?.map((s) => s.stdin)).toEqual(['Looks mostly fine.', '❕[nit] y', '🚫[blocker] x'])
    expect(item.steps?.[1]?.argv).toEqual(expect.arrayContaining(['--reply', '41']))
    expect(item.steps?.[2]?.argv).toEqual(expect.arrayContaining(['--file', 'src/a.ts', '--line', '3', '--line-type', 'ADDED', '--blocker']))
    expect(item.steps?.[0]?.heldOnStrike).toBe(true)
    expect(item.steps?.[1]?.group).toBe(1)
    // Nothing was sent.
    expect(r.w.real).toEqual([])

    expect(r.entry()).toEqual({
      repo: 'web', id: '7', round: 1, cursor: LATEST, mode: 'full', agentId: reviewer!.agentId, failures: 0, reworks: 0, retries: 0,
      chain: { itemId: item.id, session: 'sess', status: 'waiting', head: H1, round: 1 },
    })
    expect(r.gits.filter((g) => g.argv[1] === 'update-ref')).toEqual([{ argv: ['git', 'update-ref', 'refs/pr-review/7', H1], cwd: CLONE }])
    expect(r.notices).toEqual([{ text: 'PR #7: 3 comments waiting (1 blocker)', title: 'PR review' }])
    // The reviewer stays gated for a rework; the verifier, done, is dropped.
    expect(await r.agents()).toEqual({
      [reviewer!.agentId]: {
        clone: CLONE,
        gitDir: `${CLONE}/.git`,
        readRoots: [prDir(ROOT, ORG, 'web', '7'), sharedDir(ROOT, ORG), MEMORY, SKILL],
        writeFiles: [`${round(1)}/batch.json`, notesPath(ROOT, ORG, 'web', '7')],
        writeDir: '',
      },
    })
    expect(verifier!.agentId in (await r.agents())).toBe(false)
    // The verifier could write its verified.json and nothing else: not the reviewer's batch.
    expect(verifier!.ctx).toEqual({ clone: CLONE, gitDir: `${CLONE}/.git`, readRoots: reviewer!.ctx!.readRoots, writeFiles: [`${round(1)}/verified.json`], writeDir: '' })
  })

  test('a head that moves after the reviewer discards the round and queues nothing', async (_$, on) => {
    const r = await rig(on, { agent: (role) => (role === 'reviewer' ? { then: () => { r.server.heads['7'] = H2 } } : {}) })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer'])
    expect(r.w.queue()).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(r.notices).toEqual([])
    expect(r.log()).toContain('moved')
  })

  // There git finds the working copy from the git directory the agents run
  // in, so a revision-less read would show them uncommitted work.
  test('a clone whose git config names a working tree runs no agent, and counts nothing', async (_$, on) => {
    const r = await rig(on, { workTree: CLONE })
    await tick(r.e, S, ORG)
    expect(r.spawns).toEqual([])
    expect(r.w.queue()).toEqual([])
    expect(r.entry()?.failures ?? 0).toBe(0)
    expect(r.entry()?.inflight).toBeUndefined()
    expect(r.log()).toContain('core.worktree')
  })

  // Before git 2.25 a plain clone's git directory answered `--show-toplevel`
  // with an empty line and exit 0, rather than exit 128: no working tree.
  test('an empty answer from the git directory is no working tree', async (_$, on) => {
    const r = await rig(on, { workTree: '' })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer', 'verifier'])
  })

  test('offline after the reviewer queues nothing and counts nothing', async (_$, on) => {
    const r = await rig(on, { agent: (role, n) => (role === 'reviewer' && n === 1 ? { then: () => { r.server.offline = true } } : {}) })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer'])
    expect(r.w.queue()).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(r.notices).toEqual([])
    expect(await lineOf(r.e)).toContain('offline')

    // The next tick that reaches the server starts over, in a round of its own.
    r.server.offline = false
    await tick(r.e, S, ORG)
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(r.entry()?.failures).toBe(0)
    expect(await lineOf(r.e)).not.toContain('offline')
  })

  test('a reload mid-review clears inflight and the next tick reviews again', async (_$, on) => {
    const r = await rig(on, { agent: (role, n) => (role === 'reviewer' && n === 1 ? { hold: true } : {}) })
    // The tick of the copy a reload replaced: the reload took its waiter with
    // it, so its reviewer's answer never reaches it, and it never goes on.
    void tick(r.e, S, ORG)
    await r.settle()
    const orphan = r.spawns[0]!
    expect(r.entry()?.inflight).toEqual({ head: H1, mode: 'full', startedAt: NOW, round: 1 })
    // While its round was live, the gate let the orphan write its batch.
    expect(await r.gateCall(orphan.agentId, 'Write', { file_path: `${round(1)}/batch.json`, content: '{}' })).toBe('allowed')

    // The reloaded copy's next tick.
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => [s.role, s.vars.round])).toEqual([['reviewer', '1'], ['reviewer', '2'], ['verifier', '2']])
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(r.entry()).toMatchObject({ failures: 0, round: 2, chain: { status: 'waiting', round: 2 } })
    expect(r.entry()?.inflight).toBeUndefined()
    expect(r.log()).toContain('not counted')

    // The orphan still runs, with no one to hear it: the gate no longer holds
    // it to its round, and refuses what it still tries to write there or in
    // the notes the next review is given.
    expect(Object.keys(await r.agents())).toEqual([r.spawns[1]!.agentId])
    for (const file_path of [`${round(1)}/batch.json`, notesPath(ROOT, ORG, 'web', '7')]) {
      expect(await r.gateCall(orphan.agentId, 'Write', { file_path, content: 'late' })).toEqual({ deny: expect.any(String) })
    }
  })

  test('a run that outlives the reload of its copy records nothing', async (_$, on) => {
    const r = await rig(on, { agent: (role, n) => (role === 'reviewer' && n === 1 ? { hold: true } : {}) })
    const stale = tick(r.e, S, ORG)
    await r.settle()
    await tick(r.e, S, ORG)
    // Should the stale run still be heard, its round is no longer anyone's.
    const before = r.entry()
    await r.release()
    await stale
    expect(r.spawns.length).toBe(3)
    expect(r.w.queue().length).toBe(1)
    expect(r.entry()).toEqual(before)
  })

  test('a reviewer that gives no answer in time counts once and loses its gate', async (_$, on) => {
    const r = await rig(on, { agent: (role) => (role === 'reviewer' ? { hold: true } : {}) })
    const t = tick(r.e, S, ORG)
    await r.settle()
    const slow = r.spawns[0]!
    expect(slow.agentId in (await r.agents())).toBe(true)
    await r.expire()
    await t
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    expect(r.entry()?.inflight).toBeUndefined()
    // It may still run: nothing of its round is its to write any more.
    expect(await r.agents()).toEqual({})
    expect(await r.gateCall(slow.agentId, 'Write', { file_path: `${round(1)}/batch.json`, content: 'late' })).toEqual({ deny: expect.any(String) })
  })

  test('two failures on a head skip it until a new push', async (_$, on) => {
    const r = await rig(on, { agent: (role, n) => (role === 'reviewer' && n <= 2 ? { batch: 'not a batch' } : {}) })
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    expect(r.entry()?.inflight).toBeUndefined()
    expect(r.notices).toEqual([])
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ failures: 2, failedHead: H1 })
    expect(r.notices).toEqual([{ text: 'PR #7: review failed twice, skipped until a new push', title: 'PR review' }])
    // Nothing more on that head, and the person is told once.
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer', 'reviewer'])
    expect(r.notices.length).toBe(1)
    expect(r.w.queue()).toEqual([])

    // A push starts it again.
    r.server.heads['7'] = H2
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer', 'reviewer', 'reviewer', 'verifier'])
    expect(r.w.queue().length).toBe(1)
    expect(r.entry()).toMatchObject({ failures: 0, chain: { head: H2 } })
  })

  test('a waiting chain whose head moved is withdrawn and reviewed as a delta from the decided head', async (_$, on) => {
    const r = await rig(on, {
      heads: { '7': H3 },
      ancestors: [[H1, H3]],
      queue: [CHAIN_ITEM(5, 2)],
      state: { prs: { [KEY]: entryOf({ round: 2, decidedHead: H1, cursor: LATEST, mode: 'full', agentId: 'agent-old', chain: { itemId: 5, session: 'sess', status: 'waiting', head: H2, round: 2 } }) } },
    })
    await tick(r.e, S, ORG)
    expect(r.toasts).toContain('review #7 withdrawn: the pull request moved')
    expect(r.w.store().some((i) => i.id === 5)).toBe(false)
    expect(r.gits.some((g) => g.argv.join(' ') === `git merge-base --is-ancestor ${H1} ${H3}`)).toBe(true)
    expect(r.spawns.map((s) => [s.role, s.vars.mode, s.vars.round])).toEqual([['reviewer', 'delta', '3'], ['verifier', 'delta', '3']])
    expect(r.file(`${round(3)}/range.json`)).toMatchObject({ mode: 'delta', head: H3, prevHead: H1, prevBase: BASE })
    expect(r.disk[`${round(3)}/interdiff.patch`]).toContain('+++ new.patch')
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@3`])
    expect(r.entry()).toMatchObject({ decidedHead: H1, mode: 'delta', round: 3, chain: { head: H3, round: 3, status: 'waiting' } })
    // The routine's own diffs (the files, both net patches, the overlap's)
    // run none of the person's diff drivers, textconv filters or colours.
    const diffs = r.gits.filter((g) => g.argv[1] === 'diff')
    expect(diffs.length).toBeGreaterThan(3)
    for (const g of diffs) expect({ argv: g.argv, flags: g.argv.slice(2, 5) }).toEqual({ argv: g.argv, flags: ['--no-ext-diff', '--no-textconv', '--no-color'] })
    expect(r.disk[`${round(3)}/old.patch`]).toBe(`diff ${BASE} ${H1}\n`)
  })

  test('a chain left by a closed session is queued again after a head check', async (_$, on) => {
    // Released by that session's stop() as it ended: it was waiting, never taken.
    const left = { prs: { [KEY]: entryOf({ round: 1, cursor: LATEST, mode: 'full', agentId: 'agent-old', chain: { itemId: 3, session: 'closed', status: 'waiting', head: H1, round: 1, released: true } }) } }
    const disk = { [`${round(1)}/verified.json`]: JSON.stringify(BATCH), [`${round(1)}/pr.json`]: JSON.stringify({ id: 7, title: 'Fix the thing' }) }
    const r = await rig(on, { state: left, disk })
    await tick(r.e, S, ORG)
    // From verified.json, with no agent: the person decides what was already verified.
    expect(r.spawns).toEqual([])
    expect(r.antlerReads).toContainEqual(PR_ARGV)
    const queued = r.w.queue()
    expect(queued.map((i) => [i.origin?.key, i.steps?.length])).toEqual([[`${ORG}/web#7@1`, 3]])
    expect(r.entry()?.chain).toEqual({ itemId: queued[0]!.id, session: 'sess', status: 'waiting', head: H1, round: 1 })
    expect(r.notices).toEqual([{ text: 'PR #7: 3 comments waiting (1 blocker)', title: 'PR review' }])

    // Its head moved since: the old chain is dropped and the PR reviewed afresh.
    const m = await rig(on, { state: left, disk, heads: { '7': H2 } })
    await tick(m.e, S, ORG)
    expect(m.spawns.map((s) => [s.role, s.vars.head])).toEqual([['reviewer', H2], ['verifier', H2]])
    expect(m.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@2`])
    expect(m.entry()?.chain).toMatchObject({ session: 'sess', head: H2, round: 2 })
  })

  test('an approved chain is not withdrawn by a moved head', async (_$, on) => {
    const waiting = { prs: { [KEY]: entryOf({ round: 2, decidedHead: H1, cursor: LATEST, mode: 'full', chain: { itemId: 5, session: 'sess', status: 'waiting' as const, head: H2, round: 2 } }) } }
    const r = await rig(on, { heads: { '7': H3 }, ancestors: [[H1, H3]], queue: [CHAIN_ITEM(5, 2, { status: 'approved' })], state: waiting })
    await tick(r.e, S, ORG)
    // The tick ran, and the chain the person approved stayed theirs, unread and untouched.
    expect(r.antlerReads[0]?.slice(0, 2)).toEqual(['antler', 'status'])
    expect(r.w.store().map((i) => [i.id, i.status])).toEqual([[5, 'approved']])
    expect(r.toasts.some((t) => t.includes('withdrawn'))).toBe(false)
    expect(r.entry()?.chain).toEqual(waiting.prs[KEY]!.chain)
    expect(r.spawns).toEqual([])

    // A press under way holds it too: of the press and the withdrawal, the press won.
    const p = await rig(on, { heads: { '7': H3 }, ancestors: [[H1, H3]], queue: [CHAIN_ITEM(5, 2)], state: waiting })
    holdInFlight([5])
    try {
      await tick(p.e, S, ORG)
    } finally {
      releaseInFlight([5])
    }
    // The head was read and found moved, and the withdrawal lost to the press.
    expect(p.antlerReads).toContainEqual(PR_ARGV)
    expect(p.w.store().map((i) => [i.id, i.status])).toEqual([[5, 'waiting']])
    expect(p.entry()?.chain).toEqual(waiting.prs[KEY]!.chain)
    expect(p.spawns).toEqual([])
  })

  test('review <repo> <id> ignores the quiet threshold', async (_$, on) => {
    const r = await rig(on, { rows: [row('web', '7', { quietMs: MIN })] })
    await tick(r.e, S, ORG)
    expect(r.spawns).toEqual([])
    await tick(r.e, S, ORG, { repo: 'web', id: '7' })
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer', 'verifier'])
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@1`])
  })

  test('a repo with no clone is skipped and said so in status', async (_$, on) => {
    const r = await rig(on, { rows: [row('other', '9', { sinceMs: MIN }), row('web', '7')], heads: { '9': H2 }, repos: { '9': 'other' } })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => [s.role, s.vars.repo])).toEqual([['reviewer', 'web'], ['verifier', 'web']])
    // In web's clone, or in its git directory (whether it has a working tree): none for the other.
    expect(r.gits.every((g) => g.cwd === CLONE || g.cwd === `${CLONE}/.git`)).toBe(true)
    // Its head is read only to log the skip once per head; nothing else of it.
    expect(r.antlerReads.filter((a) => a.includes('9'))).toEqual([['antler', 'pr', '9', '--repo', 'other', '--for', ORG, '--json']])
    expect(r.log()).toMatch(/other #9.*no clone/)
    const said = await prReviewRoutine(r.e, S).status()
    expect(said).toMatch(/other #9.*no clone/)
    expect(said).toContain('web #7')
  })

  // `on`'s answer names the setting to add once, for every repository with no
  // clone set; `status` keeps each pull request's own reason, as does a clone
  // that is set but cannot be used.
  test('on’s plan puts the pull requests with no clone set in one line naming the setting to add; status keeps each', async (_$, on) => {
    const s = readSettings({ reviewClones: `web=${CLONE},api=/nowhere` })
    const r = await rig(on, {
      rows: [row('web', '7'), row('other', '9'), row('api', '3'), row('docs', '4'), row('other', '10')],
      heads: { '9': H2, '3': H3, '4': H2, '10': H2 },
      repos: { '9': 'other', '3': 'api', '4': 'docs', '10': 'other' },
    })
    expect((await prReviewRoutine(r.e, s).plan!()).split('\n')).toEqual([
      `PR review for ${ORG}: pull requests waiting on you, quiet for 15 min.`,
      '- web #7 Fix the thing: would review (full)',
      '- api #3 Fix the thing: skipped, the clone of api, /nowhere, is not there',
      '- other #9, docs #4, other #10: skipped, as no clone is set. Add other=<path>,docs=<path> to the "PR review: clones" option to review them.',
    ])
    const status = await prReviewRoutine(r.e, s).status()
    expect(status).toContain('- other #9 Fix the thing: skipped, no clone of other is set: add other=<path> to the review clones setting')
    expect(status).toContain('- other #10 Fix the thing: skipped, no clone of other is set')
    expect(status).toContain('- docs #4 Fix the thing: skipped, no clone of docs is set')
    expect(status).not.toContain('PR review: clones')
  })

  // `on` in a clone records it in the marker: its repository is reviewed from
  // there when the clone setting names none for it. One the setting names is
  // the person's deliberate choice (a clone kept apart from their work), and wins.
  test('the clone on was turned on in reviews its repository where the setting names none', async (_$, on) => {
    for (const [s, from] of [[readSettings({}), CLONE], [readSettings({ reviewClones: `web=${HERE}` }), HERE]] as const) {
      const r = await rig(on)
      const m = JSON.parse(r.disk[markerPath(ROOT)]!) as Record<string, unknown>
      r.disk[markerPath(ROOT)] = JSON.stringify({ ...m, repo: 'web', clone: CLONE })
      // What `on` answers its first run will do, and what status says next.
      const plan = await prReviewRoutine(r.e, s).plan!()
      expect(plan).toContain('web #7')
      expect(plan).not.toContain('no clone')
      await prReviewRoutine(r.e, s).run()
      expect(r.spawns.map((x) => [x.role, x.cwd])).toEqual([['reviewer', `${from}/.git`], ['verifier', `${from}/.git`]])
      expect(r.w.queue().map((i) => i.cwd)).toEqual([from])
      expect(await prReviewRoutine(r.e, s).status()).not.toContain('no clone')
    }
  })

  test('fetch never runs checkout and the working copy is never read', async (_$, on) => {
    const r = await rig(on, {
      heads: { '7': H3 },
      ancestors: [[H1, H3]],
      state: { prs: { [KEY]: entryOf({ round: 1, decidedHead: H1, cursor: LATEST, mode: 'full' }) } },
    })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.vars.mode)).toEqual(['delta', 'delta'])
    expect(r.gits.length).toBeGreaterThan(0)
    for (const g of r.gits) {
      expect(['fetch', 'rev-parse', 'merge-base', 'diff', 'update-ref']).toContain(g.argv[1])
      for (const word of ['checkout', 'reset', 'switch', 'stash', 'clean', 'pull', 'merge', 'rebase']) expect(g.argv).not.toContain(word)
    }
    for (const g of r.gits.filter((x) => x.argv[1] === 'fetch')) {
      expect(g.argv.slice(0, 5)).toEqual(['git', 'fetch', '--quiet', '--no-tags', 'origin'])
      for (const spec of g.argv.slice(5)) expect(spec).toMatch(/^\+refs\/heads\/[^:]+:refs\/remotes\//)
    }
    expect(r.reads.filter((p) => p === CLONE || p.startsWith(`${CLONE}/`))).toEqual([])
    expect(r.writes.filter((p) => p === CLONE || p.startsWith(`${CLONE}/`))).toEqual([])
  })
})

describe('who the person is', () => {
  // whoami prints every row and then exits 1 over a failed one; the code row
  // is the only one a tick needs, so a tracker that is down stops nothing.
  test('a failed whoami row on another role still reviews, as the code row’s login', async (_$, on) => {
    const r = await rig(on)
    r.server.whoamiFails = 'issues'
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => [s.role, s.vars.me])).toEqual([['reviewer', ME], ['verifier', ME]])
  })

  test('a failed code row stops the tick before any review', async (_$, on) => {
    const r = await rig(on)
    r.server.whoamiFails = 'code'
    await tick(r.e, S, ORG).catch(() => undefined)
    expect(r.spawns).toEqual([])
    expect(r.w.store()).toEqual([])
    expect(r.log()).toContain('antler whoami failed: HTTP 500 from code.example: down')
  })
})

describe('a state that cannot be read', () => {
  test('stops the tick, is said on the line and in the log, and is never overwritten', async (_$, on) => {
    const r = await rig(on)
    const broken = '{"prs": {"web#7": {"repo": "web", "id"'
    r.disk[statePath(ROOT, ORG)] = broken
    await expect(tick(r.e, S, ORG)).rejects.toThrow('not valid JSON')
    expect(r.disk[statePath(ROOT, ORG)]).toBe(broken)
    expect(r.spawns).toEqual([])
    expect(r.w.store()).toEqual([])
    expect(r.log()).toContain('the tick stopped')
    expect(await lineOf(r.e)).toContain('stopped')
  })
})

describe('what a tick queues', () => {
  test('a review with nothing to raise is decided at once', async (_$, on) => {
    const r = await rig(on, { agent: (role) => (role === 'verifier' ? { batch: NOTHING } : {}) })
    await tick(r.e, S, ORG)
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toMatchObject({ decidedHead: H1, round: 1, failures: 0 })
    expect(r.entry()?.chain).toBeUndefined()
    expect(r.notices).toEqual([{ text: 'PR #7: reviewed, nothing to raise', title: 'PR review' }])
    expect(r.gits.some((g) => g.argv.join(' ') === `git update-ref refs/pr-review/7 ${H1}`)).toBe(true)
  })

  test('a refused anchor goes back for rework and the rest are queued', async (_$, on) => {
    const r = await rig(on, { previewFor: (argv) => (argv.includes('--file') ? { out: 'antler: error: line 3 of src/a.ts is not in the diff', exit: 1 } : undefined) })
    await tick(r.e, S, ORG)
    const item = r.w.queue()[0]!
    expect(item.steps?.map((s) => [s.entry, s.stdin])).toEqual([[0, 'Looks mostly fine.'], [1, '❕[nit] y']])
    expect(r.file(`${round(1)}/rework.json`)).toEqual({
      head: H1, round: 1, items: [{ finding: 0, reason: expect.stringContaining('not in the diff'), why: 'refused' }],
    })
    // The reviewer's mistake on the right version: one failure on the head.
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1, chain: { itemId: item.id, status: 'waiting' } })
    expect(r.notices).toEqual([{ text: 'PR #7: 2 comments waiting (0 blockers)', title: 'PR review' }])
  })

  test('a refused reply takes the resolve that belongs to it', async (_$, on) => {
    const resolving = { ...BATCH, findings: [BATCH.findings[0], { ...BATCH.findings[1], resolve: true }] }
    const r = await rig(on, {
      agent: () => ({ batch: resolving }),
      previewFor: (argv) => (argv.includes('--reply') ? { out: 'antler: error: the thread is resolved', exit: 1 } : undefined),
    })
    await tick(r.e, S, ORG)
    const queued = r.w.queue()
    expect(queued.length).toBe(1)
    expect(queued[0]!.steps?.map((s) => s.stdin)).toEqual(['Looks mostly fine.', '🚫[blocker] x'])
    expect(queued[0]!.steps?.some((s) => s.argv.includes('resolve'))).toBe(false)
    expect(JSON.parse(r.disk[`${round(1)}/steps.json`]!)).toEqual([
      { entry: 0, finding: 'summary', role: 'summary' },
      { entry: 1, finding: 0, role: 'inline' },
    ])
    expect(r.file(`${round(1)}/rework.json`)).toMatchObject({ items: [{ finding: 1, reason: expect.stringContaining('resolved') }] })
    expect(r.entry()?.chain?.itemId).toBe(queued[0]!.id)
  })

  test('a dry run that cannot reach the server queues nothing and counts nothing', async (_$, on) => {
    // The VPN drops as the last step's dry run goes: the head, read again, fails too.
    const r = await rig(on, { previewFor: (argv) => (argv.includes('--file') ? unreachable(r) : undefined) })
    await tick(r.e, S, ORG)
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(r.notices).toEqual([])
    expect(await lineOf(r.e)).toContain('offline')
  })

  // antler's refusals as the real code renders them (write_pr_comment.go,
  // explainAnchorRefusal): every changed path, the anchorable line numbers,
  // the PR's own number. Read for offline, these once stopped every tick.
  test('a refusal is the reviewer’s whatever its paths and numbers spell, once the head reads unchanged', async (_$, on) => {
    for (const out of [
      "\n'src/a.ts' is not in the diff of PR #7. Files that are:\n\n  src/net/TlsConfig.java\n  web/ProxyController.kt\n  src/auth/CertificateStore.java\n  src/api/ForbiddenHandler.ts\nantler: nothing was posted.\n",
      "\nline 3 of 'src/a.ts' is not in this diff.\n  lines in the diff: 401, 402, 403\n  see them in context with:  antler pr diff 403 --file src/a.ts\nantler: nothing was posted.\n",
    ]) {
      const r = await rig(on, { previewFor: (argv) => (argv.includes('--file') ? { out, exit: 1 } : undefined) })
      await tick(r.e, S, ORG)
      const item = r.w.queue()[0]!
      expect(item.steps?.map((s) => s.stdin)).toEqual(['Looks mostly fine.', '❕[nit] y'])
      // The strip counts the comments queued, not those the batch held.
      expect(item.origin?.label).toBe('review #7 · 2')
      expect(r.file(`${round(1)}/rework.json`)).toMatchObject({ items: [{ finding: 0, why: 'refused', reason: expect.stringContaining('nothing was posted') }] })
      expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1, chain: { itemId: item.id, status: 'waiting' } })
      expect(await lineOf(r.e)).not.toContain('offline')
      expect(r.log()).not.toContain('offline')
    }
  })

  test('a dry run refused as the pull request moves withdraws the chain and counts nothing', async (_$, on) => {
    const r = await rig(on, {
      previewFor: (argv) => {
        if (!argv.includes('--file')) return undefined
        r.server.heads['7'] = H2
        return { out: "\nline 3 of 'src/a.ts' is not in this diff.\n  lines in the diff: 9\nantler: nothing was posted.\n", exit: 1 }
      },
    })
    await tick(r.e, S, ORG)
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(r.disk[`${round(1)}/rework.json`]).toBeUndefined()
    expect(r.notices).toEqual([])
    expect(r.log()).toContain('moved')
    expect(await lineOf(r.e)).not.toContain('offline')
  })

  // `stop` withdraws and marks what the queue holds when the role leaves; a
  // chain that reaches the queue after that was left waiting in a session
  // that no longer holds the role, beside the review the next one makes.
  test('a chain queued as the role leaves is withdrawn and released for the next orchestrator', async (_$, on) => {
    const takeOver = () => {
      r.disk[markerPath(ROOT)] = JSON.stringify({ session: 'other', name: 'x', org: ORG, startedAt: NOW, heartbeatAt: NOW })
    }
    const r = await rig(on, { previewFor: (argv) => (argv.includes('--file') ? (takeOver(), undefined) : undefined) })
    await setNextTick(r.e, NOW + 15 * MIN)
    await tick(r.e, S, ORG)
    expect(r.w.store()).toEqual([])
    expect(r.entry()?.chain).toMatchObject({ session: 'sess', status: 'waiting', head: H1, round: 1, released: true })
    expect(r.entry()?.chain?.taken).toBeUndefined()
    expect(r.notices).toEqual([])
    expect(r.log()).toContain('left this session')
    // Said where the person is, with no next tick: none comes in this session.
    expect(r.transcript.slice(-2)).toEqual([
      'PR review: web #7: PR review left this session, so nothing was queued',
      'PR review: pass stopped after 1 of 1, as PR review left this session.',
    ])

    // The next orchestrator queues it again; this session no longer has it.
    const b = await rig(on, { session: 'other', disk: { ...r.disk } })
    await tick(b.e, S, ORG)
    expect(b.spawns).toEqual([])
    expect(b.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@1`])
  })

  test('a chain the person took as the role left is marked theirs, never queued again elsewhere', async (_$, on) => {
    const r = await rig(on, {
      previewFor: (argv) => {
        if (argv.includes('--file')) r.disk[markerPath(ROOT)] = JSON.stringify({ session: 'other', name: 'x', org: ORG, startedAt: NOW, heartbeatAt: NOW })
        return undefined
      },
    })
    // A press holds every id the chain could take: the withdrawal loses.
    const ids = [1, 2, 3, 4, 5, 6]
    holdInFlight(ids)
    try {
      await tick(r.e, S, ORG)
    } finally {
      releaseInFlight(ids)
    }
    expect(r.w.queue().length).toBe(1)
    expect(r.entry()?.chain).toMatchObject({ itemId: r.w.queue()[0]!.id, session: 'sess', status: 'waiting', taken: true })
  })

  // The head's second failure, with its chain still waiting on the person:
  // nothing is skipped until a push yet, since deciding that chain starts the
  // count again, so it is not said.
  test('a refusal that is the head’s second failure does not say it is skipped while its chain waits', async (_$, on) => {
    let refusing = false
    const r = await rig(on, {
      agent: (role, n) => (role === 'reviewer' && n === 1 ? { batch: null } : {}),
      previewFor: (argv) => (refusing && argv.includes('--file') ? { out: "\nline 3 of 'src/a.ts' is not in this diff.\nantler: nothing was posted.\n", exit: 1 } : undefined),
    })
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ failures: 1, failedHead: H1 })
    refusing = true
    await tick(r.e, S, ORG)
    expect(r.entry()).toMatchObject({ failures: 2, failedHead: H1, chain: { status: 'waiting' } })
    expect(r.notices.filter((n) => n.text.includes('failed twice'))).toEqual([])
  })

  test('a chain is queued only while this session holds the role', async (_$, on) => {
    const r = await rig(on, { agent: (role) => (role === 'verifier' ? { then: () => { r.disk[markerPath(ROOT)] = JSON.stringify({ session: 'other', name: 'x', org: ORG, startedAt: 0, heartbeatAt: NOW }) } } : {}) })
    await tick(r.e, S, ORG)
    expect(r.spawns.map((s) => s.role)).toEqual(['reviewer', 'verifier'])
    expect(r.w.store()).toEqual([])
    expect(r.entry()?.chain).toBeUndefined()
    expect(r.entry()?.failures).toBe(0)
  })
})

// The skills preloaded into the agents are named as the session lists them:
// `<plugin>:<skill>` for a plugin's, a bare name for one of the person's own
// (`~/.claude/skills/<name>`). The gate lets the agents read each one's folder.
describe('the skills’ folders', () => {
  const HOME_SKILLS = '/home/u/.claude/skills'
  test('a plugin’s skill is placed in the checkout, a bare name among the person’s own, and one not placed is logged', async (_$, on) => {
    const s = readSettings({ reviewClones: `web=${CLONE}`, reviewSkills: 'antler:reviewing-a-pull-request,acme:acme,lonely,ghost:nothing' })
    const r = await rig(on, {
      disk: {
        '/plugins/antler/plugins/acme/skills/acme/SKILL.md': 'x',
        [`${HOME_SKILLS}/lonely/SKILL.md`]: 'x',
        // antler's own folder holds no skill of that name to be mistaken for it.
        '/plugins/antler/skills/lonely/SKILL.md': 'x',
      },
    })
    await tick(r.e, s, ORG)
    const roots = r.spawns[0]!.ctx!.readRoots
    expect(roots).toEqual(expect.arrayContaining([SKILL, '/plugins/antler/plugins/acme/skills/acme', `${HOME_SKILLS}/lonely`]))
    expect(roots).not.toContain('/plugins/antler/skills/lonely')
    expect(r.log()).toContain('ghost:nothing')
    expect(r.log()).not.toContain('lonely')
  })

  test('installed from the plugin cache, another plugin’s skill is found under any marketplace', async (_$, on) => {
    const cache = '/home/u/.claude/plugins/cache'
    const root = `${cache}/mkt/antler/2.28.0`
    const s = readSettings({ reviewClones: `web=${CLONE}`, reviewSkills: 'antler:reviewing-a-pull-request,acme:acme' })
    const r = await rig(on, {
      disk: {
        [`${root}/skills/reviewing-a-pull-request/SKILL.md`]: 'x',
        [`${cache}/other-mkt/acme/1.0.0/skills/acme/SKILL.md`]: 'x',
      },
    })
    ;(r.e.plugin as { root: string }).root = root
    r.disk[`${root}/mod/review/prompts/reviewer.md`] = r.disk['/plugins/antler/mod/review/prompts/reviewer.md']!
    r.disk[`${root}/mod/review/prompts/verifier.md`] = r.disk['/plugins/antler/mod/review/prompts/verifier.md']!
    await tick(r.e, s, ORG)
    expect(r.spawns[0]!.ctx!.readRoots).toEqual(expect.arrayContaining([`${root}/skills/reviewing-a-pull-request`, `${cache}/other-mkt/acme/1.0.0/skills/acme`]))
    expect(r.log()).not.toContain('could not be placed')
  })
})

describe('the failure rules', () => {
  test('git that cannot reach the server stops the tick and changes nothing', async (_$, on) => {
    const r = await rig(on)
    r.server.gitOffline = () => true
    await tick(r.e, S, ORG)
    expect(r.spawns).toEqual([])
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toBeUndefined()
    expect(await lineOf(r.e)).toContain('offline')
    expect(r.log()).toContain('offline')
  })

  test('an offline tick leaves overlap.json as it was', async (_$, on) => {
    const kept = JSON.stringify({ updatedAt: 'earlier', overlaps: { 'web#7': [{ pr: '8', title: 'other', sharedFiles: ['src/a.ts'] }] } })
    const r = await rig(on, { heads: { '8': H2 }, disk: { [`${sharedDir(ROOT, ORG)}/overlap.json`]: kept } })
    // The PR's own fetch goes through; the fetch of every open PR does not.
    r.server.gitOffline = (specs) => specs.some((x) => x.endsWith('refs/remotes/pr/8'))
    await tick(r.e, S, ORG)
    expect(r.disk[`${sharedDir(ROOT, ORG)}/overlap.json`]).toBe(kept)
    expect(r.spawns).toEqual([])
    expect(r.w.store()).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(await lineOf(r.e)).toContain('offline')
  })

  test('the tick’s own problem stops it and counts against no pull request', async (_$, on) => {
    // No reviewer prompt file: an install problem, not the pull request's.
    const r = await rig(on)
    delete r.disk['/plugins/antler/mod/review/prompts/reviewer.md']
    await expect(tick(r.e, S, ORG)).rejects.toThrow('ENOENT')
    expect(r.spawns).toEqual([])
    expect(r.entry()).toEqual(entryOf({}))
    expect(r.log()).toContain('the tick stopped')
    expect(await lineOf(r.e)).toContain('stopped')

    // A prompt with a placeholder nobody fills.
    const g = await rig(on)
    g.disk['/plugins/antler/mod/review/prompts/reviewer.md'] = 'review {{nope}}'
    await expect(tick(g.e, S, ORG)).rejects.toThrow('{{nope}}')
    expect(g.entry()).toEqual(entryOf({}))

    // An agent the engine would not start.
    const d = await rig(on, { agent: () => ({ deny: 'no such agent type' }) })
    await expect(tick(d.e, S, ORG)).rejects.toThrow('no such agent type')
    expect(d.entry()).toEqual(entryOf({}))
  })

  test('a chain whose record fails leaves the queue, and the next tick queues one', async (_$, on) => {
    let refuse = true
    const r = await rig(on, { failWrite: (path, text) => refuse && path === statePath(ROOT, ORG) && text.includes('"chain"') })
    await expect(tick(r.e, S, ORG)).rejects.toThrow('EIO')
    expect(r.w.store()).toEqual([])
    expect(r.entry()?.chain).toBeUndefined()
    expect(r.entry()?.inflight).toBeUndefined()
    expect(r.log()).toContain('was withdrawn')
    refuse = false
    await tick(r.e, S, ORG)
    expect(r.w.queue().length).toBe(1)
    expect(r.entry()?.chain?.itemId).toBe(r.w.queue()[0]!.id)
  })

  test('an offline dry run on a chain the person already took records it as theirs', async (_$, on) => {
    const r = await rig(on, { previewFor: (argv) => (argv.includes('--file') ? unreachable(r) : undefined) })
    // A press holds every id the chain could take: the withdrawal loses.
    const ids = [1, 2, 3, 4, 5, 6]
    holdInFlight(ids)
    try {
      await tick(r.e, S, ORG)
    } finally {
      releaseInFlight(ids)
    }
    const queued = r.w.queue()
    expect(queued.length).toBe(1)
    expect(r.entry()?.chain).toMatchObject({ itemId: queued[0]!.id, status: 'waiting' })
    expect(await lineOf(r.e)).toContain('offline')
  })

  test('a skip is logged once per head', async (_$, on) => {
    const r = await rig(on, { rows: [row('other', '9')], heads: { '9': H1 }, repos: { '9': 'other' } })
    await tick(r.e, S, ORG)
    await tick(r.e, S, ORG)
    expect(r.log().match(/other #9: skipped/g)?.length).toBe(1)
    r.server.heads['9'] = H2
    await tick(r.e, S, ORG)
    expect(r.log().match(/other #9: skipped/g)?.length).toBe(2)

    // A fork's branch, which origin does not have.
    const f = await rig(on)
    f.server.forks.add('7')
    await tick(f.e, S, ORG)
    await tick(f.e, S, ORG)
    expect(f.log().match(/web #7: git fetch failed/g)?.length).toBe(1)
    expect(f.spawns).toEqual([])
  })

  test('a gate context that cannot be dropped is logged, and the round still recorded', async (_$, on) => {
    const r = await rig(on, { failAgentDrop: true })
    await tick(r.e, S, ORG)
    expect(r.log()).toContain('the gate could not let go of agent')
    expect(r.w.queue().length).toBe(1)
    expect(r.entry()?.chain).toMatchObject({ status: 'waiting' })
  })
})

// The pass's progress in the orchestrator session's transcript (`$.ui.log`,
// which never wakes its model): what it will do, each review as it starts and
// ends, and a summary; a pass with nothing to do says nothing.
describe('what a pass says as it goes', () => {
  test('a pass with work says what it will review and skip, each review as it starts and ends, then a summary', async (_$, on) => {
    const r = await rig(on, {
      rows: [row('web', '7'), row('web', '8'), row('other', '9'), row('other', '10')],
      heads: { '8': H2, '9': H3, '10': H3 },
      repos: { '9': 'other', '10': 'other' },
      agent: (role, n) => (role === 'verifier' && n === 2 ? { batch: NOTHING } : {}),
    })
    await setNextTick(r.e, NOW + 15 * MIN)
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([
      'PR review: 2 pull requests to review; 2 skipped: 2 with no clone set (other)',
      // One line each as it starts and as it ends, the server's names cleaned.
      'PR review: reviewing web #7 (1 of 2)',
      'PR review: web #7 queued with 3 comments → /antler-queue',
      'PR review: reviewing web #8 (2 of 2)',
      'PR review: web #8: nothing to raise',
      `PR review: pass done: 1 queued → /antler-queue, 1 with nothing to raise. Next tick at ${hhmm(NOW + 15 * MIN)}.`,
    ])
  })

  test('a pass with nothing to do says nothing, however often it finds the same skip', async (_$, on) => {
    const r = await rig(on, { rows: [row('other', '9'), row('web', '7')], heads: { '9': H2 }, repos: { '9': 'other' } })
    await tick(r.e, S, ORG)
    r.transcript.length = 0
    // web #7 now waits on the person, and other #9 has no clone.
    await tick(r.e, S, ORG)
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([])
    expect(r.log().match(/other #9: skipped/g)?.length).toBe(1)
    // A skip noted at a head is no drop: given a clone, other #9 is counted and said.
    await tick(r.e, readSettings({ reviewClones: `web=${CLONE},other=${CLONE}` }), ORG)
    expect(r.transcript).toEqual([
      'PR review: 1 pull request to review; 1 skipped: 1 waiting on you',
      'PR review: reviewing other #9 (1 of 1)',
      'PR review: other #9 queued with 3 comments → /antler-queue',
      'PR review: pass done: 1 queued → /antler-queue.',
    ])
  })

  test('a review that fails, moves or meets the server down says so as it ends', async (_$, on) => {
    const failed = await rig(on, { agent: (role) => (role === 'reviewer' ? { batch: 'not a batch' } : {}) })
    await tick(failed.e, S, ORG)
    expect(failed.transcript[2]).toMatch(/^PR review: web #7 failed: the reviewer's batch.json: /)
    expect(failed.transcript[3]).toBe('PR review: pass done: 1 failed.')

    const moved = await rig(on, { agent: (role) => (role === 'reviewer' ? { then: () => { moved.server.heads['7'] = H2 } } : {}) })
    await tick(moved.e, S, ORG)
    expect(moved.transcript.slice(1)).toEqual([
      'PR review: reviewing web #7 (1 of 1)',
      `PR review: web #7 dropped: moved to ${H2} during its review of ${H1}; the round is dropped, and the next tick reviews the new head`,
      'PR review: pass done: 1 dropped.',
    ])

    const down = await rig(on, { rows: [row('web', '7'), row('web', '8')], heads: { '8': H2 }, agent: (role) => (role === 'reviewer' ? { then: () => { down.server.offline = true } } : {}) })
    await tick(down.e, S, ORG)
    expect(down.transcript.slice(1)).toEqual([
      'PR review: reviewing web #7 (1 of 2)',
      'PR review: web #7: offline, so nothing was queued and the pass stopped',
      'PR review: pass stopped offline after 1 of 2.',
    ])

    // The tick's own problem (no reviewer prompt): said, and thrown for the orchestrator to report.
    const broken = await rig(on)
    await setNextTick(broken.e, NOW + 15 * MIN)
    delete broken.disk['/plugins/antler/mod/review/prompts/reviewer.md']
    await expect(tick(broken.e, S, ORG)).rejects.toThrow('ENOENT')
    expect(broken.transcript.slice(1)).toEqual([
      'PR review: reviewing web #7 (1 of 1)',
      "PR review: web #7: the pass stopped: ENOENT: no such file or directory, open '/plugins/antler/mod/review/prompts/reviewer.md'",
      `PR review: pass stopped after 1 of 1. Next tick at ${hhmm(NOW + 15 * MIN)}.`,
    ])
  })

  // A fork's branch, which origin does not have: every round of it is dropped
  // before it starts, at that head, every tick. It is still tried, quietly.
  test('a review dropped at a head it was dropped at before is not said again each tick', async (_$, on) => {
    const r = await rig(on, {
      rows: [row('web', '7'), row('web', '8')],
      heads: { '8': H2 },
      // The third reviewer is #7's, once its branch can be fetched.
      agent: (role, n) => (role === 'reviewer' && n === 3 ? { hold: true } : {}),
    })
    r.server.forks.add('7')
    const fetchFailed = expect.stringMatching(/^PR review: web #7 dropped: git fetch failed: /)
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([
      'PR review: 2 pull requests to review',
      'PR review: reviewing web #7 (1 of 2)',
      fetchFailed,
      'PR review: reviewing web #8 (2 of 2)',
      'PR review: web #8 queued with 3 comments → /antler-queue',
      'PR review: pass done: 1 queued → /antler-queue, 1 dropped.',
    ])
    r.transcript.length = 0
    // #8 waits on the person; #7 is tried again, quietly.
    await tick(r.e, S, ORG)
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([])
    // #8 moves, and is the only one counted.
    r.server.heads['8'] = H3
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([
      'PR review: 1 pull request to review',
      'PR review: reviewing web #8 (1 of 1)',
      'PR review: web #8 queued with 3 comments → /antler-queue',
      'PR review: pass done: 1 queued → /antler-queue.',
    ])
    r.transcript.length = 0
    // A push to #7 is new: said again, then quiet again at that head.
    r.server.heads['7'] = H2
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([
      'PR review: 1 pull request to review; 1 skipped: 1 waiting on you',
      'PR review: reviewing web #7 (1 of 1)',
      fetchFailed,
      'PR review: pass done: 1 dropped.',
    ])
    r.transcript.length = 0
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([])
    // Tried quietly, it says how it ended once that is no drop, with no place in a pass.
    r.server.forks.delete('7')
    const t = tick(r.e, S, ORG)
    await r.settle()
    expect(await lineOf(r.e)).toContain('#7 reviewing (full) ·')
    await r.release()
    await t
    expect(r.transcript).toEqual(['PR review: web #7 queued with 3 comments → /antler-queue', 'PR review: pass done: 1 queued → /antler-queue.'])
  })

  test('the line names the review under way and its place in the pass', async (_$, on) => {
    const r = await rig(on, { rows: [row('web', '7'), row('web', '8')], heads: { '8': H2 }, agent: (role, n) => (role === 'reviewer' && n === 1 ? { hold: true } : {}) })
    const t = tick(r.e, S, ORG)
    await r.settle()
    expect(await lineOf(r.e)).toContain('#7 reviewing (full, 1 of 2)')
    await r.release()
    await t
    expect(await lineOf(r.e)).not.toContain('reviewing')
  })

  test('a review asked for by number says it starts and how it ended, and one not reviewed why', async (_$, on) => {
    const r = await rig(on, { rows: [row('web', '7', { quietMs: MIN })] })
    // Not quiet long enough: nothing to do, nothing said.
    await tick(r.e, S, ORG)
    expect(r.transcript).toEqual([])
    await tick(r.e, S, ORG, { repo: 'web', id: '7' })
    expect(r.transcript).toEqual([
      'PR review: reviewing web #7 (1 of 1)',
      'PR review: web #7 queued with 3 comments → /antler-queue',
      'PR review: pass done: 1 queued → /antler-queue.',
    ])
    r.transcript.length = 0
    await tick(r.e, S, ORG, { repo: 'web', id: '7' })
    expect(r.transcript).toEqual(['PR review: reviewing web #7 (1 of 1)', 'PR review: web #7 skipped: waiting on you', 'PR review: pass done: 1 skipped.'])
  })

  test('what it says is one clean line whatever the server names', async (_$, on) => {
    const r = await rig(on, { rows: [row('web', '7'), row('o\u001b[2J\r\nx', '9')], heads: { '9': H2 }, repos: { '9': 'o\u001b[2J\r\nx' } })
    await tick(r.e, S, ORG)
    expect(r.transcript.length).toBe(4)
    for (const line of r.transcript) expect(line).not.toMatch(/[\u0000-\u001f\u007f-\u009f]/)
    expect(r.transcript[0]).toBe('PR review: 1 pull request to review; 1 skipped: 1 with no clone set (o[2J x)')
  })
})

describe('the routine', () => {
  test('stop withdraws this session’s waiting chain, and the next tick queues it again', async (_$, on) => {
    const r = await rig(on)
    await tick(r.e, S, ORG)
    const first = r.w.queue()[0]!
    await prReviewRoutine(r.e, S).stop()
    expect(r.w.store()).toEqual([])
    // Its record stays, for whichever session holds the role next.
    expect(r.entry()?.chain).toMatchObject({ itemId: first.id, session: 'sess', status: 'waiting' })
    await tick(r.e, S, ORG)
    expect(r.spawns.length).toBe(2)
    expect(r.w.queue().map((i) => i.origin?.key)).toEqual([`${ORG}/web#7@1`])
    expect(r.entry()?.chain?.itemId).toBe(r.w.queue()[0]!.id)
  })

  test('stop leaves a chain the person approved', async (_$, on) => {
    const r = await rig(on, { queue: [CHAIN_ITEM(5, 1, { status: 'approved' })] })
    await prReviewRoutine(r.e, S).stop()
    expect(r.w.store().map((i) => [i.id, i.status])).toEqual([[5, 'approved']])
  })
})

describe('the routine in the plugin', () => {
  test('a review agent’s antler write is refused by the gate, never queued', async ($, on) => {
    const w = world(on)
    await start($)
    const ctx: GateCtx = { clone: CLONE, gitDir: `${CLONE}/.git`, readRoots: [], writeFiles: [], writeDir: '' }
    await (w.engine as unknown as { state: { set: (r: unknown, v: unknown) => Promise<unknown> } }).state.set({ plugin: 'antler', key: 'reviewAgents' }, { 'agent-r': ctx })
    const r = await bash($, 'antler pr comment 7 -m x', 'agent-r')
    expect(typeof r.deny).toBe('string')
    expect(w.queue()).toEqual([])
    expect(w.real).toEqual([])
  })
})
