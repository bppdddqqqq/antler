package guard

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// Python's \d is any Unicode decimal digit, so each is \p{Nd} here.
var (
	countArg       = regexp.MustCompile(`^[+-]?\p{Nd}+[A-Za-z]*$`)
	dashCount      = regexp.MustCompile(`^-\p{Nd}+$`)
	attachedCount  = regexp.MustCompile(`^-[nc][+-]?\p{Nd}+[A-Za-z]*$`)
	longCount      = regexp.MustCompile(`^--(lines|bytes)=[+-]?\p{Nd}+[A-Za-z]*$`)
	wcClusterOfOne = regexp.MustCompile(`^-[lwcmL]+$`)
)

// headTailArgsOK allows only counts and quiet/verbose: no file operand, no
// follow.
func headTailArgsOK(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case pyFullMatch(dashCount, arg):
			// `head -20`, the historical spelling of `-n 20`
		case arg == "-n" || arg == "-c":
			i++
			if i >= len(args) || !pyFullMatch(countArg, args[i]) {
				return false
			}
		case pyFullMatch(attachedCount, arg), pyFullMatch(longCount, arg):
		case arg == "-q" || arg == "-v" || arg == "--quiet" || arg == "--silent" || arg == "--verbose":
		default:
			return false
		}
	}
	return true
}

// wcArgsOK allows only the counters: no file operand, no `--files0-from`.
func wcArgsOK(args []string) bool {
	for _, a := range args {
		switch a {
		case "--lines", "--words", "--bytes", "--chars", "--max-line-length":
			continue
		}
		if !pyFullMatch(wcClusterOfOne, a) {
			return false
		}
	}
	return true
}

var (
	grepSwitches     = "iyEFGPvwxcnoqsHhlL"
	grepValued       = "ABCme"
	grepLongSwitches = map[string]bool{
		"--ignore-case": true, "--no-ignore-case": true, "--invert-match": true, "--word-regexp": true,
		"--line-regexp": true, "--count": true, "--line-number": true, "--only-matching": true, "--quiet": true,
		"--silent": true, "--extended-regexp": true, "--fixed-strings": true, "--basic-regexp": true,
		"--perl-regexp": true, "--with-filename": true, "--no-filename": true,
		"--files-with-matches": true, "--files-without-match": true, "--color": true, "--colour": true,
	}
	grepLongValued = map[string]bool{
		"--after-context": true, "--before-context": true, "--context": true,
		"--max-count": true, "--regexp": true, "--color": true, "--colour": true,
	}
)

// grepArgsOK allows a pattern and match options, and no file operand: one
// positional is the pattern, and none at all once `-e` has given one.
func grepArgsOK(args []string) bool {
	positionals, patternGiven := 0, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals += len(args) - i - 1
			break
		}
		switch {
		case strings.HasPrefix(arg, "--"):
			name, _, eq := strings.Cut(arg, "=")
			switch {
			case eq:
				if !grepLongValued[name] {
					return false
				}
			case grepLongSwitches[name]:
			case grepLongValued[name]:
				i++
				if i >= len(args) {
					return false
				}
			default:
				return false
			}
			if name == "--regexp" {
				patternGiven = true
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			letters := []rune(arg)[1:]
			for k, letter := range letters {
				if strings.ContainsRune(grepSwitches, letter) {
					continue
				}
				if !strings.ContainsRune(grepValued, letter) {
					return false
				}
				if letter == 'e' {
					patternGiven = true
				}
				if k == len(letters)-1 { // the value is the next word
					i++
					if i >= len(args) {
						return false
					}
				}
				break // the rest of the cluster is the value
			}
		default:
			positionals++
		}
	}
	if patternGiven {
		return positionals <= 0
	}
	return positionals <= 1
}

var (
	jqSwitches     = "rjacnseSCMR"
	jqLongSwitches = map[string]bool{
		"--raw-output": true, "--raw-output0": true, "--join-output": true, "--ascii-output": true,
		"--compact-output": true, "--null-input": true, "--slurp": true, "--raw-input": true,
		"--sort-keys": true, "--color-output": true, "--monochrome-output": true, "--exit-status": true,
		"--tab": true, "--seq": true, "--stream": true,
	}
	// jqLongValued is how many words after each flag are its values.
	jqLongValued = map[string]int{"--indent": 1, "--arg": 2, "--argjson": 2}
)

// jqArgsOK allows output-shaping flags and at most one program, which reads
// only its input: no file operand, no `--rawfile`/`--slurpfile`/`-f`/`-L`, and
// no `--args`, which would turn the words after it into something else.
func jqArgsOK(args []string) bool {
	var programs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case strings.HasPrefix(arg, "--"):
			if n, ok := jqLongValued[arg]; ok {
				i += n
				if i >= len(args) {
					return false
				}
			} else if !jqLongSwitches[arg] {
				return false
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			for _, letter := range arg[1:] {
				if !strings.ContainsRune(jqSwitches, letter) {
					return false
				}
			}
		default:
			programs = append(programs, arg)
		}
	}
	if len(programs) > 1 {
		return false // the second is a file
	}
	for _, p := range programs {
		if jqReadsElsewhere(p) {
			return false
		}
	}
	return true
}

// jqReadsElsewhere is whether a jq program can read something besides its
// input: the environment (`$ENV`, `env`) or other files (`import`,
// `include`). An `env` right after `.`, `$`, a quote or a word character is a
// key, a string or part of a longer name, not the builtin. Python's
// \$ENV\b|(?<![.\w$"])env\b|\bimport\b|\binclude\b, with \w and \b over Unicode.
func jqReadsElsewhere(program string) bool {
	for i := 0; i < len(program); i++ {
		before, haveBefore := utf8.RuneError, i > 0
		if haveBefore {
			before, _ = utf8.DecodeLastRuneInString(program[:i])
		}
		rest := program[i:]
		switch {
		case strings.HasPrefix(rest, "$ENV") && wordBoundaryAfter(program, i+4):
			return true
		case strings.HasPrefix(rest, "env") && wordBoundaryAfter(program, i+3) &&
			!(haveBefore && (before == '.' || before == '$' || before == '"' || shell.IsWord(before))):
			return true
		case strings.HasPrefix(rest, "import") && wordBoundaryAfter(program, i+6) &&
			!(haveBefore && shell.IsWord(before)):
			return true
		case strings.HasPrefix(rest, "include") && wordBoundaryAfter(program, i+7) &&
			!(haveBefore && shell.IsWord(before)):
			return true
		}
	}
	return false
}

// wordBoundaryAfter is \b just after a word character ending at i: the end of
// the string, or a character that is not \w.
func wordBoundaryAfter(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return !shell.IsWord(r)
}
