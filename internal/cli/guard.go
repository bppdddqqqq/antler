package cli

import (
	"io"
	"sync"

	"github.com/bppdddqqqq/antler/internal/guard"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// guardName is the agent write guard: hooks/antler-write-guard, the hook
// Claude Code runs before every Bash call and every antler MCP or queue tool,
// runs `antler __guard` with the payload on stdin. It answers a program, so
// like __write-commands it is in no help, no completion and not in the write
// set.
//
// It is answered in ExecuteTTY before anything else, and that is the point of
// it being here rather than a cobra command. Every Bash call an agent makes
// pays for it, antler or not, so it reads no configuration, runs no git and
// builds no command tree for a line that names no antler. And it must answer
// whatever state the person's configuration is in: the write set and the
// parser it judges with are compiled into this binary and depend on none of
// it, and a configuration that will not load must not make every antler call
// one the front blocks.
const guardName = "__guard"

// guardProtocolLine opens the answer when the hook's front asks with
// `--front`. The front trusts only an answer that says it came from a guard:
// a stand-in that exits 0 and prints nothing -- `true` in
// ANTLER_WRITE_GUARD_BIN, a wrapper that swallows an unknown command -- would
// otherwise read as "no decision", which is a write let through unasked. The
// front takes the line off; what Claude Code reads is the answer alone.
const guardProtocolLine = "antler __guard 1\n"

// runGuard is `antler __guard [--front] [--list-writes]`: one PreToolUse
// payload on stdin, the decision (or the list-writes document) on stdout,
// exit 0 always. See internal/guard for what it decides and why.
func runGuard(args []string, stdin io.Reader, stdout io.Writer) int {
	c := config.Builtin()
	h := guard.Hook{
		WriteSet:  sync.OnceValue(func() *guard.WriteSet { return guardWriteSet(c) }),
		Classify:  guardClassify(c),
		IsProgram: guard.SameBinary(guard.OSEnvironment()),
	}
	listWrites, front := false, false
	for _, a := range args {
		// Anywhere among the arguments, as the Python guard read them; any
		// other argument is ignored, as it was there.
		listWrites = listWrites || a == "--list-writes"
		front = front || a == "--front"
	}
	if front {
		if _, err := io.WriteString(stdout, guardProtocolLine); err != nil {
			return 1
		}
	}
	if listWrites {
		return h.MainListWrites(stdin, stdout)
	}
	return h.Main(stdin, stdout)
}

// guardWriteSet is the write set this binary's own registry describes: the
// same commands `antler __write-commands` prints, without the round trip
// through JSON and a second process.
func guardWriteSet(c *config.Config) *guard.WriteSet {
	doc := collectWriteCommands(c)
	commands := make([]guard.Command, len(doc.Commands))
	for i, e := range doc.Commands {
		commands[i] = guard.Command{Path: e.Path, Aliases: e.Aliases, AliasPaths: e.AliasPaths, Scope: e.Scope}
	}
	return guard.NewWriteSet(commands, doc.MutatingFlags)
}

// guardClassify is `antler __classify` in-process. Each argv gets a tree of its
// own: classifyArgv parses into the tree's own flags, so a second argv read
// with the same tree would see the first one's flags as set --
// `issue link --types` would make the next `issue link A B` on the line read
// as the listing (TestEachInvocationIsClassifiedOnItsOwn). A tree is cheaper
// than the process per invocation the Python guard spent on the same answer.
func guardClassify(c *config.Config) guard.Classify {
	return func(args []string) *guard.Classification {
		root := newRoot(c, &Options{}, io.Discard, io.Discard, false)
		d := classifyArgv(c, root, args)
		return &guard.Classification{
			Path:           d.Path,
			EffectiveScope: &d.EffectiveScope,
			ParseError:     &d.ParseError,
			UnknownFlag:    &d.UnknownFlag,
		}
	}
}
