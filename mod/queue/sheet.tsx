import type { Card, CardStep, Field, Item, Status } from '../types'
import { clip } from './fields'
import { stepEnd } from './model'
import { clean } from './outcome'

// The body of a write's card, shared by the card under a tool call (card.tsx)
// and the card in a decision command's reply: the same lines either way.

export const COLOUR: Record<Status, string> = {
  waiting: 'yellow',
  approved: 'yellow',
  inflight: 'blue',
  sent: 'green',
  failed: 'red',
  denied: 'red',
}
export const ICON: Record<Status, string> = { waiting: '⏳', approved: '⏳', inflight: '↗', sent: '✅', failed: '❌', denied: '❌' }

const TIMED_OUT = 'may have been sent; check the server'

type StepEnd = ReturnType<typeof stepEnd>
type Ending = { status: Status; outcome?: string; reason?: string; timedOut?: boolean; steps: StepEnd[] }

// How the write stands: the live item while the queue holds it, else the final
// state written into the card when the agent was told. Neither: it left the
// queue waiting (withdrawn, or dropped at session end), so it was never sent.
function endingOf(card: Card, live: Item | undefined): Ending | null {
  if (live) {
    return {
      status: live.status,
      ...(live.outcome !== undefined ? { outcome: live.outcome } : {}),
      ...(live.reason !== undefined ? { reason: live.reason } : {}),
      ...(live.timedOut !== undefined ? { timedOut: live.timedOut } : {}),
      steps: (live.steps ?? []).map(stepEnd),
    }
  }
  if (card.final) return { ...card.final, steps: card.final.steps ?? [] }
  return null
}

// A value drawn on one line: a field's label, the card's title.
export const oneLine = (s: string) => s.replace(/\n/g, ' ')
const firstLine = (s: string) => clean(s).split('\n').find((l) => l.trim() !== '') ?? ''

// A labelled row: the label padded to `width`, continuation lines indented
// under the value.
function labelled(label: string, value: string[], width: number): string[] {
  const pad = ' '.repeat(width)
  return value.map((l, i) => (i === 0 ? oneLine(label).padEnd(width) : pad) + l)
}

export const widthOf = (labels: string[]) => Math.max(0, ...labels.map((l) => oneLine(l).length)) + 2

export function fieldRows(fields: Field[], width: number, expanded: boolean): string[] {
  return fields.flatMap((f) => labelled(f.label, clip(f.value, expanded), width))
}

function singleBody(card: Card, end: Ending | null, expanded: boolean): string[] {
  const outcomeLabel = end?.status === 'failed' ? ['Error'] : end?.status === 'denied' ? ['Reason'] : []
  const width = widthOf([...card.fields.map((f) => f.label), ...outcomeLabel])
  const out = fieldRows(card.fields, width, expanded)
  if (end === null) out.push('not sent')
  else if (end.status === 'sent') out.push(`→ ${firstLine(end.outcome ?? '') || '(no output)'}`)
  else if (end.status === 'failed') out.push(...labelled('Error', [...clip(clean(end.outcome ?? ''), expanded), ...(end.timedOut ? [TIMED_OUT] : [])], width))
  else if (end.status === 'denied') out.push(...reason(end, width, expanded))
  return out
}

function reason(end: Ending, width: number, expanded: boolean): string[] {
  const words = clean(end.reason ?? '')
  return labelled('Reason', words.trim() === '' ? ['(none given)'] : clip(words, expanded), width)
}

function stepStatus(s: StepEnd | undefined, expanded: boolean): string[] {
  switch (s?.status) {
    case 'sent':
      return [`✅ sent → ${firstLine(s.outcome ?? '') || '(no output)'}`]
    case 'failed': {
      // As a single write's card: a step that timed out may have been sent.
      const lines = [...clip(clean(s.outcome ?? ''), expanded), ...(s.timedOut ? [TIMED_OUT] : [])]
      const head = '❌ failed: '
      return lines.map((l, i) => (i === 0 ? head : ' '.repeat(head.length)) + l)
    }
    case 'notrun': {
      // Why it did not run, when the store says (a reload cut the chain off).
      const why = firstLine(s.outcome ?? '')
      return [why === '' ? '⊘ not run' : `⊘ not run — ${why}`]
    }
    case 'struck': {
      // Never sent: held only because another step was, or struck with the person's reason.
      if (s.struck?.held) return ['⏸ held for rework']
      const why = firstLine(s.struck?.reason ?? '')
      return [why === '' ? '⊘ struck' : `⊘ struck — ${why}`]
    }
    case 'waiting':
      return ['⏳ waiting']
    case 'inflight':
      return ['↗ inflight']
    default:
      return []
  }
}

// Each step numbered, its title then its fields on the numbered line and
// under it, indented by the number's width, then how that step ended
// (`statusOf`; nothing while the call has not been queued yet).
export function stepRows(steps: CardStep[], statusOf: (n: number) => string[], expanded: boolean): string[] {
  const out: string[] = []
  for (const step of steps) {
    const num = `#${step.n}. `
    const indent = ' '.repeat(num.length)
    const title = oneLine(step.title)
    const inner = [
      ...(title !== '' ? [title] : []),
      ...fieldRows(step.fields, widthOf(step.fields.map((f) => f.label)), expanded),
      ...statusOf(step.n),
    ]
    out.push(...(inner.length === 0 ? [''] : inner).map((l, i) => (i === 0 ? num : indent) + l))
  }
  return out
}

function chainBody(card: Card, end: Ending | null, expanded: boolean): string[] {
  // A denied chain's steps keep `waiting` in the store; none of them ran,
  // and the header and the reason already say so.
  const out = stepRows(card.steps ?? [], (n) => (end?.status === 'denied' ? [] : stepStatus(end?.steps.find((s) => s.n === n), expanded)), expanded)
  if (end === null) out.push('not sent')
  else if (end.status === 'denied') out.push(...reason(end, widthOf(['Reason']), expanded))
  return out
}

// The card as lines: its header, the colour it draws in, whether it is dim (a
// removed write), and the body rows.
export function cardLines(card: Card, live: Item | undefined, expanded: boolean): { head: string; colour: string; dim: boolean; body: string[] } {
  const end = endingOf(card, live)
  const head = end === null
    ? `⊘ REMOVED · #${card.id} · ${oneLine(card.title)}`
    : `${ICON[end.status]} ${end.status.toUpperCase()} · #${card.id} · ${oneLine(card.title)}`
  const body = card.steps ? chainBody(card, end, expanded) : singleBody(card, end, expanded)
  return { head, colour: end === null ? 'gray' : COLOUR[end.status], dim: end === null, body }
}
