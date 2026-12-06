// Package term answers one question: is this file descriptor a terminal?
//
// It exists because os.Stat cannot answer it. A terminal reports
// ModeCharDevice -- and so does /dev/null, so a stat-based check calls
// `antler pr-watch 932 </dev/null` interactive and prompts a caller that cannot
// answer. Rail 9 turns on getting this right: the non-interactive refusal is
// what stops an agent writing to a host the whole team shares.
//
// The real test is an ioctl, which is what isatty(3) and Python's
// sys.stdin.isatty() do.
package term
