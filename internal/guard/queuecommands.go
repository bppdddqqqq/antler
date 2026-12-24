package guard

import (
	"strings"

	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// queueCommands are the slash commands the write-queue mod and its
// orchestrator register, each of which decides, opens or hides what waits for
// the person: mod/queue/commands.ts's DECISION_COMMANDS, mod/queue/open.ts's
// QUEUE_COMMAND and mod/review/line.ts's COMMAND
// (TestTheQueueCommandsAreTheModsOwn reads them there).
var queueCommands = []string{
	"antler-queue",
	"antler-approve", "antler-approve-all", "antler-deny", "antler-deny-all",
	"antler-strike", "antler-dismiss", "antler-strip", "antler-auto-approve",
	"antler-orchestrator",
}

// QueueCommands is every command NamesAQueueCommand looks for.
func QueueCommands() []string { return append([]string(nil), queueCommands...) }

// NamesAQueueCommand is the queue command a command line names -- `/<name>`,
// or `:<name>` as a plugin's namespaced spelling -- or "" (I2).
//
// The mod decides only on a command whose origin Claude Code stamps as the
// person's (mod/queue/person.ts), and keystrokes another process writes into
// a session's terminal -- `tmux send-keys`, a terminal relay, a synthetic
// keystroke -- reach it as the person's own: the engine cannot tell them from
// a hand. The guard cannot see a terminal either. It can see the line that
// would write into one, and a text rule over that line is cheap: asking is the
// safe direction, and a line that names a queue command and is not doing that
// costs one keystroke.
//
// Read as MentionsAProgram reads a name -- quotes, backslashes and `$` taken
// out, case folded -- after a quoted heredoc's body is taken out, so a commit
// message or a doc written through `cat` stays silent; a body a shell runs is
// read (shellScripts). A name with no `/` or `:` in front is not a command,
// and a longer word (`antler-approvers`) is not the name.
func NamesAQueueCommand(command string) string {
	return namesAQueueCommand(command, 0)
}

func namesAQueueCommand(command string, depth int) string {
	text := asciiLower(unquoteForMention(shell.StripQuotedHeredocBodies(command)))
	found := ""
	for _, name := range queueCommands {
		for at := 0; ; {
			k := strings.Index(text[at:], name)
			if k < 0 {
				break
			}
			k += at
			at = k + len(name)
			before := k > 0 && (text[k-1] == '/' || text[k-1] == ':')
			after := at == len(text) || !isNameByte(text[at])
			if before && after && len(name) > len(found) {
				found = name
			}
		}
	}
	if found != "" {
		return found
	}
	if depth < maxInterpreterDepth {
		for _, body := range shellScripts(command) {
			if name := namesAQueueCommand(body, depth+1); name != "" {
				return name
			}
		}
	}
	return ""
}

func isNameByte(c byte) bool {
	return c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func queueCommandReason(name string) string {
	return "This line names `/" + name + "`, a command that decides, opens or hides the antler writes waiting " +
		"for the person. Typed into a session's terminal (tmux send-keys, a terminal relay, a keystroke), " +
		"it acts as if the person had typed it. Approve it only if you meant to."
}
