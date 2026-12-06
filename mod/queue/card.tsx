import type { On } from 'claude-code'

import { fieldsFromInput, requestContent, toolTitle } from './fields'
import { cardById, readCard } from './model'
import { clean } from './outcome'
import { cardLines, fieldRows, oneLine, stepRows, widthOf } from './sheet'
import { isToolEntry } from './toolwrite'
import type { ToolEntry } from './toolwrite'

// The card under an antler write tool call's transcript row: what the call
// files, a field to a line, and how it ended. It only draws: no Button, no
// Link, nothing that decides (the pane and `/antler-approve` are the one gate),
// and nothing that reaches antler. It reads the card and the live item through
// `readCard`, so a reload, which keeps `$.state`, still draws it.

const PREFIX = 'mcp__antler__'
const DECISION = /^antler-(approve|approve-all|deny|deny-all)$/
// The engine hands over the reply as it shows it, with the plugin's name in
// front of the first line (`antler: #1 approved`); without the optional prefix
// the first decision, and so every single-id reply, never drew its card.
const LINE = /^(?:antler: )?#(\d+) (approved|denied)$/
// Nothing is filed by taking writes back.
const REMOVE = `${PREFIX}queue_remove`
const REQUEST = `${PREFIX}request_writes`

// What a call still running files, from its own input: it has no write
// number and no status yet. A `request_writes` line is read as written, with
// no registry (drawing never reaches antler), so its flags show as written; a
// `{tool, args}` entry shows its arguments, as that tool's call would.
function draft(tool: string, input: unknown, expanded: boolean): { title: string; body: string[] } | null {
  if (input === null || typeof input !== 'object') return null
  const given = input as Record<string, unknown>
  if (tool === REQUEST) {
    const commands: unknown[] = Array.isArray(given.commands) ? given.commands : []
    const lines = commands.flatMap((c, k): { n: number; command?: string; call?: ToolEntry }[] =>
      typeof c === 'string' ? [{ n: k + 1, command: c }] : isToolEntry(c) ? [{ n: k + 1, call: c }] : [])
    if (lines.length === 0) return null
    const c = requestContent(lines, [])
    const body = c.steps ? stepRows(c.steps, () => [], expanded) : fieldRows(c.fields, widthOf(c.fields.map((f) => f.label)), expanded)
    return { title: c.title, body }
  }
  const fields = fieldsFromInput(given)
  return { title: toolTitle(tool.slice(PREFIX.length), fields), body: fieldRows(fields, widthOf(fields.map((f) => f.label)), expanded) }
}

export function registerCard(on: On): void {
  on('ui.render', { component: 'ToolUse' }, async ($, e, next) => {
    const tool = e.props.tool
    if (!tool.startsWith(PREFIX) || tool === REMOVE) return next(e)
    const got = await readCard($, e.props.tool_use_id)
    if (got === null) {
      // Once the call resolved with no card it was refused: nothing was queued.
      const d = e.props.isRunning === true ? draft(tool, e.props.input, e.props.isExpanded === true) : null
      if (d === null) return next(e)
      const row = await next(e)
      const { Box, Text } = $.ui.resolve(e)
      return (
        <Box flexDirection="column" borderStyle="round" borderColor="gray">
          {row}
          <Text key="head" bold>{oneLine(clean(d.title))}</Text>
          {d.body.map((l, i) => <Text key={`l${i}`}>{l}</Text>)}
        </Box>
      )
    }
    const { card, live } = got
    const { head, colour, dim, body } = cardLines(card, live, e.props.isExpanded === true)

    const row = await next(e)
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box flexDirection="column" borderStyle="round" borderColor={colour}>
        {row}
        <Text key="head" bold={!dim} dimColor={dim} color={dim ? undefined : colour}>{head}</Text>
        {body.map((l, i) => <Text key={`l${i}`} dimColor={dim}>{l}</Text>)}
      </Box>
    )
  }).catch(($, e, next) =>
    // `next` is replay-safe here: when the hook had drawn the row before it
    // failed, this hands that row back without drawing it again; when it had
    // not, the row is drawn once. Either way the call shows as the engine draws
    // it, so `next.called` needs no branch here.
    next(e),
  )
  // The same card inside the reply of a decision command: the engine's row is
  // replaced by one tree, so the reply is not shown twice. The text is the
  // reply as the agent got it, drawn line by line; a line naming a carded id
  // becomes that id's card, every other line stays as written.
  on('ui.render', { component: 'CommandOutput' }, async ($, e, next) => {
    if (!DECISION.test(e.props.command) || e.props.isErrored) return next(e)
    const rows: Array<{ line: string } | { id: number; found: NonNullable<Awaited<ReturnType<typeof cardById>>> }> = []
    let any = false
    for (const line of e.props.text.split('\n')) {
      const m = LINE.exec(line)
      const found = m ? await cardById($, Number(m[1])) : null
      if (m && found) {
        rows.push({ id: Number(m[1]), found })
        any = true
      } else rows.push({ line })
    }
    if (!any) return next(e)
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {rows.map((r, k) => {
          if ('line' in r) return <Text key={`t${k}`}>{clean(r.line)}</Text>
          const { head, colour, dim, body } = cardLines(r.found.card, r.found.live, false)
          return (
            <Box key={`c${k}`} flexDirection="column" borderStyle="round" borderColor={colour}>
              <Text key="head" bold={!dim} dimColor={dim} color={dim ? undefined : colour}>{head}</Text>
              {body.map((l, i) => <Text key={`l${i}`} dimColor={dim}>{l}</Text>)}
            </Box>
          )
        })}
      </Box>
    )
  }).catch(($, e, next) => next(e))
}
