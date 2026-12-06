#!/usr/bin/env python3
"""
The pseudo-terminal walk for `antler tui`.

    python3 dev/tui-walk.py --bin bin/antler
    python3 dev/tui-walk.py --bin /path/to/another/antler --verbose
    python3 dev/tui-walk.py --bin bin/antler \\
        --corpus tests/fixtures/replay-github \\
        --profile tests/fixtures/replay-github/profile.json

Dev-only, like dev/gen-completions.py: never installed, not in antler's command
tree, and it imports nothing outside the standard library so it runs wherever
`go test` does.

**Why this exists.** internal/tui/harness_test.go closes the gap between "the
renderer returned these rows" and "this is what is on the screen", and its own
comment says what it still cannot see: a real terminal -- escape sequences, the
alt screen, a resize arriving mid-frame, and how an emulator interprets what it
is handed. This is the half of that obligation a machine can take. It allocates
a pseudo-terminal, launches the TUI under it, and asserts against the RAW BYTE
STREAM and against a grid built by feeding that stream to a terminal emulator,
so the things the frame harness is structurally blind to become checkable:

  - the alt screen is entered before anything is drawn and left on exit, and
    the cursor, bracketed paste and mouse reporting are all put back;
  - a resize arrives mid-run and the program redraws coherently at the new
    size, including a size below the 60x16 the layout is designed for, and
    back;
  - nothing is written past the right margin, with each cell's width measured
    the way a terminal measures it -- a tab expanded to the next tab stop, a
    wide rune as two columns. CLAUDE.md records a tab counted as one cell
    pushing every later row down a line, which is exactly this class;
  - a keystroke reaches the action the keymap documents, driven from a table
    a caller can override when the bindings move;
  - `q` exits, from every screen the crawl can reach, with status 0.

**It does not replace the human walk.** See "What this still cannot see" at
the bottom of this file, and say so in any report that cites it.

**Safety.** Every launch has a hard deadline and a guaranteed kill, because a
TUI waits for a keystroke that never comes. Nothing here can reach a real
server: the child is pointed at a directory of recorded responses through the
same $ANTLER_HTTP_REPLAY seam `--fixtures` sets, at a synthetic profile that names
no real host, and at --read-only. Its config, cache, state and profile
directories are a temporary tree that is removed afterwards, so the walk cannot
read or write the caller's own antler state. One check, the replay modal,
drops --read-only to draw a write's modal for real; check_replay_modal says why
that still sends nothing.

**Four corpora.** tests/fixtures/replay is Jira, Bitbucket and Confluence Data
Center, and is the default. replay-github, replay-gitlab and replay-jira-cloud
are the same walk against GitHub.com, gitlab.com and an Atlassian Cloud site,
each with the synthetic profile beside it (--profile; a corpus's own
profile.json is used when --profile is not given). Their recordings are
SYNTHETIC -- written in the shape of each API from the adapters' wire structs
and offline tests, never captured -- because a capture carries real ticket
text, logins and hostnames, which is why tests/fixtures/recordings/ is
gitignored. What each corpus walks is its PLANS entry below: the screens
differ by which roles the profile fills, so the paths and the fragments that
prove a path arrived differ with them, while every check is the same.
"""

import argparse
import codecs
import fcntl
import json
import os
import pty
import re
import select
import shutil
import signal
import struct
import sys
import tempfile
import termios
import time
import unicodedata

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# The corpus the walk replays when --corpus names none: Jira, Bitbucket and
# Confluence Data Center, the one the walk was written against.
DEFAULT_CORPUS = os.path.join(REPO, "tests", "fixtures", "replay")

# The profile the default corpus resolves against.
#
# Synthetic on purpose, and inline rather than in a file of its own so there is
# one thing to read. It names no real host, and its project and repositories
# are the ones tests/fixtures/replay was recorded against -- which is what lets
# a recorded response answer a request the TUI builds from config. Running
# against the caller's own profile would put their employer's project keys in
# this harness's output, and would make the walk's content depend on whose
# machine it ran on. The other corpora carry theirs as profile.json beside
# their recordings, for the same reason: the profile names the repositories
# and the project the recordings answer for, so the two are one unit.
WALK_PROFILE = {
    "schema": "3.0",
    "name": "walk",
    "description": "Synthetic profile for dev/tui-walk.py. Names no real host.",
    "sources": {
        "walk-jira": {"kind": "jira", "host": "jira.invalid",
                      "credentialKey": "walk-jira-pat"},
        "walk-bitbucket": {"kind": "bitbucket", "host": "bitbucket.invalid",
                           "credentialKey": "walk-bitbucket-pat"},
        "walk-confluence": {"kind": "confluence", "host": "confluence.invalid",
                            "credentialKey": "walk-confluence-pat"},
    },
    "organisations": {
        "walk": {
            "roles": {"issues": "walk-jira", "code": "walk-bitbucket",
                      "wiki": "walk-confluence"},
            "defaults": {
                "jira": {"project": "SYN"},
                "bitbucket": {"project": "OTHER",
                              "repos": ["repo-one", "repo-two"]},
                "confluence": {"space": None},
                "output": {"pretty": "auto"},
            },
        }
    },
    "projects": {"walk-project": {"organisation": "walk",
                                  "roots": ["/nowhere/walk"]}},
}


def walk_organisation(profile):
    """The organisation a profile's walk acts as, which $ANTLER_PROJECT names.

    One, and only one: a walk profile describes the single organisation its
    corpus was written for, and choosing among several would make which
    screens the walk reaches a property of dictionary order.
    """
    orgs = sorted(profile.get("organisations") or {})
    if len(orgs) != 1:
        raise ValueError("a walk profile names exactly one organisation; "
                         "%r names %d" % (profile.get("name"), len(orgs)))
    return orgs[0]

# What the status row leads with under --fixtures: internal/tui's
# replayMarker, the TUI's spelling of the stderr notice every other command
# prints under $ANTLER_HTTP_REPLAY.
REPLAY_MARKER = "REPLAY: not live"

# ---------- the terminal ----------

# A keystroke by the name the keymap uses, to the bytes a terminal sends.
KEYS = {
    "enter": "\r", "esc": "\x1b", "tab": "\t", "space": " ",
    "backspace": "\x7f",
    "up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
    "ctrl+d": "\x04", "ctrl+u": "\x15", "ctrl+c": "\x03",
}


def cell_width(ch):
    """How many columns a terminal gives this rune.

    Not len(): a combining mark occupies none and an East Asian wide or
    fullwidth rune occupies two. Counting either as one is the arithmetic
    error this harness exists to catch, so it must not make it itself.
    """
    if unicodedata.combining(ch):
        return 0
    if unicodedata.east_asian_width(ch) in ("W", "F"):
        return 2
    return 1


class Term:
    """A terminal emulator: bytes in, a grid and a mode set out.

    Deliberately small. It implements what bubbletea's renderer actually
    writes -- absolute and relative cursor moves, erase-in-line, erase-in-
    display, carriage return, line feed, tab, and the private modes for the
    alt screen, the cursor, bracketed paste and mouse reporting -- and ignores
    styling, which is the part the frame harness already strips.

    What it records beyond the grid is the point: an overflow is a write that
    would have run past the right margin and wrapped, which is how a row three
    cells too wide stops being a cosmetic defect and starts pushing every row
    below it down one.
    """

    # The parameter bytes and the two readings of them, built from one class
    # so the pair cannot come to disagree: CSI is a sequence whose final byte
    # has arrived, CSI_PARTIAL one whose has not. Telling those apart is what
    # `pending` below rests on, and a class that matched in one and not the
    # other would make a complete sequence look cut in half or the reverse.
    CSI_PARAMS = r"[0-9;?]"
    CSI = re.compile(r"\[(" + CSI_PARAMS + r"*)([@-~])")
    CSI_PARTIAL = re.compile(r"\[" + CSI_PARAMS + r"*$")

    def __init__(self, width, height):
        self.width, self.height = width, height
        self.grid = self.blank()
        self.saved = None          # the primary screen, while the alt one is up
        self.row = self.col = 0
        self.alt = False
        self.cursor_visible = True
        self.modes = {}            # private mode number -> bool
        self.overflows = []        # (row, col, text) that wrapped past the margin
        self.printed_before_alt = 0
        self.printed_after_alt_exit = 0
        self.raw = ""
        self.tabs_written = 0
        # Answers owed to the program. A terminal is not only a screen: the
        # TUI asks it questions on startup -- the background colour, where the
        # cursor is -- and waits for the replies before it draws anything. A
        # harness that only reads will watch it wait forever and report a hang
        # that no real terminal would produce.
        self.replies = []
        self.queries = []
        # An escape sequence a read boundary cut in half, held until the rest
        # of it arrives. See feed().
        self.pending = ""

    def blank(self):
        return [[" "] * self.width for _ in range(self.height)]

    def resize(self, width, height):
        """Resize the grid the way a terminal does: keep what fits.

        The program is expected to repaint, so this only has to leave a grid
        of the right shape behind -- but it must not lose the cursor, or the
        first write after the resize lands in a row that no longer exists.
        """
        old = self.grid
        self.width, self.height = width, height
        self.grid = self.blank()
        for r in range(min(len(old), height)):
            for c in range(min(len(old[r]), width)):
                self.grid[r][c] = old[r][c]
        self.row = min(self.row, height - 1)
        self.col = min(self.col, width - 1)

    # -- writing --

    def put(self, ch):
        w = cell_width(ch)
        if w == 0:
            return
        if self.col + w > self.width:
            # A real terminal wraps here (DECAWM is on by default), which is
            # the defect: the row below is now the tail of this one, and
            # everything under it has moved.
            self.overflows.append((self.row, self.col, ch))
            self.col = 0
            self.newline()
        if self.alt:
            pass
        elif self.saved is None:
            self.printed_before_alt += 1
        else:
            self.printed_after_alt_exit += 1
        if 0 <= self.row < self.height and 0 <= self.col < self.width:
            self.grid[self.row][self.col] = ch
            for k in range(1, w):
                if self.col + k < self.width:
                    self.grid[self.row][self.col + k] = ""
        self.col += w

    def newline(self):
        if self.row + 1 >= self.height:
            self.grid.pop(0)
            self.grid.append([" "] * self.width)
        else:
            self.row += 1

    def feed(self, text):
        """Take one read's worth of bytes.

        A READ IS NOT A FRAME, and this is the one place that has to know it.
        The pty hands over at most its output queue's worth at a time -- 1024
        bytes on Darwin -- so any frame bigger than that arrives in several
        reads, split wherever the queue happened to fill. Nothing aligns those
        splits to anything: they fall in the middle of a word, and just as
        readily in the middle of an escape sequence.

        A sequence cut in half used to be parsed as though the rest were never
        coming: escape() below found no final byte, took its "two-byte escape"
        path, swallowed the ESC and the '[', and the parameter bytes were then
        PRINTED. The last thing a bubbletea frame writes in the alt screen is
        x/ansi's CursorPosition -- "\\x1b[30;H" on a 30-row terminal -- so the
        cost was four characters of "30;H" appended to a row that was already
        exactly the terminal's width. That is an overflow this file reports,
        and put() then wraps it, which on the LAST row means newline() scrolls
        the grid: the heading vanishes and every row moves up one. Both
        symptoms, from a byte nobody wrote.

        So an incomplete sequence is held here until the rest of it arrives,
        which is what a real terminal does and is why no real terminal has
        ever shown this. `raw` still records the bytes as they came, because
        the checks that read it are asking what was written and not how it
        was parsed.
        """
        self.raw += text
        text = self.pending + text
        self.pending = ""
        i, n = 0, len(text)
        while i < n:
            ch = text[i]
            if ch == "\x1b":
                nxt = self.escape(text, i)
                if nxt < 0:                  # cut in half; wait for the rest
                    self.pending = text[i:]
                    return
                i = nxt
                continue
            if ch == "\r":
                self.col = 0
            elif ch == "\n":
                self.newline()
            elif ch == "\b":
                self.col = max(0, self.col - 1)
            elif ch == "\t":
                self.tabs_written += 1
                nxt = (self.col // 8 + 1) * 8
                while self.col < min(nxt, self.width):
                    self.put(" ")
            elif ch == "\x07":
                pass
            elif ch < " ":
                pass
            else:
                self.put(ch)
            i += 1

    # -- escapes --

    def escape(self, text, i):
        """The index just past the escape at text[i], or -1 if it is cut short.

        -1 is "the rest of this sequence has not been read yet", and every
        path that can run out of bytes answers it rather than guessing. feed()
        turns that into a wait; guessing turned it into printed text. The two
        cases are told apart by what is missing: a terminator that has not
        arrived, versus a byte that could never be one.
        """
        rest = text[i + 1:]
        if not rest:
            return -1                            # a lone ESC at the tail
        if rest[0] == "]":                       # OSC ... BEL or ST
            end, term = rest.find("\x07"), 1
            if end < 0:
                end, term = rest.find("\x1b\\"), 2
            if end < 0:
                return -1                        # no terminator yet
            self.osc(rest[1:end])
            return i + 1 + end + term
        if rest[0] == "P":                       # DCS ... ST
            end = rest.find("\x1b\\")
            if end < 0:
                return -1                        # no ST yet
            self.queries.append("DCS " + rest[1:end])
            # XTGETTCAP and friends: an honest "I do not have that".
            self.replies.append("\x1bP0+r\x1b\\")
            return i + 1 + end + 2
        if rest[0] != "[":
            # Two-byte escapes: charset selection, keypad mode, and so on.
            if rest[0] in "()#":
                return -1 if len(rest) < 2 else i + 3
            return i + 2
        m = self.CSI.match(rest)
        if not m:
            # Parameter bytes and no final byte is a sequence still arriving;
            # anything else is one this emulator does not implement, and is
            # skipped the way it always was.
            return -1 if self.CSI_PARTIAL.match(rest) else i + 2
        self.csi(m.group(1), m.group(2))
        return i + 1 + m.end()

    def osc(self, body):
        """Answer the colour queries, in the format xterm answers them."""
        self.queries.append("OSC " + body)
        parts = body.split(";")
        if len(parts) >= 2 and parts[1] == "?" and parts[0] in ("10", "11"):
            # 10 is the foreground, 11 the background. A dark background is
            # the honest answer for a harness that renders nothing.
            rgb = "ffff/ffff/ffff" if parts[0] == "10" else "0000/0000/0000"
            self.replies.append("\x1b]%s;rgb:%s\x1b\\" % (parts[0], rgb))

    def csi(self, params, final):
        priv = params.startswith("?")
        gt = params.startswith(">")
        body = params[1:] if (priv or gt) else params
        nums = [int(p) for p in body.split(";") if p.isdigit()]

        def arg(k, default=1):
            return nums[k] if len(nums) > k else default

        if final == "n" and nums and nums[0] == 6:
            # Where is the cursor? Asked on startup, and waited for.
            self.queries.append("CSI %s n" % params)
            lead = "?" if priv else ""
            self.replies.append("\x1b[%s%d;%dR" % (lead, self.row + 1,
                                                   self.col + 1))
            return
        if final == "c":
            self.queries.append("CSI %s c" % params)
            self.replies.append("\x1b[>1;10;0c" if gt else "\x1b[?62;22c")
            return
        if final == "q" and gt:
            self.queries.append("CSI >q")
            self.replies.append("\x1bP>|tui-walk\x1b\\")
            return
        if priv and final in "hl":
            on = final == "h"
            for nmode in nums:
                self.modes[nmode] = on
                if nmode == 25:
                    self.cursor_visible = on
                elif nmode == 1049:
                    self.enter_alt() if on else self.leave_alt()
            return
        if final == "H" or final == "f":
            self.row = max(0, min(self.height - 1, arg(0) - 1))
            self.col = max(0, min(self.width - 1, arg(1) - 1))
        elif final == "A":
            self.row = max(0, self.row - arg(0))
        elif final == "B":
            self.row = min(self.height - 1, self.row + arg(0))
        elif final == "C":
            self.col = min(self.width - 1, self.col + arg(0))
        elif final == "D":
            self.col = max(0, self.col - arg(0))
        elif final == "G":
            self.col = max(0, min(self.width - 1, arg(0) - 1))
        elif final == "d":
            self.row = max(0, min(self.height - 1, arg(0) - 1))
        elif final == "J":
            self.erase_display(arg(0, 0))
        elif final == "K":
            self.erase_line(arg(0, 0))
        elif final == "L":
            for _ in range(arg(0)):
                self.grid.insert(self.row, [" "] * self.width)
                del self.grid[-1]
        elif final == "M":
            for _ in range(arg(0)):
                del self.grid[self.row]
                self.grid.append([" "] * self.width)
        # m (styling), r (margins), s/u (cursor save) and the rest are
        # deliberately ignored: this harness looks at what is on the screen,
        # not at how it is painted.

    def erase_line(self, mode):
        if self.row >= self.height:
            return
        if mode == 0:
            rng = range(self.col, self.width)
        elif mode == 1:
            rng = range(0, min(self.col + 1, self.width))
        else:
            rng = range(0, self.width)
        for c in rng:
            self.grid[self.row][c] = " "

    def erase_display(self, mode):
        if mode == 2 or mode == 3:
            self.grid = self.blank()
            return
        if mode == 0:
            self.erase_line(0)
            for r in range(self.row + 1, self.height):
                self.grid[r] = [" "] * self.width
        elif mode == 1:
            self.erase_line(1)
            for r in range(0, self.row):
                self.grid[r] = [" "] * self.width

    def enter_alt(self):
        if self.alt:
            return
        self.saved = self.grid
        self.grid = self.blank()
        self.row = self.col = 0
        self.alt = True

    def leave_alt(self):
        if not self.alt:
            return
        self.grid = self.saved if self.saved is not None else self.blank()
        self.alt = False

    # -- reading --

    def rows(self):
        return ["".join(c for c in row if c != "") for row in self.grid]

    def text(self):
        return "\n".join(r.rstrip() for r in self.rows())

    def joined(self):
        """The rows rejoined into running text.

        A row that reaches the right margin is a hard break in the middle of
        something, so it joins with nothing; a shorter one ended on purpose and
        joins with a space. This is what makes a wrapped error message
        greppable for the recording key it names.
        """
        out = []
        for row in self.rows():
            stripped = row.rstrip()
            out.append(stripped)
            out.append("" if len(row) - len(stripped) == 0 else " ")
        return "".join(out)


# ---------- the process ----------

class Walk:
    """One run of the TUI under a pseudo-terminal.

    The deadline and the kill are the first thing built and the last thing
    run, because a TUI that is waiting for a keystroke does not fail, it
    hangs -- and this harness's own hang would look exactly like the defect it
    is meant to report.
    """

    def __init__(self, argv, env, cwd, width=100, height=30, deadline=60.0,
                 quiet=0.30, settle_max=6.0):
        self.argv, self.env, self.cwd = argv, env, cwd
        self.term = Term(width, height)
        self.deadline = time.time() + deadline
        self.quiet, self.settle_max = quiet, settle_max
        self.exit_code = None
        self.pid, self.fd = pty.fork()
        if self.pid == 0:                     # child
            try:
                os.chdir(cwd)
                self.set_size(width, height, child=True)
                os.execvpe(argv[0], argv, env)
            finally:
                os._exit(127)
        self.set_size(width, height)

    # pty.fork gives the child a session and a controlling terminal of its
    # own, which subprocess(stdin=slave) does not -- and without a controlling
    # terminal SIGWINCH is never delivered, so the resize check would pass by
    # testing nothing.
    def set_size(self, width, height, child=False):
        fd = 0 if child else self.fd
        fcntl.ioctl(fd, termios.TIOCSWINSZ,
                    struct.pack("HHHH", height, width, 0, 0))

    def resize(self, width, height):
        self.term.resize(width, height)
        self.set_size(width, height)
        return self.settle()

    def read_once(self, timeout):
        try:
            r, _, _ = select.select([self.fd], [], [], timeout)
        except (OSError, ValueError):
            return None
        if not r:
            return ""
        try:
            chunk = os.read(self.fd, 65536)
        except OSError:
            return None                      # the child closed the pty
        if not chunk:
            return None
        # One decoder for the whole stream, never a decode per read: a read
        # can end inside a multi-byte character, and decoding each chunk on
        # its own turned the two halves of a box-drawing glyph into two
        # U+FFFD -- two cells where the program wrote one, so a row of
        # exactly the terminal's width wrapped. That was invisible while
        # frames were ASCII; the framed panes are mostly three-byte glyphs.
        if not hasattr(self, "_decoder"):
            self._decoder = codecs.getincrementaldecoder("utf-8")("replace")
        return self._decoder.decode(chunk)

    def answer(self):
        """Send the terminal's side of any question the program asked."""
        while self.term.replies:
            reply = self.term.replies.pop(0)
            try:
                os.write(self.fd, reply.encode())
            except OSError:
                return

    def settle(self):
        """Read until the program stops writing, or the deadline bites."""
        start = last = time.time()
        while True:
            if time.time() > self.deadline:
                raise TimeoutError("the walk's hard deadline passed while "
                                   "waiting for the screen to settle")
            if time.time() - start > self.settle_max:
                # A program still writing after this long is not settling.
                # Stopping here is not a failure on its own -- the checks read
                # whatever is on the grid -- but waiting forever would be.
                break
            chunk = self.read_once(0.05)
            if chunk is None:
                self.reap()
                return self.term
            if chunk:
                self.term.feed(chunk)
                self.answer()
                last = time.time()
                continue
            if time.time() - last >= self.quiet:
                break
        return self.term

    def press(self, *keys):
        for k in keys:
            os.write(self.fd, KEYS.get(k, k).encode())
            self.settle()
            if k == "esc":
                # A lone ESC is the prefix of every arrow key, so the program
                # waits before deciding it was a keystroke of its own.
                time.sleep(0.12)
                self.settle()
        return self.term

    def reap(self, timeout=5.0):
        if self.exit_code is not None:
            return self.exit_code
        end = time.time() + timeout
        while time.time() < end:
            try:
                pid, status = os.waitpid(self.pid, os.WNOHANG)
            except ChildProcessError:
                self.exit_code = -1
                return self.exit_code
            if pid:
                self.exit_code = os.waitstatus_to_exitcode(status)
                return self.exit_code
            time.sleep(0.05)
        return None

    def quit_and_wait(self, key="q", timeout=5.0):
        """Send the quit key and drain until the child is gone.

        The drain matters: the bytes that put the terminal back -- the alt
        screen, the cursor, bracketed paste -- are written on the way out, and
        a harness that stopped reading at the keystroke would never see them
        and would report a restore that did happen as missing.
        """
        try:
            os.write(self.fd, KEYS.get(key, key).encode())
        except OSError:
            pass
        end = time.time() + timeout
        while time.time() < end:
            chunk = self.read_once(0.1)
            if chunk is None:
                break
            if chunk:
                self.term.feed(chunk)
            if self.reap(0.01) is not None:
                # One more pass: the child can exit with bytes still in the
                # pty buffer.
                while True:
                    chunk = self.read_once(0.1)
                    if not chunk:
                        break
                    self.term.feed(chunk)
                break
        return self.close()

    def close(self):
        if self.exit_code is None:
            try:
                os.killpg(os.getpgid(self.pid), signal.SIGKILL)
            except (ProcessLookupError, PermissionError, OSError):
                try:
                    os.kill(self.pid, signal.SIGKILL)
                except OSError:
                    pass
            self.reap(3.0)
        try:
            os.close(self.fd)
        except OSError:
            pass
        return self.exit_code

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()
        return False


# ---------- the workspace ----------

BODY_DIGEST = re.compile(r"_b[0-9a-f]{16,17}(?=\.json$)")

# What a recording's file name looks like: transport's replayKey, which leads
# with the method. Anything else in a corpus directory -- its profile.json --
# is not a recording and is not flattened in with them.
RECORDING = re.compile(r"^[A-Z]+_.*\.json$")


def key_shape(name):
    """A recording key with the parts that vary between runs blanked.

    The page size, the pull request's number and the digest of a JQL body are
    what separate a request the TUI makes from the same request the CLI made
    when the corpus was recorded. Everything else -- the method, the endpoint,
    the repository, which query keys are present -- has to agree.
    """
    return re.sub(r"\d+", "#", BODY_DIGEST.sub("_bDIGEST", name))


class Workspace:
    """A temporary antler installation the walk owns.

    Its profile, config, cache and recordings all live under one directory
    that is removed at the end, so the walk cannot read the caller's own
    credentials or state, and cannot leave anything behind that a later run
    would see.

    The recordings directory is named `r` and the child runs with the
    workspace as its working directory, so `--fixtures r` is what the TUI is
    handed. That is not cosmetic: a missing recording is reported as a message
    naming the directory, the request and the key, and the seeding pass below
    reads that message off the screen -- which it can only do if the message
    fits on it.
    """

    def __init__(self, repo, keep=False, corpus=None, profile=None, plan=None):
        self.repo, self.keep = repo, keep
        self.corpus = corpus or DEFAULT_CORPUS
        self.profile = profile if profile is not None else WALK_PROFILE
        self.plan = plan if plan is not None else PLANS["replay"]
        self.org = walk_organisation(self.profile)
        self.root = tempfile.mkdtemp(prefix="antler-tui-walk-")
        self.profiles = os.path.join(self.root, "profiles")
        self.rec = os.path.join(self.root, "r")
        self.conf = os.path.join(self.root, "config")
        for d in (self.profiles, self.rec, self.conf):
            os.makedirs(d, exist_ok=True)
        with open(os.path.join(self.profiles, "walk.json"), "w") as fh:
            json.dump(self.profile, fh, indent=2)
        self.donors = {}
        self.substituted = {}
        self.load_donors()

    def load_donors(self):
        """Flatten the corpus into the recordings directory.

        The corpus stores one directory per recorded case and the replay seam
        keys on the request alone, so flattening is what makes a body recorded
        for `antler prs` answer the same request made by the TUI. A key recorded
        twice with different bytes is reported rather than silently resolved:
        whichever copy wins would otherwise be a property of directory order.
        """
        src = self.corpus
        self.clashes = []
        if not os.path.isdir(src):
            return
        for base, _, files in sorted(os.walk(src)):
            for name in sorted(files):
                if not RECORDING.match(name):
                    continue
                path = os.path.join(base, name)
                if name in self.donors:
                    with open(path, "rb") as a, open(self.donors[name], "rb") as b:
                        if a.read() != b.read():
                            self.clashes.append(name)
                    continue
                self.donors[name] = path
                shutil.copy(path, os.path.join(self.rec, name))

    def serve(self, key):
        """Answer a key nothing recorded, by re-keying the nearest donor.

        The bodies stay the corpus's own -- this only files a copy under the
        name the TUI's own request builds, which differs from the CLI's by a
        page size, a pull request's number or the body of a JQL search.

        The match is on the key's SHAPE: its numbers and its body digest
        blanked, and the rest required to agree exactly. A longest-common-
        prefix rule was tried first and is why this one is written down -- it
        answered a request for a pull request's diff with the recording of
        that pull request's activity feed, because the two keys agree for
        sixty characters and differ only in what they ask for. A screen filled
        with the wrong endpoint's body is worse than an empty one: it looks
        like content.

        Every substitution is reported, because a screen filled this way is
        showing real recorded content under a request nobody recorded.
        """
        if os.path.exists(os.path.join(self.rec, key)):
            return None
        want = key_shape(key)
        best, best_len = None, -1
        for name in self.donors:
            if key_shape(name) != want:
                continue
            n = 0
            for a, b in zip(name, key):
                if a != b:
                    break
                n += 1
            if n > best_len:
                best, best_len = name, n
        if best is None:
            return None
        shutil.copy(self.donors[best], os.path.join(self.rec, key))
        self.substituted[key] = best
        return best

    def env(self):
        env = dict(os.environ)
        # VISUAL outranks EDITOR, so a caller's own would be the editor a
        # write opens; ANTLER_STATE and ANTLER_CACHE outrank the XDG homes
        # set below, so a caller's own would take the walk's drafts and cache.
        for name in ("ANTLER_HTTP_RECORD", "ANTLER_PROFILE", "ANTLER_FOR",
                     "VISUAL", "ANTLER_STATE", "ANTLER_CACHE"):
            env.pop(name, None)
        env.update({
            "TERM": "xterm-256color",
            # The frame is read from the grid, so styling is noise -- and a
            # screen that is wrong only in colour is the one thing this
            # harness is not the right tool for.
            "NO_COLOR": "1",
            "ANTLER_PROFILE_PATH": self.profiles,
            "ANTLER_PROJECT": self.org,
            "ANTLER_CONFIG": os.path.join(self.conf, "config.json"),
            "XDG_CONFIG_HOME": self.conf,
            "XDG_CACHE_HOME": os.path.join(self.root, "cache"),
            "XDG_STATE_HOME": os.path.join(self.root, "state"),
            "HOME": self.root,
            "EDITOR": "/usr/bin/false",
            "PAGER": "cat",
        })
        return env

    def launch(self, binary, width, height, extra=(), deadline=60.0, env=None,
               read_only=True):
        argv = [binary, "tui", "--fixtures", "r"]
        if read_only:
            argv.append("--read-only")
        argv += list(extra)
        full = self.env()
        full.update(env or {})
        # Only the replay modal drops --read-only, and only on the replay
        # seam: --fixtures is what makes the gate refuse every write, so a
        # launch that could write without it, or that records, is a defect
        # in this harness, refused before anything starts.
        if not read_only and ("--fixtures" not in argv
                              or full.get("ANTLER_HTTP_RECORD")):
            raise RuntimeError("a launch without --read-only must replay and "
                               "must not record")
        return Walk(argv, full, self.root, width=width, height=height,
                    deadline=deadline)

    def editor(self):
        """An $EDITOR that writes one line above the template, and exits 0.

        It writes in place (`cat > "$1"`), keeping the file the TUI made:
        a rename would hand it back a file of another mode.
        """
        path = os.path.join(self.root, "walk-editor")
        with open(path, "w") as fh:
            fh.write("#!/bin/sh\n"
                     "{ printf '%s\\n' \"$WALK_TEXT\"; cat \"$1\"; } > \"$1.walk\" "
                     "&& cat \"$1.walk\" > \"$1\" && rm -f \"$1.walk\"\n")
        os.chmod(path, 0o700)
        return path

    def cleanup(self):
        if self.keep:
            return
        shutil.rmtree(self.root, ignore_errors=True)


# ---------- the crawl ----------

class Shows:
    """A crawl fragment that is on the screen, with words that must not be.

    A plain string is enough to say a screen arrived. What it cannot say is
    that a row is ABSENT -- the Boards row a Jira Cloud tracker does not
    declare, the Search row a GitLab wiki cannot answer -- and an absence is
    exactly what a refusal by capability looks like on a menu: the row a
    Data Center organisation is offered is simply not there.
    """

    def __init__(self, present, without=()):
        self.present, self.without = present, tuple(without)

    def missing(self, text):
        if self.present not in text:
            return "%r is not on the screen" % self.present
        found = [w for w in self.without if w in text]
        if found:
            return "%r is on the screen, which should not offer it" % found[0]
        return None

    def __repr__(self):
        return "Shows(%r, without=%r)" % (self.present, list(self.without))


def fragment_missing(fragment, text):
    """Why a crawl fragment is not satisfied by text, or None when it is."""
    if not fragment:
        return None
    if isinstance(fragment, Shows):
        return fragment.missing(text)
    if fragment not in text:
        return "%r is not on the screen" % fragment
    return None


# One entry per screen the walk visits: a name, the keys that reach it from a
# fresh start, and a fragment that must be on the screen once it is there --
# a string, or a Shows that also names what must not be.
#
# The fragment is what makes a path an assertion rather than a hope: a key
# sequence that silently stopped reaching its screen would otherwise be
# checked at whatever screen it did reach.
#
# This is the default corpus's crawl (tests/fixtures/replay, Data Center); each
# other corpus has its own below, in PLANS.
CRAWL = [
    # antler tui lands on the dashboard since #122, and the system menu is 0 on
    # top of it. The board's first tab is the Overview, so that is what lands:
    # its Needs you widget is drawn whatever the fixtures hold, which a derived
    # tab's title is not (the walk's config names no sections).
    ("overview", [], "Needs you"),
    # Enter on a widget's title opens it full screen; the title is where every
    # widget's cursor starts.
    ("overview-widget", ["enter"], "› Needs you"),
    ("root", ["0"], "Issues"),
    ("jira-menu", ["1"], "issues"),
    ("jira-my-issues", ["1", "enter"], None),
    ("jira-issue", ["1", "enter", "enter"], None),
    # The walk profile's Jira project is the one the boards fixtures were
    # recorded against (tests/fixtures/replay/boards), so the slot the project's
    # issue list would have is filled with its boards, ranked by the issue of
    # yours each holds: Board One, a scrum board, is the first tab after the
    # Overview and `l` reaches it. Columns when every column fits the terminal
    # (the walk's 160x48 holds them), so "To Do" is a column's title.
    ("jira-board", ["l"], "To Do"),
    # `b` toggles the view and the choice is kept per board: the List's
    # headings carry their card count, "To Do (".
    ("jira-board-list", ["l", "b"], "To Do ("),
    # Enter on a card opens that card's own issue screen. The walk's widths
    # draw both views (the narrow ones the List, whose cursor starts on a
    # column's heading, where Enter folds), so one `j` first: it lands on the
    # first card in the List and on the second in Columns, and either opens.
    ("jira-board-card", ["l", "j", "enter"], "Description"),
    # The 1 menu's Boards row opens the picker of every board; it is the
    # fourth row of the Issues menu. The row is what a board's tab is not:
    # the whole list, not just the three ranked.
    ("jira-boards", ["1", "j", "j", "j", "enter"], "Board"),
    ("bitbucket-menu", ["2"], "Repos"),
    ("bitbucket-repos", ["2", "enter"], None),
    ("bitbucket-prs", ["2", "j", "enter"], None),
    ("bitbucket-pr", ["2", "j", "enter", "enter"], None),
    ("bitbucket-pr-diff", ["2", "j", "enter", "enter", "j", "enter"], None),
    ("bitbucket-branches", ["2", "j", "j", "j", "enter"], None),
    ("confluence-menu", ["3"], None),
    ("confluence-spaces", ["3", "enter"], None),
    ("help", ["?"], "quit"),
]

MISS = re.compile(r"looked for (\S+\.json)")


def seed(ws, binary, passes=4, width=800, height=48, log=lambda *a: None):
    """Fill the recordings directory with what the TUI actually asks for.

    A miss reports the key it wanted, and that message is rendered as one row
    of the list pane -- cut to the pane's width, not wrapped -- so the crawl is
    run on an absurdly wide terminal (the pane is about half of it, and a key
    runs to 210 characters) purely so the whole key survives to be read back
    off the grid. Each is then answered from the nearest donor. Repeated, because a screen that could
    not load never issues the request its child screen would have made.
    """
    for attempt in range(passes):
        wanted = set()
        for name, keys, _ in ws.plan["crawl"]:
            walk = ws.launch(binary, width, height)
            try:
                walk.settle()
                walk.press(*keys)
                wanted |= set(MISS.findall(walk.term.joined()))
            except TimeoutError as exc:
                log("seed: %s timed out: %s" % (name, exc))
            finally:
                walk.quit_and_wait()
        added = [k for k in sorted(wanted) if ws.serve(k)]
        log("seed pass %d: %d wanted, %d answered from a donor"
            % (attempt + 1, len(wanted), len(added)))
        for key in added:
            log("    %s  <-  %s" % (key, ws.substituted[key]))
        if not added:
            # Whatever is still wanted has no donor of its shape. The screens
            # that need it show a load error, which is a screen too -- but it
            # is not the screen the crawl names, so it is reported rather than
            # left for a reader to infer from a thin-looking frame.
            return sorted(wanted)
    return []


# ---------- the checks ----------

PASS, FAIL, WARN, SKIP = "PASS", "FAIL", "WARN", "SKIP"


class Report:
    def __init__(self, verbose=False):
        self.rows = []
        self.verbose = verbose
        self.notes = []

    def add(self, status, name, detail=""):
        self.rows.append((status, name, detail))
        line = "%-4s  %s" % (status, name)
        if detail:
            line += "\n        " + detail.replace("\n", "\n        ")
        print(line, flush=True)

    def note(self, text):
        self.notes.append(text)
        if self.verbose:
            print("      " + text, flush=True)

    def failed(self):
        return any(s == FAIL for s, _, _ in self.rows)

    def summary(self):
        counts = {}
        for status, _, _ in self.rows:
            counts[status] = counts.get(status, 0) + 1
        return "  ".join("%s %d" % (k, counts[k])
                         for k in (PASS, WARN, FAIL, SKIP) if k in counts)


def mode_on(term, number):
    return bool(term.modes.get(number))


def overflow_detail(term, limit=6):
    out = []
    for row, col, ch in term.overflows[:limit]:
        text = "".join(term.grid[row]) if row < len(term.grid) else ""
        out.append("row %d ran past column %d with %r: %r"
                   % (row, col, ch, text[-40:]))
    if len(term.overflows) > limit:
        out.append("... and %d more" % (len(term.overflows) - limit))
    return "\n".join(out)


def last_nonblank(term):
    rows = term.rows()
    for i in range(len(rows) - 1, -1, -1):
        if rows[i].strip():
            return i
    return -1


def check_corpus_answers(ws, report, unanswered):
    """A corpus written for the TUI answers every request its crawl makes.

    The default corpus was recorded for the command line, so the walk files
    some of its recordings under the TUI's own requests (seed) and reports
    that as notes. A corpus written for these screens has no such excuse: a
    request it does not answer is a screen showing a load error where its
    rows should be, and re-keying a neighbour's recording would fill that
    screen with an answer to a different question. So for a plan that says
    it is complete, either is a failure, named by its key.
    """
    name = "the corpus answers every request the crawl makes"
    if not ws.plan.get("complete"):
        report.add(SKIP, name, "%s was recorded for the command line; the "
                   "walk re-keys its recordings for the TUI's requests "
                   "(--verbose lists them)" % os.path.relpath(ws.corpus, REPO))
        return
    if unanswered is None:
        report.add(SKIP, name, "--no-seed: nothing asked which requests the "
                   "crawl makes")
        return
    problems = ["no recording for %s" % k for k in unanswered]
    problems += ["no recording for %s; answered with %s's" % (k, donor)
                 for k, donor in sorted(ws.substituted.items())]
    if problems:
        report.add(FAIL, name, "\n".join(problems))
    else:
        report.add(PASS, name)


def check_startup_and_restore(ws, binary, report):
    """The terminal is taken over cleanly and handed back the way it was."""
    walk = ws.launch(binary, 100, 30)
    try:
        walk.settle()
        term = walk.term
        entered = "\x1b[?1049h" in term.raw
        before = term.printed_before_alt
        code = walk.quit_and_wait()
    finally:
        walk.close()
    term = walk.term

    if not entered:
        report.add(FAIL, "alt screen is entered",
                   "no \\e[?1049h in the stream: the TUI drew over the "
                   "caller's scrollback")
    elif before:
        report.add(FAIL, "alt screen is entered before anything is drawn",
                   "%d characters reached the primary screen first" % before)
    else:
        report.add(PASS, "alt screen is entered before anything is drawn")

    left = "\x1b[?1049l" in term.raw
    if not left or term.alt:
        report.add(FAIL, "alt screen is left on exit",
                   "the emulator is still on the alt screen after the "
                   "process exited; a real terminal would be too")
    else:
        report.add(PASS, "alt screen is left on exit")

    broken = []
    if not term.cursor_visible:
        broken.append("the cursor is still hidden (\\e[?25l with no ?25h)")
    if mode_on(term, 2004):
        broken.append("bracketed paste is still on (?2004)")
    for m in (1000, 1002, 1003, 1005, 1006, 1015):
        if mode_on(term, m):
            broken.append("mouse reporting is still on (?%d)" % m)
    if term.printed_after_alt_exit:
        broken.append("%d characters were written to the primary screen "
                      "after leaving the alt screen"
                      % term.printed_after_alt_exit)
    if broken:
        report.add(FAIL, "the terminal is restored on exit", "\n".join(broken))
    else:
        report.add(PASS, "the terminal is restored on exit")

    if code == 0:
        report.add(PASS, "q exits with status 0")
    else:
        report.add(FAIL, "q exits with status 0", "exit status was %r" % code)


def check_frames(ws, binary, report, widths):
    """Every screen, at every width: nothing runs past the right margin.

    This is the check the in-repo frame harness cannot make. It pads rows to a
    width it computes itself, so a row three cells too wide is a row it
    believes is exactly right. Here the terminal does the arithmetic, and a
    row that does not fit wraps -- which is what pushes every row below it
    down one and is how the tab defect showed up in the first place.
    """
    bad, checked, unreached, short = [], 0, [], []
    for width in widths:
        height = 30
        for name, keys, fragment in ws.plan["crawl"]:
            walk = ws.launch(binary, width, height)
            try:
                walk.settle()
                walk.press(*keys)
                term = walk.term
                checked += 1
                why = fragment_missing(fragment, term.text())
                if why:
                    unreached.append("%s at %d cols: %s" % (name, width, why))
                if term.overflows:
                    bad.append("%s at %d cols:\n%s"
                               % (name, width, overflow_detail(term)))
                last = last_nonblank(term)
                if last >= 0 and last != height - 1:
                    short.append((name, width, last + 1, height))
            except TimeoutError as exc:
                bad.append("%s at %d cols: %s" % (name, width, exc))
            finally:
                walk.quit_and_wait()
    if bad:
        report.add(FAIL, "no row is written past the right margin (%d screens)"
                   % checked, "\n".join(bad))
    else:
        report.add(PASS, "no row is written past the right margin (%d screens "
                   "at %s columns)" % (checked, "/".join(map(str, widths))))
    if unreached:
        report.add(FAIL, "every crawl path reaches the screen it names",
                   "\n".join(unreached))
    else:
        report.add(PASS, "every crawl path reaches the screen it names")

    # Reported once rather than per screen: when it fires at all it fires
    # everywhere, and sixty identical lines hide whatever else is in the run.
    if short:
        name, width, last, height = short[0]
        report.add(FAIL, "the bottom row of the frame is the bottom row of "
                   "the terminal",
                   "on %d of %d screens the last row with anything on it is "
                   "row %d of %d -- the status and hint rows sit one row above "
                   "the bottom and the row under them is blank (first seen on "
                   "%s at %d columns)"
                   % (len(short), checked, last, height, name, width))
    else:
        report.add(PASS, "the bottom row of the frame is the bottom row of "
                   "the terminal")


def normalise(rows):
    """A frame with its volatile parts taken out.

    The bottom two rows carry a cache age, a fetch's outcome and what the last
    key did, none of which two runs have to agree about. Everything above them
    is the screen, and is what a redraw has to reproduce.
    """
    return [r.rstrip() for r in rows[:-2]]


def check_resize(ws, binary, report):
    """A resize mid-run, including one that is cruel, and back.

    The strong half is the comparison at the end: the frame after shrinking to
    a size the TUI refuses to draw at and growing back must be the frame a run
    that started at that size draws. A redraw that leaves anything of the old
    width behind fails it.
    """
    fresh = ws.launch(binary, 100, 30)
    try:
        fresh.settle()
        fresh.press(*ws.plan["resize"])
        want = normalise(fresh.term.rows())
    finally:
        fresh.quit_and_wait()

    walk = ws.launch(binary, 100, 30)
    problems, steps, tiny = [], [], []
    try:
        walk.settle()
        walk.press(*ws.plan["resize"])
        for width, height in ((132, 40), (72, 20), (61, 16), (40, 12),
                              (24, 8), (100, 30)):
            walk.resize(width, height)
            term = walk.term
            steps.append("%dx%d" % (width, height))
            if term.overflows:
                problems.append("at %dx%d, after the resize:\n%s"
                                % (width, height, overflow_detail(term)))
                term.overflows = []
            rows = term.rows()
            if len(rows) != height:
                problems.append("at %dx%d the screen has %d rows"
                                % (width, height, len(rows)))
            if any(len(r) > width for r in rows):
                problems.append("at %dx%d a row is wider than the terminal"
                                % (width, height))
            if (width < 60 or height < 16) and not drew_the_list(term):
                tiny.append("at %dx%d it did not draw the list:\n%s"
                            % (width, height, indent(term.text())))
        got = normalise(walk.term.rows())
        if got != want:
            diff = []
            for i, (a, b) in enumerate(zip(want, got)):
                if a != b:
                    diff.append("row %d\n  fresh: %r\n  after: %r" % (i, a, b))
            if len(want) != len(got):
                diff.append("%d rows fresh, %d after the resize"
                            % (len(want), len(got)))
            problems.append("after shrinking to 24x8 and growing back to "
                            "100x30 the screen is not the one a fresh run "
                            "draws at 100x30:\n" + "\n".join(diff[:8]))
        code = walk.quit_and_wait()
        if code != 0:
            problems.append("q after the resizes exited %r" % code)
    except TimeoutError as exc:
        problems.append(str(exc))
    finally:
        walk.close()
    if problems:
        report.add(FAIL, "a resize mid-run redraws coherently (%s)"
                   % " -> ".join(steps), "\n".join(problems))
    else:
        report.add(PASS, "a resize mid-run redraws coherently (%s)"
                   % " -> ".join(steps))
    # Separate from the redraw, because it is a different kind of answer: the
    # redraw is the program's own promise, and this is a promise docs/antler-tui.md
    # makes on its behalf -- that below 60x16 it degrades rather than refusing.
    # It used to promise a "terminal too small" message the TUI never had
    # (#137); degrading was kept as the better behaviour, and this is what
    # stops a refusal arriving later without the doc changing with it.
    if tiny:
        report.add(FAIL, "a terminal below 60x16 still draws rather than "
                   "refusing (docs/antler-tui.md, 'Starting it')",
                   "the list was not drawn, which the doc says does not "
                   "happen -- a size guard, whatever it says, draws a "
                   "message instead.\n" + "\n".join(tiny))
    else:
        report.add(PASS, "a terminal below 60x16 still draws rather than refusing")


def drew_the_list(term):
    """Whether a small screen still shows the list rather than a message.

    The walk has a list open when it shrinks the terminal, so the cursor row
    is there unless something drew over it. Asking for the list rather than
    for the absence of some wording is what makes this bite on a guard
    phrased any way at all: "too small", "resize to 60x16", a centred
    message filling exactly the terminal's rows.
    """
    return cursor_row(term) >= 0 and "too small" not in term.text().lower()


# What a key must be seen to do. The key is the default binding; --key moves
# one, which is the whole reason this is a table: a walk of a tree that has
# rebound something is the same walk with a different left-hand column.
#
# Each entry is: action, default key, the keys that set the screen up, and a
# predicate over the screen before and after the keystroke.
def cursor_row(term):
    """The row the focused list's cursor is on, or -1.

    Two markers, so the same walk grades a tree from before the framed panes
    and one after: ">" was the selected row's first cell, and since then it is
    "▌", behind the list frame's left border when the terminal is wide enough
    to draw one.
    """
    for i, row in enumerate(term.rows()):
        if row[:1] in ("┃", "│"):
            row = row[1:]
        if row.startswith(">") or row.startswith("▌"):
            return i
    return -1


def key_actions(plan):
    """The key table for one corpus.

    The menu keys come from the plan, because what 1, 2 and 3 open is the
    organisation's: a role it does not fill answers with a status line rather
    than a menu, and that line is what the key must be seen to give. The
    movement keys are tried on the plan's `menu`, a list every corpus has with
    more than one row, so they grade the same keymap on every corpus.
    """
    menu = list(plan["menu"])
    title = plan["menu_title"]
    return [(action, key, [], predicate, what)
            for action, key, predicate, what in plan["roles"]] + [
        ("down", "j", menu,
         lambda a, b: cursor_row(b) == cursor_row(a) + 1,
         "the cursor moves down one row"),
        ("up", "k", menu + ["j"],
         lambda a, b: cursor_row(b) == cursor_row(a) - 1,
         "the cursor moves up one row"),
        ("bottom", "G", menu,
         lambda a, b: cursor_row(b) > cursor_row(a),
         "the cursor jumps to the last row"),
        ("top", "g", menu + ["G"],
         lambda a, b: cursor_row(b) < cursor_row(a),
         "the cursor jumps back to the first row"),
        ("enter", "enter", menu,
         lambda a, b: b.text() != a.text(),
         "drills into the selected row"),
        ("back", "esc", menu + ["enter"],
         lambda a, b: title in b.text(),
         "backs out to the menu"),
        ("help", "?", [],
         lambda a, b: "quit" in b.text() and b.text() != a.text(),
         "the help"),
        ("search", "/", menu,
         lambda a, b: b.text() != a.text(),
         "a search prompt"),
        ("refresh-all", "R", menu,
         lambda a, b: True,
         "accepted without dying"),
        ("tab", "tab", menu,
         lambda a, b: True,
         "accepted without dying"),
    ]


def unfilled(a, b):
    """A menu key for a role the organisation does not fill: it says so.

    openSystem's own words, read off the whole screen rather than one row,
    because the status row cuts what does not fit.
    """
    return "fills no such role" in b.joined()


# ---------- the corpora ----------

# What each corpus walks, keyed by the corpus directory's name.
#
#   crawl       the screens, as CRAWL above
#   roles       what 1, 2 and 3 must be seen to do: (action, key, predicate,
#               what) -- the action names are the keymap's, which --key moves
#   menu        the keys that open a list of several rows from a fresh start,
#               for the movement keys, the wheel, the mouse and the resize
#   menu_title  a fragment of that list, which Esc out of its first row must
#               come back to
#   resize      the keys that open the list the resize check redraws
#   golden      the root-menu golden under tests/fixtures/tui/screens that the
#               terminal must draw row for row, and the tabs to hide so the
#               landing screen is the root menu (see check_golden_alignment)
#   complete    the corpus was written for these screens, so a request it does
#               not answer fails the walk (see check_corpus_answers)
#   modal       a write to draw for real under replay (see check_replay_modal):
#               the keys to its row, the write's key, the modal's title, and
#               whether it opens $EDITOR first
#
# A plan is written down rather than derived from the profile's roles because
# the fragments are about the corpus's content as much as its shape -- "To Do"
# is a column of the default corpus's board -- and a derived fragment would be
# one nobody chose.
PLANS = {
    "replay": {
        "what": "Jira, Bitbucket and Confluence Data Center",
        "crawl": CRAWL,
        "roles": [
            ("jira", "1", lambda a, b: "issues" in b.text(), "the Jira menu"),
            ("bitbucket", "2", lambda a, b: "Repos" in b.text(),
             "the Bitbucket menu"),
            ("confluence", "3", lambda a, b: b.text() != a.text(),
             "the Confluence menu"),
        ],
        "menu": ["2"],
        "menu_title": "Repos in the project",
        "resize": ["2", "j", "enter"],
        # A comment on the pull request the crawl's bitbucket-pr opens.
        "modal": {"keys": ["2", "j", "enter", "enter"], "write": "c",
                  "title": "comment on #", "editor": True},
        # The derived tabs, hidden: the Overview, the board tabs the boards
        # fixtures name in the slot the SYN issue list would have, and one per
        # remembered repository.
        "golden": ("root-replay.txt",
                   ["Overview", "Board One", "Board Two", "Board Three",
                    "repo-one", "repo-two"]),
    },
    # GitHub.com: code and issues from one source, no wiki. Its fragments are
    # CONTENT where the default corpus's are mostly titles: the corpus was
    # written for these screens, so a screen whose read failed -- an error
    # row where its rows should be -- fails its fragment rather than passing
    # as a screen that drew.
    "replay-github": {
        "what": "GitHub.com code and issues",
        "complete": True,
        "crawl": [
            ("overview", [], "repo-one#21"),
            # The widget full screen: its first row is my review of #9, and
            # only a full-screen widget has a detail pane to show it in. The
            # crumb's "› Needs you" the default corpus looks for is cut at 60
            # columns here, where the status (a row count and "just now")
            # outranks a crumb below its floor, as the status row is meant to.
            ("overview-widget", ["enter"], "YOU · repo-one"),
            ("root", ["0"], "GitHub - pull requests"),
            ("issues-menu", ["1"], "GitHub search"),
            ("my-issues", ["1", "enter"], "repo-one#21"),
            ("issue", ["1", "enter", "enter"], "Description"),
            ("issue-comments", ["1", "enter", "enter", "j", "enter"],
             "rowan-fixture"),
            ("issue-history", ["1", "enter", "enter", "j", "j", "enter"],
             "-> bug"),
            # Project issues: every repository's, the unassigned #17 among
            # them, which My issues never lists.
            ("project-issues", ["1", "j", "enter"], "repo-one#17"),
            # The search's results, not its prompt: a prompt takes every key,
            # q included, so a crawl path may not end on one.
            ("github-search", ["1", "j", "j", "enter", "o", "a", "k", "enter"],
             "GitHub: oak"),
            ("code-menu", ["2"], "Repos in the project"),
            # github.project names the owner, an organisation, so this is
            # /orgs/walk-org/repos -- repo-three is configured nowhere else.
            ("repos", ["2", "enter"], "repo-three"),
            # all-open: #11 is a draft.
            ("prs", ["2", "j", "enter"], "#11"),
            ("pr", ["2", "j", "enter", "enter"], "can merge"),
            ("pr-diff", ["2", "j", "enter", "enter", "j", "enter"],
             "parser/util.go"),
            ("pr-comments", ["2", "j", "enter", "enter", "j", "j", "enter"],
             "parse.go:4"),
            ("branches", ["2", "j", "j", "enter"], "walk/stale-spike"),
            # The derived tab: no issue tab (the issues role names no single
            # project), so the first after the Overview is repo-one's.
            ("repo-tab", ["l"], "#9"),
            ("repo-tab-pr", ["l", "enter"], "Checks"),
            ("no-wiki", ["3"], "the wiki: this organisation"),
            ("help", ["?"], "quit"),
        ],
        "roles": [
            ("jira", "1", lambda a, b: "GitHub search" in b.text(),
             "the issues menu"),
            ("bitbucket", "2", lambda a, b: "Repos in the project" in b.text(),
             "the GitHub menu"),
            ("confluence", "3", unfilled, "no wiki, said"),
        ],
        "menu": ["2"],
        "menu_title": "Repos in the project",
        "resize": ["2", "j", "enter"],
        "modal": {"keys": ["2", "j", "enter", "enter"], "write": "c",
                  "title": "comment on #12", "editor": True},
        "golden": ("root-replay-github.txt",
                   ["Overview", "repo-one", "repo-two"]),
    },
    # gitlab.com: one source filling all three roles, one of its projects in
    # a subgroup. Content fragments, for the GitHub corpus's reason.
    "replay-gitlab": {
        "what": "gitlab.com code, issues and wiki",
        "complete": True,
        "crawl": [
            ("overview", [], "repo-one#14"),
            # Needs you names a merge request in GitLab's own word: it read
            # "PR #5" for the one waiting on my review, which is no GitLab
            # name for anything.
            ("overview-mr-word", [], Shows("review MR #5", without=["PR #5"])),
            ("overview-widget", ["enter"], "YOU · repo-one"),
            ("root", ["0"], "GitLab wiki - spaces"),
            ("issues-menu", ["1"], "GLQL search"),
            ("my-issues", ["1", "enter"], "repo-one#14"),
            ("issue", ["1", "enter", "enter"], "Description"),
            ("issue-comments", ["1", "enter", "enter", "j", "enter"],
             "Rowan Fixture"),
            ("issue-history", ["1", "enter", "enter", "j", "j", "enter"],
             "~bug"),
            ("project-issues", ["1", "j", "enter"], "repo-one#10"),
            ("glql-search",
             ["1", "j", "j", "enter"] + list("type = Issue") + ["enter"],
             "GLQL: type = Issue"),
            ("code-menu", ["2"], "Repos in the project"),
            # gitlab.project names the group: its own projects, repo-three
            # among them, configured nowhere else.
            ("repos", ["2", "enter"], "repo-three"),
            ("prs", ["2", "j", "enter"], "#6"),
            ("pr", ["2", "j", "enter", "enter"], "can merge"),
            ("pr-diff", ["2", "j", "enter", "enter", "j", "enter"],
             "parser/util.go"),
            ("pr-comments", ["2", "j", "enter", "enter", "j", "j", "enter"],
             "parse.go:4"),
            ("branches", ["2", "j", "j", "enter"], "walk/stale-spike"),
            # The project in a subgroup: its whole path is one escaped
            # segment of every request.
            ("subgroup-prs", ["2", "j", "j", "j", "enter"], "#3"),
            ("repo-tab", ["l"], "#5"),
            ("repo-tab-pr", ["l", "enter"], "Checks"),
            # A GitLab wiki cannot be searched, so its menu offers no Search.
            ("wiki-menu", ["3"], Shows("Spaces", without=["Search"])),
            ("wiki-spaces", ["3", "enter"], "walk-group/sub/repo-two"),
            ("wiki-pages", ["3", "enter", "enter"], "runbooks/deploy"),
            ("wiki-page", ["3", "enter", "enter", "j", "enter"],
             "Page runbooks/deploy"),
            ("help", ["?"], "quit"),
        ],
        "roles": [
            ("jira", "1", lambda a, b: "GLQL search" in b.text(),
             "the issues menu"),
            ("bitbucket", "2", lambda a, b: "Repos in the project" in b.text(),
             "the GitLab menu"),
            ("confluence", "3", lambda a, b: "Spaces" in b.text(),
             "the GitLab wiki menu"),
        ],
        "menu": ["2"],
        "menu_title": "Repos in the project",
        "resize": ["2", "j", "enter"],
        "modal": {"keys": ["2", "j", "enter", "enter"], "write": "c",
                  "title": "comment on #7", "editor": True},
        "golden": ("root-replay-gitlab.txt",
                   ["Overview", "repo-one", "repo-two"]),
    },
    # Jira Cloud and Confluence Cloud on one site, no code host. Cloud does
    # not declare boards or the one-request issue-with-comments read: the
    # Issues menu offers no Boards row (Data Center's does), the project's
    # slot is its issue list rather than board tabs, and an issue's comments
    # are a read of their own, which only this corpus answers.
    "replay-jira-cloud": {
        "what": "Jira Cloud and Confluence Cloud",
        "complete": True,
        "crawl": [
            # No Needs you: antler log needs a code host as well.
            ("overview", [], "CLD-42"),
            # The widget full screen, its cursor on the first heading; the
            # landing grid draws no cursor inside a widget.
            ("overview-widget", ["enter"], "▌ To Do (1)"),
            ("root", ["0"], "Confluence - search"),
            ("issues-menu", ["1"], Shows("JQL search", without=["Boards"])),
            ("my-issues", ["1", "enter"], "CLD-41"),
            ("issue", ["1", "enter", "enter"], "Description"),
            ("issue-comments", ["1", "enter", "enter", "j", "enter"],
             "Rowan Fixture"),
            ("issue-history", ["1", "enter", "enter", "j", "j", "enter"],
             "To Do ->"),
            ("project-issues", ["1", "j", "enter"], "CLD-37"),
            ("sprint", ["1", "j", "j", "enter"], "current sprint"),
            ("jql-search",
             ["1", "j", "j", "j", "enter"] + list("summary ~ oak") + ["enter"],
             "JQL: summary ~ oak"),
            ("issue-tab", ["l"], "CLD-39"),
            ("issue-tab-issue", ["l", "enter"], "Description"),
            ("no-code", ["2"], "the code host: this"),
            ("wiki-menu", ["3"], "Search"),
            ("wiki-spaces", ["3", "enter"], "OPS"),
            ("wiki-space", ["3", "enter", "enter"], "70002"),
            ("wiki-page", ["3", "enter", "enter", "enter"], "Page 70001"),
            ("help", ["?"], "quit"),
        ],
        "roles": [
            ("jira", "1", lambda a, b: "JQL search" in b.text(),
             "the issues menu"),
            ("bitbucket", "2", unfilled, "no code host, said"),
            ("confluence", "3", lambda a, b: "Spaces" in b.text(),
             "the Confluence menu"),
        ],
        # No code host, so the movement keys are tried on the Issues menu,
        # whose last row is the one Esc out of My issues must come back past.
        "menu": ["1"],
        "menu_title": "Open issue...",
        "resize": ["1", "enter"],
        # No code host: the issue write that needs no text. It reads who you
        # are first (myself/ in the corpus), then reaches the gate.
        "modal": {"keys": ["1", "enter", "enter"], "write": "a",
                  "title": "assign CLD-42 to me", "editor": False},
        "golden": ("root-replay-jira-cloud.txt", ["Overview", "CLD"]),
    },
}


def check_keys(ws, binary, report, overrides):
    """A keystroke reaches the action the keymap documents.

    Written as an effect rather than as an internal state, because the only
    thing a terminal can see is the screen -- and because a binding that moves
    should fail here by being pressed at its new letter, not by the harness
    reading the table it moved in.
    """
    problems = []
    actions = key_actions(ws.plan)
    for action, key, setup, predicate, what in actions:
        key = overrides.get(action, key)
        walk = ws.launch(binary, 100, 30)
        try:
            walk.settle()
            walk.press(*setup)
            before = Term(walk.term.width, walk.term.height)
            before.grid = [row[:] for row in walk.term.grid]
            walk.press(key)
            if not predicate(before, walk.term):
                problems.append("%-12s %-7r did not give %s. It gave:\n%s"
                                % (action, key, what,
                                   indent(walk.term.text())))
        except TimeoutError as exc:
            problems.append("%-12s %-7r %s" % (action, key, exc))
        finally:
            # Esc first. A key that opened a prompt has left one on screen,
            # and a prompt takes EVERY keystroke -- so the quit key would be
            # typed into it, which is the documented behaviour and not a
            # defect. Quitting from a prompt on purpose is what
            # check_quit_everywhere is for.
            try:
                walk.press("esc")
            except (TimeoutError, OSError):
                pass
            if walk.quit_and_wait() != 0:
                problems.append("%-12s %-7r left the program unable to quit"
                                % (action, key))
    if problems:
        report.add(FAIL, "each key reaches the action it is bound to (%d keys)"
                   % len(actions), "\n".join(problems))
    else:
        report.add(PASS, "each key reaches the action it is bound to (%d keys)"
                   % len(actions))


def indent(text, prefix="    | "):
    return "\n".join(prefix + line for line in text.split("\n") if line.strip())


def wheel(col, row, down=True):
    """An SGR wheel event at a 0-based cell: what a terminal sends for one
    notch once the program has asked for ?1006 reporting."""
    return "\x1b[<%d;%d;%dM" % (65 if down else 64, col + 1, row + 1)


def check_mouse_left_alone(ws, binary, report):
    """Without --mouse the mouse is the terminal's (G-P1): capture cost every
    plain drag its text selection and bought the wheel alone, so it is off
    unless asked for."""
    walk = ws.launch(binary, 100, 30)
    problems = []
    try:
        walk.settle()
        walk.press(*ws.plan["menu"])
        for m in (1000, 1002, 1003, 1006):
            if mode_on(walk.term, m):
                problems.append("mouse reporting is on (?%d) though nothing asked for it" % m)
    except TimeoutError as exc:
        problems.append(str(exc))
    finally:
        if walk.quit_and_wait() != 0:
            problems.append("the program could not quit afterwards")
        walk.close()
    if problems:
        report.add(FAIL, "the mouse is left to the terminal unless --mouse asks", "\n".join(problems))
    else:
        report.add(PASS, "the mouse is left to the terminal unless --mouse asks")


def check_wheel(ws, binary, report):
    """With --mouse, the wheel scrolls the pane UNDER THE POINTER (#233).

    Before mouse reporting was on, a terminal either dropped the wheel or
    turned it into arrow keys -- which moved the list cursor wherever the
    pointer was. So: reporting has to be switched on at all, a notch over the
    list moves the cursor, and a notch over the detail pane leaves it alone.
    """
    walk = ws.launch(binary, 100, 30, extra=("--mouse",))
    problems = []
    try:
        walk.settle()
        walk.press(*ws.plan["menu"])
        term = walk.term
        if not (mode_on(term, 1006) and (mode_on(term, 1002) or mode_on(term, 1000))):
            problems.append("mouse reporting was never switched on (?1002/?1006) under --mouse")
        start = cursor_row(term)
        walk.press(wheel(70, start + 1))
        if cursor_row(walk.term) != start:
            problems.append("a notch over the detail pane moved the list cursor "
                            "from row %d to %d" % (start, cursor_row(walk.term)))
        walk.press(wheel(5, start + 1))
        if cursor_row(walk.term) != start + 1:
            problems.append("a notch over the list did not move the cursor down "
                            "one row (row %d, then %d):\n%s"
                            % (start, cursor_row(walk.term), indent(walk.term.text())))
    except TimeoutError as exc:
        problems.append(str(exc))
    finally:
        if walk.quit_and_wait() != 0:
            problems.append("the program could not quit afterwards")
        walk.close()
    if problems:
        report.add(FAIL, "the wheel scrolls the pane under the pointer", "\n".join(problems))
    else:
        report.add(PASS, "the wheel scrolls the pane under the pointer")


def check_quit_everywhere(ws, binary, report, quit_key):
    """q works from every screen the crawl reaches, and exits 0.

    The one failure nobody forgives: a TUI you cannot get out of. It is
    checked per screen rather than once because the screens differ in what
    they are waiting on -- a prompt, a pane, a fetch in flight.
    """
    problems = []
    crawl = ws.plan["crawl"]
    for name, keys, _ in crawl:
        walk = ws.launch(binary, 100, 30)
        try:
            walk.settle()
            walk.press(*keys)
            code = walk.quit_and_wait(quit_key)
            if code != 0:
                problems.append("%s: exit status %r" % (name, code))
            term = walk.term
            if term.alt:
                problems.append("%s: quit without leaving the alt screen" % name)
            if not term.cursor_visible:
                problems.append("%s: quit with the cursor still hidden" % name)
        except TimeoutError as exc:
            problems.append("%s: %s" % (name, exc))
        finally:
            walk.close()
    if problems:
        report.add(FAIL, "q quits from every screen (%d)" % len(crawl),
                   "\n".join(problems))
    else:
        report.add(PASS, "q quits from every screen (%d), leaving the "
                   "terminal restored" % len(crawl))


def check_golden_alignment(ws, binary, report):
    """The screen a terminal shows is the frame the in-repo goldens record.

    This is the join between the two harnesses, and it is worth making even
    though only the root menu can be compared -- its content comes from the
    configuration rather than from fixture data, so both harnesses draw the
    same thing. Every other golden is drawn from internal/tui's own demo
    options and has nothing here to compare with.

    It is also the check with a name for what it finds. A frame handed to
    bubbletea is split on "\\n" and, when it has more lines than the terminal
    has rows, the renderer keeps the LAST rows -- so a view that ends in a
    newline is one line too long and loses its FIRST row. The frame harness
    cannot see it: it reads View()'s own string, which is correct.
    """
    name, hide = ws.plan["golden"]
    path = os.path.join(REPO, "tests", "fixtures", "tui", "screens", name)
    if not os.path.isfile(path):
        report.add(SKIP, "the terminal shows the frame the goldens record",
                   "no tests/fixtures/tui/screens/%s to compare with" % name)
        return
    with open(path) as fh:
        golden = [line.rstrip("\n").rstrip() for line in fh]
    # The walk runs under --fixtures, so its status row leads with the replay
    # marker; root-replay.txt is internal/tui's frame of the same menu drawn
    # under the same marker (TestTheRootMenuUnderReplayLooksLikeThis), compared
    # row for row. The status row used to be rebuilt here from root.txt, cut
    # at 80 columns as the frame once cut it; since its keys are dropped whole
    # rather than cut, only the program can say which ones a marker leaves room
    # for. This is still the check that the marker reaches a real terminal.
    # Each other corpus has a golden of its own, drawn the same way over fake
    # adapters that name themselves as the corpus's hosts do: the root menu's
    # rows are the hosts' own words, so one golden cannot serve every corpus.
    if golden and not golden[-1].startswith("  " + REPLAY_MARKER + "   "):
        report.add(FAIL, "the terminal shows the frame the goldens record",
                   "%s's status row does not lead with %r: %r"
                   % (name, REPLAY_MARKER, golden[-1]))
        return
    # The golden is the root menu as the LANDING screen, which is what a
    # board with no tabs at all gets -- so this one launch is given one. An
    # empty "sections" alone no longer is: since the derived tabs it is the
    # derived tabs alone, and the walk profile derives three (its Jira
    # project's issue list and one per remembered repository; it has no ci
    # role, so no CI tab). Since the Overview the board has a fourth tab that
    # nothing derives, so "Overview" is hidden as well as the three. Since
    # Jira boards the project's issue tab is replaced by up to three board
    # tabs, named by the boards fixtures, so their names are hidden in
    # place of "SYN", which the slot replaced (a hide naming no tab is a note
    # under ?, and the golden has none). Every other corpus names its own
    # derived tabs in its plan. Every other check walks the dashboard.
    no_sections = os.path.join(ws.conf, "no-sections.json")
    with open(no_sections, "w") as fh:
        json.dump({"tui": {"sections": [], "hide": list(hide)}}, fh)
    walk = ws.launch(binary, 80, len(golden), env={"ANTLER_CONFIG": no_sections})
    try:
        walk.settle()
        rows = [r.rstrip() for r in walk.term.rows()]
    except TimeoutError as exc:
        report.add(FAIL, "the terminal shows the frame the goldens record",
                   str(exc))
        walk.close()
        return
    finally:
        walk.quit_and_wait()

    if rows == golden:
        report.add(PASS, "the terminal shows the frame the goldens record")
        return
    if rows[:len(golden) - 1] == golden[1:] and not rows[-1].strip():
        report.add(FAIL, "the terminal shows the frame the goldens record",
                   "the whole frame is one row higher than the golden: the "
                   "golden's first row (%r) never reaches the screen, every "
                   "other row has moved up one, and the last row is blank.\n"
                   "View() returns %d rows and ends with a newline, so "
                   "bubbletea splits it into %d lines and -- being one more "
                   "than the terminal has rows -- keeps the last %d, dropping "
                   "the first. internal/tui's frame harness reads View()'s own "
                   "string and cannot see this."
                   % (golden[0], len(golden), len(golden) + 1, len(golden)))
        return
    diff = ["row %d\n  golden: %r\n  screen: %r" % (i, g, s)
            for i, (g, s) in enumerate(zip(golden, rows)) if g != s]
    report.add(WARN, "the terminal shows the frame the goldens record",
               "the golden and the walk do not draw the same content, so this "
               "comparison says nothing about either:\n" + "\n".join(diff[:6]))


# What the gate answers every write while a fixture seam is set
# (internal/write's admit), which the modal shows in place of a preview.
SEAM_REFUSAL = "the fixture seams cover reads only"

# What a confirmation asks for, in either of its levels (internal/tui/modal.go).
CONFIRMATIONS = ("press y to send", "type yes and press Enter to send")

# The line the walk's $EDITOR writes above the template: a comment's body.
WALK_TEXT = "walk: a comment the gate refuses under replay"


def flat(term):
    """The screen as one line, so a sentence wrapped over rows is found."""
    return re.sub(r"\s+", " ", " ".join(term.rows()))


def modal_problems(term, title):
    """What is wrong with a frame that should be the refused write's modal."""
    out = []
    if ("-- " + title) not in term.text():
        out.append("no modal titled %r on the screen" % title)
    if SEAM_REFUSAL not in flat(term):
        out.append("the modal does not show the gate's refusal (%r): "
                   "something other than the gate stopped this write"
                   % SEAM_REFUSAL)
    for c in CONFIRMATIONS:
        if c in term.text():
            out.append("a confirmation (%r) was offered under replay, where "
                       "the gate refuses the preview it would confirm" % c)
    return out


def wait_for(walk, ready, timeout=15.0):
    """Settle until `ready(term)`, or the time is up; the screen either way.

    A write's preview runs off the main loop (and a comment's editor before
    it), so the modal can land after the screen first goes quiet.
    """
    end = time.time() + timeout
    while True:
        term = walk.settle()
        if ready(term) or time.time() > end:
            return term
        time.sleep(0.1)


def check_replay_modal(ws, binary, report):
    """A write's modal drawn in a real terminal, under replay, sending nothing.

    Every other check runs --read-only, so no write modal had been drawn in a
    terminal: the frame harness draws them, and cannot see an escape sequence,
    the editor handing the terminal over and back, or what Esc leaves. This
    launch drops --read-only, opens a write (a comment, through $EDITOR, where
    there is a code host), and checks the failed modal, that `y` -- the key
    that sends from a confirmation -- does not send, and that Esc leaves the
    screen as it was and the terminal restored.

    **Why it sends nothing.** Three things, each enough alone: `--fixtures`
    sets $ANTLER_HTTP_REPLAY, and internal/write's admit refuses every write
    under it, before the transport, --dry-run included, so the modal's preview
    is that refusal and no confirmation is ever offered; under replay every
    request, a write's too, is answered from the recordings directory and
    none leaves the process (pkg/transport's do, whose replay branch comes
    first); and the profile names hosts under .invalid or public API hosts
    with no credential anywhere in the walk's own HOME. Workspace.launch
    refuses a launch without --read-only that does not replay. The check
    fails unless the modal shows the gate's own refusal, so a write stopped
    by anything else -- a recording missing -- is reported, not passed.
    """
    name = ("a write under replay draws its modal, the gate refuses it, y "
            "sends nothing, and Esc leaves the screen whole")
    plan = ws.plan.get("modal")
    if not plan:
        report.add(SKIP, name, "the corpus's plan names no write to draw")
        return
    env = {
        "WALK_TEXT": WALK_TEXT,
        # `y` on a failed modal copies the error: through the terminal (OSC
        # 52, which the emulator records), never the caller's own clipboard.
        "SSH_TTY": "/dev/walk",
    }
    if plan.get("editor"):
        env["EDITOR"] = ws.editor()
    problems = []
    walk = ws.launch(binary, 100, 30, env=env, read_only=False)
    try:
        walk.settle()
        walk.press(*plan["keys"])
        before = normalise(walk.term.rows())
        walk.press(plan["write"])
        term = wait_for(walk, lambda t: SEAM_REFUSAL in flat(t)
                        or any(c in t.text() for c in CONFIRMATIONS))
        problems += modal_problems(term, plan["title"])
        if term.overflows:
            problems.append("the modal ran past the right margin:\n"
                            + overflow_detail(term))
        osc52 = len([q for q in term.queries if q.startswith("OSC 52;")])
        walk.press("y")
        problems += ["after y: " + p
                     for p in modal_problems(walk.term, plan["title"])]
        if "sending..." in walk.term.text():
            problems.append("y started a send")
        if len([q for q in walk.term.queries if q.startswith("OSC 52;")]) <= osc52:
            problems.append("y did not copy the error through the terminal")
        walk.press("esc")
        after = walk.term
        if ("-- " + plan["title"]) in after.text():
            problems.append("Esc left the modal on the screen")
        got = normalise(after.rows())
        if got != before:
            diff = ["row %d\n  before: %r\n  after:  %r" % (i, a, b)
                    for i, (a, b) in enumerate(zip(before, got)) if a != b]
            problems.append("after Esc the screen is not the one the write "
                            "was opened from:\n" + "\n".join(diff[:6]))
        if after.overflows:
            problems.append("a row ran past the right margin:\n"
                            + overflow_detail(after))
        last = last_nonblank(after)
        if last >= 0 and last != after.height - 1:
            problems.append("after Esc the last row drawn is %d of %d"
                            % (last + 1, after.height))
        code = walk.quit_and_wait()
        term = walk.term
        if code != 0:
            problems.append("q after the modal exited %r" % code)
        if term.alt or not term.cursor_visible or mode_on(term, 2004):
            problems.append("the terminal was not restored on exit")
    except TimeoutError as exc:
        problems.append(str(exc))
    finally:
        walk.close()
    if plan.get("editor"):
        # Closing a failed write keeps its text as a draft: in the walk's own
        # state directory, never the caller's.
        drafts = os.path.join(ws.root, "state", "antler", "drafts")
        if not (os.path.isdir(drafts) and os.listdir(drafts)):
            problems.append("no draft was kept under the walk's own state "
                            "directory (%s)" % drafts)
    if problems:
        report.add(FAIL, name, "\n".join(problems))
    else:
        report.add(PASS, name + " (%s)" % plan["title"])


def check_stream_hygiene(ws, binary, report):
    """Things the raw stream says that a stripped frame cannot.

    A literal tab is the one with history here: CLAUDE.md records one counted
    as a single cell and expanded by the terminal to four, which pushed every
    row below it down. lipgloss expands tabs to four columns and a terminal to
    the next multiple of eight, so a tab that reaches the terminal at all is a
    row whose width two parties disagree about.
    """
    walk = ws.launch(binary, 100, 30)
    tabs, queries = 0, []
    try:
        walk.settle()
        for _, keys, _ in ws.plan["crawl"]:
            walk.press(*keys)
            walk.press("1")            # back to a known screen
        tabs = walk.term.tabs_written
        queries = walk.term.queries
    except TimeoutError as exc:
        report.add(FAIL, "the raw stream is free of cell-width hazards", str(exc))
        walk.close()
        return
    finally:
        walk.quit_and_wait()
    if tabs:
        report.add(WARN, "the raw stream is free of cell-width hazards",
                   "%d literal tabs were written to the terminal. A tab is "
                   "one rune and eight columns here, four to lipgloss: any "
                   "row containing one is a row whose width the program and "
                   "the terminal disagree about." % tabs)
    else:
        report.add(PASS, "the raw stream is free of cell-width hazards "
                   "(no literal tabs)")
    if queries:
        report.note("the program asked the terminal %d questions: %s"
                    % (len(queries), ", ".join(sorted(set(queries))[:6])))



# ---------- proving the checks can fail ----------

def self_test():
    """Plant each defect and require the emulator to report it.

    internal/tui has TestTheFrameCheckActuallyBites for the same reason, and
    it gives the reason: an assertion nobody has watched fail might be
    checking nothing. Everything here runs against synthetic byte streams, so
    it needs no binary and no fixtures -- which also makes it the thing to run
    first when a walk reports something surprising.
    """
    failures, ran = [], []

    def want(name, condition):
        ran.append(name)
        print("%-4s  self-test: %s" % (PASS if condition else FAIL, name))
        if not condition:
            failures.append(name)

    good = Term(10, 4)
    good.feed("\x1b[?1049h\x1b[2J\x1b[Habcd\r\nefgh\r\n\r\nstatus")
    want("a well-formed frame reports nothing",
         not good.overflows and last_nonblank(good) == 3)

    wide = Term(10, 4)
    wide.feed("\x1b[Habcdefghijkl")
    want("a row past the right margin is an overflow", len(wide.overflows) == 1)

    tabbed = Term(20, 3)
    tabbed.feed("\x1b[Hab\tc")
    want("a tab reaches the next tab stop, not the next cell",
         tabbed.rows()[0].startswith("ab      c") and tabbed.tabs_written == 1)

    cjk = Term(4, 2)
    cjk.feed("\x1b[H你好你")
    want("a wide rune costs two columns", len(cjk.overflows) == 1)

    short = Term(10, 5)
    short.feed("\x1b[2J\x1b[Ha\r\nb\r\nstatus")
    want("a frame that stops short of the bottom is seen",
         last_nonblank(short) != 4)

    listed = Term(24, 8)
    listed.feed("\x1b[2J\x1b[H>   #943   d#932\r\n    #932   oSecond")
    guarded = Term(24, 8)
    guarded.feed("\x1b[2J\x1b[4;3HPlease resize to 60x16")
    want("a small screen that still shows the list counts as drawn",
         drew_the_list(listed))
    want("a size guard, however worded, does not count as drawn",
         not drew_the_list(guarded))

    stuck = Term(10, 3)
    stuck.feed("\x1b[?25l\x1b[?1049h\x1b[?2004hhi")
    want("an alt screen never left is seen", stuck.alt)
    want("a cursor never shown again is seen", not stuck.cursor_visible)
    want("bracketed paste left on is seen", mode_on(stuck, 2004))

    restored = Term(10, 3)
    restored.feed("\x1b[?25l\x1b[?1049h\x1b[?2004hhi"
                  "\x1b[?2004l\x1b[?1049l\x1b[?25h")
    want("a clean exit reports nothing",
         not restored.alt and restored.cursor_visible
         and not mode_on(restored, 2004))

    scribble = Term(10, 3)
    scribble.feed("oops\x1b[?1049hhi\x1b[?1049l")
    want("drawing before the alt screen is seen",
         scribble.printed_before_alt == 4)

    after = Term(10, 3)
    after.feed("\x1b[?1049hhi\x1b[?1049lleftovers")
    want("drawing after leaving the alt screen is seen",
         after.printed_after_alt_exit == 9)

    asked = Term(10, 3)
    asked.feed("\x1b[6n\x1b]11;?\x1b\\")
    want("a terminal query is answered rather than ignored",
         len(asked.replies) == 2)

    # A read boundary inside an escape sequence. Split at every offset rather
    # than at one, because the failure this guards was reached at two
    # different offsets on two terminal sizes, and a single split would have
    # been one of them. The frame below is what bubbletea writes in the alt
    # screen: rows exactly the terminal's width, and CursorPosition last --
    # so a sequence parsed as text lands on a row with no room for it and the
    # grid scrolls. Nothing of it may print, at any split.
    frame = "\x1b[H\x1b[2Jabcdefghij\r\nklmnopqrst\r\nstatus    \x1b[3;H"
    whole = Term(10, 3)
    whole.feed(frame)
    intact = whole.rows()
    split_ok, scrolled = True, []
    for cut in range(1, len(frame)):
        part = Term(10, 3)
        part.feed(frame[:cut])
        part.feed(frame[cut:])
        if part.overflows or part.rows() != intact:
            split_ok = False
            scrolled.append(cut)
    want("an escape sequence cut in half by a read boundary is not printed "
         "as text (%d of %d splits sound)"
         % (len(frame) - 1 - len(scrolled), len(frame) - 1), split_ok)

    # The other half of the same rail: holding an incomplete sequence back
    # must not hold back a real overrun. A check that stopped reporting the
    # thing it exists for would pass every walk.
    over = Term(10, 2)
    over.feed("\x1b[Habcdefghij")
    over.feed("k\x1b[2;H")
    want("a row that overruns across a read boundary is still an overflow",
         len(over.overflows) == 1)

    held = Term(10, 2)
    held.feed("ab\x1b[")
    want("an incomplete sequence is held rather than printed",
         held.rows()[0].rstrip() == "ab" and held.pending == "\x1b[")
    held.feed("2;3Hcd")
    want("a held sequence acts once the rest of it arrives",
         held.pending == "" and held.rows()[1].rstrip() == "  cd")

    menu = "Issues\n  My issues\n  Boards\n  JQL search"
    want("a fragment naming what must not be there fails when it is",
         fragment_missing(Shows("JQL search", without=["Boards"]), menu)
         is not None
         and fragment_missing(Shows("JQL search", without=["Boards"]),
                              menu.replace("Boards", "")) is None
         and fragment_missing(Shows("Spaces"), menu) is not None
         and fragment_missing("JQL search", menu) is None
         and fragment_missing("Spaces", menu) is not None)

    want("a recording key is told from a corpus's profile",
         RECORDING.match("GET_user_.json") is not None
         and RECORDING.match("POST_rest_api_2_search_jql_b109dccbad02f3bc4.json")
         is not None
         and RECORDING.match("profile.json") is None)

    shaped = Term(10, 3)
    want("a recording key matches its donor by shape",
         key_shape("GET_a_b_pull-requests_943_diff_contextLines=3.json")
         == key_shape("GET_a_b_pull-requests_932_diff_contextLines=0.json")
         and key_shape("GET_a_b_pull-requests_943_diff_contextLines=3.json")
         != key_shape("GET_a_b_pull-requests_932_activities_limit=100.json")
         and shaped.width == 10)

    refused = Term(100, 6)
    refused.feed("\x1b[2J\x1b[H-- comment on #12 ------\r\n"
                 "  refusing to run a write command under ANTLER_HTTP_REPLAY:"
                 " the fixture\r\n  seams cover reads only\r\n"
                 "  y: copy it  ·  any other key closes")
    want("a refused write's modal, its refusal wrapped over two rows, is "
         "what the replay modal check passes",
         modal_problems(refused, "comment on #12") == [])
    confirm = Term(100, 6)
    confirm.feed("\x1b[2J\x1b[H-- comment on #12 ------\r\n  walk: a comment"
                 "\r\n  Preview — nothing sent yet.\r\n"
                 "  press y to send · Esc cancels")
    want("a confirmation offered under replay fails the replay modal check",
         any("confirmation" in p for p in modal_problems(confirm, "comment on #12")))
    missing = Term(60, 6)
    missing.feed("\x1b[2J\x1b[H-- assign CLD-42 to me ------\r\n"
                 "  ANTLER_HTTP_REPLAY=r has no recording for GET /myself")
    want("a write stopped by anything but the gate fails the replay modal check",
         any("gate's refusal" in p for p in modal_problems(missing, "assign CLD-42 to me")))
    want("a write modal that never opened fails the replay modal check",
         any("no modal" in p for p in modal_problems(Term(60, 6), "comment on #12")))

    print("\nself-test: %d of %d checks bite"
          % (len(ran) - len(failures), len(ran)))
    return 1 if failures else 0


# ---------- the command line ----------

def parse_args(argv):
    p = argparse.ArgumentParser(
        prog="dev/tui-walk.py",
        description="Walk `antler tui` in a pseudo-terminal and check what it "
                    "writes to it.",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="The binary is a parameter on purpose: the point is to run the "
               "same walk against a tree under review and against one that is "
               "known good.")
    p.add_argument("--bin", default=os.path.join(REPO, "bin", "antler"),
                   help="the antler binary to walk (default: this checkout's "
                        "bin/antler)")
    p.add_argument("--widths", default="60,72,80,100,132",
                   help="terminal widths to check every screen at")
    p.add_argument("--key", action="append", default=[], metavar="ACTION=KEY",
                   help="rebind one action for the key check, for a tree that "
                        "has moved it (repeatable)")
    p.add_argument("--quit-key", default="q",
                   help="the key that quits, if it has moved")
    p.add_argument("--dump", metavar="KEYS",
                   help="print the screen after this comma-separated key "
                        "sequence and exit, instead of checking anything")
    p.add_argument("--size", default="100x30",
                   help="the terminal size for --dump")
    p.add_argument("--keep", action="store_true",
                   help="leave the temporary workspace behind")
    p.add_argument("--verbose", action="store_true")
    p.add_argument("--self-test", action="store_true",
                   help="plant each defect in a synthetic byte stream and "
                        "require the check to report it; needs no binary")
    p.add_argument("--no-seed", action="store_true",
                   help="do not re-key donor recordings for requests the "
                        "corpus does not answer")
    p.add_argument("--corpus", default=DEFAULT_CORPUS, metavar="DIR",
                   help="the recordings to replay (default: tests/fixtures/"
                        "replay); its directory name picks the plan the walk "
                        "follows: %s" % ", ".join(sorted(PLANS)))
    p.add_argument("--profile", metavar="FILE",
                   help="the profile to resolve against (default: the "
                        "corpus's own profile.json, else the inline one the "
                        "default corpus was recorded against)")
    return p.parse_args(argv)


def resolve_corpus(corpus, profile_path):
    """The corpus, its plan and its profile, or a reason there are none.

    The plan is looked up by the corpus directory's name rather than guessed:
    a corpus nobody wrote a plan for would otherwise be walked along another's
    paths, and every fragment would fail as though the TUI were at fault.
    """
    corpus = os.path.abspath(corpus)
    if not os.path.isdir(corpus):
        return None, None, None, "%s is not a directory" % corpus
    plan = PLANS.get(os.path.basename(corpus.rstrip(os.sep)))
    if plan is None:
        return None, None, None, (
            "no walk plan for the corpus %s; PLANS in dev/tui-walk.py has %s"
            % (corpus, ", ".join(sorted(PLANS))))
    if profile_path is None:
        own = os.path.join(corpus, "profile.json")
        profile_path = own if os.path.isfile(own) else None
    if profile_path is None:
        return corpus, plan, WALK_PROFILE, None
    try:
        with open(profile_path) as fh:
            profile = json.load(fh)
        walk_organisation(profile)
    except (OSError, ValueError) as exc:
        return None, None, None, "%s: %s" % (profile_path, exc)
    return corpus, plan, profile, None


def main(argv=None):
    args = parse_args(argv if argv is not None else sys.argv[1:])
    if args.self_test:
        return self_test()
    binary = os.path.abspath(args.bin)
    if not os.path.isfile(binary) or not os.access(binary, os.X_OK):
        print("dev/tui-walk.py: %s is not an executable. Build it with "
              "./dev/build-go.sh, or pass --bin." % binary, file=sys.stderr)
        return 2

    corpus, plan, profile, why = resolve_corpus(args.corpus, args.profile)
    if why:
        print("dev/tui-walk.py: " + why, file=sys.stderr)
        return 2
    ws = Workspace(REPO, keep=args.keep, corpus=corpus, profile=profile,
                   plan=plan)
    report = Report(verbose=args.verbose)
    try:
        if ws.clashes:
            report.note("%d recording keys appear more than once in the "
                        "corpus with different bytes; the first walk of the "
                        "tree wins: %s"
                        % (len(ws.clashes), ", ".join(ws.clashes[:3])))

        if args.dump:
            width, height = (int(x) for x in args.size.lower().split("x"))
            walk = ws.launch(binary, width, height)
            try:
                walk.settle()
                keys = [k for k in args.dump.split(",") if k]
                walk.press(*keys)
                print(walk.term.text())
                if walk.term.overflows:
                    print("\n-- overflows --\n" + overflow_detail(walk.term))
                for key in sorted(set(MISS.findall(walk.term.joined()))):
                    print("-- no recording for " + key)
            finally:
                walk.quit_and_wait()
            return 0

        unanswered = None
        if not args.no_seed:
            unanswered = seed(ws, binary, log=report.note)
            if ws.substituted:
                report.note("%d requests were answered by re-keying a donor "
                            "recording" % len(ws.substituted))
            for key in unanswered:
                report.note("no recording and no donor of its shape for %s; "
                            "the screens that need it show a load error"
                            % key)

        overrides = {}
        for item in args.key:
            action, _, key = item.partition("=")
            overrides[action] = key

        widths = [int(w) for w in args.widths.split(",") if w]
        print("walking %s\nagainst %s (%s) as %s\n"
              % (binary, os.path.relpath(ws.corpus, REPO), plan["what"],
                 ws.org), flush=True)
        check_corpus_answers(ws, report, unanswered)
        check_startup_and_restore(ws, binary, report)
        check_frames(ws, binary, report, widths)
        check_resize(ws, binary, report)
        check_golden_alignment(ws, binary, report)
        check_keys(ws, binary, report, overrides)
        check_mouse_left_alone(ws, binary, report)
        check_wheel(ws, binary, report)
        check_quit_everywhere(ws, binary, report, args.quit_key)
        check_replay_modal(ws, binary, report)
        check_stream_hygiene(ws, binary, report)
        print("\n" + report.summary(), flush=True)
        if report.notes and not args.verbose:
            print("\n%d notes; --verbose prints them" % len(report.notes))
        return 1 if report.failed() else 0
    finally:
        if args.keep:
            print("workspace kept at %s" % ws.root)
        ws.cleanup()


if __name__ == "__main__":
    sys.exit(main())


# ---------- what this still cannot see ----------
#
# Said here rather than in a report, because a report is written once and this
# file is read every time somebody trusts the harness.
#
# - **A real terminal emulator.** The grid is built by the small emulator in
#   this file, not by Terminal.app, iTerm2, Ghostty, tmux or Alacritty. It
#   implements what bubbletea writes; anything it does not implement it
#   ignores, so a sequence it drops is one this harness cannot report. Nothing
#   here says how a font renders a box-drawing character, what an emulator does
#   with an ambiguous-width rune whose table it disagrees with, or how any of
#   it looks under a theme.
# - **Colour and emphasis.** Styling is ignored on purpose: the run sets
#   NO_COLOR, and the grid carries characters only. The open question recorded
#   in this project's notes -- a High-priority row invisible under NO_COLOR --
#   is exactly the kind of defect this cannot see, and neither can the frame
#   harness.
# - **Anything about scrollback.** The alt screen is entered and left, and the
#   primary grid is restored from a copy; whether a real emulator's scrollback
#   survived is not something a pty can be asked.
# - **Timing, input latency and a resize arriving mid-write.** The resize here
#   lands between frames, because the harness waits for the screen to settle
#   before it changes the window size. A SIGWINCH that arrives halfway through
#   a frame is a race this does not create.
# - **A person's judgement about whether the screen is any good.** Every row
#   fitting is not the same as the columns being readable, the truncation
#   falling in a sensible place, or the right thing being emphasised. That is
#   the whole of what a reviewer walking pull requests #135 and #136 is for.
# - **The content behind the screens.** The walk runs on recorded responses,
#   some of them re-keyed from a neighbouring recording, so what a screen shows
#   is a recorded shape rather than a live server's. A defect that only appears
#   with a particular server's data is invisible here. Of the writes it sees
#   one modal per corpus, refused by the gate under replay (check_replay_modal):
#   never a confirmation, a send, a server's answer or a done modal, which only
#   a person on a test project can walk.
