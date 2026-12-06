// The person's settings for the review routine, from the plugin's `userConfig`
// (`.claude-plugin/plugin.json`), which the engine hands `register(on,
// options)` with its defaults filled in. Read again at every load: a change in
// the config menu reloads the module with the new values.

// `model`: an alias, a full id, or `inherit`, the session's own. `effort`:
// absent, none is named, and the agent runs at what Claude Code gives one
// that names none.
export type Role = { model: string; effort?: string }

export type Settings = {
  everyMs: number
  quietMs: number
  reviewer: Role
  verifier: Role
  // repo → the person's clone of it, as written (a leading `~` is the
  // caller's to expand with `HOME`). It has no prototype, so a repository
  // named `constructor` or `__proto__` finds only what the person set.
  clones: Record<string, string>
  skills: string[]
}

const MINUTE = 60_000
const EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max']
// The config menu's word for naming no effort: its picker offers only the
// values listed, and the default has to be one of them.
const NO_EFFORT = 'default'

// The manifest's defaults again, for a field the engine did not fill (a test,
// or an options record from an older manifest). The session's own model at
// the effort Claude Code gives an agent that names none (R-5.6): the agents
// spend what the session already spends, every tick, for every pull request
// waiting on the person, so the default is not a dearer model than the one
// they chose. An opus reviewer at xhigh and an opus verifier was the default
// before, and is still a setting away.
const DEFAULTS = {
  reviewEveryMinutes: 15,
  reviewQuietMinutes: 15,
  reviewerModel: 'inherit',
  reviewerEffort: NO_EFFORT,
  verifierModel: 'inherit',
  verifierEffort: NO_EFFORT,
  reviewClones: '',
  reviewSkills: 'antler:reviewing-a-pull-request',
}

function minutes(v: unknown, fallback: number, least: number): number {
  const n = typeof v === 'number' ? v : typeof v === 'string' && v.trim() !== '' ? Number(v) : NaN
  return Number.isFinite(n) && n >= least ? n : fallback
}

function text(v: unknown, fallback: string): string {
  return typeof v === 'string' && v.trim() !== '' ? v.trim() : fallback
}

// A level, or undefined for none named; anything else is the default's.
function effort(v: unknown, fallback: string): string | undefined {
  const e = typeof v === 'string' && (EFFORTS.includes(v.trim()) || v.trim() === NO_EFFORT) ? v.trim() : fallback
  return e === NO_EFFORT ? undefined : e
}

function role(model: string, e: string | undefined): Role {
  return e === undefined ? { model } : { model, effort: e }
}

// Unlike the others, an empty list is a choice the person made (no clone, no
// skill), so only a missing field takes the default.
function list(v: unknown, fallback: string): string[] {
  const s = typeof v === 'string' ? v : fallback
  return s.split(',').map((x) => x.trim()).filter((x) => x !== '')
}

// `repo=path` pairs separated by `,`. A pair with no `=`, or an empty side, is
// left out: that repository then has no clone, which `status` says.
function clones(v: unknown): Record<string, string> {
  const pairs: [string, string][] = []
  for (const pair of list(v, DEFAULTS.reviewClones)) {
    const at = pair.indexOf('=')
    if (at < 0) continue
    const repo = pair.slice(0, at).trim()
    const path = pair.slice(at + 1).trim()
    if (repo !== '' && path !== '') pairs.push([repo, path])
  }
  // `fromEntries` defines own properties, so `__proto__=...` is a key like any
  // other instead of setting the object's prototype; with none left, no
  // lookup reaches `Object.prototype`.
  return Object.setPrototypeOf(Object.fromEntries(pairs), null) as Record<string, string>
}

export function readSettings(options: Record<string, unknown>): Settings {
  return {
    // At least a minute between ticks: a zero interval would review without
    // pause. A zero quiet threshold is a choice: review at once.
    everyMs: minutes(options.reviewEveryMinutes, DEFAULTS.reviewEveryMinutes, 1) * MINUTE,
    quietMs: minutes(options.reviewQuietMinutes, DEFAULTS.reviewQuietMinutes, 0) * MINUTE,
    reviewer: role(text(options.reviewerModel, DEFAULTS.reviewerModel), effort(options.reviewerEffort, DEFAULTS.reviewerEffort)),
    verifier: role(text(options.verifierModel, DEFAULTS.verifierModel), effort(options.verifierEffort, DEFAULTS.verifierEffort)),
    clones: clones(options.reviewClones),
    skills: list(options.reviewSkills, DEFAULTS.reviewSkills),
  }
}

// The settings a run uses: the person's, with the clone `/antler-orchestrator
// on` was turned on in (the marker's `repo` and `clone`) for its repository
// when the clone setting names none for it. One the setting names is the
// person's deliberate choice, such as a clone kept apart from their own work,
// and wins. Strings only, as any process can write the marker; `cloneFor`
// still refuses a path that is not absolute or not there.
export function withClone(s: Settings, m: { repo?: unknown; clone?: unknown }): Settings {
  if (typeof m.repo !== 'string' || m.repo === '' || typeof m.clone !== 'string' || m.clone === '') return s
  if (Object.prototype.hasOwnProperty.call(s.clones, m.repo)) return s
  // No prototype, as `clones` builds it: `__proto__` is an ordinary key.
  const clones = Object.assign(Object.create(null) as Record<string, string>, s.clones)
  clones[m.repo] = m.clone
  return { ...s, clones }
}
