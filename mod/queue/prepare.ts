import type { EngineInterface } from 'claude-code'

import { classify, mainWorktree, removeSnapshot, runPreview, snapshot } from './cli'
import type { Classified } from './cli'
import { quote } from './command'
import type { Parsed } from './command'
import { allocateIds } from './model'
import type { Item } from './model'
import { clean } from './outcome'

// What the Bash intercept and `request_writes` share: whether an argv is a
// write the queue takes, and the item it becomes (its stdin read now, its
// input files copied, its preview made). Neither caller has a second copy of
// these rules; each only decides what to do with the answer. Nothing here
// sends: the item comes back `pending`, for `send` and a person's press.

export const SEEN = [
  'NOT RUN — `antler log --seen` marks every change as seen for the person, and only works in their own terminal.',
  'Do not run it. If they want the list cleared, tell them to run `! antler log --seen` themselves.',
].join('\n')

const NO_PREVIEW = {
  local: 'No preview: this changes local state only.',
  config: 'No preview: this changes how antler resolves on this machine.',
} as const

// The writes that install a file and have no dry run: the row shows the file
// itself in place of one (C1 rule 4), or the write is not queued.
const SHOWS_FILE = new Set(['profile import', 'fields import'])

// `ok: false`: not a write the queue takes. `why` says so to a `request_writes`
// caller; `answer`, when set, is what the agent is told instead of the command
// running (today only `log --seen`); without it the Bash call goes on as before.
export type Verdict = { ok: true; c: Classified } | { ok: false; why: string; answer?: string }

export async function checkWrite($: EngineInterface, bin: string, argv: string[], cwd: string): Promise<Verdict> {
  const c = await classify($, bin, argv, cwd)
  if (!c) return { ok: false, why: 'antler could not classify it' }
  if (c.effectiveScope === '' || c.dryRun || c.help) return { ok: false, why: 'not a write (a read, --dry-run or --help): run it with Bash' }
  // An argv antler refuses to parse is not queued: what it would do is unknown.
  // Nor is one naming a flag the command does not define (`log watch K --yes`):
  // the real run would refuse it, and the queue would only delay the error.
  if (c.parseError !== '') return { ok: false, why: `antler cannot parse it${c.parseError ? `: ${clean(c.parseError)}` : ''}` }
  if (c.unknownFlag) return { ok: false, why: 'it names a flag the command does not define' }
  // A credential never passes through the mod: `auth` stays with the guard's prompt.
  if (c.path?.[0] === 'auth') return { ok: false, why: 'an `antler auth` command is never queued: run it with Bash, where the person is asked' }
  // A hidden command (`__snapshot`) is the queue's own tool, never a write an
  // agent hands it; the guard asks about it instead.
  if (c.path?.[0]?.startsWith('__')) return { ok: false, why: 'a hidden antler command is never queued: the person is asked about it directly' }
  // `log --seen` advances the seen marks only when stdout is a terminal, so a
  // send from here would do nothing while the outcome said "sent". It is
  // answered, not queued or run. `--seen` is the only mutating flag `log`
  // defines (notif.go), so `path == ['log']` with `mutatingFlag` is exactly it.
  if (c.path?.length === 1 && c.path[0] === 'log' && c.mutatingFlag) return { ok: false, why: 'antler log --seen only works in the person\'s own terminal', answer: SEEN }
  // A shared write is never sent on a preview nobody saw.
  if (c.effectiveScope === 'shared' && !c.hasDryRun) return { ok: false, why: 'a shared write with no dry run cannot be previewed' }
  return { ok: true, c }
}

// The dry run made again right before a send, compared with the one the person
// saw. Every send asks, however recently the item was queued: the agent may
// have changed what the write reads in between (`git checkout` before a
// `pr create`), and the preview is the only thing that would show it.
// null: antler no longer reads `<argv> --dry-run` as a dry run, so nothing ran.
// A chain's step is previewed again the same way, just before it runs: it
// takes the step as `claimStep` handed it out (the step's argv, stdin and
// preview under the chain's bin and cwd), so only those fields are read.
export async function previewAgain(
  $: EngineInterface,
  item: Pick<Item, 'bin' | 'argv' | 'cwd' | 'stdin' | 'preview' | 'previewOk'>,
): Promise<{ same: boolean; preview: string; previewOk: boolean; previewAt: number } | null> {
  const r = await runPreview($, item.bin, item.argv, item.cwd, item.stdin)
  if (r === null) return null
  const preview = r.out
  const previewOk = r.exitCode === 0
  return { same: preview === item.preview && previewOk === item.previewOk, preview, previewOk, previewAt: await $.clock.now() }
}

// Where a shared write queued from a linked git worktree is kept: the
// repository's main working tree, when the same dry run made there reads
// exactly as it did where it was queued (output and exit code), else where it
// was queued. A worktree is often removed before the person decides, and the
// approval's re-check and the send both run in the stored directory: one that
// is gone fails the write. Safe by construction: the stored preview is the one
// both runs gave, and the approval's re-check, run in the main working tree,
// compares against it, so a run there that resolved anything differently is
// caught before a send. Any doubt keeps the original: no main working tree, a
// git error, a preview that is not a clean dry run there, a timeout either side.
export async function lastingCwd(
  $: EngineInterface,
  bin: string,
  argv: string[],
  cwd: string,
  stdin: string | undefined,
  here: { out: string; exitCode: number; timedOut: boolean },
): Promise<string> {
  if (here.timedOut) return cwd
  try {
    const main = await mainWorktree($, cwd)
    if (main === null) return cwd
    const there = await runPreview($, bin, argv, main, stdin)
    if (there === null || there.timedOut) return cwd
    return there.out === here.out && there.exitCode === here.exitCode ? main : cwd
  } catch {
    return cwd
  }
}

const resolvePath = (cwd: string, p: string) => (p.startsWith('/') ? p : `${cwd.replace(/\/+$/, '')}/${p}`)

// The stdin a command was written with, read now: the person decides later and
// a file may change before then. null when a `< file` cannot be read.
export async function captureStdin($: EngineInterface, cwd: string, parsed: Parsed): Promise<string | undefined | null> {
  if (parsed.stdin?.kind === 'heredoc') return parsed.stdin.text
  if (parsed.stdin?.kind === 'file') {
    try {
      return await $.fs.read(resolvePath(cwd, parsed.stdin.path))
    } catch {
      return null
    }
  }
  return undefined
}

// `item`: ready to enqueue or send, any copies already taken (and the caller's
// to remove). `pass`: not queued, for a reason the guard's prompt handles
// better (an unreadable `< file`, a directory, a preview that is not a clean
// dry run), with `why` for a `request_writes` caller. `refuse`: not queued,
// and the agent is told this text instead of anything running.
export type Staged = { item: Item } | { pass: string } | { refuse: string }

export async function stageWrite(
  $: EngineInterface,
  bin: string,
  cwd: string,
  c: Classified,
  parsed: Parsed,
  agentId?: string,
): Promise<Staged> {
  const scope = c.effectiveScope
  if (scope === '') return { pass: 'not a write' }
  // Read now: the person decides later, and a file may change before then.
  const stdin = await captureStdin($, cwd, parsed)
  if (stdin === null) return { pass: 'the file it reads from cannot be read' }

  let id: number | undefined
  let snap: string | undefined
  let copied: { to: string; sha256: string }[] | undefined
  let argv = parsed.argv
  let shown = ''
  if (c.inputFiles.length > 0) {
    // A file the write reads when it runs is copied now, and the preview, the
    // pane and the send all name the copy (C1 rule 4). The id is taken first
    // because it names the copies' directory.
    ;[id = 0] = await allocateIds($, 1)
    snap = `${await $.session.id()}-${id}`
    const name = snap
    const copies = await snapshot($, bin, cwd, name, c.inputFiles)
    if (!(copies instanceof Map)) {
      await removeSnapshot($, bin, name)
      // A local directory (`issue attach K somedir/`) cannot be copied file by
      // file, and the case is rare, so it goes to the guard, which asks.
      if (copies.notAFile) return { pass: `${clean(copies.error)}; only a regular file can be copied for the queue` }
      return { refuse: [
        `NOT RUN — a file this antler write would send cannot be read, so it was not queued: ${clean(copies.error)}`,
        'Nothing was sent. Fix the path or the file, then run the command again.',
      ].join('\n') }
    }
    // Matched by the exact string `__classify` returned, which is the word as typed.
    if (!c.inputFiles.every((f) => parsed.argv.includes(f))) {
      await removeSnapshot($, bin, name)
      return { pass: 'its input files could not be matched to its arguments' }
    }
    if (SHOWS_FILE.has((c.path ?? []).join(' '))) {
      // What is installed is a file nobody would otherwise see: it is shown in
      // full in the row, or the write is not queued (C1 rule 4).
      const parts: string[] = []
      for (const f of c.inputFiles) {
        const text = copies.get(f)?.text
        if (text === undefined) {
          await removeSnapshot($, bin, name)
          return { refuse: [
            `NOT RUN — ${clean(f)} cannot be shown to the person (it is not UTF-8 text, or it is over 64 KiB), so this write was not queued.`,
            'Nothing was installed. Make the file plain text under that size, then run the command again.',
          ].join('\n') }
        }
        parts.push(`--- ${clean(f)} ---\n${clean(text).replace(/\n$/, '')}`)
      }
      shown = parts.join('\n')
    }
    argv = parsed.argv.map((a) => copies.get(a)?.to ?? a)
    copied = [...copies.values()].map(({ to, sha256 }) => ({ to, sha256 }))
  }

  try {
    // The agent's own `--yes` stays: it may be a flag's value (`-m --yes`), and
    // dropping it would change the write. `send` appends one anyway where the
    // command takes it, a repeated boolean flag is harmless, and `--dry-run`
    // wins over `--yes` in antler's confirm.
    // A command with a dry run is previewed by it (C3); one without has nothing
    // to run, so the row says what it is and what it touches instead.
    let preview: { out: string; ok: boolean; kind: 'dry-run' | 'none' }
    // Where the item runs: where it was queued, but for a shared write from a
    // linked worktree that previews the same from the main working tree. A
    // local or config write, or one with no dry run, is never moved.
    let at = cwd
    if (c.hasDryRun) {
      // Not a clean dry run with `--dry-run` appended: the guard decides it instead.
      const r = await runPreview($, bin, argv, cwd, stdin)
      if (r === null) {
        if (snap) await removeSnapshot($, bin, snap)
        return { pass: 'antler does not read it with --dry-run appended as a dry run, so it cannot be previewed' }
      }
      preview = { out: r.out, ok: r.exitCode === 0, kind: 'dry-run' }
      if (scope === 'shared') at = await lastingCwd($, bin, argv, cwd, stdin, r)
    } else if (scope === 'shared') {
      // checkWrite refuses this first; kept so no path sends a shared write unpreviewed.
      if (snap) await removeSnapshot($, bin, snap)
      return { pass: 'a shared write with no dry run cannot be previewed' }
    } else {
      preview = { out: [c.short, NO_PREVIEW[scope], ...(shown ? [shown] : [])].join('\n'), ok: true, kind: 'none' }
    }
    if (id === undefined) [id = 0] = await allocateIds($, 1)
    const now = await $.clock.now()
    return {
      item: {
        id,
        command: argv.map(quote).join(' '),
        bin,
        argv,
        ...(c.path ? { path: c.path } : {}),
        stdin,
        cwd: at,
        scope,
        confirms: c.hasYes,
        previewKind: preview.kind,
        ...(agentId ? { agent: agentId } : {}),
        ...(snap ? { snapshot: snap, copies: copied ?? [] } : {}),
        preview: preview.out,
        previewOk: preview.ok,
        previewAt: now,
        createdAt: now,
        status: 'waiting',
      },
    }
  } catch (e) {
    if (snap) await removeSnapshot($, bin, snap)
    throw e
  }
}
