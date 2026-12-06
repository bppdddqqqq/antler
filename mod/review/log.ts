import type { EngineInterface } from 'claude-code'

import { clean } from '../queue/outcome'
import { logPath } from './paths'
import { writeText } from './store'

// The routine's log, `<org>/logs/review.log`: one line per thing a tick did or
// left alone, for the person reading why. `$.fs` has no append, so a line is a
// read and a write of the whole file, which keeps only its last KEEP lines,
// written whole or not at all (`writeText`).

const KEEP = 1000

// Never throws: the log is bookkeeping, and no tick stops for it. A line is
// one line whatever the text carries (a server's error, a PR title).
export async function appendLog($: EngineInterface, root: string, org: string, text: string): Promise<void> {
  try {
    const path = logPath(root, org)
    const at = new Date(await $.clock.now()).toISOString()
    const before = (await $.fs.exists(path)) ? ((await $.fs.read(path)) as string) : ''
    const lines = before.split('\n').filter((l) => l !== '')
    lines.push(`${at} ${clean(text).replace(/\s+/g, ' ').trim()}`)
    await writeText($, path, `${lines.slice(-KEEP).join('\n')}\n`)
  } catch {
    // The tick goes on without its line.
  }
}
