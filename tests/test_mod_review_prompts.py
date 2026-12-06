"""The review agents' prompt files, read as files.

The mod's test kit has no file system, so `fillPrompt`'s own test cannot load
the prompts the plugin ships. This suite can: every `{{name}}` in
mod/review/prompts/*.md must be a placeholder mod/review/agents.ts lists, so
the code that fills them knows each one, and `fillPrompt` refuses to start an
agent on a prompt with a gap rather than leave one in it.
"""
import os
import re
import unittest

from _load import ROOT

PROMPTS = os.path.join(ROOT, "mod", "review", "prompts")
AGENTS = os.path.join(ROOT, "mod", "review", "agents.ts")
PLACEHOLDER = re.compile(r"\{\{(\w+)\}\}")


def _placeholders():
    with open(AGENTS, encoding="utf-8") as fh:
        m = re.search(r"export const PLACEHOLDERS = \[([^\]]*)\]", fh.read())
    if m is None:
        raise AssertionError("PLACEHOLDERS not found in agents.ts")
    return set(re.findall(r"'(\w+)'", m.group(1)))


class ThePromptsUseOnlyKnownPlaceholders(unittest.TestCase):
    def test_each_prompt_names_only_placeholders_the_code_fills(self):
        known = _placeholders()
        self.assertIn("roundDir", known)
        for name in ("reviewer.md", "verifier.md"):
            with open(os.path.join(PROMPTS, name), encoding="utf-8") as fh:
                text = fh.read()
            used = set(PLACEHOLDER.findall(text))
            self.assertTrue(used, f"{name} names no placeholder")
            self.assertEqual(used - known, set(), f"{name} names placeholders agents.ts does not list")
            # A brace pair that is not a placeholder would survive filling.
            self.assertEqual(PLACEHOLDER.sub("", text).count("{{"), 0, f"{name} has a stray '{{{{'")

    def test_the_reviewer_writes_its_batch_and_the_verifier_its_verified_batch(self):
        with open(os.path.join(PROMPTS, "reviewer.md"), encoding="utf-8") as fh:
            reviewer = fh.read()
        with open(os.path.join(PROMPTS, "verifier.md"), encoding="utf-8") as fh:
            verifier = fh.read()
        self.assertIn("{{roundDir}}/batch.json", reviewer)
        self.assertIn("{{notesFile}}", reviewer)
        self.assertIn("Rework needed:", reviewer)
        self.assertIn("{{roundDir}}/batch.json", verifier)
        self.assertIn("{{roundDir}}/verified.json", verifier)
        self.assertIn("When unsure, drop.", verifier)

    def test_posted_text_names_no_ai_no_toolchain_and_no_tool(self):
        for name in ("reviewer.md", "verifier.md"):
            with open(os.path.join(PROMPTS, name), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("an AI, an assistant, a model, a tool vendor, antler, this toolchain or any tool", text, name)

    def test_revisions_with_a_caret_or_tilde_are_quoted(self):
        for name in ("reviewer.md", "verifier.md"):
            with open(os.path.join(PROMPTS, name), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("`'HEAD~2'`", text, name)


class ThePromptsSayWhereTheAgentsRead(unittest.TestCase):
    """The agents run in the clone's git directory (mod/review/agents.ts,
    spawnAndWait), where git has no working copy: a read with no commit
    fails there, and the gate refuses one of the index. A prompt that still
    told them about a working copy beside them would send them looking."""

    def test_each_prompt_says_the_current_directory_is_the_git_directory(self):
        for name in ("reviewer.md", "verifier.md"):
            with open(os.path.join(PROMPTS, name), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("the clone's git directory", text, name)
            self.assertIn("`--cached`", text, name)


class TheReviewerPromptMatchesWhatTheCodeDoes(unittest.TestCase):
    """What the prompt tells the reviewer about its inputs and a rework must
    be what mod/review/tick.ts and rework.ts do, or it reasons from a fact
    that is not so."""

    def _reviewer(self):
        with open(os.path.join(PROMPTS, "reviewer.md"), encoding="utf-8") as fh:
            return fh.read()

    def test_range_files_is_described_as_the_code_lists_it(self):
        # tick.ts prepare(): git diff --name-only <base> <head>, two commits.
        text = self._reviewer()
        self.assertNotIn("--stat base...head", text)
        self.assertIn("git diff --name-only base head", text)

    def test_the_rework_section_names_every_kind_of_item_sent_back(self):
        # rework.ts WHY: struck, denied, held, refused, and unsent ("not sent":
        # a retry the pull request changed under, to anchor again).
        rework = self._reviewer().split("## Rework", 1)[1]
        for kind in ("struck", "denied", "refused", "held back", "not sent"):
            self.assertIn(kind, rework, kind)


if __name__ == "__main__":
    unittest.main()
