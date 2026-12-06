import type { EngineInterface } from 'claude-code'

import { placed, resolveBinary } from './cli'
import { isLatched } from './model'

// Is the queue's UI wanted here? Once a write has been queued in this session
// (the latch, C4), or, before that, where antler is configured for the
// directory, so `request_writes` is there from session.start. Writes are queued
// everywhere; this decides only what is visible, so a repository that never
// runs an antler write carries no trace of the queue.
//
// Module state, reset by a reload: the interactive flag is the session's own,
// and the placed answer is a cache per directory so a hook never asks the
// binary twice for the same place between two refreshes.

let interactive = false
let cache = new Map<string, Promise<boolean>>()

// session.start says whether anyone can drain a queue (D8). Until it has said
// so, nobody can.
export function setInteractive(on: boolean): void {
  interactive = on
  cache = new Map()
}

export const isInteractive = (): boolean => interactive

// Refreshed after every Bash call (a `cd` or a `context --init` changes the
// answer) and at turn.complete.
export function refreshPlaced(): void {
  cache = new Map()
}

// Rule 3 or 4 of antler's own resolution: a marker, a repository's
// `.antler/project.json`, or a root. The binary decides; the mod never reads
// those files.
export function placedHere($: EngineInterface, cwd: string): Promise<boolean> {
  let p = cache.get(cwd)
  if (!p) {
    p = resolveBinary($).then((bin) => placed($, bin, cwd))
    cache.set(cwd, p)
  }
  return p
}

export async function queueActive($: EngineInterface): Promise<boolean> {
  if (await isLatched($)) return true
  if (!interactive) return false
  return placedHere($, await $.session.cwd())
}
