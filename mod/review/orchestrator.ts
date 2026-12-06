import type { EngineInterface, On, Timer } from 'claude-code'

import { antlerJson, gitRead, resolveBinary } from '../queue/cli'
import { approveRoutine } from '../queue/commands'
import { placedHere } from '../queue/gate'
import { isLatched } from '../queue/model'
import { QUEUE_COMMAND } from '../queue/open'
import { clean } from '../queue/outcome'
import { byPerson, notThePerson } from '../queue/person'
import { COMMAND, stoppedView } from './line'
import type { LineView } from './line'
import { claimReviewBusy, isOrchestrating, setNextTick, setOrchestrating, setReviewBusy, setReviewLine } from './model'
import { orgDir, reviewRoot } from './paths'
import { routinesFor } from './routines'
import type { Settings } from './settings'
import { STALE_MS, readMarker, readMarkerAt, writeMarkerIf } from './store'
import type { Marker } from './store'
import { NAMES_WORK_TREE, ROUTINE, noteTick, workTreeFrom } from './tick'

// The orchestrator: the one session on this machine that runs the background
// routines on a timer, made so by hand with `/antler-orchestrator on`. Code
// runs the loop; the session's model is never woken for it. Sessions agree on
// which one it is through the marker file alone, every decision here reads it
// again rather than trusting `$.state`, and it is the role's lock: written
// only at the version it was read at (`writeMarkerIf`), so a take-over, a
// heartbeat, an `off` and a session's end that cross cannot both land, where
// the engine gives a version. That is not "two sessions never both hold the
// role": the API says a version can repeat after a plain write of as many
// bytes within one tick of the volume's clock, and where no version is given
// the marker is written as it always was.

// A routine bound to one session's engine (`routinesFor`): its methods take no
// `$`, which the engine's hooks scan would refuse to pass to them.
//
// A run can outlast the role: a review already running finishes after `off`
// or a take-over. So a run checks the role again (`orchestrating`, and the
// marker still this session's) right before it queues anything, and queues
// nothing once it has gone.
export type Routine = {
  name: string
  // One tick; with `request`, that one pull request now (`review <repo> <id>`).
  run(request?: { repo: string; id: string }): Promise<void>
  // Withdraw what waits in this session: the role is leaving it.
  stop(): Promise<void>
  // The full picture, for `status`.
  status(): Promise<string>
  // What its next run would do, read now and changing nothing: `on`'s
  // answer. Left out, `status` answers for it.
  plan?(): Promise<string>
  // What it shows on the line above the prompt, refreshed once a minute.
  line(): Promise<LineView | null>
  // The role arrived in this session (`on`, or a session.start that resumes
  // it): make ready what a run needs, such as agent types, which the engine
  // takes only once the session is bound.
  start?(): Promise<void>
}

export const HEARTBEAT_MS = 60_000
// How often a session that is not the orchestrator reads the marker for the
// line: once a minute, never as the line is drawn.
const LINE_MS = 60_000
// Kept beside the marker in store.ts, which the tick reads too; the command's
// name beside the line that names it.
export { COMMAND, STALE_MS }
const HINT = 'on [org] | off | status | now | review <repo> <id> | approve'
const USAGE = `Usage: /${COMMAND} ${HINT}`
const TAKE_OVER = 'Take over'
const CANCEL = 'Cancel'

// One registration's timers and the last problem it reported. A reload loads
// the module again and the engine stops the old copy's `every` timers, so
// they belong to the copy that started them, not to `$.state`. `routines`:
// what a test hands in; absent, the registry's.
type Ctx = { settings: Settings; routines?: Routine[]; tick?: Timer; beat?: Timer; reported?: string }

const asText = (e: unknown) => (e instanceof Error ? e.message : String(e))
// A name or an organisation, as read back from the marker, which any process
// can write: drawn in a dialog or an answer, so one clean line.
const oneLine = (s: string) => clean(String(s)).replace(/\s+/g, ' ').trim()

// Still held by its session: not closed, and its heartbeat recent. A heartbeat
// older than STALE_MS with no `endedAt` is a session that crashed.
export function isLive(m: Marker, now: number): boolean {
  return m.endedAt === undefined && now - m.heartbeatAt <= STALE_MS
}

function isOwn(m: Marker, session: string): boolean {
  return m.session === session && m.endedAt === undefined
}

async function rootOf($: EngineInterface): Promise<string> {
  const home = await $.env.get('HOME')
  if (!home) throw new Error('HOME is not set, so the review state directory cannot be found')
  return reviewRoot(home)
}

function routinesOf($: EngineInterface, ctx: Ctx): Routine[] {
  return ctx.routines ?? routinesFor($, ctx.settings)
}

// How the marker names a session to the person in another one: the folder it
// runs in and the start of its id. The engine gives a mod no session title.
function sessionName(cwd: string, id: string): string {
  const folder = cwd.split('/').filter((p) => p !== '').pop() ?? cwd
  return `${folder} (${id.slice(0, 8)})`
}

// A problem met on a timer, where nobody asked: one line in the transcript,
// and not the same line again until a heartbeat has gone through.
function report($: EngineInterface, ctx: Ctx, what: string): void {
  const line = `antler orchestrator: ${oneLine(what)}`
  if (line === ctx.reported) return
  try {
    $.ui.log(line)
    ctx.reported = line
  } catch {
    // The next problem tries again.
  }
}

function stopTimers(ctx: Ctx): void {
  ctx.tick?.cancel()
  ctx.beat?.cancel()
  ctx.tick = undefined
  ctx.beat = undefined
}

async function startTimers($: EngineInterface, ctx: Ctx): Promise<void> {
  stopTimers(ctx)
  ctx.tick = $.clock.every(ctx.settings.everyMs, () => void timed($, ctx, 'tick'))
  ctx.beat = $.clock.every(HEARTBEAT_MS, () => void timed($, ctx, 'beat'))
  await noteNextTick($, ctx)
}

// The next tick is due one interval from now: from the timers' start, and
// again as each tick fires. Bookkeeping: the line goes without it.
async function noteNextTick($: EngineInterface, ctx: Ctx): Promise<void> {
  try {
    await setNextTick($, (await $.clock.now()) + ctx.settings.everyMs)
  } catch {
    // The next tick or heartbeat tries again.
  }
}

// The role has left this session: its line and its next tick go with it.
async function clearLine($: EngineInterface): Promise<void> {
  await setReviewLine($, null)
  await setNextTick($, null)
}

// The orchestrator's line from its routines' views, the first that has one:
// on its heartbeat, as the role arrives, and as a run ends. Never as the line
// is drawn. Written only while the role is still here, so a line read as the
// role left does not outlive it.
async function refreshLine($: EngineInterface, ctx: Ctx): Promise<void> {
  try {
    if (!(await isOrchestrating($))) return
    let view: LineView | null = null
    for (const r of routinesOf($, ctx)) {
      view = await r.line()
      if (view !== null) break
    }
    if (await isOrchestrating($)) await setReviewLine($, view)
  } catch (e) {
    report($, ctx, `the line could not be refreshed: ${asText(e)}`)
  }
}

// Each routine readied for the role (`Routine.start`); what failed, named.
async function startRoutines($: EngineInterface, ctx: Ctx): Promise<string[]> {
  return each(routinesOf($, ctx), async (r) => {
    await r.start?.()
  })
}

// A timer's work never throws at the engine: what goes wrong is reported.
// The heartbeat refreshes the line whatever it met, so a marker it could not
// read shows there too.
async function timed($: EngineInterface, ctx: Ctx, which: 'tick' | 'beat'): Promise<void> {
  try {
    if (which === 'tick') {
      await noteNextTick($, ctx)
      await onTick($, ctx)
    } else {
      await onBeat($, ctx)
    }
  } catch (e) {
    report($, ctx, asText(e))
  }
  if (which === 'beat') await refreshLine($, ctx)
}

// Each routine asked in turn; one that throws is named, and the rest still run.
async function each(routines: Routine[], ask: (r: Routine) => Promise<void>): Promise<string[]> {
  const problems: string[] = []
  for (const r of routines) {
    try {
      await ask(r)
    } catch (e) {
      problems.push(`${r.name}: ${asText(e)}`)
    }
  }
  return problems
}

// Each routine's `status`, or with `first`, what its first run would do.
async function plans($: EngineInterface, ctx: Ctx, first = false): Promise<string> {
  const routines = routinesOf($, ctx)
  if (routines.length === 0) return 'No routine is registered, so nothing runs.'
  const parts: string[] = []
  for (const r of routines) {
    try {
      parts.push(clean(first && r.plan !== undefined ? await r.plan() : await r.status()))
    } catch (e) {
      parts.push(`${r.name}: its status could not be read: ${oneLine(asText(e))}`)
    }
  }
  return parts.join('\n\n')
}

// Why a session that held the role no longer does, from the marker it found.
function movedOn(m: Marker | null): string {
  return m !== null && m.endedAt === undefined
    ? `PR review now runs in ${oneLine(m.name)}, so it stopped in this session.`
    : 'PR review was turned off, so it stopped in this session.'
}

// The role has left this session (another took it over, `off` ran elsewhere,
// the marker is gone): act as `off`, withdrawing what waits here so a review
// chain only ever waits in the current orchestrator, but leave the marker,
// which is not this session's to change.
// `why` is reported where nobody asked (a timer); a command says it in its answer.
async function lose($: EngineInterface, ctx: Ctx, why?: string): Promise<void> {
  stopTimers(ctx)
  await setOrchestrating($, false)
  await clearLine($)
  for (const p of await each(routinesOf($, ctx), (r) => r.stop())) report($, ctx, `could not withdraw: ${p}`)
  if (why !== undefined) report($, ctx, why)
}

// The routines' run, once this session holds the busy flag, which it lets go
// whatever the run did, so a routine that throws cannot hold off every later tick.
async function runClaimed($: EngineInterface, ctx: Ctx, request?: { repo: string; id: string }): Promise<void> {
  try {
    for (const p of await each(routinesOf($, ctx), (r) => r.run(request))) report($, ctx, p)
  } finally {
    // Left set, it would skip every tick until a reload: said, not swallowed.
    await setReviewBusy($, false).catch((e) => report($, ctx, `the busy flag could not be let go, so ticks may be skipped until a reload: ${asText(e)}`))
    await refreshLine($, ctx)
  }
}

// A tick reads the marker first: a session that lost the role since its last
// heartbeat must not run beside the one that took it.
async function onTick($: EngineInterface, ctx: Ctx): Promise<void> {
  const m = await readMarker($, await rootOf($))
  if (m === null || !isOwn(m, await $.session.id())) return lose($, ctx, movedOn(m))
  if (await claimReviewBusy($)) await runClaimed($, ctx)
}

async function onBeat($: EngineInterface, ctx: Ctx): Promise<void> {
  const lost = await beat($, await rootOf($), await $.session.id())
  if (lost !== undefined) return lose($, ctx, movedOn(lost))
  ctx.reported = undefined
}

// How many times a marker write that missed is made again on the marker read afresh.
const TRIES = 3

// This session's heartbeat, written at the version the marker was read at: a
// take-over that landed since makes it miss, and the marker read again names
// the session that took the role. Undefined: the heartbeat is in. Else the
// marker that stood, which is not this session's (null: none).
async function beat($: EngineInterface, root: string, session: string): Promise<Marker | null | undefined> {
  for (let attempt = 1; ; attempt++) {
    const { marker: m, version } = await readMarkerAt($, root)
    if (m === null || !isOwn(m, session)) return m
    if (await writeMarkerIf($, root, { ...m, heartbeatAt: await $.clock.now() }, version)) return undefined
    // Still this session's, yet moved: a version may move with no write. Read again.
    if (attempt >= TRIES) throw new Error('the heartbeat could not be written: the marker kept changing under it')
  }
}

// What `antler context` says of this session's directory: the organisation it
// resolves, and the configured repository the checkout is a clone of (`repo`,
// "" when none). Else why it said nothing.
type Here = { org: string; repo: string } | { error: string }

async function contextHere($: EngineInterface): Promise<Here> {
  const bin = await resolveBinary($)
  if (!bin) return { error: 'antler could not be found, so no organisation resolves here' }
  const r = (await antlerJson($, bin, ['antler', 'context', '--json'], await $.session.cwd())) as { organisation?: unknown; repo?: unknown; error?: unknown } | null
  const org = typeof r === 'object' && r !== null ? r.organisation : undefined
  if (typeof org === 'string' && org !== '') return { org, repo: typeof r?.repo === 'string' ? r.repo : '' }
  return { error: typeof r?.error === 'string' ? `antler context failed: ${r.error}` : 'antler context names no organisation here' }
}

// The clone `on` is turned on in: the repository antler says this checkout
// is, for the organisation being watched, at the checkout's top level. Its
// pull requests are then reviewed from here with no setting to make first.
// Else why not, said in `on`'s answer.
async function cloneHere($: EngineInterface, here: Here, org: string): Promise<{ repo: string; clone: string } | { why: string }> {
  if ('error' in here) return { why: here.error }
  if (here.org !== org) return { why: `this directory is ${oneLine(here.org)}'s, not ${oneLine(org)}'s` }
  if (here.repo === '') return { why: `this directory is no clone of a repository ${oneLine(org)} is configured with` }
  const r = await gitRead($, await $.session.cwd(), ['rev-parse', '--show-toplevel'])
  const top = 'error' in r || r.exitCode !== 0 ? '' : r.out.trim()
  if (!top.startsWith('/') || top.includes('\n')) return { why: 'git could not say where this clone starts' }
  // A clone every round would refuse (`roundGate`) is not taken either.
  const d = await gitRead($, top, ['rev-parse', '--absolute-git-dir'])
  const gitDir = 'error' in d || d.exitCode !== 0 ? '' : d.out.trim()
  const wt = gitDir.startsWith('/') && !gitDir.includes('\n') ? await workTreeFrom($, gitDir) : null
  if (wt === null || 'error' in wt) return { why: "git could not say where this clone's git directory is" }
  if (wt.workTree !== '') return { why: `this clone's ${NAMES_WORK_TREE}` }
  // The routine names a repository by its last segment, as `antler status`
  // rows give it (`waitingCandidates`): a path such as GitLab's is matched so.
  return { repo: here.repo.split('/').pop() ?? here.repo, clone: top }
}

// Where `repo` is reviewed from, for `on` and `status`: the clone the review
// clones setting names for it, which wins (`withClone`), else the one `on`
// took. Read back from a marker any process can write: one clean line each.
function reviewing(s: Settings, repo: string, clone: string): string {
  const set = Object.prototype.hasOwnProperty.call(s.clones, repo) ? s.clones[repo] : undefined
  return set !== undefined
    ? `, reviewing ${oneLine(repo)} from ${oneLine(set)}, the clone the review clones setting names`
    : `, reviewing ${oneLine(repo)} from ${oneLine(clone)}`
}

async function turnOn($: EngineInterface, ctx: Ctx, given: string | undefined): Promise<string> {
  const root = await rootOf($)
  const session = await $.session.id()
  const here = await contextHere($)
  let org: string
  if (given !== undefined) org = given
  else if ('error' in here) throw new Error(`${here.error}. Name one: /${COMMAND} on <org>`)
  else org = here.org
  // Every later path is under `<org>/`: one that cannot name a directory is refused now.
  orgDir(root, org)
  const read = await readMarkerAt($, root)
  const m = read.marker
  if (m !== null && isOwn(m, session) && ctx.tick !== undefined && (await isOrchestrating($))) {
    return m.org === org
      ? `PR review already runs in this session for ${oneLine(org)}.`
      : `PR review runs in this session for ${oneLine(m.org)}. Turn it off first (/${COMMAND} off) to watch ${oneLine(org)}.`
  }
  // The session the person agreed to take the role from, if they were asked.
  let agreed: string | undefined
  if (m !== null && m.session !== session && isLive(m, await $.clock.now())) {
    const name = oneLine(m.name)
    const a = await $.ui.ask(`PR review runs in ${name}. Take over?`, { header: 'PR review', options: [TAKE_OVER, CANCEL] }).catch(() => CANCEL)
    if (a !== TAKE_OVER) return `Not changed: PR review still runs in ${name}.`
    agreed = m.session
  }
  const taken = await cloneHere($, here, org)
  const at = await $.clock.now()
  const clone = 'why' in taken ? {} : { repo: taken.repo, clone: taken.clone }
  const mine: Marker = { session, name: sessionName(await $.session.cwd(), session), org, startedAt: at, heartbeatAt: at, ...clone }
  const refused = await take($, root, mine, read.version, agreed)
  if (refused !== undefined) return refused
  // Said once the role is taken, never on an `on` that changed nothing, and
  // marked said only as the answer goes (`noticed`): an `on` that throws past
  // here never showed it.
  const notice = await noticeDue($)
  const told = notice !== null ? [notice] : []
  await setOrchestrating($, true)
  ctx.reported = undefined
  await startTimers($, ctx)
  const unready = (await startRoutines($, ctx)).map((p) => `Not ready: ${oneLine(p)}`)
  await refreshLine($, ctx)
  // The first pass reviews every pull request already waiting, so the answer
  // says what that will be, as the reference's dry run did: read before the
  // pass starts, so it is not a plan of a pass already part-way through.
  const plan = await plans($, ctx, true)
  const n = ctx.settings.everyMs / 60_000
  const minutes = `${n} minute${n === 1 ? '' : 's'}`
  const head = `PR review is on in this session for ${oneLine(org)}, every ${minutes}${
    'why' in taken
      ? `. No clone was taken from here (${oneLine(taken.why)}), so it reviews only the repositories in the review clones setting`
      : reviewing(ctx.settings, taken.repo, taken.clone)
  }.`
  if (routinesOf($, ctx).length === 0) return noticed($, notice, [...told, head, ...unready, plan].join('\n\n'))
  // The first pass starts now, as `review` does, rather than an interval from
  // now: the person turned it on to see reviews. The timer still ticks every
  // interval from here. A run from before that still holds the busy flag
  // (`off`, then `on` again, while it ran) leaves the first pass to the next tick.
  const now = await claimReviewBusy($)
  if (now) void runClaimed($, ctx)
  const first = now ? 'It is reviewing now:' : `A review from before is still running here, so the first pass starts at the next tick, in ${minutes}. It would review:`
  return noticed($, notice, [...told, `${head} ${first}`, ...unready, plan, NEXT].join('\n\n'))
}

// The role taken: the marker written at the version it was read at. One that
// moved since (the holder's heartbeat, most often, while the person was asked)
// is read again: still free, this session's own, or the session the person
// agreed to take over from, it is taken at the new version; another session's,
// that session took the role meanwhile, `on` changes nothing and says so.
// Undefined: taken.
async function take($: EngineInterface, root: string, mine: Marker, version: number | undefined, agreed: string | undefined): Promise<string | undefined> {
  for (let attempt = 1; ; attempt++) {
    if (await writeMarkerIf($, root, mine, version)) return undefined
    const again = await readMarkerAt($, root)
    const holder = again.marker
    const free = holder === null || holder.session === mine.session || holder.session === agreed || !isLive(holder, await $.clock.now())
    if (!free) return `Not changed: PR review now runs in ${oneLine(holder.name)}, which took it meanwhile. /${COMMAND} on again asks to take it over.`
    if (attempt >= TRIES) return `Not changed: the marker kept changing while this session took the role. /${COMMAND} on tries again.`
    version = again.version
  }
}

// What `on` says the first time on this machine: what PR review does to the
// person's own things, which nothing else in its answer says, and that it is
// young. Its clone and memory folders are the person's; `git fetch` writes
// refs there, and the agents read the memory beside their own task.
export const ON_NOTICE =
  'PR review is experimental. It runs git fetch in your clone, into remote-tracking refs ' +
  '(refs/remotes/origin/<target>, refs/remotes/pr/<id>) and refs/pr-review/<id>, never your branches or your working copy, ' +
  "and its agents read your Claude memory folders for that clone's project (~/.claude/projects/<project>/memory). " +
  `Every tick runs a reviewer and a verifier agent for each pull request waiting on you; /${COMMAND} status says on which model. ` +
  `/${COMMAND} off stops it. This is said once on this machine.`

// Kept in the plugin's own store, which every session on this machine shares.
const NOTICED = 'orchestratorNoticed'

// The notice, until the role has been taken on this machine with it said;
// null after. A store that cannot be read says it again rather than never.
async function noticeDue($: EngineInterface): Promise<string | null> {
  try {
    return (await $.store.get(NOTICED)) === true ? null : ON_NOTICE
  } catch {
    return ON_NOTICE
  }
}

// `answer`, with the notice marked said when it carries it: the last thing
// `on` does, so one that threw before answering says it the next time. A store
// that cannot be written says it again.
async function noticed($: EngineInterface, notice: string | null, answer: string): Promise<string> {
  if (notice !== null) {
    try {
      await $.store.set(NOTICED, true)
    } catch {
      // Said again next time.
    }
  }
  return answer
}

// The last line of `on`'s answer: what happens next, and what the person does.
const NEXT =
  `Next: each review is said here as it starts and ends. Each finished review waits in /${QUEUE_COMMAND}, where you approve, strike, deny or dismiss it; ` +
  `nothing is posted before you approve it. /${COMMAND} approve approves every review waiting there at once.`

// Off for the machine, from any session: this session's role and timers if it
// holds them, and the marker whoever holds it, so a closed orchestrator's
// stopped line goes away, and a live one elsewhere stops at its next heartbeat.
async function turnOff($: EngineInterface, ctx: Ctx): Promise<string> {
  const was = await isOrchestrating($)
  // Stopped before the marker is read, so one that cannot be read still leaves this session off.
  stopTimers(ctx)
  const lines: string[] = []
  if (was) {
    await setOrchestrating($, false)
    await clearLine($)
    lines.push('PR review is off in this session; what waited here was withdrawn.')
    for (const p of await each(routinesOf($, ctx), (r) => r.stop())) lines.push(`Not withdrawn: ${oneLine(p)}`)
  }
  const root = await rootOf($)
  const session = await $.session.id()
  let m: Marker | null
  try {
    m = await clearMarker($, root)
  } catch (e) {
    return [...lines, `The marker was left as it is: ${oneLine(asText(e))}`].join('\n')
  }
  // A stopped line this session drew from the marker goes with it now, not
  // at its watch's next minute.
  if (!was) await setReviewLine($, null)
  if (m !== null && m.session !== session && isLive(m, await $.clock.now())) {
    lines.push(`PR review is off: ${oneLine(m.name)} stops at its next heartbeat, within a minute.`)
  } else if (!was) {
    lines.push(m !== null ? 'PR review had stopped; it is off now.' : 'PR review was not on.')
  }
  return lines.join('\n')
}

// Off for the machine: the tombstone written at the version the marker was
// read at, and made again on a marker that moved meanwhile (a heartbeat), so
// it never lands over a take-over it did not see without reading it first.
// Answers the marker it took away (null: there was none).
async function clearMarker($: EngineInterface, root: string): Promise<Marker | null> {
  for (let attempt = 1; ; attempt++) {
    const { marker: m, version } = await readMarkerAt($, root)
    if (m === null) return null
    if (await writeMarkerIf($, root, null, version)) return m
    if (attempt >= TRIES) throw new Error('it kept changing while this session turned PR review off; run off again')
  }
}

// The clone the marker says `on` was turned on in, for `status`: strings
// only, as any process can write the marker.
function reviewingOf(s: Settings, m: Marker): string {
  return typeof m.repo === 'string' && m.repo !== '' && typeof m.clone === 'string' ? reviewing(s, m.repo, m.clone) : ''
}

async function statusOf($: EngineInterface, ctx: Ctx): Promise<string> {
  let head: string
  try {
    const m = await readMarker($, await rootOf($))
    const session = await $.session.id()
    if (m === null) head = `PR review is off. /${COMMAND} on runs it in this session.`
    else if (isOwn(m, session)) head = `PR review runs in this session for ${oneLine(m.org)}${reviewingOf(ctx.settings, m)}.`
    else if (isLive(m, await $.clock.now())) head = `PR review runs in ${oneLine(m.name)} for ${oneLine(m.org)}${reviewingOf(ctx.settings, m)}.`
    else head = `PR review stopped in ${oneLine(m.name)}: ${m.endedAt === undefined ? 'its session stopped answering' : m.cleared === true ? 'its session was cleared' : 'its session closed'}. /${COMMAND} on runs it in this session.`
  } catch (e) {
    head = `The orchestrator's marker could not be read: ${oneLine(asText(e))}`
  }
  return [head, await plans($, ctx)].join('\n\n')
}

// `review <repo> <id>`, that pull request now; with no request, `now`: a
// whole pass, as a tick runs one. Not awaited: a review takes as long as its
// agents do, far past a command's budget. The busy flag is claimed first, so
// the answer can say it runs. The marker is read first, as a tick reads it:
// the role may have moved since this session's last heartbeat.
async function reviewNow($: EngineInterface, ctx: Ctx, request?: { repo: string; id: string }): Promise<string> {
  if (!(await isOrchestrating($))) {
    return `PR review is not on in this session. Run /${COMMAND} on first, so the ${request !== undefined ? 'review waits' : 'reviews wait'} in this session's queue.`
  }
  const m = await readMarker($, await rootOf($))
  if (m === null || !isOwn(m, await $.session.id())) {
    await lose($, ctx)
    return movedOn(m)
  }
  if (routinesOf($, ctx).length === 0) return 'No routine is registered, so nothing can be reviewed.'
  if (!(await claimReviewBusy($))) return 'A review is running now; ask again once it has finished.'
  void runClaimed($, ctx, request)
  // A pass with nothing due says nothing (`tick`), so the answer says where to look then.
  return request !== undefined
    ? `Reviewing ${oneLine(request.repo)} #${request.id} now.`
    : `Reviewing every pull request waiting on you now; each review is said here as it starts and ends. If none is due, nothing is said: /${COMMAND} status says why.`
}

// Every review chain waiting in this session's queue, approved in one act
// through the queue's own approval (`approveRoutine`, the decide core's
// `approve`): the claim, the runner and the preflight a press in the queue
// makes, never a send of its own, and never an agent's write. Review chains
// wait only in the orchestrator's queue, so elsewhere it says where they are.
async function approveReviews($: EngineInterface): Promise<string> {
  if (await isOrchestrating($)) return (await approveRoutine($, ROUTINE)) ?? 'No review is waiting in this session.'
  const m = await readMarker($, await rootOf($))
  if (m !== null && isLive(m, await $.clock.now())) {
    return `PR review runs in ${oneLine(m.name)}: its reviews wait in that session's queue, so run /${COMMAND} approve there.`
  }
  return `PR review is not on, so no review waits. /${COMMAND} on runs it in this session.`
}

async function answer($: EngineInterface, ctx: Ctx, args: string): Promise<string> {
  const [verb, ...rest] = args.trim().split(/\s+/).filter((w) => w !== '')
  if (verb === 'on' && rest.length <= 1) return turnOn($, ctx, rest[0])
  if (verb === 'off' && rest.length === 0) return turnOff($, ctx)
  if (verb === 'status' && rest.length === 0) return statusOf($, ctx)
  if (verb === 'now' && rest.length === 0) return reviewNow($, ctx)
  if (verb === 'review' && rest.length === 2) {
    const id = rest[1]!.replace(/^#/, '')
    if (!/^\d+$/.test(id)) return `${USAGE}\nThe pull request is named by its number.`
    return reviewNow($, ctx, { repo: rest[0]!, id })
  }
  if (verb === 'approve' && rest.length === 0) return approveReviews($)
  return USAGE
}

// After a reload this session is still the orchestrator (`$.state` kept it),
// but the engine stopped the old copy's timers: start them again, from the
// marker on disk.
async function resume($: EngineInterface, ctx: Ctx): Promise<void> {
  if (!(await isOrchestrating($))) return
  // This copy's timers already run (a session.start that was no reload): so
  // does any run the busy flag guards, which must keep it.
  if (ctx.tick !== undefined) return
  // The run the flag guarded was the old copy's, and the reload cut it off:
  // left set, it would skip every tick from now on. So did the round it was
  // in, before its own `finally` could say nothing is under review now.
  await setReviewBusy($, false)
  await noteTick($, { current: null })
  const root = await rootOf($)
  let lost: Marker | null | undefined
  try {
    lost = await beat($, root, await $.session.id())
  } catch (e) {
    // Kept on: each heartbeat reads it again, and a tick runs nothing until it can.
    report($, ctx, asText(e))
    await startTimers($, ctx)
    await refreshLine($, ctx)
    return
  }
  if (lost !== undefined) return lose($, ctx, movedOn(lost))
  await startTimers($, ctx)
  for (const p of await startRoutines($, ctx)) report($, ctx, `not ready: ${p}`)
  await refreshLine($, ctx)
}

// A reload whose resume failed before the timers started: the role is still
// this session's, yet nothing runs. The line must not name a next tick that
// never comes; it says what stopped it, and how to start it again.
async function stalled($: EngineInterface, ctx: Ctx, err: unknown): Promise<void> {
  try {
    if (ctx.tick !== undefined || !(await isOrchestrating($))) return
    await setNextTick($, null)
    await setReviewLine($, { orchestrating: true, waiting: 0, failed: [], offline: false, problem: `it did not start again after a reload: ${asText(err)}. /${COMMAND} on starts it` })
  } catch {
    // Reported already, by the caller.
  }
}

// The session is ending: its role ends with it. `endedAt` tells every other
// session at once, rather than after the three minutes a stale heartbeat takes.
// A /clear ends the conversation, not the process: the person is still at
// the prompt, so they are told here, and the marker says it was cleared, so
// other sessions do not say its session closed.
async function ended($: EngineInterface, ctx: Ctx, session: string, reason: string): Promise<void> {
  if (!(await isOrchestrating($))) return
  stopTimers(ctx)
  await setOrchestrating($, false)
  await clearLine($)
  // As `off`: the queue's own end has dropped what waited; a chain the person
  // took is marked theirs, so the next orchestrator does not queue it again.
  await each(routinesOf($, ctx), (r) => r.stop())
  const cleared = reason === 'clear'
  if (cleared) {
    try {
      $.ui.log(`PR review stopped: /clear ended the session it ran in. /${COMMAND} on runs it again here.`)
    } catch {
      // The line says it within a minute.
    }
  }
  const root = await rootOf($)
  // At the version read, as every marker write is: a take-over that landed
  // meanwhile is not this session's to end.
  for (let attempt = 1; attempt <= TRIES; attempt++) {
    const { marker: m, version } = await readMarkerAt($, root)
    if (m === null || !isOwn(m, session)) return
    if (await writeMarkerIf($, root, { ...m, endedAt: await $.clock.now(), ...(cleared ? { cleared: true as const } : {}) }, version)) return
  }
}

// Registered where the queue's own commands would be (C4: no trace where
// antler is not used): a session nobody can answer has no use for it, and a
// directory antler is not placed in shows none of antler's commands until a
// write is queued there. Not awaited at session.start, as the queue's command
// is not: the placement probe may be slow, and a failure costs the command,
// never the session its start.
async function registerCommand($: EngineInterface): Promise<void> {
  try {
    if (!(await isLatched($)) && !(await placedHere($, await $.session.cwd()))) return
    await $.command.register({
      name: COMMAND,
      description: 'Run PR review from this session on a timer: on, off, status, now for a pass at once, review one pull request now, or approve every review waiting',
      argumentHint: HINT,
      immediate: true,
    })
  } catch {
    // A reload registers it again; nothing runs without it.
  }
}

// Any session's line outside the role: the marker, read once a minute, says
// whether PR review stopped (its session closed or was cleared, or its
// heartbeat went stale); nothing while it runs, or while none is on. In the
// orchestrator its heartbeat draws the routine's own line, so this leaves it.
// A marker that cannot be read is the line's to say; anything else that goes
// wrong is said in the transcript, once until the watch next goes through.
async function watchLine($: EngineInterface, w: Watch): Promise<void> {
  try {
    if (await isOrchestrating($)) return
    const home = await $.env.get('HOME')
    if (!home) return
    let view: LineView | null
    try {
      view = stoppedView(await readMarker($, reviewRoot(home)), await $.clock.now())
    } catch (e) {
      view = { orchestrating: false, waiting: 0, failed: [], offline: false, problem: `the orchestrator's marker could not be read: ${asText(e)}` }
    }
    // The role may have arrived while the marker was read.
    if (!(await isOrchestrating($))) await setReviewLine($, view)
    w.reported = undefined
  } catch (e) {
    const line = `antler orchestrator: the line could not be read: ${oneLine(asText(e))}`
    if (line === w.reported) return
    try {
      $.ui.log(line)
      w.reported = line
    } catch {
      // The next minute tries again.
    }
  }
}

// One registration's watch, and the last problem it logged: a reload loads
// the module again and the engine stops the old copy's `every` timers, so the
// timer is the copy's own.
type Watch = { timer?: Timer; reported?: string }

// Where /antler-orchestrator is registered (antler placed here, or a write
// queued: C4), so a session that never uses antler shows nothing of it.
async function startWatch($: EngineInterface, w: Watch): Promise<void> {
  try {
    if (w.timer !== undefined) return
    if (!(await isLatched($)) && !(await placedHere($, await $.session.cwd()))) return
    if (w.timer !== undefined) return
    w.timer = $.clock.every(LINE_MS, () => void watchLine($, w))
    await watchLine($, w)
  } catch {
    // A reload starts it again; until then the line shows nothing.
  }
}

// Registered beside the orchestrator by the plugin: every interactive
// session where antler is in use reads the marker for the line, on a clock
// of its own. Not awaited at session.start, as the command is not. A session
// that ends takes its watch with it, so the next session.start in the process
// (a resume) starts one of its own. Not a /clear: the process goes on under a
// new session id and no session.start follows it, so a watch stopped then
// would never start again; it goes on reading the marker.
export function registerLineWatch(on: On): void {
  const w: Watch = {}
  on('session.start', { cwd: /^/ }, async ($, e, next) => {
    if (e.isInteractive === true) void startWatch($, w)
    return next(e)
  })
  on('session.end', { reason: /^/ }, async ($, e, next) => {
    if (e.reason !== 'clear') {
      w.timer?.cancel()
      w.timer = undefined
      w.reported = undefined
    }
    return next(e)
  })
}

// `routines`: left out, the registry's (`routinesFor`), bound to the engine of
// each hook that asks; a test hands in its own.
export function registerOrchestrator(on: On, settings: Settings, routines?: Routine[]): void {
  const ctx: Ctx = { settings, ...(routines !== undefined ? { routines } : {}) }

  // The matchers keep these registrations from being bare (the queue's hooks
  // say why); every session and every end satisfies them.
  on('session.start', { cwd: /^/ }, async ($, e, next) => {
    // Only where someone can answer: a review chain waits for the person.
    if (e.isInteractive === true) void registerCommand($)
    try {
      await resume($, ctx)
    } catch (err) {
      report($, ctx, asText(err))
      await stalled($, ctx, err)
    }
    return next(e)
  })

  // The person's command (`person.ts`): `approve` decides review chains, and
  // `on`, `off`, `now` and `review` start or stop agents that cost money and
  // withdraw what waits. Only `status`, which changes nothing, answers whoever asks.
  on('command.run', { command: COMMAND }, async ($, e) => {
    try {
      const verb = (e.args ?? '').trim().split(/\s+/)[0] ?? ''
      if (verb !== 'status' && !byPerson(e.origin)) {
        const what = verb === 'approve' ? 'decides antler writes' : 'starts, stops and runs PR review'
        return { text: notThePerson($, COMMAND, what, e.origin) }
      }
      return { text: await answer($, ctx, e.args ?? '') }
    } catch (err) {
      return { text: `antler orchestrator: ${oneLine(asText(err))}` }
    }
  })

  on('session.end', { reason: /^/ }, async ($, e, next) => {
    try {
      await ended($, ctx, e.sessionId, e.reason)
    } catch {
      // Within the end's short bound there is nobody to tell. Without
      // `endedAt` the marker reads as stopped once its heartbeat is stale.
    }
    return next(e)
  })
}
