import { describe, expect, test } from 'claude-code/testing'

import type { EngineInterface } from 'claude-code'

import { antlerJson, antlerJsonWithPartial, forgetBinary, gitFetch, gitRead, interdiff, pinReviewed, readField } from './queue/cli'

type Ans = { exitCode?: number; stdout?: string; stderr?: string } | Error

// A hand-rolled `$` whose `process.run` records every argv with its cwd.
const rig = (answer: (argv: readonly string[]) => Ans) => {
  const runs: { argv: readonly string[]; cwd?: string }[] = []
  const $ = {
    process: {
      run: async (argv: readonly string[], init?: { cwd?: string }) => {
        runs.push({ argv, cwd: init?.cwd })
        const a = answer(argv)
        if (a instanceof Error) throw a
        return { exitCode: 0, stdout: '', stderr: '', ...a }
      },
    },
  } as unknown as EngineInterface
  return { $, runs }
}

const says = (o: Record<string, unknown> = {}) => ({
  stdout: JSON.stringify({
    version: 1, path: ['pr'], scope: '', dryRun: false, help: false, parseError: '', effectiveScope: '',
    mutatingFlag: false, hasDryRun: false, hasYes: false, unknownFlag: false, inputFiles: [], short: 'x', ...o,
  }),
})
const READ = ['antler', 'pr', '7', '--json']
const isClassify = (argv: readonly string[]) => argv[1] === '__classify'

describe('the routine reads', () => {
  test('antlerJson refuses a write and runs nothing but the classifier', async () => {
    forgetBinary()
    const { $, runs } = rig(() => says({ path: ['pr', 'comment'], scope: 'shared', effectiveScope: 'shared' }))
    const r = await antlerJson($, 'antler', ['antler', 'pr', 'comment', '7', '-m', 'x'], '/w')
    expect(r).toEqual({ error: expect.stringContaining('not run') })
    expect(runs.length).toBe(1)
    expect(isClassify(runs[0].argv)).toBe(true)
  })

  // whoami prints its whole document and then exits non-zero over a failed
  // row; the failure keeps the document for a caller that needs another row,
  // and antlerJson's failures stay as they were, since its callers tell one
  // by its keys alone.
  test('antlerJsonWithPartial keeps the document a failed read printed', async () => {
    const doc = { rows: [{ role: 'issues', status: 'FAIL' }, { role: 'code', status: 'OK', login: 'me' }] }
    const failing = (argv: readonly string[]) => (isClassify(argv) ? says() : { exitCode: 1, stdout: JSON.stringify(doc), stderr: 'antler: HTTP 500 from x.example: down\n' })
    expect(await antlerJsonWithPartial(rig(failing).$, 'antler', READ, '/w')).toEqual({ error: 'HTTP 500 from x.example: down', partial: doc })
    expect(await antlerJson(rig(failing).$, 'antler', READ, '/w')).toEqual({ error: 'HTTP 500 from x.example: down' })
    const silent = (argv: readonly string[]) => (isClassify(argv) ? says() : { exitCode: 1, stderr: 'antler: HTTP 500 from x.example: down\n' })
    expect(await antlerJsonWithPartial(rig(silent).$, 'antler', READ, '/w')).toEqual({ error: 'HTTP 500 from x.example: down' })
    const fine = (argv: readonly string[]) => (isClassify(argv) ? says() : { stdout: JSON.stringify(doc) })
    expect(await antlerJsonWithPartial(rig(fine).$, 'antler', READ, '/w')).toEqual(doc)
  })

  test('antlerJson parses what a read prints', async () => {
    const { $, runs } = rig((argv) => (isClassify(argv) ? says() : { stdout: '{"id":7}' }))
    expect(await antlerJson($, 'antler', READ, '/w')).toEqual({ id: 7 })
    expect(runs[1].argv).toEqual(['antler', 'pr', '7', '--json'])
  })

  test('gitRead refuses checkout, -c and --output', async () => {
    const { $, runs } = rig(() => ({ stdout: 'ok' }))
    for (const args of [['checkout', 'x'], ['log', '-c', 'core.pager=x'], ['diff', '--output=/tmp/x'], ['show', '--ext-diff'], ['diff', '--textconv'], ['grep', '-Oless', 'x'], ['grep', '--open-files-in-pager=less', 'x'], ['grep', '--open-files-in-pager', 'x'], ['diff', '--ext'], ['show', '--text'], ['show', '--textc'], ['grep', '--open=echo', 'x'], ['grep', '--open-files', 'x'], ['diff', '--outp=/tmp/x'], ['diff', '--out', 'x'], ['diff', '--ext-d'], ['log', '--exe=x'], ['grep', '--op=echo', 'x'], ['grep', '--o', 'x'], ['diff', '--te'], ['grep', '-nOecho', 'x'], ['grep', '-inOless', 'x'], ['grep', '-n', '-Oecho', 'x'], ['diff', '-Oorder', 'a', 'b'], ['log', '--show-signature', '-1', 'abc'], ['show', '--show-sig', 'abc'], ['log', '--format=%G?', '-1', 'abc'], ['log', '--pretty=format:%GS', 'abc'], ['cat-file', '--filters', 'abc:a.txt'], ['cat-file', '--fil', 'abc:a.txt'], ['diff', '--end-of-options', 'a', 'b'], ['diff', '--end-of', 'a'], ['grep', '--untracked', 'x'], ['grep', '--untr', 'x'], ['grep', '--no-exclude-standard', 'x'], ['grep', '--no-exclude', 'x'], []]) {
      expect(await gitRead($, '/clone', args)).toEqual({ error: expect.any(String) })
    }
    expect(runs.length).toBe(0)
    // Each refusal says why it is refused.
    expect(await gitRead($, '/clone', ['diff', '--end-of-options', 'a'])).toEqual({ error: expect.stringContaining('ends option parsing') })
    expect(await gitRead($, '/clone', ['grep', '--untracked', 'x'])).toEqual({ error: expect.stringContaining('does not track') })
    expect(await gitRead($, '/clone', ['diff', '--output=/tmp/x'])).toEqual({ error: expect.stringContaining('run a program or write a file') })
    expect(await gitRead($, '/clone', ['log', '-1'])).toEqual({ exitCode: 0, out: 'ok' })
    expect(runs[0]).toEqual({ argv: ['git', 'log', '-1'], cwd: '/clone' })
    // options that merely resemble a refused one still run
    for (const args of [['diff', '--name-only', 'a', 'b'], ['diff', '--stat', 'a..b'], ['log', '--oneline', 'a..b'], ['show', 'abc:src/a.ts'], ['grep', '-e', 'foo', 'abc', '--', 'src'], ['diff', '--no-index', 'a', 'b'], ['log', '--exclude=x', 'a'], ['diff', '--unified=3', 'a', 'b'], ['grep', '-n', '-i', '-e', 'x', 'abc'], ['log', '-p', '-1', 'abc'], ['log', '--format=%H %s', '-1', 'abc'], ['show', '--stat', 'abc'], ['cat-file', '-p', 'abc:a.txt']]) {
      expect(await gitRead($, '/clone', args)).toEqual({ exitCode: 0, out: 'ok' })
    }
    expect(runs.length).toBe(14)
  })

  test('gitFetch refuses a refspec writing outside refs/remotes', async () => {
    const { $, runs } = rig(() => ({}))
    for (const spec of ['refs/heads/x:refs/heads/x', '+a:refs/remotes/../heads/x', 'a', '--upload-pack=x:refs/remotes/o/x']) {
      expect(await gitFetch($, '/clone', [spec])).toEqual({ error: expect.any(String) })
    }
    expect(runs.length).toBe(0)
    expect(await gitFetch($, '/clone', ['+refs/pull/1/head:refs/remotes/origin/pr/1'])).toEqual({ ok: true })
    expect(runs[0].argv).toEqual(['git', 'fetch', '--quiet', '--no-tags', 'origin', '+refs/pull/1/head:refs/remotes/origin/pr/1'])
  })

  test('pinReviewed writes only refs/pr-review/<id>', async () => {
    const { $, runs } = rig(() => ({}))
    await pinReviewed($, '/clone', '12', 'abcdef1234')
    expect(runs[0].argv).toEqual(['git', 'update-ref', 'refs/pr-review/12', 'abcdef1234'])
    await expect(pinReviewed($, '/clone', '../heads/x', 'abcdef1234')).rejects.toThrow()
    await expect(pinReviewed($, '/clone', '12', '--delete')).rejects.toThrow()
    expect(runs.length).toBe(1)
  })

  test('interdiff treats exit 1 as the diff', async () => {
    let code = 1
    const { $, runs } = rig(() => ({ exitCode: code, stdout: '--- a\n+++ b\n' }))
    expect(await interdiff($, '/d', 'old.patch', 'new.patch')).toBe('--- a\n+++ b\n')
    expect(runs[0]).toEqual({ argv: ['diff', '-u', 'old.patch', 'new.patch'], cwd: '/d' })
    code = 0
    expect(await interdiff($, '/d', 'a', 'b')).toBe('--- a\n+++ b\n')
    code = 2
    await expect(interdiff($, '/d', 'a', 'b')).rejects.toThrow()
  })

  // Each line as git itself printed it, fetching from a remote that fails
  // (git 2.55 on macOS: curl for https, OpenSSH for ssh).
  test('git’s own network lines read as offline', async () => {
    for (const err of [
      "fatal: unable to access 'https://nonexistent.invalid/web.git/': Could not resolve host: nonexistent.invalid",
      "fatal: unable to access 'https://127.0.0.1:1/web.git/': Failed to connect to 127.0.0.1 port 1 after 0 ms: Couldn't connect to server",
      'ssh: connect to host 127.0.0.1 port 1: Connection refused\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.',
      'ssh: Could not resolve hostname nonexistent.invalid: nodename nor servname provided, or not known\nfatal: Could not read from remote repository.',
      'ssh: connect to host 10.255.255.1 port 22: Operation timed out\nfatal: Could not read from remote repository.',
      'ssh: connect to host code.example port 7999: Connection timed out\nfatal: Could not read from remote repository.',
      'ssh: connect to host code.example port 7999: Network is unreachable\nfatal: Could not read from remote repository.',
    ]) {
      const { $ } = rig(() => ({ exitCode: 128, stderr: `${err}\n` }))
      expect({ err, r: await gitFetch($, '/clone', ['+refs/heads/main:refs/remotes/origin/main']) }).toEqual({ err, r: { error: expect.any(String), offline: true } })
    }
  })

  // A pull request's branch, or a remote that is not a repository, is no
  // network's doing, whatever the names in it spell.
  test('git’s other failures never read as offline', async () => {
    for (const err of [
      "fatal: couldn't find remote ref refs/heads/feature/tls-upgrade",
      "fatal: couldn't find remote ref refs/heads/feature/proxy-401-fix",
      "fatal: couldn't find remote ref refs/heads/fix/certificate-403-forbidden",
      "fatal: couldn't find remote ref refs/heads/feature/connection-refused-fix",
      "fatal: '/nonexistent/web.git' does not appear to be a git repository\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.",
      'Host key verification failed.\nfatal: Could not read from remote repository.',
      "remote: Repository not found.\nfatal: repository 'https://code.example/web.git/' not found",
    ]) {
      const { $ } = rig(() => ({ exitCode: 128, stderr: `${err}\n` }))
      const r = await gitFetch($, '/clone', ['+refs/heads/main:refs/remotes/origin/main'])
      expect({ err, offline: 'offline' in r }).toEqual({ err, offline: false })
    }
  })

  // antler's own words for a server out of reach (pkg/transport): any
  // failure to connect, resolve or hear back is `host unreachable`, exit 3; a
  // 401 is a rejected token; a 403 is `HTTP 403 from`; an SSO portal
  // answering for the API is HTML.
  test('antler’s transport failures read as offline', async () => {
    for (const [stderr, exitCode] of [
      ['antler: host unreachable: code.example. Is the VPN up?\n', 3],
      ['antler: the token was rejected: the code PAT is invalid or expired\n', 1],
      ['antler: HTTP 403 from code.example: {"errors":[{"message":"You are not permitted"}]}\n', 1],
      ['antler: response was not JSON: code.example answered with HTML, not the API. Is the VPN up?\n', 1],
    ] as const) {
      const r = rig((argv) => (isClassify(argv) ? says() : { exitCode, stderr }))
      expect({ stderr, r: await antlerJson(r.$, 'antler', READ, '/w') }).toEqual({ stderr, r: { error: expect.any(String), offline: true } })
    }
    const timeout = rig((argv) => (isClassify(argv) ? says() : new Error('process timed out')))
    expect(await antlerJson(timeout.$, 'antler', READ, '/w')).toEqual({ error: 'process timed out', offline: true })
    // elapsed time, as `run` reads it: a non-zero exit that took the whole limit
    let t = 0
    const now = () => (t += 60_000)
    const slow = rig((argv) => (isClassify(argv) ? says() : { exitCode: 1, stderr: 'killed' }))
    expect(await antlerJson(slow.$, 'antler', READ, '/w', now)).toEqual({ error: 'killed', offline: true })
    // and readField shares the rule
    const field = rig((argv) => (isClassify(argv) ? says() : { exitCode: 1, stderr: 'antler: HTTP 403 from code.example: no\n' }))
    expect(await readField(field.$, 'antler', READ, '/w', 'a')).toEqual({ error: 'HTTP 403 from code.example: no', offline: true })
  })

  // What antler prints when it refuses an anchor (internal/cli/
  // write_pr_comment.go, explainAnchorRefusal, rendered by the real code): the
  // requested line, the anchorable line numbers, `antler pr diff <PR id>`, and
  // for a file not in the diff every changed path. None of it is the network's.
  test('antler’s refusals and other failures never read as offline', async () => {
    for (const [out, exitCode] of [
      ["\n'src/a.ts' is not in the diff of PR #88. Files that are:\n\n  src/net/TlsConfig.java\n  web/ProxyController.kt\n  src/auth/CertificateStore.java\n  src/api/ForbiddenHandler.ts\n  src/b.ts\nantler: nothing was posted.\n", 1],
      ["\nline 412 of 'src/app/Main.java' is not a ADDED line in this diff.\n  anchorable ADDED lines: 395, 396, 397, 398, 399, 400, 401, 402, 403\n  see them in context with:  antler pr diff 88 --file src/app/Main.java\nantler: nothing was posted.\n", 1],
      ["\nline 12 of 'src/a.ts' is not a ADDED line in this diff.\n  anchorable ADDED lines: 3, 4\n  see them in context with:  antler pr diff 401 --file src/a.ts\nantler: nothing was posted.\n", 1],
      ["\nline 9 of 'src/a.ts' is not in this diff.\n  lines in the diff: 401, 402, 403\n  see them in context with:  antler pr diff 403 --file src/a.ts\nantler: nothing was posted.\n", 1],
      ["\ncannot anchor that range in 'src/tls/x.go': the range crosses a hunk.\n  see the anchorable lines with:  antler pr diff 88 --file src/tls/x.go\nantler: nothing was posted.\n", 1],
      ['antler: 404 not found: /rest/api/1.0/projects/P/repos/web/pull-requests/401\n', 1],
      ['antler: HTTP 400 from code.example: proxy certificate TLS 401 403 forbidden unauthorized\n', 1],
    ] as const) {
      const r = rig((argv) => (isClassify(argv) ? says() : { exitCode, stderr: out }))
      const got = await antlerJson(r.$, 'antler', READ, '/w')
      expect({ out, offline: 'offline' in (got as object) }).toEqual({ out, offline: false })
    }
    const gone = rig((argv) => (isClassify(argv) ? says() : new Error('spawn ENOENT')))
    expect(await antlerJson(gone.$, 'antler', READ, '/w')).toEqual({ error: 'spawn ENOENT' })
  })
})
