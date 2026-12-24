"""The mod's one write path, pinned by reading its sources.

`docs/architecture/write-queue.md` and the write-queue spec (D3) say the mod adds `--yes`
in exactly one place, `send` in mod/queue/model.ts, and that only a person's
press mints the Decision it needs: `approveBy` is called from the decide core
(mod/queue/decide.ts, which every typed command and every menu or dialog
decision in the list goes through) alone: request_writes only queues a chain, it never decides one. The mod's own test kit runs with no filesystem,
so it cannot read a source file; this suite can, and is where the claim is
held. A new path that sends must change this file, in review, on purpose.

The same goes for `__snapshot`, the one non-read the mod runs before a press
(C1 rule 4): it is run from mod/queue/cli.ts alone.

And for `run`, cli.ts's runner, which runs any argv: most queued writes
(`config set`, `profile remove`, `fields import`) need no `--yes`, so pinning
the literal alone would let a new `run(...)` caller send one with no Decision.
`run` is imported by model.ts alone, where only `send` calls it, and inside
cli.ts only `runPreview` calls it, on an argv antler has read as a dry run.
"""
import os
import re
import unittest

from _load import ROOT

MOD = os.path.join(ROOT, "mod")

# The files allowed to mint a Decision and to call send.
PRESS_SITES = {"queue/decide.ts"}

# The tests' kits: test code that is not a `*.test` file (so the runner never
# loads it alone). The queue's fakes an engine that answers `__snapshot` and
# reads `--yes` off an argv; the review routine's builds on it. They are left
# out of the sources below only while no mod source imports either
# (`test_the_test_kit_is_imported_only_by_tests`).
TEST_KITS = ("queue/testkit.tsx", "review/testkit.tsx")


def _sources():
    out = {}
    for dirpath, _dirs, files in os.walk(MOD):
        for f in files:
            if not f.endswith((".ts", ".tsx")) or ".test." in f or f.endswith(".d.ts"):
                continue
            path = os.path.join(dirpath, f)
            if os.path.relpath(path, MOD) in TEST_KITS:
                continue
            with open(path, encoding="utf-8") as fh:
                out[os.path.relpath(path, MOD)] = fh.read()
    return out


def _code(text):
    """The text with comments blanked, so a comment naming `--yes` is not code.

    Strings are kept (a `//` inside a quoted string is not a comment). Good
    enough for this codebase's sources; it is not a TypeScript lexer."""
    out, i, n = [], 0, len(text)
    while i < n:
        c = text[i]
        if c in "'\"`":
            j = i + 1
            while j < n and text[j] != c:
                j += 2 if text[j] == "\\" else 1
            out.append(text[i : j + 1])
            i = j + 1
        elif text.startswith("//", i):
            j = text.find("\n", i)
            i = n if j < 0 else j
        elif text.startswith("/*", i):
            j = text.find("*/", i + 2)
            i = n if j < 0 else j + 2
        else:
            out.append(c)
            i += 1
    return "".join(out)


YES = re.compile(r"""(['"`])--yes\1""")
APPROVE_CALL = re.compile(r"(?<![\w.])approveBy\s*\(")
APPROVE_DEF = re.compile(r"function\s+approveBy\s*\(")
# The press a call of the decide core's `approve` hands it, as written.
APPROVE_PRESS = re.compile(r"(?<![\w.])(?<!function )approve\s*\(\s*\$\s*,(?:[^()]|\([^()]*\))*,\s*([^,()]+?)\s*\)")
PERSONS_PRESSES = {"'command'", "'menu'", "'dialog'"}
SNAPSHOT = re.compile(r"""(['"`])__snapshot\1""")
SEND_IMPORT = re.compile(r"import\s*\{[^}]*\bsend\b[^}]*\}\s*from\s*'\./model'")
FROM_CLI = re.compile(r"import\s+(?!type\b)([^;]*?)\s+from\s*['\"](?:\./|\.\./queue/)cli['\"]")
RUN_CALL = re.compile(r"(?<![\w.$])run\s*\(")
RUN_DEF = re.compile(r"function\s+run\s*\(")


def _body(text, opener):
    """The text of the top-level function starting at `opener`, to its closing
    brace at column 0."""
    start = text.find(opener)
    if start < 0:
        return None
    end = text.find("\n}\n", start)
    return text[start : end + 2]


class TheModHasOneSendSite(unittest.TestCase):
    def setUp(self):
        self.src = {k: _code(v) for k, v in _sources().items()}
        self.assertIn("queue/model.ts", self.src, "mod/queue/model.ts not found")

    def test_the_yes_literal_is_only_in_send(self):
        hits = [(f, m.start()) for f, t in self.src.items() for m in YES.finditer(t)]
        self.assertEqual([f for f, _ in hits], ["queue/model.ts"], f"'--yes' outside send: {hits}")
        model = self.src["queue/model.ts"]
        start = model.find("export async function send(")
        self.assertGreaterEqual(start, 0, "send() not found in model.ts")
        end = model.find("\n}\n", start)
        self.assertTrue(start < hits[0][1] < end, "'--yes' in model.ts is not inside send()")

    def test_a_decision_is_minted_only_by_a_press(self):
        callers = set()
        for f, t in self.src.items():
            calls = len(APPROVE_CALL.findall(t)) - len(APPROVE_DEF.findall(t))
            if calls > 0:
                callers.add(f)
        self.assertEqual(callers, PRESS_SITES)

    def test_only_auto_passes_an_automatic_press(self):
        # `/antler-auto-approve` is the person's standing approval, and auto.ts
        # is where the level they set is read. Anything else naming one of its
        # presses, or handing `approve` a press it was given, could send with
        # nobody having approved anything.
        bad = set()
        for f, t in self.src.items():
            for m in APPROVE_PRESS.finditer(t):
                if m.group(1) not in PERSONS_PRESSES:
                    bad.add(f)
        self.assertLessEqual(bad, {"queue/auto.ts"})

    def test_send_is_imported_only_where_a_press_is(self):
        importers = {f for f, t in self.src.items() if SEND_IMPORT.search(t)}
        self.assertEqual(importers, PRESS_SITES)

    def test_run_is_imported_only_by_model(self):
        importers = set()
        for f, t in self.src.items():
            for m in FROM_CLI.finditer(t):
                names = m.group(1)
                # A namespace or default import would reach `run` unseen.
                self.assertTrue(names.strip().startswith("{"),
                                f"{f} imports cli.ts other than by name: {names}")
                if re.search(r"(?<![\w$])run(?![\w$])", names):
                    importers.add(f)
        self.assertEqual(importers, {"queue/model.ts"})

    def test_run_is_called_only_by_send_and_run_preview(self):
        model = self.src["queue/model.ts"]
        send = _body(model, "export async function send(")
        self.assertIsNotNone(send, "send() not found in model.ts")
        self.assertEqual(len(RUN_CALL.findall(model)), len(RUN_CALL.findall(send)),
                         "run( called in model.ts outside send()")
        cli = self.src["queue/cli.ts"]
        preview = _body(cli, "export async function runPreview(")
        self.assertIsNotNone(preview, "runPreview() not found in cli.ts")
        calls = len(RUN_CALL.findall(cli)) - len(RUN_DEF.findall(cli))
        self.assertEqual(calls, len(RUN_CALL.findall(preview)),
                         "run( called in cli.ts outside runPreview()")
        self.assertGreater(calls, 0)

    def test_the_test_kit_is_imported_only_by_tests(self):
        for kit in TEST_KITS:
            self.assertTrue(os.path.exists(os.path.join(MOD, kit)), f"mod/{kit} not found")
        importers = sorted(f for f, t in self.src.items() if re.search(r"""from\s*['"][./]*(?:(?:queue|review)/)?testkit['"]""", t))
        self.assertEqual(importers, [], f"mod sources importing a test kit: {importers}")

    def test_snapshot_is_run_only_from_cli(self):
        files = sorted({f for f, t in self.src.items() if SNAPSHOT.search(t)})
        self.assertEqual(files, ["queue/cli.ts"], f"'__snapshot' outside cli.ts: {files}")


if __name__ == "__main__":
    unittest.main()
