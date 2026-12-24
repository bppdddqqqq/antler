// The antler mod's state contract: what the write queue keeps and draws.

// `waiting` needs the person; `approved` is claimed for a send not yet out;
// `inflight` is out (written before the send runs). `sent`, `failed` and
// `denied` are ready: they stay in the queue until the agent is told (or, for
// an item with an `origin`, the routine is handed it), then leave it.
// waiting → approved → inflight → sent | failed; waiting → denied.
// The one way back, `approved` → `waiting`, is for a single write whose
// re-preview changed before its send: the person decides again on the new
// preview (Ruling 4). Nothing ever goes back from `inflight`.
export type Status = 'waiting' | 'approved' | 'inflight' | 'sent' | 'failed' | 'denied'

// How far the person lets writes go without a press (`/antler-auto-approve`).
export type AutoLevel = 'off' | 'on' | 'bypass'
export type AutoPhase = 'running' | 'paused' | 'idle'

// One labelled value of a write's card: what a call or a queued command line says.
export type Field = { label: string; value: string }

// What a queued write's card shows, kept per tool call: the content as the
// agent wrote it, the queued item it belongs to, and, once the agent has been
// told and the queue forgets the item, how it ended.
export type CardStep = { n: number; title: string; fields: Field[] }
export type CardFinal = {
  status: Status
  outcome?: string
  reason?: string
  timedOut?: boolean
  steps?: { n: number; status: Step['status']; outcome?: string; timedOut?: boolean; struck?: Step['struck'] }[]
}
export type Card = { id: number; title: string; fields: Field[]; steps?: CardStep[]; final?: CardFinal }

// One decided write as an `[antler-queue]` result message reported it, kept
// for that message's short card, and carried as a quiet round's
// `antler.decided` row's data: its title (the card's, else its command), the
// first line of its output or of the person's reason, and whether a failed
// send timed out. A chain's steps are kept the same way; a struck step's line
// is its reason.
export type ToldStep = { n: number; status: 'sent' | 'failed' | 'notrun' | 'struck'; line: string; timedOut: boolean; held?: true; changed?: true }
// `auto`: auto-approve took it, at that level. `changed`: it was sent on a dry
// run that had changed (`bypass` alone).
export type Told = {
  id: number
  agent?: string
  status: 'sent' | 'failed' | 'denied'
  title: string
  line: string
  timedOut: boolean
  auto?: 'auto' | 'bypass'
  changed?: true
  steps?: ToldStep[]
}

// One write of a chain, staged in full when the chain was queued: no step reads
// another's output. `inflight`: handed out by `claimStep` to be sent, once.
// `notrun`: an earlier step failed, or a reload stopped the chain, so it never ran.
// `struck`: the person took it out of a routine chain before approving the
// rest (`strikeSteps`); it is never sent, and `struck` says why.
export type Step = {
  n: number
  command: string
  argv: string[]
  // As an item's.
  path?: string[]
  confirms: boolean
  previewKind: 'dry-run' | 'none'
  snapshot?: string
  copies?: { to: string; sha256: string }[]
  stdin?: string
  preview: string
  previewOk: boolean
  previewAt: number
  status: 'waiting' | 'inflight' | 'sent' | 'failed' | 'notrun' | 'struck'
  outcome?: string
  exitCode?: number
  timedOut?: boolean
  // Set with `struck`: the person's reason, or, `held`, a step struck only
  // because another was (the summary), held for rework rather than judged.
  struck?: { reason: string; held?: true }
  // Its dry run had changed by the time it was sent, and a `bypass` approval
  // sent it as it then read (`preview`).
  changed?: true
  // A routine chain's step: the index, in the entries the routine handed
  // over, of the one this step was staged from (entries it refused leave gaps,
  // so `n` alone cannot say which); the steps that belong together (a reply
  // and the resolve that goes with it); and whether the step is held back
  // whenever any other is struck (the summary). Absent on an agent's chain.
  entry?: number
  group?: number
  heldOnStrike?: true
}

// What a routine chain asks to be checked before any of its steps is sent: an
// antler read whose `--json` answer, at the dotted `field`, must still equal
// `expect` (the PR's head the review was written against). The runner reads
// it, then makes every waiting step's dry run again, before the first step
// goes; either failing sends nothing (a moved head or a changed dry run is a
// `diffError`).
export type Preflight = { argv: string[]; field: string; expect: string }

// The routine that queued an item from code, not an agent: which routine,
// its own key for what the item is about, and the label the strip shows. Set
// only by code; no tool call or command line can carry one. Its outcome goes
// to the routine (`setRoutineSink`), never into an `[antler-queue]` message,
// and no agent can remove it.
export type Origin = { routine: string; key: string; label: string }

export type Item = {
  id: number
  command: string
  bin: string
  // As the agent wrote it (a `--yes` in it is kept, it may be a flag's value);
  // `send` appends its own when `confirms`.
  argv: string[]
  // The command's words as antler read them (`['pr', 'merge']`), wherever the
  // flags stand in argv: what a permission rule is asked about. Absent on an
  // item an earlier build stored.
  path?: string[]
  // What the write reaches: a server, how antler resolves here, or local state.
  scope: 'shared' | 'config' | 'local'
  // The command defines `--yes`, so `send` passes it; one that does not would refuse it.
  confirms: boolean
  // 'none': the command has no `--dry-run`; `preview` is its description, and
  // nothing is re-previewed before the send.
  previewKind: 'dry-run' | 'none'
  // The subagent that queued it; absent for the main loop.
  agent?: string
  // The name of the `__snapshot` directory holding the item's copies of its
  // input files, `<session id>-<item id>`; its argv names the copies.
  snapshot?: string
  // Each copy and its sha256 as `__snapshot` reported it when the item was
  // queued; `send` has antler check them first, and a changed copy is not sent.
  copies?: { to: string; sha256: string }[]
  stdin?: string
  cwd: string
  preview: string
  previewOk: boolean
  previewAt: number
  createdAt: number
  status: Status
  // The output tail for sent/failed; a denied item keeps the person's words in `reason`.
  outcome?: string
  // A timed-out send may have reached the server.
  timedOut?: boolean
  // The send's exit code; absent until one ran.
  exitCode?: number
  // A chain's steps, run in order; absent for a single write. The item's own
  // argv, stdin and preview are its first step's, for whatever reads one write.
  steps?: Step[]
  // What the agent said the writes are for.
  why?: string
  // What the agent said it will do once this is sent (`thenOf`); absent when
  // nothing waits on the result, and never kept for a subagent's write.
  then?: string
  // The person's words when they denied it.
  reason?: string
  // Set when auto-approve took it rather than a press of the person's
  // (`/antler-auto-approve`): which level did. Cleared if it goes back to waiting.
  auto?: 'auto' | 'bypass'
  // It was approved once and went back to waiting because its dry run had
  // changed. Auto-approve's `on` never takes such a write again: one that reads
  // differently every time would go round for ever.
  rewaited?: true
  // Why auto-approve's `on` left it to the person, as last judged.
  held?: string
  // As a step's: sent by a `bypass` approval on a dry run that had changed.
  changed?: true
  // Set only on the value `claimStep` hands to `send`: which step of the chain
  // (whose id it carries) this is. Never stored.
  step?: number
  // Set when a routine queued it; absent for an agent's write.
  origin?: Origin
  // Set only by a routine, with its origin: what is checked before any step is sent.
  preflight?: Preflight
  // Set on a `failed` chain whose preflight refused it (`failPreflight`): the
  // pull request moved, or a step's dry run changed or now fails, so the
  // review was written for another version of it. Nothing of the chain was
  // sent. A preflight that could not check (the head unreadable, a dry run
  // that could not be made again) sends nothing too, and leaves it unset.
  diffError?: true
  // Set on a `denied` routine item the person dismissed: they do not want it
  // at all, so the routine does not rework it. A deny leaves it unset.
  dismissed?: true
}

// What the PR review routine's gate (`review/gate.ts`) holds one of its
// agents to, every path absolute: `clone`, the person's clone, which the agent
// reads only through git; `gitDir`, the clone's git directory, where the agent
// runs (`spawnAndWait`): git has no working copy there, so a read that names
// no commit fails rather than reading the person's files; `readRoots`, the folders its Read, Grep and Glob may
// reach (never inside `clone`); `writeDir`, the folder whose files it may
// write (its round directory; '' for none); `writeFiles`, the other files it
// may write (its PR's shared notes).
export type GateCtx = { clone: string; gitDir: string; readRoots: string[]; writeFiles: string[]; writeDir: string }

// The PR review routine's last tick as this session ran it, for its line
// (`review/routine.ts`): when, the pull request under review now, whether the
// servers could not be reached, and what stopped the tick, if anything did.
export type ReviewTick = {
  at: number
  offline: boolean
  // The pull request under review, and in a pass over what discovery found,
  // its place in that pass (`k` of `n`).
  current?: { repo: string; id: string; mode: 'full' | 'delta' | 'replies' | 'rework'; k?: number; n?: number }
  problem?: string
  // Per pull request (`<repo>#<id>`), the skip last logged for it (its head
  // and why), so a skip is logged once per head rather than every tick.
  noted?: Record<string, string>
  // The pull requests (`<repo>#<id>`) the last whole tick found waiting on
  // the person, so the line names only those as failed twice.
  open?: string[]
}

// What the PR review routine's line above the prompt shows (`review/line.ts`
// draws it). In the orchestrator: the pull request under review (`current`),
// when the next tick is due, how many review chains wait on the person here,
// the PRs that failed twice and still wait, whether the servers could be
// reached, and a problem the tick or the line met. In another session:
// nothing while the orchestrator runs, `stopped` once its session closed
// (`closed`, or `cleared` by a /clear) or its heartbeat went stale, and
// `problem` when the marker cannot be read.
export type LineView = {
  orchestrating: boolean
  current?: { id: string; mode: 'full' | 'delta' | 'replies' | 'rework'; k?: number; n?: number }
  nextAt?: number
  waiting: number
  failed: string[]
  offline: boolean
  stopped?: 'closed' | 'stale' | 'cleared'
  problem?: string
}

declare module 'claude-code' {
  interface PluginState {
    antler: {
      // The one store (`queue-4`).
      items: Shaped<Item[]>
      // The pre-`queue-4` queue, read once by `migrateQueue3` and emptied.
      queue: Shaped<unknown[]>
      // The pre-`queue-4` outbox, read once by `migrateQueue3` and emptied.
      outbox: Shaped<unknown[]>
      queueSeq: number
      // The highest write number this session handed out; never kept with
      // the conversation, so a rewind does not put it back.
      queueHigh: number
      queueLatched: boolean
      // The item whose details the list shows: none, or one id.
      queueOpen: number[]
      queueAlert: boolean
      // Per tool call (`tool_use_id`): the card drawn under it.
      cards: Record<string, Card>
      // Per result message (`toldKey` of its text): what it reported, for its
      // short card, or `quiet` for one that went as a quiet row.
      told: Shaped<Record<string, Told[] | 'quiet'>>
      // Whether the strip above the prompt is drawn (`/antler-strip`).
      stripVisible: boolean
      // The level `/antler-auto-approve` set for this session; null, the setting's.
      autoLevel: AutoLevel | null
      // The countdown under way, in seconds; 0 once it is over and something
      // still holds it; null when none is.
      autoArmed: number | null
      // Whether auto-approve may start: `idle`, the last main turn ended in an
      // answer; `paused`, it ended otherwise; `running`, one runs, or none has
      // been heard to end.
      autoPhase: AutoPhase
      // Whether this session is the orchestrator (`/antler-orchestrator on`);
      // kept across a reload, so session.start restarts its timers.
      orchestrating: boolean
      // What the review routine's line above the prompt shows, refreshed once
      // a minute; null draws none.
      reviewLine: LineView | null
      // When the orchestrator's next tick is due; null outside the role.
      nextTick: number | null
      // A routine's run is under way in this session; a tick due meanwhile is skipped.
      reviewBusy: boolean
      // The routine's review agents by agent id, each with what the gate holds
      // it to; kept across a reload, so the gate outlives the module copy.
      reviewAgents: Record<string, GateCtx>
      // The routine's last tick in this session, which its line reads; null
      // before the first. Kept across a reload, as the line is.
      reviewTick: ReviewTick | null
    }
  }
}
