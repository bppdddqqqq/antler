// Reads a Bash command line as ONE plain `antler ...` invocation the mod can run
// later without a shell, or refuses (null). Every doubt refuses: a wrong accept
// would run something other than what the shell would have run.

export type Parsed = {
  argv: string[]
  stdin?: { kind: 'heredoc'; text: string } | { kind: 'file'; path: string }
}

// Unquoted, these change meaning in a shell (expansion, globbing, control, redirect).
const SPECIAL = new Set(['$', '`', '\\', '*', '?', '[', ']', '{', '}', '|', ';', '&', '>', '<', '(', ')', '!', '\n', '\r'])

export function parseCommand(command: string): Parsed | null {
  const s = command
  const n = s.length
  const argv: string[] = []
  let stdin: Parsed['stdin']
  let i = 0

  // Reads one word starting at i (unquoted, '..' or ".." pieces); null on any doubt.
  const word = (): string | null => {
    let out = ''
    let started = false
    while (i < n) {
      const c = s.charAt(i)
      if (c === ' ' || c === '\t') break
      if (c === "'") {
        const end = s.indexOf("'", i + 1)
        if (end < 0) return null
        out += s.slice(i + 1, end)
        i = end + 1
      } else if (c === '"') {
        let j = i + 1
        for (; j < n && s[j] !== '"'; j++) {
          if (s[j] === '$' || s[j] === '`' || s[j] === '\\') return null
          out += s[j]
        }
        if (j >= n) return null
        i = j + 1
      } else {
        if (SPECIAL.has(c) || c === '~') return null
        // Word-start only: # starts a comment, and zsh expands =cmd to a path; mid-word both are literal.
        if (!started && (c === '#' || c === '=')) return null
        out += c
        i++
      }
      started = true
    }
    return started ? out : null
  }

  while (i < n) {
    const c = s.charAt(i)
    if (c === ' ' || c === '\t') {
      i++
      continue
    }
    if (c === '<') {
      if (argv.length === 0 || stdin) return null
      if (s[i + 1] === '<') {
        const m = /^<<'([A-Za-z0-9_]+)'\n/.exec(s.slice(i))
        if (!m) return null
        const delim = m[1] ?? ''
        const rest = s.slice(i + m[0].length)
        const lines = rest.endsWith('\n') ? rest.slice(0, -1).split('\n') : rest.split('\n')
        const last = lines.length - 1
        // The shell ends the body at the FIRST delimiter line, so it must be the last line.
        if (lines[last] !== delim || lines.slice(0, last).includes(delim)) return null
        stdin = { kind: 'heredoc', text: lines.slice(0, last).map((l) => l + '\n').join('') }
        return argv[0] === 'antler' ? { argv, stdin } : null
      }
      i++
      while (s[i] === ' ' || s[i] === '\t') i++
      const path = word()
      if (path === null || path === '') return null
      stdin = { kind: 'file', path }
      continue
    }
    const w = word()
    if (w === null) return null
    argv.push(w)
  }
  if (argv[0] !== 'antler') return null
  return stdin ? { argv, stdin } : { argv }
}

// A shell-safe spelling of an argv word, for showing a command back to a person
// or an agent. It is one parseCommand reads back as the same word wherever it
// can be: a word with an apostrophe and nothing double quotes would expand is
// double-quoted (`'\''` holds a backslash, which parseCommand refuses), and a
// leading `#` or `=` (a comment, a zsh path expansion) is quoted.
export const quote = (w: string) => {
  if (w !== '' && !/[^A-Za-z0-9_@%+=:,./#-]/.test(w) && !/^[#=]/.test(w)) return w
  if (w.includes("'") && !/[$`\\"]/.test(w)) return `"${w}"`
  return `'${w.replace(/'/g, `'\\''`)}'`
}

// The shell's control operators split a line into commands; quotes are kept
// whole. null where the split itself is in doubt: an open quote, a comment
// (its text is not run), a heredoc (its body is not commands), a `\`.
function commandsOf(line: string): string[] | null {
  const out: string[] = []
  let cur = ''
  let atWordStart = true
  for (let i = 0; i < line.length; i++) {
    const c = line.charAt(i)
    if (c === "'" || c === '"') {
      const end = line.indexOf(c, i + 1)
      if (end < 0) return null
      cur += line.slice(i, end + 1)
      i = end
      atWordStart = false
      continue
    }
    if (c === '\\') return null
    if (c === '#' && atWordStart) return null
    if (c === '<' && line[i + 1] === '<') return null
    if (c === ';' || c === '&' || c === '|' || c === '\n') {
      out.push(cur)
      cur = ''
      atWordStart = true
      continue
    }
    cur += c
    atWordStart = c === ' ' || c === '\t' || c === '(' || c === '{'
  }
  out.push(cur)
  return out.map((x) => x.trim()).filter((x) => x !== '')
}

// What, in a command beside the write, changes where or how the write runs:
// a directory change, an environment change, a sourced file, an eval.
const CHANGES_THE_WRITE = new Set(['cd', 'pushd', 'popd', 'export', 'unset', 'set', 'source', '.', 'alias', 'eval', 'exec', 'env', 'umask'])

// The plain line a compound line's write can be run as, or null. Only when it
// is the bare `antler <args>` form, appears in the line as a command of its
// own spelled exactly so (no expansion, redirection, prefix or wrapper on it,
// and not fed by a pipe), reads back through parseCommand to the same argv,
// and nothing else in the line changes where or how it runs. A suggestion that
// loops, or that runs a different write, is worse than none (I1/I2).
export function plainSuggestion(line: string, argv: readonly string[]): string | null {
  if (argv[0] !== 'antler') return null
  // What is shown must be what runs: no control character, no newline.
  if (argv.some((a) => /[\u0000-\u001f\u007f-\u009f]/.test(a))) return null
  const same = (a: readonly string[]) => a.length === argv.length && a.every((x, k) => x === argv[k])
  const suggestion = argv.map(quote).join(' ')
  const back = parseCommand(suggestion)
  if (!back || back.stdin || !same(back.argv)) return null
  // A single `|` feeds or takes the write's stdio; `||` does not.
  if (/(^|[^|])\|([^|]|$)/.test(line.replace(/'[^']*'|"[^"]*"/g, "''"))) return null
  const cmds = commandsOf(line)
  if (!cmds) return null
  let found = false
  for (const cmd of cmds) {
    const p = parseCommand(cmd)
    if (p && !p.stdin && same(p.argv)) {
      found = true
      continue
    }
    const words = cmd.replace(/'[^']*'|"[^"]*"/g, "''").split(/[\s(){}!]+/).filter((x) => x !== '')
    if (words.some((x) => CHANGES_THE_WRITE.has(x) || /^[A-Za-z_][A-Za-z0-9_]*=/.test(x))) return null
  }
  return found ? suggestion : null
}
