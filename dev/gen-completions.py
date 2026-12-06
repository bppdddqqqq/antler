#!/usr/bin/env python3
"""
Regenerate the committed shell completions.

Dev-only. The generated files under completions/ are committed precisely so
that installing the toolchain never needs shtab, a Go toolchain, or anything
else -- tab-completion costs no build and no Python process at the prompt.

    python3 dev/gen-completions.py

One tool, one source: `./bin/antler completion <shell>`, cobra's own generator.

There were two until the Python TUI was deleted. Its script came from shtab
reading its module-level build_parser(), which is why the invocation above used
to need `uvx --with shtab`. antler tui's flags are completed by antler's own scripts,
which call the binary back, so nothing replaced that generator -- it had nothing
left to read.

**antler's scripts are not a snapshot.** Cobra emits a small script that calls the
binary back (`antler __complete ...`) for every completion, so it describes
whatever tree the binary has at the moment you press tab. It changes only when
cobra's template does -- adding a command does not touch it.

That is the fix for how this script used to work. It read the Python implementation's argparse
parser and wrote the result as antler.*, on the reasoning that the two
implementations were graded identical. They stopped being identical at the
cutover: `antler context`, `antler tui` and the root `--for` flag exist only in Go, so
all three were uncompletable in every shell, and nothing could detect it --
doctor.sh compared the committed files against the Python implementation's mtime, and
the Python implementation will never change again.
"""

import pathlib
import subprocess
import sys

# Importing bin/<tool> would otherwise litter bin/ with a __pycache__ directory,
# which install.sh would then dutifully symlink into $BIN_DIR.
sys.dont_write_bytecode = True

ROOT = pathlib.Path(__file__).resolve().parent.parent
OUT = ROOT / "completions"
ANTLER = ROOT / "bin" / "antler"

# Committed as <tool>.<shell>; install.sh renames them to whatever each shell
# wants on disk (zsh insists on a leading underscore and no extension).
SHELLS = ("bash", "zsh", "fish")


def write(name, shell, body):
    dest = OUT / "{}.{}".format(name, shell)
    if not body.endswith("\n"):
        body += "\n"
    dest.write_text(body)
    print("wrote  {}".format(dest.relative_to(ROOT)))


def gen_antler():
    """antler's completions, from the Go binary's own generator."""
    if not ANTLER.is_file():
        sys.exit("bin/antler is not built -- nothing to generate antler's completions from.\n"
                 "    ./dev/build-go.sh")
    for shell in SHELLS:
        proc = subprocess.run([str(ANTLER), "completion", shell],
                              capture_output=True, text=True)
        if proc.returncode != 0:
            sys.exit("antler completion {} failed:\n{}".format(shell, proc.stderr))
        write("antler", shell, proc.stdout)


def main():
    OUT.mkdir(exist_ok=True)
    gen_antler()
    print("\nCommit anything that changed. antler's scripts delegate to the binary, so they\n"
          "change only when cobra's template does -- if they come back identical after\n"
          "adding a command, that is correct, not a failure.")


if __name__ == "__main__":
    main()
