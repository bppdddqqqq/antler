import type { EngineInterface, On } from 'claude-code'

import { approve, deny, dismiss, listDeciding, listHasKeyboard, maybeDeliver, offerDelivery, strike } from './decide'
import type { IdReport } from './decide'
import { queueActive } from './gate'
import { detailsShown, listQueue, showDetails } from './model'
import type { Item, Status, Step } from './model'
import { NOT_HERE, PANE, PANE_TITLE } from './open'
import { clean } from './outcome'
import { byPerson, notThePerson } from './person'

// The list (`/antler-queue`): the engine's own menu, then its question
// dialog, so it behaves like the built-in menus and needs no Tab. Arrows move,
// Enter picks, Esc returns to the prompt. Every decision goes through the
// decide core (`decide.ts`), which mints the Decision and sends; this file
// only draws, asks, and says whether the list has the keyboard.

const MENU = 'queue'
const ALL = 'all'
const APPROVE_ALL = 'Approve all waiting'

// The dialog's labels carry the id (Ruling 8): the engine takes free text
// typed under Other that equals a label as that option, and a reason such as
// "Approve" must stay a reason, never become an approval.
const APPROVE = (id: number) => `Approve #${id}`
const DENY = (id: number) => `Deny #${id}`
const DETAILS = (id: number) => `Show details #${id}`
// Offered only on a routine chain, whose steps the person may strike one by
// one; an agent's chain is decided whole.
const STRIKE = (id: number) => `Strike from #${id}`
// The reason step offers these beside Other (Ruling 7): the engine pads a
// dialog with fewer than two options, so Other alone is not a dialog it draws.
const NO_REASON = 'No reason'
const REASONS = [NO_REASON, 'Not needed', 'Wrong target or content'] as const
// Dismiss is in Deny's reason step, first, rather than a fifth option of the
// dialog: the engine's dialog takes two to four options (`AskOptions`), and a
// routine chain's already has four. Any other reason denies, which the routine
// reworks; a dismissal is not reworked.
const DISMISS_REASON = 'Dismiss — do not rework'

// The strike picker: while it is set and that chain still has a step to
// strike, the menu lists those steps and Back instead of the queue. A step's
// value is `<id>.<n>`, which no item's id is, so the two menus' values never
// mix.
const BACK = 'back'
const STEP_VALUE = /^(\d+)\.(\d+)$/
let striking: number | undefined

// Whether the list has the keyboard is decided by the delivery gate, live
// (`decide.ts`'s `listHolds`): a pick being decided, or the pane focused on any
// surface as the engine says when asked. This file reports the pick, keeps
// the last drawing's word for where the engine cannot be asked, and asks the
// gate again whenever the keyboard may have left. A pick holds until its
// decision is stored, so a dialog closing never lets a message out ahead of
// the decision it just made.
let picking = false
// Each surface's last drawing's word on the keyboard, so the keyboard leaving
// the list on a surface asks the gate once.
const drawnFocused = new Map<string, boolean>()
// The option last picked, so the menu's cursor stays on it when it redraws.
let lastPick: string | undefined

// The keyboard may have left the list: ask the gate now. Never from inside a
// drawing, where a state write is refused: a delivery whose submit went in and
// whose bookkeeping was refused would be told twice.
function released($: EngineInterface): void {
  void maybeDeliver($).catch(() => undefined)
}

// A session starts at the prompt (a reload redraws an open pane, focus and all).
export function forgetList(): void {
  picking = false
  lastPick = undefined
  striking = undefined
  drawnFocused.clear()
  listDeciding(false)
  listHasKeyboard(false)
}

// A surface leaving draws nothing more: the gate asks the engine which panes
// still hold the keyboard.
export function surfaceLeft($: EngineInterface): void {
  listHasKeyboard(false)
  released($)
}

const STATUS: Record<Status, string> = {
  waiting: 'waiting',
  approved: 'approved',
  inflight: 'sending',
  sent: 'sent',
  failed: 'failed',
  denied: 'denied',
}

// One line, nothing the agent wrote can drive the terminal.
const oneLine = (s: string) => clean(s).replace(/\s+/g, ' ').trim()

// The command as the menu names it: its words up to the first flag, so a long
// `-m` body never reaches a menu row (`pr comment 841`); a chain by its length.
function what(i: Item): string {
  if (i.steps !== undefined && i.steps.length > 1) return `chain of ${i.steps.length}`
  const words: string[] = []
  for (const a of i.argv.slice(1)) {
    if (a.startsWith('-')) break
    words.push(a)
  }
  return oneLine(words.join(' '))
}

const where = (i: Item) => oneLine(i.cwd.split('/').filter(Boolean).pop() ?? i.cwd)

const menuLabel = (i: Item) => `#${i.id}  ${what(i)}  ${where(i)}  ${STATUS[i.status]}`

const lines = (text: string) => clean(text).replace(/\s+$/, '').split('\n')

// The pane drawn again: what it shows changed (details, a decided row).
function redraw($: EngineInterface): void {
  try {
    $.ui.invalidate('ui.render')
  } catch {
    // The next drawing shows it.
  }
}

async function detailsOf($: EngineInterface, id: number | undefined): Promise<void> {
  await showDetails($, id)
  redraw($)
}

function tell($: EngineInterface, reports: readonly IdReport[]): void {
  for (const r of reports) if (!r.ok && r.why) $.ui.toast(r.why)
}

// The dialog's question names the write and warns when its preview failed. A
// chain is judged by its steps (its own preview is its first step's), and a
// struck step is never sent, so its preview does not count.
function question(i: Item): string {
  const ok = i.steps !== undefined ? i.steps.every((s) => s.status === 'struck' || s.previewOk) : i.previewOk
  const warn = ok ? '' : ' Its preview failed, so it will likely fail.'
  return `#${i.id} ${what(i)} in ${where(i)}.${warn} Approve it?`
}

// A step as the strike picker and the details name it: its command, on one line.
const stepTitle = (s: Step) => oneLine(s.command)

// The steps the strike picker offers: those of a waiting routine chain still
// waiting. None when the chain was decided meanwhile, or every step is struck.
const strikable = (i: Item | undefined): Step[] =>
  i !== undefined && i.status === 'waiting' && i.origin !== undefined ? (i.steps ?? []).filter((s) => s.status === 'waiting') : []

// How a struck step is told in the details: held only because another was, or
// struck with the person's reason.
const struckWords = (s: Step) =>
  s.struck?.held ? 'held for rework' : s.struck !== undefined && s.struck.reason.trim() !== '' ? `struck — ${oneLine(s.struck.reason)}` : 'struck'

// Undefined when the person dismissed the dialog.
async function ask($: EngineInterface, q: string, header: string, options: readonly string[]): Promise<string | undefined> {
  try {
    return await $.ui.ask(q, { header, options })
  } catch {
    return undefined
  }
}

// A picked waiting item: Approve, Strike (a routine chain), Deny (then a
// reason, or for a routine item Dismiss), Show details, or a reason typed
// under Other. A dismissal of the dialog changes nothing. Show details does not
// ask again (Ruling 5): the whole preview is drawn under the menu, where the
// pane's own scrolling reaches all of it and the keyboard is back on the menu,
// its cursor on this item; picking the item again opens the dialog. Strike
// does not ask again either: the menu becomes the strike picker, with the
// chain's details under it.
async function decideOne($: EngineInterface, id: number): Promise<void> {
  const i = (await listQueue($)).find((x) => x.id === id)
  if (i === undefined) return
  if (i.status !== 'waiting') return detailsOf($, id)
  const routine = i.origin !== undefined
  const canStrike = routine && strikable(i).length > 0
  const a = await ask($, question(i), 'antler', canStrike ? [APPROVE(id), STRIKE(id), DENY(id), DETAILS(id)] : [APPROVE(id), DENY(id), DETAILS(id)])
  if (a === undefined || a.trim() === '') return
  if (a === DETAILS(id)) return detailsOf($, id)
  if (a === APPROVE(id)) {
    // Not waited for: the sends run behind the menu, which stays usable.
    tell($, await approve($, [id], 'dialog'))
    return
  }
  if (canStrike && a === STRIKE(id)) {
    striking = id
    return detailsOf($, id)
  }
  let reason = a
  if (a === DENY(id)) {
    const r = routine
      ? await ask($, `Type the reason under Other, or pick one. Why deny #${id}? Denied, it is reworked; dismissed, it is not.`, 'Deny', [DISMISS_REASON, ...REASONS])
      : await ask($, `Type the reason under Other, or pick one. Why deny #${id}?`, 'Deny', REASONS)
    if (r === undefined) return
    if (routine && r === DISMISS_REASON) {
      tell($, await dismiss($, [id]))
      return
    }
    reason = r.trim() === '' || r === NO_REASON ? '' : r
  }
  tell($, await deny($, [id], reason))
}

// A step picked in the strike picker: its reason asked as a deny's is, then
// struck. The picker stays on the chain's steps until Back; once none is left
// to strike (the chain was decided, or every step is struck) the menu is the
// queue's own again, as the drawing finds it.
async function strikeOne($: EngineInterface, id: number, n: number): Promise<void> {
  const s = strikable((await listQueue($)).find((x) => x.id === id)).find((x) => x.n === n)
  if (s === undefined) return
  const r = await ask($, `Type the reason under Other, or pick one. Why strike #${id}.${n} ${stepTitle(s)}?`, 'Strike', REASONS)
  if (r === undefined) return
  tell($, [await strike($, id, n, r.trim() === '' || r === NO_REASON ? '' : r)])
}

// One pick at a time: a second while a dialog is up would stack another
// dialog; the first one's answer settles it.
async function pick($: EngineInterface, value: string): Promise<void> {
  if (picking) return
  picking = true
  lastPick = value
  listDeciding(true)
  try {
    // Back to the queue's own menu, its cursor on the chain whose details
    // the picker showed.
    if (value === BACK) {
      striking = undefined
      return
    }
    const st = STEP_VALUE.exec(value)
    if (st !== null) return await strikeOne($, Number(st[1]), Number(st[2]))
    // A pick from the queue's own menu: drawn only once the picker's chain has
    // nothing left to strike, so the picker is closed for good.
    striking = undefined
    if (value === ALL) {
      const ids = (await listQueue($)).filter((i) => i.status === 'waiting').map((i) => i.id)
      if (ids.length === 0) {
        $.ui.toast('No antler writes are waiting.')
        return
      }
      tell($, await approve($, ids, 'menu'))
      return
    }
    const id = Number(value)
    const i = (await listQueue($)).find((x) => x.id === id)
    if (i === undefined) return
    if (i.status !== 'waiting') return detailsOf($, id)
    // The details of another item would sit under this item's dialog.
    if ((await detailsShown($)) !== id) await detailsOf($, undefined)
    await decideOne($, id)
  } finally {
    // Back to the menu, where the pane still holds the keys. Only then is
    // the pick let go, and the gate asks the engine whether the list still
    // has the keyboard: several picks in one visit are one message.
    await Promise.resolve()
      .then(() => $.ui.focus({ requestId: PANE, key: MENU }))
      .catch(() => undefined)
    picking = false
    listDeciding(false)
    redraw($)
    released($)
  }
}

export function registerPane(on: On): void {
  on('command.run', { command: 'antler-queue' }, async ($, e) => {
    // The list opens with the keyboard on it, so one the person did not ask
    // for would take keys typed for the prompt: Enter on the first row, then
    // on the dialog's first choice, approves (`person.ts`).
    if (!byPerson(e.origin)) return { text: notThePerson($, e.command, 'opens the list where antler writes are decided, with the keyboard on it', e.origin) }
    // The command cannot be unregistered, so it declines where the queue is not
    // set up and no write has been queued this session, unless writes are still waiting (C4).
    if ((await listQueue($)).length === 0 && !(await queueActive($))) {
      return { text: NOT_HERE }
    }
    // Opened with the keyboard (the gate asks the engine; this is its word
    // where it cannot). Not placed, it has none.
    listHasKeyboard(true)
    try {
      const r = await $.ui.open({ id: PANE, title: PANE_TITLE, focus: true })
      if (!r.isPlaced) surfaceLeft($)
    } catch (e) {
      surfaceLeft($)
      throw e
    }
    return { text: 'antler queue opened.' }
  })

  // A close draws nothing more, so it is heard here. (An unload runs no hook
  // of ours; the gate's live question covers it.)
  on('ui.close', { id: PANE }, async ($, e, next) => {
    const r = await next(e)
    surfaceLeft($)
    return r
  })

  on('ui.render', { component: 'Pane', requestId: PANE }, async ($, e) => {
    // The engine draws again when focus comes or goes. Drawn without it (Esc
    // back to the prompt, the person elsewhere), the gate is asked again, but
    // outside this drawing: a draw may not write state, and delivering does.
    // On any surface still holding the keyboard the gate keeps holding.
    if (drawnFocused.get(e.surface) === true && !e.props.isFocused) offerDelivery($)
    drawnFocused.set(e.surface, e.props.isFocused)
    listHasKeyboard(e.props.isFocused)
    const els = $.ui.resolve(e)
    const { Box, Text } = els
    const items = await listQueue($)
    if (items.length === 0) return <Text dimColor>No antler writes are waiting.</Text>
    const detailId = await detailsShown($)
    const detail = items.find((i) => i.id === detailId)
    const preview = (text: string, k: string) => (
      <Box key={k} flexDirection="column">
        {lines(text).map((l, n) => (
          <Text key={`${k}l${n}`} dimColor>{l === '' ? ' ' : l}</Text>
        ))}
      </Box>
    )
    const body = (stdin: string | undefined, k: string) =>
      stdin === undefined ? null : (
        <Box key={`${k}b`} flexDirection="column">
          <Text dimColor>body:</Text>
          {preview(stdin, `${k}b`)}
        </Box>
      )
    // A struck step stays, crossed out, with why under it; it is never sent,
    // so a preview that failed says nothing of what will.
    const step = (i: Item, s: Step) => (
      <Box key={`s${s.n}`} flexDirection="column" marginTop={1}>
        {s.status === 'struck' ? (
          <Text strikethrough>{`#${i.id}.${s.n}  ${stepTitle(s)}`}</Text>
        ) : (
          <Text>{`#${i.id}.${s.n}  ${stepTitle(s)}  ${s.status === 'notrun' ? 'not run' : s.status === 'inflight' ? 'sending' : s.status}`}</Text>
        )}
        {s.status === 'struck' ? <Text>{struckWords(s)}</Text> : !s.previewOk ? <Text color="error">will fail</Text> : null}
        {preview(s.preview, `s${s.n}p`)}
        {body(s.stdin, `s${s.n}`)}
        {s.outcome !== undefined ? preview(s.outcome, `s${s.n}o`) : null}
      </Box>
    )
    const details = (i: Item) => (
      <Box key="details" flexDirection="column" marginTop={1}>
        <Text bold>{`#${i.id}  ${oneLine(i.command)}  ${STATUS[i.status]}`}</Text>
        {i.why !== undefined ? <Text dimColor>{`why: ${oneLine(i.why)}`}</Text> : null}
        {i.reason !== undefined && i.reason !== '' ? <Text>{`reason: ${oneLine(i.reason)}`}</Text> : null}
        {i.steps !== undefined ? (
          i.steps.map((s) => step(i, s))
        ) : (
          <Box key="one" flexDirection="column">
            {!i.previewOk ? <Text color="error">will fail</Text> : null}
            {preview(i.preview, 'p')}
            {body(i.stdin, 'one')}
            {i.outcome !== undefined ? preview(i.outcome, 'o') : null}
          </Box>
        )}
      </Box>
    )
    // The strike picker, while a chain it was opened on still has a step to
    // strike; otherwise the queue's own menu. The same Select either way, so
    // the keyboard stays on it when it switches.
    const struckFrom = striking
    const pickable = struckFrom === undefined ? [] : strikable(items.find((i) => i.id === struckFrom))
    const options = pickable.length > 0
      ? [
          ...pickable.map((s) => ({ value: `${struckFrom}.${s.n}`, label: `#${struckFrom}.${s.n}  ${stepTitle(s)}` })),
          { value: BACK, label: 'Back' },
        ]
      : [
          ...items.map((i) => ({ value: String(i.id), label: menuLabel(i) })),
          { value: ALL, label: APPROVE_ALL },
        ]
    // A surface without a Select (the mobile app) lists the items, and the
    // commands decide.
    const at = pickable.length === 0 && detail !== undefined ? String(detail.id) : lastPick
    const picker = e.surface !== 'mobile' && 'Select' in els
    const menu = picker ? (
      <els.Select
        key={MENU}
        options={options}
        {...(at !== undefined && options.some((o) => o.value === at) ? { value: at } : {})}
        autoFocus
        onSelect={(value: string) => pick($, value).catch(() => $.ui.toast('antler queue: that choice did not go through'))}
      />
    ) : (
      <Box key={MENU} flexDirection="column">
        {items.map((i) => <Text key={`m${i.id}`}>{menuLabel(i)}</Text>)}
        <Text dimColor>Decide with /antler-approve or /antler-deny.</Text>
      </Box>
    )
    return (
      <Box flexDirection="column">
        {picker && pickable.length > 0 ? <Text key="strike" bold>{`Strike from #${struckFrom}: pick a step, or Back.`}</Text> : null}
        {menu}
        {detail !== undefined ? details(detail) : null}
      </Box>
    )
  })
}
