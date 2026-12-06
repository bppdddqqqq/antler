import type { EngineInterface } from 'claude-code'

import type { Routine } from './orchestrator'
import { prReviewRoutine } from './routine'
import type { Settings } from './settings'

// The registry: every routine the orchestrator runs, bound to the engine of
// the hook that asks. A routine's methods take no `$`: the engine's hooks scan
// refuses to load a module that passes `$` to a value (an object's method, a
// parameter), so each routine is made here, by a function declaration given
// `$`, and its methods close over it, passing it on only to declared
// functions. PR review is the one routine.
export function routinesFor($: EngineInterface, settings: Settings): Routine[] {
  return [prReviewRoutine($, settings)]
}
