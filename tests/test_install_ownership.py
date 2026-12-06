"""install.sh replaces and removes only what it put there (H4).

It ran `rm -rf` over a skill of the same name before copying antler's, and
`ln -sfn` over whatever `~/.local/bin/antler` was, and --uninstall deleted
both without asking whose they were. A skill is antler's when the skills
manifest lists it; the binary is when it links into this checkout (or is a
copy identical to it), or when install.sh's own record says an install put it
there -- from this checkout or another, as a link or a --copy. --uninstall
also undoes what install.sh did to Claude Code, by the same record, and
nothing else: a plugin it disabled at user scope, a pack marketplace it added.
"""
import json
import os
import unittest

from installer_sandbox import ORG_PLUGIN_DIR, Sandbox
from test_install_packs import PACK, directory_marketplace, row

MINE = "---\nname: antler\ndescription: somebody's own skill of the same name\n---\n"


def skills_dir(sb):
    return os.path.join(sb.home, ".claude", "skills")


def bin_path(sb):
    return os.path.join(sb.home, ".local", "bin", "antler")


def record(sb):
    return os.path.join(sb.home, ".local", "share", "antler", "install-record")


def own_skill(sb, name="antler"):
    d = os.path.join(skills_dir(sb), name)
    os.makedirs(d)
    with open(os.path.join(d, "SKILL.md"), "w") as f:
        f.write(MINE)
    return os.path.join(d, "SKILL.md")


def own_binary(sb, link_to=None):
    """Somebody's own `antler` in $BIN_DIR: a file, or a link to one elsewhere."""
    os.makedirs(os.path.dirname(bin_path(sb)), exist_ok=True)
    if link_to:
        sb._write(link_to, "#!/bin/sh\necho mine\n")
        os.symlink(link_to, bin_path(sb))
    else:
        sb._write(bin_path(sb), "#!/bin/sh\necho mine\n")


def read(path):
    with open(path) as f:
        return f.read()


def lines(out, word):
    return [l for l in out.splitlines() if l.split(" ", 1)[0] == word]


class ASkillIsAntlersOnlyWhenTheManifestSaysSo(unittest.TestCase):
    def test_a_persons_skill_of_the_same_name_survives_install_and_is_said(self):
        with Sandbox() as sb:
            mine = own_skill(sb)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(mine), MINE)
            said = [l for l in lines(r.stdout, "skipped") if os.path.join(skills_dir(sb), "antler") in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("not in antler's skills manifest", said[0])
            # Not recorded as antler's either, so nothing later takes it.
            self.assertNotIn("antler", read(os.path.join(skills_dir(sb), ".installed-by-antler")).split())
            # The others are installed as ever.
            self.assertTrue(os.path.isdir(os.path.join(skills_dir(sb), "reviewing-a-pull-request")))

    def test_a_persons_skill_of_the_same_name_survives_uninstall(self):
        with Sandbox() as sb:
            mine = own_skill(sb)
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(mine), MINE)
            self.assertFalse(os.path.exists(os.path.join(skills_dir(sb), "reviewing-a-pull-request")))

    def test_a_skill_the_manifest_lists_is_replaced(self):
        with Sandbox() as sb:
            stale = own_skill(sb)
            with open(os.path.join(skills_dir(sb), ".installed-by-antler"), "w") as f:
                f.write("antler\n")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(stale), read(os.path.join(sb.src, "skills", "antler", "SKILL.md")))

    def test_uninstall_removes_the_manifest(self):
        with Sandbox() as sb:
            sb.run("install.sh")
            manifest = os.path.join(skills_dir(sb), ".installed-by-antler")
            self.assertTrue(os.path.isfile(manifest))
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(manifest))
            self.assertEqual(os.listdir(skills_dir(sb)), [])

    def test_uninstall_removes_a_listed_skill_the_checkout_no_longer_ships(self):
        with Sandbox() as sb:
            sb.run("install.sh")
            gone = os.path.join(skills_dir(sb), "retired-skill")
            os.makedirs(gone)
            with open(os.path.join(skills_dir(sb), ".installed-by-antler"), "a") as f:
                f.write("retired-skill\n")
            sb.run("install.sh", "--uninstall")
            self.assertFalse(os.path.exists(gone))


class TheBinaryIsReplacedOnlyWhenItIsAntlers(unittest.TestCase):
    def test_a_persons_own_antler_survives_install_and_is_said(self):
        with Sandbox() as sb:
            own_binary(sb)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.islink(bin_path(sb)))
            self.assertEqual(read(bin_path(sb)), "#!/bin/sh\necho mine\n")
            said = [l for l in lines(r.stdout, "skipped") if bin_path(sb) in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("no record of installing", said[0])

    def test_a_link_to_somebody_elses_antler_survives_install_and_uninstall(self):
        with Sandbox() as sb:
            theirs = os.path.join(sb.tmp, "elsewhere", "antler")
            os.makedirs(os.path.dirname(theirs))
            own_binary(sb, link_to=theirs)
            sb.run("install.sh")
            self.assertEqual(os.readlink(bin_path(sb)), theirs)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(os.readlink(bin_path(sb)), theirs)

    def test_a_persons_own_antler_survives_uninstall(self):
        with Sandbox() as sb:
            own_binary(sb)
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(bin_path(sb)), "#!/bin/sh\necho mine\n")

    def test_a_link_into_this_checkout_is_replaced_and_removed(self):
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(bin_path(sb)))
            os.symlink(os.path.join(sb.src, "bin", "antler"), bin_path(sb))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(os.readlink(bin_path(sb)), os.path.join(sb.src, "bin", "antler"))
            # Linked again, not passed over as somebody else's.
            self.assertEqual([l for l in lines(r.stdout, "skipped") if bin_path(sb) in l], [])
            self.assertEqual(len([l for l in lines(r.stdout, "linked") if bin_path(sb) in l]), 1)
            sb.run("install.sh", "--uninstall")
            self.assertFalse(os.path.lexists(bin_path(sb)))

    def test_a_dangling_link_is_replaced(self):
        # A link into a worktree since removed: doctor.sh says to run
        # install.sh, and nothing is lost by replacing a link to nothing.
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(bin_path(sb)))
            os.symlink(os.path.join(sb.tmp, "removed-worktree", "bin", "antler"), bin_path(sb))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(os.readlink(bin_path(sb)), os.path.join(sb.src, "bin", "antler"))

    def test_a_copy_an_install_made_is_updated_by_the_next(self):
        with Sandbox() as sb:
            sb.run("install.sh", "--copy")
            self.assertFalse(os.path.islink(bin_path(sb)))
            sb._write(os.path.join(sb.src, "bin", "antler"), "#!/bin/sh\necho rebuilt\n")
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(bin_path(sb)), "#!/bin/sh\necho rebuilt\n")

    def test_a_link_an_install_from_another_checkout_made_is_repointed(self):
        with Sandbox() as sb:
            other = os.path.join(sb.tmp, "other-checkout", "bin", "antler")
            os.makedirs(os.path.dirname(other))
            sb._write(other, "#!/bin/sh\n")
            os.makedirs(os.path.dirname(bin_path(sb)))
            os.symlink(other, bin_path(sb))
            os.makedirs(os.path.dirname(record(sb)))
            with open(record(sb), "w") as f:
                f.write("tool\t%s\n" % bin_path(sb))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(os.readlink(bin_path(sb)), os.path.join(sb.src, "bin", "antler"))

    def test_uninstall_removes_a_recorded_copy_when_the_checkout_has_no_build(self):
        with Sandbox() as sb:
            sb.run("install.sh", "--copy")
            os.remove(os.path.join(sb.src, "bin", "antler"))
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(bin_path(sb)))

    def test_dry_run_records_nothing(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(record(sb)))


def guard_path(sb):
    return os.path.join(sb.home, ".claude", "hooks", "antler-write-guard")


def zsh_completion(sb):
    return os.path.join(sb.home, "comp", "zsh", "_antler")


MINE_TEXT = "#!/bin/sh\necho mine\n"


class HooksAndCompletionsAreReplacedOnlyWhenTheyAreAntlers(unittest.TestCase):
    """Phase 5 review M1: the hooks and the completions were replaced and
    removed by name, so somebody's own file at antler-write-guard or _antler
    went with `ln -sfn` or --uninstall, and an uninstall from a worktree took
    the main checkout's links. They follow the tools' rule now: the record, or
    a link into this checkout (or a copy identical to its file); anything
    else is said and kept."""

    def plant(self, path, text=MINE_TEXT):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(text)
        return path

    def test_a_persons_own_hook_of_the_same_name_survives_install_and_uninstall(self):
        with Sandbox() as sb:
            mine = self.plant(guard_path(sb))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.islink(mine))
            self.assertEqual(read(mine), MINE_TEXT)
            said = [l for l in lines(r.stdout, "skipped") if mine in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("no record of installing", said[0])
            self.assertNotIn("hook\t%s\t" % mine, read(record(sb)))
            # The closing block does not call somebody's file the guard.
            guard = [l for l in r.stdout.splitlines() if l.strip().startswith("write guard")]
            self.assertEqual(len(guard), 1, r.stdout)
            self.assertIn("NOT installed", guard[0])
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(mine), MINE_TEXT)
            self.assertTrue([l for l in r.stdout.splitlines() if mine in l and "stays" in l], r.stdout)

    def test_a_link_to_somebody_elses_hook_survives(self):
        with Sandbox() as sb:
            theirs = self.plant(os.path.join(sb.tmp, "elsewhere", "guard"))
            os.makedirs(os.path.dirname(guard_path(sb)))
            os.symlink(theirs, guard_path(sb))
            sb.run("install.sh")
            self.assertEqual(os.readlink(guard_path(sb)), theirs)
            sb.run("install.sh", "--uninstall")
            self.assertEqual(os.readlink(guard_path(sb)), theirs)

    def test_a_persons_own_completion_survives_install_and_uninstall(self):
        with Sandbox() as sb:
            mine = self.plant(zsh_completion(sb), "#compdef antler\n# mine\n")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(mine), "#compdef antler\n# mine\n")
            self.assertEqual(len([l for l in lines(r.stdout, "skipped") if mine in l]), 1, r.stdout)
            sb.run("install.sh", "--uninstall")
            self.assertEqual(read(mine), "#compdef antler\n# mine\n")

    def test_what_install_placed_is_recorded_and_goes_with_the_uninstall(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            rec = read(record(sb))
            # Each line says what was placed: here a copy, by its checksum.
            self.assertIn("hook\t%s\tcopy " % guard_path(sb), rec)
            self.assertIn("completion\t%s\tcopy " % zsh_completion(sb), rec)
            # The checkout moves on: the copies are no longer identical to it,
            # and are antler's all the same, by the record.
            with open(os.path.join(sb.src, "hooks", "antler-write-guard"), "a") as f:
                f.write("# changed since\n")
            with open(os.path.join(sb.src, "completions", "antler.zsh"), "a") as f:
                f.write("# changed since\n")
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("# changed since", read(guard_path(sb)))
            self.assertIn("# changed since", read(zsh_completion(sb)))
            with open(os.path.join(sb.src, "hooks", "antler-write-guard"), "a") as f:
                f.write("# and again\n")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(guard_path(sb)))
            self.assertFalse(os.path.lexists(zsh_completion(sb)))

    def test_a_copied_hook_edited_since_is_somebodys_and_stays(self):
        # The record names what was placed, not only where: an edit makes it
        # the person's, as an edited completion always was.
        with Sandbox() as sb:
            self.assertEqual(sb.run("install.sh", "--copy").returncode, 0)
            with open(guard_path(sb), "a") as f:
                f.write("# my change\n")
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("# my change", read(guard_path(sb)))
            sb.run("install.sh", "--uninstall")
            self.assertIn("# my change", read(guard_path(sb)))

    def test_a_hook_replaced_since_its_install_is_said_once_and_keeps_no_record(self):
        # Its line names this run's directory: nothing another install needs.
        with Sandbox() as sb:
            self.assertEqual(sb.run("install.sh").returncode, 0)
            os.remove(guard_path(sb))
            mine = self.plant(guard_path(sb))
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(mine), MINE_TEXT)
            self.assertEqual(len([l for l in r.stdout.splitlines() if mine in l]), 1, r.stdout)
            self.assertFalse(os.path.lexists(record(sb)))

    def test_a_link_into_this_checkout_from_before_the_record_is_still_antlers(self):
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(guard_path(sb)))
            os.symlink(os.path.join(sb.src, "hooks", "antler-write-guard"), guard_path(sb))
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(guard_path(sb)))

    def test_a_recorded_hook_in_another_hooks_dir_stays_and_stays_recorded(self):
        # As a tool's line (I1): a run whose hooks directory is another one's
        # never acts on that one's paths, and the record keeps them for it.
        with Sandbox() as sb:
            other = self.plant(os.path.join(sb.tmp, "real-hooks", "antler-write-guard"))
            os.makedirs(os.path.dirname(record(sb)))
            with open(record(sb), "w") as f:
                f.write("hook\t%s\n" % other)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(other), MINE_TEXT)
            self.assertIn("hook\t%s\n" % other, read(record(sb)))

    def test_help_states_the_rule_for_every_destination(self):
        with Sandbox() as sb:
            out = sb.run("install.sh", "--help").stdout
        rule = " ".join(out.split())
        for dest in ("skill", "tool", "hook", "completion"):
            self.assertIn(dest, rule)
        self.assertIn("install record", rule)
        self.assertNotIn("replaced and removed by name", rule)


class UninstallUndoesWhatInstallDidAndNothingElse(unittest.TestCase):
    def test_it_names_the_credential_commands_that_exist(self):
        with Sandbox() as sb:
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn("setup-tokens.sh --remove", r.stdout)
            self.assertIn("antler auth list", r.stdout)
            self.assertIn("antler auth remove <source>", r.stdout)

    def test_a_plugin_install_disabled_at_user_scope_is_enabled_again(self):
        pid = ORG_PLUGIN_DIR + "@antler"
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {pid: True}}, f)
            sb.run("install.sh")
            self.assertIn(["plugin", "disable", pid, "--scope", "user"], [a for _, a in sb.calls()])
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "enable", pid, "--scope", "user"], [a for _, a in sb.calls()])

    def test_a_plugin_the_person_disabled_is_left_disabled(self):
        pid = ORG_PLUGIN_DIR + "@antler"
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {pid: False}}, f)
            sb.run("install.sh")
            sb.run("install.sh", "--uninstall")
            self.assertNotIn("enable", [a[1] for _, a in sb.calls() if len(a) > 1])

    def test_a_plugin_enabled_again_since_is_not_touched(self):
        pid = ORG_PLUGIN_DIR + "@antler"
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {pid: True}}, f)
            sb.run("install.sh")
            # The person turned it back on themselves after the install.
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {pid: True}}, f)
            sb.run("install.sh", "--uninstall")
            self.assertNotIn(["plugin", "enable", pid, "--scope", "user"], [a for _, a in sb.calls()])

    def test_a_pack_marketplace_install_added_is_removed(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            sb.run("install.sh")
            self.assertIn(["plugin", "marketplace", "add", r0["dir"]], [a for _, a in sb.calls()])
            # What Claude Code's own bookkeeping says after that add.
            sb.set_known_marketplaces({PACK: directory_marketplace(r0["dir"])})
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "marketplace", "remove", PACK], [a for _, a in sb.calls()])

    def test_a_pack_marketplace_registered_before_install_is_left(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            sb.set_known_marketplaces({PACK: directory_marketplace(r0["dir"])})
            sb.run("install.sh")
            sb.run("install.sh", "--uninstall")
            self.assertNotIn(["plugin", "marketplace", "remove", PACK], [a for _, a in sb.calls()])

    def test_a_marketplace_moved_elsewhere_since_is_left(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            sb.run("install.sh")
            sb.set_known_marketplaces({PACK: directory_marketplace(os.path.join(sb.tmp, "elsewhere"))})
            sb.run("install.sh", "--uninstall")
            self.assertNotIn(["plugin", "marketplace", "remove", PACK], [a for _, a in sb.calls()])

    def disabled_then_uninstalled(self, **run):
        pid = ORG_PLUGIN_DIR + "@antler"
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {pid: True}}, f)
            sb.run("install.sh")
            sb.fail = run.pop("fail", "")
            r = sb.run("install.sh", "--uninstall", **run)
            self.assertEqual(r.returncode, 0, r.stderr)
            return r.stdout, os.path.isfile(record(sb)) and read(record(sb))

    def test_an_undo_that_fails_keeps_the_record_for_the_next_uninstall(self):
        out, kept = self.disabled_then_uninstalled(fail="plugin enable")
        self.assertIn("disabled\t" + ORG_PLUGIN_DIR + "@antler", kept or "")
        self.assertIn("kept", out)

    def test_without_claude_the_record_is_kept_for_an_uninstall_with_it(self):
        out, kept = self.disabled_then_uninstalled(claude=False)
        self.assertIn("disabled\t" + ORG_PLUGIN_DIR + "@antler", kept or "")

    def test_a_recorded_path_that_is_a_directory_is_never_removed(self):
        with Sandbox() as sb:
            d = os.path.join(sb.tmp, "not-a-tool")
            os.makedirs(d)
            os.makedirs(os.path.dirname(record(sb)))
            with open(record(sb), "w") as f:
                f.write("tool\t%s\n" % d)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertTrue(os.path.isdir(d))

    def test_the_record_goes_with_the_uninstall(self):
        with Sandbox() as sb:
            sb.run("install.sh")
            self.assertTrue(os.path.isfile(record(sb)))
            sb.run("install.sh", "--uninstall")
            self.assertFalse(os.path.lexists(record(sb)))

    def test_a_dry_run_uninstall_changes_nothing(self):
        with Sandbox() as sb:
            sb.run("install.sh")
            before = sorted(os.listdir(skills_dir(sb)))
            r = sb.run("install.sh", "--uninstall", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(sorted(os.listdir(skills_dir(sb))), before)
            self.assertTrue(os.path.lexists(bin_path(sb)))
            self.assertTrue(os.path.isfile(record(sb)))


class AFileInBinThatIsNotAntlerIsSaid(unittest.TestCase):
    """install.sh links every file in bin/, and the write guard gives any
    program that is not antler no decision. A stray file there -- a build
    from before antler had its name, which nothing hides any more -- would
    so be put on PATH as a program that writes with nobody asked. It is
    still linked (the person may have put it there), and said, by name."""

    def test_a_stray_file_is_linked_and_warned_about(self):
        with Sandbox() as sb:
            stray = os.path.join(sb.src, "bin", "atl")
            sb._write(stray, "#!/bin/sh\necho old\n")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            dest = os.path.join(os.path.dirname(bin_path(sb)), "atl")
            self.assertEqual(os.path.realpath(dest), os.path.realpath(stray))
            said = [l for l in lines(r.stdout, "warning") if "bin/atl" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("is not antler", said[0])
            self.assertIn("no decision", said[0])

    def test_antler_alone_draws_no_warning_and_a_dry_run_says_it_too(self):
        with Sandbox() as sb:
            r = sb.run("install.sh")
            self.assertEqual([l for l in lines(r.stdout, "warning") if "bin/" in l], [], r.stdout)
            sb._write(os.path.join(sb.src, "bin", "atl"), "#!/bin/sh\necho old\n")
            r = sb.run("install.sh", "--dry-run")
            self.assertTrue([l for l in r.stdout.splitlines() if l.startswith("[dry] warning") and "bin/atl" in l],
                            r.stdout)


class UninstallActsOnlyOnARecordedToolOfThisCheckoutInBinDir(unittest.TestCase):
    """I1: the record is read from $XDG_DATA_HOME, which a run that sets the
    six destination overrides and not that one shares with the real install.
    Its tool lines then name the real ~/.local/bin/antler, and --uninstall
    ran rm -f on every one. A line is acted on only when it names a tool this
    checkout ships in the current $BIN_DIR; any other is said, left, and kept
    in the record for the install it belongs to."""

    def plant(self, sb, path, text="precious\n"):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(text)
        return path

    def write_record(self, sb, *paths):
        os.makedirs(os.path.dirname(record(sb)), exist_ok=True)
        with open(record(sb), "w") as f:
            f.write("".join("tool\t%s\n" % p for p in paths))

    def test_a_recorded_path_outside_bin_dir_stays_and_stays_recorded(self):
        with Sandbox() as sb:
            outside = self.plant(sb, os.path.join(sb.tmp, "outside", "antler"))
            self.write_record(sb, outside)
            for args in (("--uninstall", "--dry-run"), ("--uninstall",)):
                with self.subTest(args=args):
                    r = sb.run("install.sh", *args)
                    self.assertEqual(r.returncode, 0, r.stderr)
                    self.assertEqual(read(outside), "precious\n")
                    self.assertEqual([l for l in r.stdout.splitlines() if "removed" in l and outside in l], [], r.stdout)
                    said = [l for l in r.stdout.splitlines() if "skipped" in l and outside in l]
                    self.assertEqual(len(said), 1, r.stdout)
                    self.assertIn("tool\t%s\n" % outside, read(record(sb)))

    def test_a_recorded_name_this_checkout_does_not_ship_stays(self):
        with Sandbox() as sb:
            theirs = self.plant(sb, os.path.join(os.path.dirname(bin_path(sb)), "jq"))
            self.write_record(sb, theirs)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(read(theirs), "precious\n")
            self.assertIn("tool\t%s\n" % theirs, read(record(sb)))

    def test_a_recorded_antler_in_bin_dir_goes_with_the_record_and_atl_stays(self):
        # atl, antler's name before it was antler, is not a tool this
        # checkout ships: a record line naming it is left like any other's.
        with Sandbox() as sb:
            ours = self.plant(sb, bin_path(sb))
            old = self.plant(sb, os.path.join(os.path.dirname(bin_path(sb)), "atl"))
            self.write_record(sb, ours, old)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.lexists(ours))
            self.assertEqual(read(old), "precious\n")
            self.assertIn("tool\t%s\n" % old, read(record(sb)))


class TheInstallersOwnBookkeepingHoldsUp(unittest.TestCase):
    def test_a_manifest_line_that_reads_as_a_grep_option_removes_nothing_else_from_view(self):
        # M2: `grep -qxF "$1"` read a name starting with `-` as an option, and
        # inside the uninstall's read loop grep then ate the rest of the
        # manifest from stdin, so the skills listed after it stayed.
        with Sandbox() as sb:
            sb.run("install.sh")
            for name in ("-r", "retired-skill"):
                os.makedirs(os.path.join(skills_dir(sb), name))
            with open(os.path.join(skills_dir(sb), ".installed-by-antler"), "a") as f:
                f.write("-r\nretired-skill\n")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.exists(os.path.join(skills_dir(sb), "retired-skill")), r.stdout)
            self.assertFalse(os.path.exists(os.path.join(skills_dir(sb), "-r")), r.stdout)

    def test_dropping_a_line_from_the_record_writes_no_fixed_temporary_file(self):
        # M3: unrecord wrote $RECORD.tmp, which two runs at once share; one in
        # the way (here a directory) stopped the line from being dropped.
        from test_install_packs import directory_marketplace
        with Sandbox() as sb:
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            os.makedirs(os.path.dirname(record(sb)))
            with open(record(sb), "w") as f:
                f.write("marketplace\tgone-pack\t%s\n" % gone)
            os.makedirs(record(sb) + ".tmp")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn("marketplace\tgone-pack", read(record(sb)))
            self.assertEqual([n for n in os.listdir(os.path.dirname(record(sb))) if n not in ("install-record", "install-record.tmp")], [])

    def test_copy_over_a_linked_hook_replaces_the_link(self):
        # M4: cp wrote through the link onto the checkout's own file, which cp
        # refuses, and under set -e the install stopped there.
        with Sandbox() as sb:
            self.assertEqual(sb.run("install.sh").returncode, 0)
            hook = os.path.join(sb.home, ".claude", "hooks", "antler-write-guard")
            self.assertTrue(os.path.islink(hook))
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.islink(hook))
            self.assertEqual(read(hook), read(os.path.join(sb.src, "hooks", "antler-write-guard")))

    def test_uninstall_says_which_settings_entry_still_runs_a_removed_hook(self):
        # M1: install.sh never edits settings.json, so a hook wired there by
        # hand outlives its file; the uninstall says which entry runs it.
        with Sandbox() as sb:
            sb.run("install.sh")
            command = "$HOME/.claude/hooks/antler-write-guard"
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
                    {"type": "command", "command": command, "timeout": 10}]}]}}, f)
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            said = [l for l in r.stdout.splitlines() if sb.settings in l and "antler-write-guard" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("PreToolUse", said[0])
            self.assertIn(command, said[0])
            # The approval log is not wired there, so nothing is said of it.
            self.assertEqual([l for l in r.stdout.splitlines() if sb.settings in l and "approval-log" in l], [])


class DoctorSaysWhatInstallLeaves(unittest.TestCase):
    def test_a_skill_named_like_a_grep_option_is_read_from_the_manifest(self):
        # M2: `grep -qxF "$name"` read `-v` as invert-match, so antler's own
        # skill, edited since, was called somebody else's.
        from test_doctor_worktree_links import section
        with Sandbox(real_doctor=True) as sb:
            d = os.path.join(sb.src, "skills", "-v")
            os.makedirs(d)
            with open(os.path.join(d, "SKILL.md"), "w") as f:
                f.write("---\nname: -v\ndescription: a skill named like a flag\n---\n")
            sb.run("install.sh")
            with open(os.path.join(skills_dir(sb), "-v", "SKILL.md"), "a") as f:
                f.write("edited since\n")
            out = section(sb.run("doctor.sh", "--offline").stdout, "Agent skills")
        about = [l for l in out.splitlines() if " -v " in l]
        self.assertTrue(about, out)
        self.assertIn("differs from this checkout", about[0])

    def test_a_persons_skill_of_the_same_name_is_not_sent_back_to_install(self):
        # "./install.sh" alone would be a dead end: it leaves that skill be.
        from test_doctor_worktree_links import section
        with Sandbox(real_doctor=True) as sb:
            own_skill(sb)
            out = section(sb.run("doctor.sh", "--offline").stdout, "Agent skills")
        about = [l for l in out.splitlines() if "antler " in l or l.startswith("        ")]
        self.assertIn("not in antler's skills manifest", out)
        self.assertIn("move it aside", out)
        self.assertNotIn("(skills are copied, not linked)", "\n".join(about[:2]))


if __name__ == "__main__":
    unittest.main()
