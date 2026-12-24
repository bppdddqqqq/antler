import type { Elements, On, RenderSurface } from 'claude-code'

import { toldFor } from './model'
import { clean } from './outcome'
import { COLOUR, ICON, oneLine } from './sheet'
import type { Told, ToldStep } from '../types'

// The `[antler-queue]` result message as a person sees it: one line per decided
// write instead of the agent's whole report. The message itself is unchanged,
// byte for byte; only its transcript row is drawn differently. It only draws:
// no Button, no Link, nothing that decides, nothing that reaches antler.
//
// The lines come from what `deliver` recorded for this exact text, never from
// the text itself: a command or a server's output inside the message cannot
// shift a line or add one. No record (a message from an earlier build), no card.
//
// A quiet round (decide.ts) is no prompt: its card is the `antler.decided`
// row, drawn here from the row's data, and its message, should the engine draw
// it as a user message, is one dim line, since the person saw the card already.

const HEAD = '[antler-queue] Decisions on queued antler writes:'
const TIMED = ' (may have been sent; check the server)'

const CUT = 160
const short = (s: string) => {
  const one = oneLine(clean(s.split('\n').find((l) => l.trim() !== '') ?? ''))
  return one.length > CUT ? `${one.slice(0, CUT - 1)}…` : one
}
const or = (s: string, none: string) => (s === '' ? none : s)

const CHANGED = ' (changed before it was sent)'

// The head names auto-approve only when all of the round was its doing.
function headOf(decisions: readonly Told[]): string {
  const n = decisions.length
  if (n > 0 && decisions.every((d) => d.auto === 'auto')) return `antler · ${n} auto-approved`
  if (n > 0 && decisions.every((d) => d.auto === 'bypass')) return `antler · ${n} bypassed`
  return `antler · ${n} decision${n === 1 ? '' : 's'}`
}

// The card's lines below its head: one per decided write, one per chain step.
function cardRows(decisions: readonly Told[]): { key: string; text: string }[] {
  const rows: { key: string; text: string }[] = []
  for (const d of decisions) {
    const who = d.agent !== undefined ? ` (agent ${oneLine(clean(d.agent))})` : ''
    const head = `#${d.id}${who} ${oneLine(clean(d.title))}`
    const line = short(d.line)
    if (d.status === 'denied') {
      rows.push({ key: `d${d.id}`, text: `${ICON.denied} ${head} denied: ${or(line, '(none given)')}` })
      continue
    }
    if (d.steps === undefined) {
      const end = d.status === 'sent' ? `→ ${or(line, '(no output)')}${d.changed ? CHANGED : ''}` : `failed: ${or(line, '(no output)')}${d.timedOut ? TIMED : ''}`
      rows.push({ key: `d${d.id}`, text: `${ICON[d.status]} ${head} ${end}` })
      continue
    }
    rows.push({ key: `d${d.id}`, text: `${ICON[d.status]} ${head}` })
    for (const s of d.steps) {
      const sl = short(s.line)
      const body = s.status === 'sent'
        ? `${ICON.sent} sent → ${or(sl, '(no output)')}${s.changed ? CHANGED : ''}`
        : s.status === 'failed'
          ? `${ICON.failed} failed: ${or(sl, '(no output)')}${s.timedOut ? TIMED : ''}`
          : s.status === 'struck'
            ? (s.held ? '⏸ held for rework' : `⊘ struck${sl === '' ? '' : ` — ${sl}`}`)
            : `⊘ not run${sl === '' ? '' : ` — ${sl}`}`
      rows.push({ key: `d${d.id}.${s.n}`, text: `  #${d.id}.${s.n} ${body}` })
    }
  }
  return rows
}

// The text of a quiet round's `antler.decided` row: the card's lines, so the
// terminal's own drawing (the first line, dim, where no hook draws the row)
// and an export say what the card says.
export function decidedText(decisions: readonly Told[]): string {
  return [headOf(decisions), ...cardRows(decisions).map((r) => r.text)].join('\n')
}

// The card, in the table of whichever surface draws it.
function card({ Box, Text }: Elements[RenderSurface], decisions: readonly Told[]) {
  const bad = decisions.some((d) => d.status !== 'sent')
  return (
    <Box flexDirection="column" borderStyle="round" borderColor={bad ? COLOUR.failed : COLOUR.sent}>
      <Text key="head" bold>{headOf(decisions)}</Text>
      {cardRows(decisions).map((r) => <Text key={r.key}>{r.text}</Text>)}
    </Box>
  )
}

const isRecord = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v)
const STATUSES: readonly string[] = ['sent', 'failed', 'denied']
const STEP_STATUSES: readonly string[] = ['sent', 'failed', 'notrun', 'struck']

function stepOf(v: unknown): ToldStep | null {
  if (!isRecord(v) || !Number.isFinite(v.n) || !STEP_STATUSES.includes(v.status as string)
    || typeof v.line !== 'string' || typeof v.timedOut !== 'boolean' || (v.held !== undefined && v.held !== true) || (v.changed !== undefined && v.changed !== true)) return null
  return { n: v.n as number, status: v.status as ToldStep['status'], line: v.line, timedOut: v.timedOut, ...(v.held === true ? { held: true as const } : {}), ...(v.changed === true ? { changed: true as const } : {}) }
}

function decisionOf(v: unknown): Told | null {
  if (!isRecord(v) || !Number.isFinite(v.id) || !STATUSES.includes(v.status as string) || typeof v.title !== 'string'
    || typeof v.line !== 'string' || typeof v.timedOut !== 'boolean' || (v.agent !== undefined && typeof v.agent !== 'string')
    || (v.auto !== undefined && v.auto !== 'auto' && v.auto !== 'bypass') || (v.changed !== undefined && v.changed !== true)) return null
  let steps: ToldStep[] | undefined
  if (v.steps !== undefined) {
    if (!Array.isArray(v.steps)) return null
    steps = []
    for (const s of v.steps) {
      const step = stepOf(s)
      if (step === null) return null
      steps.push(step)
    }
  }
  return {
    id: v.id as number,
    ...(typeof v.agent === 'string' ? { agent: v.agent } : {}),
    status: v.status as Told['status'],
    title: v.title,
    line: v.line,
    timedOut: v.timedOut,
    ...(v.auto === 'auto' || v.auto === 'bypass' ? { auto: v.auto } : {}),
    ...(v.changed === true ? { changed: true as const } : {}),
    ...(steps !== undefined ? { steps } : {}),
  }
}

// A row's `data` as the decisions it should hold, or null. It is read back from
// the transcript file, which anyone can edit: every field is checked and the
// record rebuilt from what passed, and each string is still cleaned when drawn.
function decisionsOf(data: unknown): Told[] | null {
  if (!isRecord(data) || !Array.isArray(data.decisions) || data.decisions.length === 0) return null
  const out: Told[] = []
  for (const d of data.decisions) {
    const told = decisionOf(d)
    if (told === null) return null
    out.push(told)
  }
  return out
}

export function registerSummary(on: On): void {
  on('ui.render', { component: 'UserMessage' }, async ($, e, next) => {
    const { text, origin, isExpanded } = e.props
    if (origin.kind !== 'plugin' || origin.name !== 'antler' || isExpanded === true || !text.startsWith(HEAD)) return next(e)
    const decisions = await toldFor($, text)
    if (decisions === null) return next(e)
    const table = $.ui.resolve(e)
    if (decisions === 'quiet') return <table.Text dimColor>{HEAD}</table.Text>
    return card(table, decisions)
  }).catch(($, e, next) => next(e))

  // A quiet round's card (decide.ts), drawn from the row's data; a row whose
  // data is not a record of decisions is drawn as the engine draws it.
  on('ui.render', { plugin: 'antler', component: 'decided' }, async ($, e, next) => {
    const decisions = decisionsOf((e.props as { data?: unknown }).data)
    if (decisions === null) return next(e)
    return card($.ui.resolve(e), decisions)
  }).catch(($, e, next) => next(e))
}
