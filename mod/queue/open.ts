import type { EngineInterface } from 'claude-code'

import { armAuto } from './auto'
import { DECISION_COMMANDS } from './commands'
import { queueActive } from './gate'
import type { Item } from './model'

// Where the queue reaches the person without being asked: the pane's name, the
// `/antler-queue` command, and the announcement of a newly queued write. This
// file imports neither the pane nor the hooks, so both may import it.

export const PANE = 'antler-queue'
export const PANE_TITLE = 'antler queue'
// The list's own command, which the PR review routine names where it says a review waits.
export const QUEUE_COMMAND = 'antler-queue'

// The answer of every queue command where there is no queue.
export const NOT_HERE = 'antler is not set up for this directory and no antler write has been queued in this session, so there is no write queue here.'

// The command cannot be unregistered, so `command.run` answers "not here" while
// the queue is not wanted; registering is done once per session and only where
// the UI exists: after the first queued write, or where antler is placed (C4).
let registered = new Set<string>()

export async function syncCommand($: EngineInterface): Promise<void> {
  if (registered.size === 1 + DECISION_COMMANDS.length) return
  try {
    if (!(await queueActive($))) return
    // Every queue command is `immediate`: it must work while the agent is
    // mid-turn, which is when a write is waiting, and opening the list is how
    // the person sees what waits. Each name once, so a retry after a failure
    // does not register the others again.
    const specs = [
      { name: QUEUE_COMMAND, description: 'Approve or deny the antler writes waiting for you', immediate: true as const },
      ...DECISION_COMMANDS.map((c) => ({
        name: c.name,
        description: c.description,
        ...(c.argumentHint === '' ? {} : { argumentHint: c.argumentHint }),
        immediate: true as const,
      })),
    ]
    for (const spec of specs) {
      if (registered.has(spec.name)) continue
      await $.command.register(spec)
      registered.add(spec.name)
    }
  } catch {
    // Retried at the next turn; a missing command costs a shortcut, never a write.
  }
}

export function forgetCommand(): void {
  registered = new Set()
}

// A queued write never opens the pane unasked: it would take the screen from
// whatever the person is doing. The toast says it is waiting, the strip
// stays, and the command opens the pane.
export async function announce($: EngineInterface, item: Item): Promise<void> {
  // The write is queued whatever happens here; nothing in this may fail the call.
  try {
    $.ui.toast(`antler write #${item.id} queued`)
    await syncCommand($)
    // Every way a write is queued ends here. In a turn this does nothing: the
    // turn's end starts it. A background agent's write has no such end.
    await armAuto($)
  } catch {
    // The strip still says it is waiting.
  }
}
