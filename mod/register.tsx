import type { Register } from 'claude-code'

import { autoLevel, setAutoDefaults } from './queue/auto'
import { registerBinaryCheck } from './queue/binary'
import { registerCard } from './queue/card'
import { offerDelivery, setRoutineSink } from './queue/decide'
import { registerQueue } from './queue/hooks'
import { alerting, autoArmed, listQueue, stripShown, stripText } from './queue/model'
import { registerPane } from './queue/pane'
import { registerSummary } from './queue/summary'
import { registerAgentHooks } from './review/agents'
import { registerGate } from './review/gate'
import { lineWarns, reviewLineText } from './review/line'
import { readReviewLine } from './review/model'
import { registerLineWatch, registerOrchestrator } from './review/orchestrator'
import { reviewSink } from './review/outcome'
import { readSettings } from './review/settings'

// The antler write queue, the strip above the prompt that names what waits,
// and the orchestrator that runs routines on a timer in the session made so,
// whose line sits beneath the strip.

export const register: Register = (on, options) => {
  // The PR review agents' gate first: a plugin's hooks nest in registration
  // order, first outermost, so it refuses a review agent's call before the
  // queue's Bash hook could queue that agent's antler write for the person.
  registerGate(on)
  setAutoDefaults(options)
  registerQueue(on)
  // Every session records how the review chains it ran ended, whichever
  // holds the role: the routine's outcomes go to its sink, never to the agent.
  // Set here, in a hook, because the sink needs this hook's `$` and the
  // engine's hooks scan lets `$` be handed on only to a declared function.
  // A reload sets it again in the module copy it loads; until then, what is
  // ready waits in the queue. The matcher keeps the registration from being
  // bare, as the queue's own are.
  on('session.start', { cwd: /^/ }, async ($, e, next) => {
    setRoutineSink((items) => reviewSink($, items))
    try {
      offerDelivery($)
    } catch {
      // The next decision, or the queue's safety net, offers it.
    }
    return next(e)
  })
  // Whether the plugin has an antler to run, and of its own version: said
  // once per plugin version to the person, with how to install the match.
  registerBinaryCheck(on)
  registerCard(on)
  registerSummary(on)
  registerPane(on)
  // The routines are the registry's (`review/routines.ts`), each bound to
  // the engine of the hook that runs it.
  registerOrchestrator(on, readSettings(options))
  // Every other session's line: the marker, read once a minute.
  registerLineWatch(on)
  // The review agents hidden from the model, and their answers to the routine.
  registerAgentHooks(on)

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    // Waiting writes keep their strip wherever the person has gone since (C4).
    const level = await autoLevel($)
    // A hidden strip still says that nothing asks: the one thing not to forget.
    const shown = await stripShown($)
    const stripLine = e.props.hasSurvey || (!shown && level !== 'bypass') ? null : stripText(shown ? await listQueue($) : [], e.props.bodyColumns, { level, armed: await autoArmed($) })
    // The review line from its atom alone: what it says is read on a
    // one-minute clock, never here, so a drawing never waits on the disk. A
    // copy before the line had views kept its text there: drawn as nothing.
    const view = e.props.hasSurvey ? null : await readReviewLine($)
    const reviewText = view !== null && typeof view === 'object' ? reviewLineText(view, e.props.bodyColumns) : null
    if (stripLine === null && reviewText === null) return next(e)

    const { Box, Text } = $.ui.resolve(e)
    // The warning colour is the turn-end notice: the agent has stopped and
    // writes are still waiting on the person. The line's is a failure, the
    // servers out of reach, or a problem it met.
    // Bypass is in it throughout: nothing asks while it is on.
    const alert = stripLine !== null && (level === 'bypass' || (await alerting($)))
    return (
      <Box flexDirection="column" width={e.props.bodyColumns}>
        {stripLine !== null ? <Text color={alert ? 'warning' : undefined}>{stripLine}</Text> : null}
        {reviewText !== null && view !== null ? <Text color={lineWarns(view) ? 'warning' : undefined}>{reviewText}</Text> : null}
      </Box>
    )
  })
}
