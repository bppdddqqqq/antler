import type { EngineInterface, On } from 'claude-code'

import { candidates, versionOf } from './cli'

// At session start, whether the plugin has an antler to run, and whether it is
// the plugin's own version (I1). The plugin brings none when installed from a
// git URL -- bin/antler is gitignored -- and then its MCP server cannot start,
// the queue does nothing and the write guard blocks every agent call naming
// antler, each failing in its own place with its own words. One that is
// another version reads the mod's and the skills' questions with an older or
// newer command set. Either is said once per plugin version, to the person, in
// the transcript (`$.ui.log`: a dim row, never sent to the model), with what
// was found and the commands that install the matching one. Nothing is
// downloaded, built or run to fix it: the only process run is each
// candidate's `--version`, and only until one answers.
//
// Here rather than in a SessionStart command hook: the queue already resolves
// antler in the guard's order (`candidates`), the plugin's store remembers
// what was said across sessions with no file of its own, and `$.ui.log`
// reaches the person without entering the model's context, which a
// SessionStart hook's output does.

// Kept in the plugin's own store, which every session on this machine shares:
// the plugin version the notice was said for.
export const BINARY_NOTICED = 'binaryNoticed'

const RELEASES = 'https://github.com/bppdddqqqq/antler/releases'

// The plugin's version, from its own manifest; null when it cannot be read,
// and then nothing is said: there is nothing to compare, and nothing to say
// it once for.
async function pluginVersion($: EngineInterface): Promise<string | null> {
  if (!$.plugin.root) return null
  try {
    const doc = JSON.parse(String(await $.fs.read(`${$.plugin.root}/.claude-plugin/plugin.json`))) as { version?: unknown }
    return typeof doc.version === 'string' && doc.version !== '' ? doc.version : null
  } catch {
    return null
  }
}

// The routes README's "Install" lists, for version v: Homebrew's is the
// latest release, an archive is the exact version, a checkout builds itself.
function installRoutes(v: string): string {
  return (
    `To install antler ${v} (README, "Install"): brew upgrade antler, or brew install bppdddqqqq/antler/antler where Homebrew has none ` +
    `(Homebrew's is the latest release); or the archive for your platform from ${RELEASES}/tag/v${v}, ` +
    `checked against its SHA256SUMS and its antler linked onto PATH; or, in a checkout of antler at v${v}, ./dev/build-go.sh ` +
    `then ./install.sh (or claude plugin update antler, for a plugin installed from that checkout). Then start a new session.`
  )
}

// When the antler found is newer than the plugin, the plugin is the one
// behind -- a marketplace copy not updated since -- and the routes above
// change nothing (Homebrew's is already the newest) or downgrade antler (the
// archive for v): the plugin's own update is what brings them level.
function pluginUpdate(v: string): string {
  return (
    `The plugin is the one behind: update it, with claude plugin marketplace update antler && claude plugin update antler, ` +
    `then start a new session. (To keep plugin ${v} instead, antler ${v} is the archive at ${RELEASES}/tag/v${v}.)`
  )
}

// newer is whether version a is newer than b, both x.y.z, compared part by
// part as numbers (2.10.0 is newer than 2.9.0); false for one that is not a
// version.
export function newer(a: string, b: string): boolean {
  const re = /^\d+(\.\d+)*$/
  if (!re.test(a) || !re.test(b)) return false
  const x = a.split('.').map(Number)
  const y = b.split('.').map(Number)
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0)
    if (d !== 0) return d > 0
  }
  return false
}

// What the notice says for plugin version v, or null when there is nothing to
// say: the first candidate that runs is the plugin's version.
export async function binaryNotice($: EngineInterface, v: string): Promise<string | null> {
  const bins = await candidates($)
  const own = $.plugin.root ? `${$.plugin.root}/bin/antler` : ''
  const tail = ` This is said once for plugin ${v}.`
  // The first that runs is the one the plugin runs; the rest are not asked.
  for (const bin of bins) {
    const found = await versionOf($, bin)
    if (found === null) continue
    if (found === v) return null
    const where =
      bin === own ? `the plugin's own copy, ${bin}` : bin === 'antler' ? 'the antler on PATH' : `${bin} (ANTLER_WRITE_GUARD_BIN)`
    if (newer(found, v)) {
      return `antler plugin ${v} runs ${where}, which is antler ${found}, newer than the plugin. ${pluginUpdate(v)}${tail}`
    }
    const what = found === '' ? `${where}, which did not say its version` : `${where}, which is antler ${found}`
    return `antler plugin ${v} runs ${what}, not antler ${v}. ${installRoutes(v)}${tail}`
  }
  return (
    `antler plugin ${v} found no antler to run -- none on PATH${own ? `, none at ${own}` : ''} -- so its MCP tools and write queue ` +
    `cannot start, and its write guard blocks every agent call that mentions antler. ${installRoutes(v)}${tail}`
  )
}

async function noticedFor($: EngineInterface): Promise<unknown> {
  try {
    return await $.store.get(BINARY_NOTICED)
  } catch {
    // Said again rather than never.
    return undefined
  }
}

export async function checkBinary($: EngineInterface): Promise<void> {
  const v = await pluginVersion($)
  if (v === null || (await noticedFor($)) === v) return
  const text = await binaryNotice($, v)
  if (text === null) return
  $.ui.log(text)
  try {
    await $.store.set(BINARY_NOTICED, v)
  } catch {
    // Said again next session.
  }
}

export function registerBinaryCheck(on: On): void {
  // Only with a person at the prompt: a `-p` run or the SDK would spend the
  // one telling where nobody reads it. Not awaited, so a slow `--version`
  // never holds the session's start; every failure is swallowed, as nothing
  // here may stop a session.
  on('session.start', { cwd: /^/ }, async ($, e, next) => {
    const r = await next(e)
    if (e.isInteractive) void checkBinary($).catch(() => undefined)
    return r
  })
}
