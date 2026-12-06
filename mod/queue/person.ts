import type { EngineInterface } from 'claude-code'

import { clean } from './outcome'

// Who may decide. Every decision core in this mod (`decide.ts`'s approve,
// deny, strike and dismiss, the orchestrator's `approve`) assumes the slash
// command that asked was the person's. A slash command is not always typed:
// the model can schedule one (CronCreate's `prompt`, ScheduleWakeup, /loop),
// another session's model can send one (SendMessage), a plugin can submit
// one as the user's (`$.prompt.submit({ asUser })`), and a message relayed
// from a channel can carry one. The engine stamps each run's origin on
// `command.run` (`e.origin`, a PromptOrigin: "a closed set, never a text
// prefix"), and these are the ones that are the person's own hand:
//
//   composer  Enter at the prompt, "as the engine stamped it (never presumed
//             from an unstamped command)"
//   bridge    the person's own message from a Remote Control client
//   sdk       the SDK host's turn, which is how the desktop app hands over
//             what the person typed in it; the model cannot make one
//
// Everything else -- a scheduled prompt, a peer session, a plugin, a task's
// notification, a channel, a turn nobody stamped, and a run with no origin at
// all -- decides nothing.
const PERSON: readonly string[] = ['composer', 'bridge', 'sdk']

type Origin = { kind?: unknown; name?: unknown } | null | undefined

export function byPerson(origin: Origin): boolean {
  return typeof origin?.kind === 'string' && PERSON.includes(origin.kind)
}

// Where a refused run came from, in words: the engine's own kind where it has
// none here, cleaned, as a plugin's name is, because either is drawn.
function fromWhere(origin: Origin): string {
  const kind = typeof origin?.kind === 'string' ? origin.kind : ''
  if (kind === 'scheduled-trigger') return 'a scheduled prompt'
  if (kind === 'peer' || kind === 'peer-send-message') return 'another session'
  if (kind === 'plugin') return `the ${clean(String(origin?.name ?? '')).trim() || 'unnamed'} plugin`
  if (kind === 'task-notification') return "a background task's notification"
  if (kind === '') return 'nowhere the engine named'
  return clean(kind)
}

// The answer to a command the person did not type, and a toast so the person
// hears of it whatever the model makes of the answer. `what` says what the
// command does, for the answer's first words. A function declaration: the
// engine's hooks scan follows `$` into nothing else.
export function notThePerson($: EngineInterface, command: string, what: string, origin: Origin): string {
  const from = fromWhere(origin)
  try {
    $.ui.toast(`antler: /${command} from ${from} was refused; only a command you type decides`)
  } catch {
    // The answer below still says it.
  }
  return (
    `Not run: /${command} ${what}, and only a command the person types at the prompt does that. ` +
    `This one came from ${from}, so nothing was changed. The person can type it themselves.`
  )
}
