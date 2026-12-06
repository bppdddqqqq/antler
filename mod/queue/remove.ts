import type { EngineInterface } from 'claude-code'

import { withdraw } from './model'
import type { Kept } from './model'
import { clean } from './outcome'

// `queue_remove`: the agent takes back antler writes it queued by mistake (a
// wrong id, a typo in a body, a write it no longer wants) before a person has
// decided them. Removing sends nothing and decides nothing, so it needs no
// press: it only spares the person a question that should never have been
// asked. What a person already approved, what is being sent, an outcome the
// agent has not been told and anything a routine queued all stay (`withdraw`).

export const REMOVE_NAME = 'queue_remove'
// The name the engine gives it. Like `request_writes` it must stay outside the
// read-only MCP prefix the write guard auto-approves, and the guard allows it
// by this exact name.
export const REMOVE_TOOL = 'mcp__antler__queue_remove'

export const REMOVE_DESCRIPTION =
  'Remove antler writes you queued by mistake, before the person decides them: a wrong id, a typo in a body, a write no longer wanted. ' +
  'Pass the numbers from their QUEUED answers (a chain goes whole, by its one number). Nothing is sent and nobody is asked; ' +
  'the removed writes leave the queue and no outcome message follows for them. Only a write still waiting for the person, and only one you queued yourself, can be removed: ' +
  'one already approved may be on its way, and a decided one\'s outcome still reaches you (a failure or denial as an [antler-queue] message). ' +
  'To change a write, remove it and queue the corrected one.'

export const REMOVE_SCHEMA = {
  type: 'object',
  properties: {
    ids: { type: 'array', items: { type: 'integer' }, minItems: 1, description: 'The antler write numbers to remove, as their QUEUED answers named them' },
  },
  required: ['ids'],
}

const refuse = (lines: string[]) => ({ deny: ['antler queue_remove removed nothing.', ...lines].join('\n') })

const list = (ids: readonly number[]) => ids.map((i) => `#${i}`).join(', ')

function keptLine(k: Kept): string {
  switch (k.why) {
    case 'missing':
      return `#${k.id}: not in the queue (never queued, or already decided and reported)`
    case 'ambiguous':
      return `#${k.id}: the number names more than one write in the queue, so neither was removed`
    case 'routine':
      return `#${k.id}: the person's own write, queued by their routine, not by an agent; no agent can remove it, and its outcome goes to the routine, not to you`
    case 'sending':
      return `#${k.id}: the person already approved it and it may be on its way; it cannot be taken back, and its outcome still reaches you (a failure or denial as an [antler-queue] message)`
    case 'decided':
      return `#${k.id}: already ${k.status}; its outcome still reaches you (a failure or denial as an [antler-queue] message)`
    case 'other-agent':
      return `#${k.id}: queued by ${k.agent ? `agent ${clean(k.agent)}` : 'the main conversation'}, not by you; only the agent that queued it can remove it`
  }
}

export async function removeQueued($: EngineInterface, input: Record<string, unknown>): Promise<{ deny: string } | { result: string }> {
  const ids = input.ids
  if (!Array.isArray(ids) || ids.length === 0 || !ids.every((i) => Number.isSafeInteger(i) && (i as number) > 0)) {
    return refuse(['`ids` must be a non-empty list of antler write numbers, as their QUEUED answers named them.'])
  }
  const agent = typeof input.agentId === 'string' && input.agentId !== '' ? input.agentId : undefined
  const { removed, kept } = await withdraw($, ids as number[], agent)
  const notes = kept.map(keptLine)
  if (removed.length === 0) return refuse(notes)
  const gone = removed.map((i) => i.id)
  // The person watches the strip and the list; a row vanishing unexplained
  // would read as a lost write.
  $.ui.toast(`antler: the agent removed write${gone.length === 1 ? '' : 's'} ${list(gone)}`)
  return {
    result: [
      `REMOVED ${list(gone)} — never sent; the person will not be asked about ${gone.length === 1 ? 'it' : 'them'}, and no outcome message follows.`,
      ...(notes.length > 0 ? ['', 'Not removed:', ...notes] : []),
    ].join('\n'),
  }
}
