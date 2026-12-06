import { atom, read, update } from 'claude-code'
import type { EngineInterface } from 'claude-code'

import type { GateCtx, LineView, ReviewTick } from '../types'

// The orchestrator's own state, held for the session in `$.state`, which a
// reload keeps: so the session.start after one finds `orchestrating` and
// starts the timers again. Whatever another session must read (the marker,
// the review state) is on disk (`store.ts`), never here.

// Whether this session is the orchestrator (`/antler-orchestrator on`).
export const orchestrating = atom({ plugin: 'antler', key: 'orchestrating' } as const, false)

// What the line above the prompt shows (`line.ts`), refreshed on a
// one-minute clock: the routine's view in the orchestrator, the marker's in
// any other session. The AbovePrompt hook reads only this. null draws none.
export const reviewLine = atom({ plugin: 'antler', key: 'reviewLine' } as const, null)

// When the orchestrator's next tick is due, in `$.clock.now()`'s
// milliseconds, set as its timers start and as each tick fires: a reload
// starts the interval again, so it cannot be worked out from the marker.
// null while this session is not the orchestrator.
export const nextTick = atom({ plugin: 'antler', key: 'nextTick' } as const, null)

// A routine's run is under way in this session: a tick due meanwhile, or a
// `review` asked for, is skipped. One review agent works at a time.
export const reviewBusy = atom({ plugin: 'antler', key: 'reviewBusy' } as const, false)

// The routine's review agents, by agent id, and what the gate (`gate.ts`)
// holds each to. In `$.state`, so a reload, which loses the module's waits,
// keeps the gate on an agent still running.
export const reviewAgents = atom({ plugin: 'antler', key: 'reviewAgents' } as const, {} as Record<string, GateCtx>)

// The routine's last tick: what its line says (`offline`, the PR under review).
export const reviewTick = atom({ plugin: 'antler', key: 'reviewTick' } as const, null)

// The reads and writes of these atoms live here, beside the atoms, as function
// declarations: the hooks scan reads a state source only in the file that
// declares it, and follows `$` into an imported function only when it is one.
export function isOrchestrating($: EngineInterface): Promise<boolean> {
  return read($, orchestrating)
}

export async function setOrchestrating($: EngineInterface, on: boolean): Promise<void> {
  await update($, orchestrating, () => on)
}

export function readReviewLine($: EngineInterface): Promise<LineView | null> {
  return read($, reviewLine)
}

export async function setReviewLine($: EngineInterface, line: LineView | null): Promise<void> {
  await update($, reviewLine, () => line)
}

export function readNextTick($: EngineInterface): Promise<number | null> {
  return read($, nextTick)
}

export async function setNextTick($: EngineInterface, at: number | null): Promise<void> {
  await update($, nextTick, () => at)
}

export function isReviewBusy($: EngineInterface): Promise<boolean> {
  return read($, reviewBusy)
}

// A compare-and-set: true when this call turned the flag on, false when a run
// already held it. `update` may call the function again after a version miss;
// the last call's answer is the one that was written.
export async function claimReviewBusy($: EngineInterface): Promise<boolean> {
  let claimed = false
  await update($, reviewBusy, (was) => {
    claimed = was !== true
    return true
  })
  return claimed
}

export async function setReviewBusy($: EngineInterface, busy: boolean): Promise<void> {
  await update($, reviewBusy, () => busy)
}

export function readReviewAgents($: EngineInterface): Promise<Record<string, GateCtx>> {
  return read($, reviewAgents)
}

// Sets, or with null drops, one agent's gate context.
export async function setReviewAgent($: EngineInterface, agentId: string, ctx: GateCtx | null): Promise<void> {
  await update($, reviewAgents, (was) => {
    const next: Record<string, GateCtx> = { ...(was ?? {}) }
    if (ctx === null) delete next[agentId]
    else next[agentId] = ctx
    return next
  })
}

// Drops every agent whose own files lie in `dir`, a round's folder: once the
// round is dropped or cut off, nothing of it is anyone's to write, whether or
// not its agent still runs. The ids dropped.
export async function dropReviewAgentsIn($: EngineInterface, dir: string): Promise<string[]> {
  const inside = (p: string) => p === dir || p.startsWith(`${dir}/`)
  let dropped: string[] = []
  await update($, reviewAgents, (was) => {
    dropped = []
    const next: Record<string, GateCtx> = {}
    for (const [id, ctx] of Object.entries(was ?? {})) {
      if (ctx.writeFiles.some(inside) || (ctx.writeDir !== '' && inside(ctx.writeDir))) dropped.push(id)
      else next[id] = ctx
    }
    return dropped.length === 0 ? (was ?? {}) : next
  })
  return dropped
}

export function readReviewTick($: EngineInterface): Promise<ReviewTick | null> {
  return read($, reviewTick)
}

// `fn` is handed what the last tick left (null before the first).
export async function patchReviewTick($: EngineInterface, fn: (was: ReviewTick | null) => ReviewTick): Promise<void> {
  await update($, reviewTick, fn)
}
