import type { EngineInterface } from 'claude-code'

import { classify, removeSnapshot, resolveBinary, withDryRun } from './cli'
import type { Classified } from './cli'
import type { Parsed } from './command'
import { isInteractive } from './gate'
import { enqueue, latch } from './model'
import type { Item } from './model'
import { announce } from './open'
import { clean } from './outcome'
import { checkWrite, stageWrite } from './prepare'
import { chainOf } from './request'
import { WRITE_PREFIX, buildToolWrite, isToolEntry, otherCommand } from './toolwrite'
import type { ToolEntry } from './toolwrite'
import type { Origin, Preflight } from '../types'

// A chain a routine queues from code, with no agent behind it: write-tool
// calls built, checked and staged exactly as a `request_writes` `{tool, args}`
// entry is (`requestWrites`), so the queue's rules stay in one place. Unlike
// an agent's batch, an entry that fails is left out rather than refusing the
// rest, and handed back as a `Refusal`: for the PR review routine a dry run
// that refuses its anchor is the reviewer's mistake, which goes back to it.
// Nothing here sends: the chain waits for the person like any other write.

// `group`: the entries that belong together (a reply and the resolve that goes
// with it). `heldOnStrike`: held back whenever any other step is struck.
export type RoutineEntry = ToolEntry & { group?: number; heldOnStrike?: true }

// `index`: the entry's position in what the routine handed over. `preview`:
// the dry run's output when that is why it was left out, cleaned.
export type Refusal = { index: number; why: string; preview?: string }

const NOT_A_DRY_RUN = 'antler does not read it with --dry-run appended as a dry run, so it cannot be previewed'

// One entry as `requestWrites` checks a `{tool, args}` entry: built from the
// tool's own arguments, read by the queue's rules (`checkWrite`), the tool's
// own command and no other, and a dry run once `--dry-run` is appended. Why
// not, in the words of the check that said so (each already cleaned).
async function checkEntry(
  $: EngineInterface,
  bin: string,
  entry: RoutineEntry,
  cwd: string,
): Promise<{ parsed: Parsed; c: Classified } | { why: string }> {
  const call = { tool: entry.tool, args: entry.args }
  if (!isToolEntry(call)) return { why: 'not a write tool call: a tool name and an object of its arguments' }
  // The name as ToolSearch shows it is taken too, as `request_writes` takes it.
  const name = call.tool.startsWith(WRITE_PREFIX) ? call.tool : `${WRITE_PREFIX}${call.tool}`
  const built = await buildToolWrite($, bin, name, call.args, cwd)
  if ('error' in built) return { why: built.error }
  const v = await checkWrite($, bin, built.parsed.argv, cwd)
  if (!v.ok) return { why: v.why }
  const other = otherCommand(built.tool, v.c)
  if (other !== null) return { why: other }
  if (v.c.hasDryRun) {
    const dry = await classify($, bin, withDryRun(built.parsed.argv), cwd)
    if (!dry || !dry.dryRun || dry.parseError !== '') return { why: NOT_A_DRY_RUN }
  }
  return { parsed: built.parsed, c: v.c }
}

// `cwd`: the directory the writes resolve in (the person's clone), never the
// session's. `label`: the strip's label for what was kept, by the entries'
// indexes, where it counts them (unset, `origin.label`). Always a chain, even of one step, so the routine reads every
// outcome the same way. `item: null`: nothing was left to queue, and nothing
// was; each entry left out is in `refused`.
//
// Of `request_writes`'s gates, only "someone can answer" applies: a chain
// queued where nobody can decide would wait until the session ends. That is
// the session's state, not an entry's fault, so it throws rather than handing
// every entry back as a refusal the routine would take for the reviewer's
// mistake; so does an antler that cannot be found. Whether the queue is
// wanted here (`queueActive`) does not: like the Bash intercept's first write,
// a routine's chain is a write queued in this session, so it latches the
// queue, and the queue's UI comes with it.
export async function queueRoutineChain(
  $: EngineInterface,
  origin: Origin,
  entries: readonly RoutineEntry[],
  opts: { why: string; cwd: string; preflight?: Preflight; label?: (kept: readonly number[]) => string },
): Promise<{ item: Item | null; refused: Refusal[] }> {
  if (entries.length === 0) return { item: null, refused: [] }
  if (!isInteractive()) throw new Error('No one can answer in this session, so the chain was not queued.')
  const bin = await resolveBinary($)
  if (!bin) throw new Error('antler could not be found, or is too old to classify commands, so the chain was not queued.')
  const { cwd } = opts
  // Drawn above the steps, as an agent's `why` is: a PR title may be in it.
  const why = clean(opts.why).replace(/\s+/g, ' ').trim().slice(0, 200)

  const refused: Refusal[] = []
  // The staged entries, each with its index. Their copies belong to the queued
  // item once it exists; until then a failure removes them.
  const kept: { index: number; item: Item }[] = []
  let queued = false
  try {
    for (const [index, entry] of entries.entries()) {
      const checked = await checkEntry($, bin, entry, cwd)
      if ('why' in checked) {
        refused.push({ index, why: checked.why })
        continue
      }
      const s = await stageWrite($, bin, cwd, checked.c, checked.parsed)
      // A refused or passed staging has removed its own copies.
      if ('pass' in s) {
        refused.push({ index, why: s.pass })
        continue
      }
      if ('refuse' in s) {
        refused.push({ index, why: s.refuse })
        continue
      }
      if (!s.item.previewOk) {
        if (s.item.snapshot) await removeSnapshot($, bin, s.item.snapshot)
        refused.push({ index, why: 'its dry run failed, so it was not queued', preview: clean(s.item.preview) })
        continue
      }
      kept.push({ index, item: s.item })
    }
    if (kept.length === 0) return { item: null, refused }

    const chain = chainOf(kept.map((k) => k.item), why, cwd)
    const item: Item = {
      ...chain,
      origin: { routine: origin.routine, key: origin.key, label: opts.label ? opts.label(kept.map((k) => k.index)) : origin.label },
      ...(opts.preflight
        ? { preflight: { argv: [...opts.preflight.argv], field: opts.preflight.field, expect: opts.preflight.expect } }
        : {}),
      steps: (chain.steps ?? []).map((st, k) => {
        const index = kept[k]!.index
        const e = entries[index]!
        return {
          ...st,
          entry: index,
          ...(e.group !== undefined ? { group: e.group } : {}),
          ...(e.heldOnStrike ? { heldOnStrike: true as const } : {}),
        }
      }),
    }
    // As the Bash intercept: latched before the enqueue, so the queue's UI is
    // there for the item and a failure after it never leaves an item unseen.
    await latch($)
    const stored = await enqueue($, item.id, () => item)
    queued = true
    await announce($, stored)
    return { item: stored, refused }
  } finally {
    if (!queued) for (const k of kept) if (k.item.snapshot) await removeSnapshot($, bin, k.item.snapshot)
  }
}
