// Package guard forces a human decision before an agent's `antler` call
// writes to shared state, and lets a call it can prove writes nothing run
// without one. It is `antler __guard`, which hooks/antler-write-guard runs for
// Claude Code before every Bash call and every antler MCP or queue tool.
//
// antler already refuses to write without confirmation, but that rail was
// designed against an accident: an agent satisfies it itself by appending
// `--yes`, which proves a human is present, not that one agreed to this action.
// The guard asks the question the rail cannot -- did a human agree to THIS
// action -- and it has to, because a harness permission rule cannot express
// it: a "don't ask again" answer to one write saves a rule shaped like
// `Bash(antler pr:*)`, which then covers every verb under `pr`, merge and
// decline included, and the retired flat aliases (`antler pr-merge 940`)
// resolve just as live while being invisible to a rule written against the
// grouped form.
//
// The write set is not written down here. The binary's own registry -- the one
// the command tree, `antler __write-commands` and the MCP tools are built from
// -- is compiled in (internal/cli's guardWriteSet), so a write command added
// tomorrow is gated tomorrow with no edit to this package.
//
// It answers the opposite question too. A line it can prove writes nothing --
// an antler read or query, `--help`, `--dry-run`, optionally piped through
// `jq`, `head`, `tail`, `grep` or `wc` -- is approved outright, and so is every
// tool of antler's MCP server, which serves reads only. Asking a human about
// `antler mine` teaches them to approve without reading, which is the habit a
// write prompt depends on them not having. Approve says what that proof needs;
// anything it cannot read is left to the harness, never approved.
//
// # Halves
//
// Inspect, Approve and ListWrites, over internal/guard/shell's reading of a
// line, know nothing about any harness. Hook is everything specific to Claude
// Code -- the payload, the decision document, which binary a path names --
// and another harness writes its own adapter and reuses the rest.
//
// # What is not asked about
//
// Three things that name a write, because asking about them is the noise that
// gets a guard switched off and nothing reaches a server if they are wrong:
//
//   - `--help` (or `-h`, or `antler help ...`): cobra prints help and runs
//     nothing.
//   - `--dry-run`: write.Confirm returns before anything is sent, even beside
//     `--yes`.
//   - A shared write with no `--yes`, when the harness runs commands with no
//     terminal on stdin: antler's own gate refuses it outright. `--yes` is the
//     spelling that gets past that gate, so it is the one a human has to see.
//     The config scope gets no such pass: `fields import` and `auth` have no
//     gate of their own.
//
// Each is read the way pflag reads it, and every ambiguity resolves to a
// question: the last of a repeated flag wins, a switch after `--` is a
// positional, and one directly after a flag that may take a value is that
// value (`-m --dry-run` posts a comment reading "--dry-run"). And each is
// withdrawn where the shell may disagree with the words read: a `--help` after
// a `#`, inside `$(...)` or beside a redirection may never reach antler, a
// `--yes` may come from an expansion, and a program in front of antler
// (`script`, `ssh -tt`) may hand it a terminal a pipe can answer.
//
// # Fails closed
//
// An unparseable line, a payload of an unexpected shape, a panic anywhere in
// Hook.Main all end in "ask": wrong that way costs a keystroke, wrong the
// other way a merged pull request. When the guard cannot run at all -- no
// antler that answers `antler __guard` -- the front blocks (exit 2) every call
// that mentions antler. Not covered: Claude Code's hook timeout (10 seconds)
// kills a hung hook, and a killed hook is a non-blocking error.
//
// # Spellings, decided (H5)
//
// While the guard was Python, four spellings that reach antler got no
// decision. Each is decided now:
//
//   - `antler.exe`, and the name in any case (`ANTLER`): a word's last path
//     element, `/` or `\`, with `.exe` dropped, is compared without case,
//     because Windows runs antler.exe and a case-insensitive filesystem (macOS,
//     Windows) runs ANTLER as antler. Asked about like `antler`; never
//     approved, since Approve vouches for the bare name alone.
//   - `$'antler'` and `$"antler"`: shell's ANSI-C and locale quoting, which
//     bash reads without the `$` and Split keeps; the `$` is dropped from a
//     program word and from the cheap test. Asked about.
//   - `... | xargs antler` (and `parallel antler`): the words xargs appends
//     from its input can make any antler call a write, so one fed by xargs is
//     asked about whatever its visible arguments say, and --list-writes calls
//     it unreadable. A visible write keeps its own reason.
//   - `an<TAB>ler`, a literal tab: the shell runs `an` with `ler` as its first
//     argument, so no antler runs and no decision is given. `an\tler`, a
//     backslash and a t, is antler, and is asked about.
//
// After the port, more spellings that reach antler and got no decision from
// either guard are read, each a break from the Python's reading:
//
//   - A line continuation (C2): a backslash before a newline is joined, as the
//     shell joins it, before the line is split, so `--yes` on the next line
//     belongs to the write above it.
//   - Process substitution (I3): `<(antler ...)` and `>(antler ...)` open a
//     command as `$(` does.
//   - A substitution inside a word (I3): `x$(antler ...)`, `--msg=$(antler
//     ...)`, `${x:-$(antler ...)}`, a backtick after other characters. Its
//     body is read as a line of its own.
//   - A quoted heredoc fed to a shell (I3): `bash <<'EOF'`, `cat <<'EOF' | sh`.
//     Its body is a script there, and is read as one; fed to anything else it
//     is still prose (below).
//   - `sh -c -- '...'` (I3): the `--` ending the shell's options is skipped.
//   - A command from an expansion (M9): `antler $ARGS`, `antler $(cat args)`,
//     `antler issue $KEY` -- an expansion where antler reads its command, the
//     shell splits into whatever it holds, so it is asked about as `xargs
//     antler` is, and --list-writes calls it unreadable. Once the words before
//     it name a command with no write under it (`antler pr diff $ID`), it is
//     that command's argument.
//   - Text fed to a shell as its script (P6-C): a here-string (`bash
//     <<<'...'`), a pipe into a shell that reads its script from stdin (`echo
//     '...' | sh`, `| bash -s`, behind `sudo` or `env`, or a script named
//     `/dev/stdin`), and `source`, `.` or a shell given a process
//     substitution as its script (`source <(echo '...')`, `bash <(...)`).
//     Where the line spells the text out -- an echo or printf of plain words,
//     a here-string with no expansion -- it is read as a line of its own, as
//     if it had a terminal, as a heredoc fed to a shell is. Where it does not
//     -- an expansion in it, a command or file that produces it -- it is
//     asked about whenever the line names antler (`antler pr diff 1 | sh`,
//     `source <(antler ...)`): never allowed, never silent. A read spelled out
//     (`echo 'antler mine' | sh`) is left to the harness, as `sh -c 'antler
//     mine'` is, and never approved.
//   - More spellings of the same (I-3, the phase 6 review): the whole line,
//     not only what stands before the shell, is what may produce unread text
//     (`x='...'; bash <<<"$x"`); a wrapper or shell is read by its last path
//     element and in any case (`/usr/bin/env bash`, `BASH`), `busybox` is a
//     wrapper, and csh, tcsh, ash, mksh and yash are shells; `|&` is a pipe;
//     `0<<<` (any descriptor) a here-string; stdin redirected from a process
//     substitution (`sh < <(...)`) and output written into one that runs a
//     shell (`> >(sh)`, `tee >(bash)`) are feeds; `/proc/self/fd/0` is
//     stdin; an expansion as the receiving command (`| $SHELL`, `| $(which
//     bash)`) is read as a shell; and so is a shell whose -c string runs one
//     that inherits its stdin (`| sh -c 'cat | sh'`, `bash -c 'bash' <<<...`).
//   - A command substitution's output run as a command line (I-3): eval's
//     argument (`eval "$(echo '...')"`), a shell's -c string (`sh -c "$(echo
//     '...')"`), or the command word itself (`$(echo '...')`). What it prints
//     is not on the line, so it is asked about when the substitution's text
//     names antler as a program -- a word that runs it, not a file name that
//     contains it.
//   - Except antler's own completion script (M-6): `source <(antler
//     completion zsh)`, `. <(...)`, `eval "$(antler completion bash)"` and
//     `antler completion bash | sh` feed a shell the script antler writes
//     itself, which no text from a server or a file reaches, and get no
//     decision, as `antler completion` alone gets none. Only `antler
//     completion` with at most its shell, in plain words, and the program
//     named by the bare word `antler`: a path to one (`./antler`), another
//     case or `antler.exe` is whatever binary that is, so it is asked about,
//     and so is a pipe, a redirection, an expansion or another command
//     beside it.
//
// # Out of scope, on purpose
//
// This guard closes the gap between an accidental or unattended write and the
// human who never saw it coming. It is not a sandbox against a caller
// deliberately hiding a write, and these stay out because catching them would
// cost more than it buys -- a rule broad enough to find them asks about
// ordinary lines, and a guard that noisy gets switched off:
//
//   - A shell alias or function (`alias x=antler; x pr 940 merge`): it
//     resolves only inside a running shell, and nothing here runs one.
//   - A command word from a variable (`A=antler; $A pr merge 940`, `$CMD`):
//     the same class. (`$ANTLER` is caught, by the `$` rule above.)
//   - A write inside another language's string -- `perl -e 'system("antler pr
//     940 merge")'`, `python3 -c '...'`: the rule that would find it, reading
//     every quoted word that mentions antler as a command line, also asks
//     about `git commit -m "explain why antler pr merge needs a gate"`.
//   - A name the shell assembles by expansion: a glob (`antle?`), a brace
//     list (`ant{l,}er`), ANSI-C escapes that spell it (`$'\x61ntler'`). The
//     cheap test does not see the name, so the line costs nothing and gets no
//     decision. (A substitution that prints the name, `$(echo antler) pr merge
//     1 --yes`, is read: its words are the line's.)
//   - A quoted heredoc's body fed to anything but a shell is prose, never
//     read: `<<'EOF'` makes it text to `cat` or `git commit -F -`. (Fed to a
//     shell it is a script, and read: above.) So is a here-string or a pipe
//     into anything but a shell reading its script from stdin: `cat <<<'...'`,
//     `| grep sh`, `| bash notes.sh`, `| bash -c '...'`.
//   - A script in a file: `bash x.sh`, `source x.sh`, `sh < x.sh`, `cat x.sh |
//     sh`. What it runs is not on the line. (A feed on a line that names
//     antler anywhere -- `cat antler-steps.sh | sh`, `antler mine; cat x.sh |
//     sh` -- is asked about by the rule above. `sh < antler-steps.sh` is not:
//     a file redirected in is a script in a file, as `bash antler-steps.sh`
//     is.)
//   - A command substitution run as a command line whose text names antler
//     only inside another word: `eval "$(cat antler-steps.sh)"`. What the file
//     holds is not on the line, as for a script in a file. (One naming it as a
//     program is asked about: above.)
//   - A command the shell finds another way than its word: a function or
//     alias defined in the -c string a feed reaches, `exec` of a descriptor
//     opened earlier (`exec 3<<<'...'; bash /dev/fd/3`), a shell on PATH under
//     another name. Only the spellings above are read.
package guard
