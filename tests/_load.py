"""Import a hook's Python by its path: hooks/antler-approval-log has no .py
extension, so no import statement can name it.

This file used to import the Python implementation, its terminal UI and the
Python write guard the same way; all three are gone. The approval log is the
last Python hook in the toolchain: a Claude Code hook, symlinked into
~/.claude/hooks, that runs beside antler rather than inside it.
"""
import importlib.machinery
import importlib.util
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FIXTURES = os.path.join(ROOT, "tests", "fixtures")


def _load(name, path):
    loader = importlib.machinery.SourceFileLoader(name, path)
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    # Without this the loader writes __pycache__/ next to the file, and
    # doctor.sh and install.sh both glob hooks/* -- a test run would leave the
    # toolchain's own health check failing on a directory that is not a hook.
    # Saved and restored so running the tests never changes it for anything
    # else in the process.
    saved_dont_write = sys.dont_write_bytecode
    sys.dont_write_bytecode = True
    try:
        loader.exec_module(mod)
    finally:
        sys.dont_write_bytecode = saved_dont_write
    return mod
