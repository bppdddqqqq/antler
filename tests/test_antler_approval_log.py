"""The approval log: one line for every Bash prompt a person answered yes to.

Claude Code says when it is about to ask (PermissionRequest) and, separately,
that the command ran (PostToolUse / PostToolUseFailure) or was refused
(PermissionDenied). Only the pairing of the two proves a person said yes, so
that pairing is what these cases pin. The log is local bookkeeping: it must
never block or fail a tool call, and it must never keep a secret a command line
happened to carry.

It is also off until the person switches it on (`antler config set approvalLog
true`): every approved Bash command, in every project, is more than anybody
should collect by default. Every case but the switch's own runs with it on.
"""
import io
import json
import os
import shutil
import tempfile
import time
import unittest
import unittest.mock as mock

from _load import _load, ROOT

log = _load("antler_approval_log_under_test", os.path.join(ROOT, "hooks", "antler-approval-log"))


def event(name, command="git push origin main", session="s1", agent=None, **extra):
    e = {
        "hook_event_name": name,
        "session_id": session,
        "transcript_path": "/dev/null",
        "cwd": "/work/repo",
        "tool_name": extra.pop("tool_name", "Bash"),
        "tool_input": {"command": command, "description": "push"},
    }
    if agent:
        e["agent_id"] = agent
    if name != "PermissionRequest":
        e["tool_use_id"] = "toolu_1"
    e.update(extra)
    return e


def switch(path, value=True, raw=None):
    """Write a config.json holding approvalLog: value, or the raw text given."""
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(raw if raw is not None else json.dumps({"approvalLog": value}))


class ApprovalLogTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.config = os.path.join(self.tmp.name, "config", "config.json")
        switch(self.config)
        patcher = mock.patch.dict(os.environ, {"XDG_STATE_HOME": self.tmp.name,
                                               "ANTLER_CONFIG": self.config})
        patcher.start()
        self.addCleanup(patcher.stop)

    def send(self, ev):
        out = io.StringIO()
        with mock.patch("sys.stdin", io.StringIO(json.dumps(ev))), mock.patch("sys.stdout", out):
            code = log.main()
        self.assertEqual(code, 0)
        # The log never decides anything: an empty stdout leaves the prompt,
        # and the tool, exactly as the harness would have them.
        self.assertEqual(out.getvalue(), "")

    def entries(self):
        path = os.path.join(self.tmp.name, "antler", "approvals.jsonl")
        if not os.path.exists(path):
            return []
        with open(path) as f:
            return [json.loads(line) for line in f if line.strip()]

    def test_an_asked_command_that_ran_is_logged_as_approved(self):
        self.send(event("PermissionRequest"))
        self.send(event("PostToolUse", tool_response={"stdout": "", "stderr": ""}))
        [e] = self.entries()
        self.assertEqual(e["command"], "git push origin main")
        self.assertEqual(e["outcome"], "ran")
        self.assertEqual(e["cwd"], "/work/repo")
        self.assertEqual(e["session_id"], "s1")
        self.assertIn("asked_at", e)
        self.assertIn("approved_at", e)

    def test_an_approved_command_that_failed_is_still_an_approval(self):
        self.send(event("PermissionRequest"))
        self.send(event("PostToolUseFailure", error="exit 1"))
        [e] = self.entries()
        self.assertEqual(e["outcome"], "failed")

    def test_a_command_that_ran_without_a_prompt_is_not_logged(self):
        # Approved by the guard, a settings rule or the mode: nobody said yes.
        self.send(event("PostToolUse", tool_response={}))
        self.assertEqual(self.entries(), [])

    def test_a_denied_prompt_is_not_logged_and_does_not_linger(self):
        self.send(event("PermissionRequest"))
        self.send(event("PermissionDenied", reason="user said no"))
        # The same command run later without a prompt must not inherit the
        # refused prompt and be logged as approved.
        self.send(event("PostToolUse", tool_response={}))
        self.assertEqual(self.entries(), [])

    def test_prompts_pair_by_session_agent_and_command(self):
        self.send(event("PermissionRequest", command="make deploy", session="s1"))
        self.send(event("PermissionRequest", command="make deploy", session="s2"))
        self.send(event("PostToolUse", command="make deploy", session="s2", tool_response={}))
        self.send(event("PostToolUse", command="make deploy", session="s1", agent="sub", tool_response={}))
        self.assertEqual([e["session_id"] for e in self.entries()], ["s2"])

    def test_two_asks_of_the_same_command_log_twice(self):
        for _ in range(2):
            self.send(event("PermissionRequest"))
        for _ in range(2):
            self.send(event("PostToolUse", tool_response={}))
        self.assertEqual(len(self.entries()), 2)

    def test_other_tools_are_ignored(self):
        self.send(event("PermissionRequest", tool_name="Edit"))
        self.send(event("PostToolUse", tool_name="Edit", tool_response={}))
        self.assertEqual(self.entries(), [])

    def test_a_secret_on_the_command_line_is_never_written(self):
        cmd = ("curl -H 'Authorization: Bearer abc.def' --password hunter2 "
               "https://me:pw123@host.invalid/x TOKEN=s3cr3t api_key=k9 --token=t0k")
        self.send(event("PermissionRequest", command=cmd))
        self.send(event("PostToolUse", command=cmd, tool_response={}))
        [e] = self.entries()
        raw = json.dumps(e)
        for secret in ("abc.def", "hunter2", "pw123", "s3cr3t", "k9", "t0k"):
            self.assertNotIn(secret, raw)
        self.assertIn("curl", e["command"])
        # Nor in the pending file the prompt left behind on the way.
        pending = os.path.join(self.tmp.name, "antler", "approvals-pending")
        for name in os.listdir(pending) if os.path.isdir(pending) else []:
            with open(os.path.join(pending, name)) as f:
                self.assertNotIn("hunter2", f.read())

    def test_the_log_is_private_to_the_user(self):
        self.send(event("PermissionRequest"))
        self.send(event("PostToolUse", tool_response={}))
        path = os.path.join(self.tmp.name, "antler", "approvals.jsonl")
        self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)

    def test_a_stale_prompt_is_forgotten(self):
        self.send(event("PermissionRequest"))
        old = time.time() - 2 * 86400
        pending = os.path.join(self.tmp.name, "antler", "approvals-pending")
        for name in os.listdir(pending):
            os.utime(os.path.join(pending, name), (old, old))
        self.send(event("PostToolUse", tool_response={}))
        self.assertEqual(self.entries(), [])

    def test_bad_input_never_fails_the_tool_call(self):
        for raw in ("", "not json", "[]", json.dumps({"hook_event_name": "PostToolUse"})):
            with mock.patch("sys.stdin", io.StringIO(raw)), mock.patch("sys.stdout", io.StringIO()):
                self.assertEqual(log.main(), 0)

    def test_an_unwritable_state_dir_never_fails_the_tool_call(self):
        blocker = os.path.join(self.tmp.name, "antler")
        with open(blocker, "w") as f:
            f.write("a file where the directory should be")
        self.send(event("PermissionRequest"))
        self.send(event("PostToolUse", tool_response={}))


class TheSwitchTest(ApprovalLogTest):
    """Off unless the person's own config.json says approvalLog: true."""

    def approve_one(self):
        self.send(event("PermissionRequest"))
        self.send(event("PostToolUse", tool_response={}))

    def assertNothingWritten(self):
        state = os.path.join(self.tmp.name, "antler")
        written = os.path.exists(state)
        shutil.rmtree(state, ignore_errors=True)  # so each subtest starts clean
        self.assertFalse(written, "the hook wrote state while switched off")

    def test_with_no_config_it_writes_nothing(self):
        os.remove(self.config)
        self.approve_one()
        self.assertNothingWritten()

    def test_anything_but_true_is_off(self):
        for raw in ('{"approvalLog": false}', '{"approvalLog": "true"}', '{"approvalLog": 1}',
                    '{"approvalLog": null}', '{"approvallog": true}', '{"approvalLog": true',
                    "true", "[]", ""):
            with self.subTest(raw=raw):
                switch(self.config, raw=raw)
                self.approve_one()
                self.assertNothingWritten()

    def test_it_reads_the_file_antler_reads(self):
        # $ANTLER_CONFIG first, set and non-empty; then $XDG_CONFIG_HOME/antler,
        # then ~/.config/antler -- pkg/config's Path(), which config set writes.
        home = os.path.join(self.tmp.name, "home")
        xdg = os.path.join(self.tmp.name, "xdg")
        cases = [
            ({"XDG_CONFIG_HOME": xdg, "HOME": home},
             os.path.join(xdg, "antler", "config.json")),
            # Set but empty, $ANTLER_CONFIG names no file.
            ({"ANTLER_CONFIG": "", "XDG_CONFIG_HOME": xdg, "HOME": home},
             os.path.join(xdg, "antler", "config.json")),
            ({"XDG_CONFIG_HOME": "", "HOME": home},
             os.path.join(home, ".config", "antler", "config.json")),
            ({"ANTLER_CONFIG": os.path.join(self.tmp.name, "named.json"), "HOME": home},
             os.path.join(self.tmp.name, "named.json")),
            # $ATL_CONFIG, the variable's spelling before antler was named,
            # names nothing.
            ({"ATL_CONFIG": os.path.join(self.tmp.name, "old.json"), "XDG_CONFIG_HOME": "", "HOME": home},
             os.path.join(home, ".config", "antler", "config.json")),
        ]
        os.remove(self.config)
        for env, where in cases:
            with self.subTest(where=where):
                switch(where)
                with mock.patch.dict(os.environ, env):
                    if "ANTLER_CONFIG" not in env:
                        os.environ.pop("ANTLER_CONFIG", None)
                    self.approve_one()
                self.assertEqual(len(self.entries()), 1, where)
                os.remove(os.path.join(self.tmp.name, "antler", "approvals.jsonl"))
                os.remove(where)

    def test_an_atl_directory_is_not_antlers_config(self):
        # atl/ was the config directory's name before the tool was antler;
        # antler never reads it, so a switch there switches nothing on.
        xdg = os.path.join(self.tmp.name, "xdg")
        os.remove(self.config)
        switch(os.path.join(xdg, "atl", "config.json"))
        with mock.patch.dict(os.environ, {"XDG_CONFIG_HOME": xdg}):
            os.environ.pop("ANTLER_CONFIG", None)
            self.approve_one()
        self.assertNothingWritten()


class MaskTest(unittest.TestCase):
    """One case per secret shape a reviewer found the log keeping. Each keeps
    the command and the name of what was masked, and drops only the value."""

    def assertMasked(self, command, secret, keeps):
        masked = log.mask(command)
        self.assertNotIn(secret, masked)
        for word in keeps:
            self.assertIn(word, masked)

    def test_curl_user_and_password(self):
        for command in ("curl -u admin:hunter2 https://h.invalid/x",
                        "curl --user admin:hunter2 https://h.invalid/x",
                        "curl --user=admin:hunter2 https://h.invalid/x",
                        "curl -uadmin:hunter2 https://h.invalid/x",
                        "curl -u 'admin:hunter2' https://h.invalid/x"):
            with self.subTest(command=command):
                self.assertMasked(command, "hunter2", ["curl", "admin", "https://h.invalid/x"])

    def test_an_api_key_header(self):
        self.assertMasked('curl -H "X-API-Key: k3yk3y" https://h.invalid', "k3yk3y",
                          ["X-API-Key:", "https://h.invalid"])

    def test_a_private_token_header(self):
        self.assertMasked("curl --header 'PRIVATE-TOKEN: glpat-abc123' https://h.invalid",
                          "glpat-abc123", ["PRIVATE-TOKEN:", "https://h.invalid"])

    def test_mysql_with_the_password_attached_to_p(self):
        for command in ("mysql -u root -phunter2 shop", "mysqldump -phunter2 shop",
                        "mariadb -p'hunter2' shop"):
            with self.subTest(command=command):
                self.assertMasked(command, "hunter2", ["shop", "-p"])

    def test_docker_login_password(self):
        for command in ("docker login -p hunter2 -u me registry.invalid",
                        "docker login --password hunter2 registry.invalid"):
            with self.subTest(command=command):
                self.assertMasked(command, "hunter2", ["docker login", "registry.invalid"])

    def test_sshpass(self):
        for command in ("sshpass -p hunter2 ssh me@h.invalid", "sshpass -phunter2 ssh me@h.invalid"):
            with self.subTest(command=command):
                self.assertMasked(command, "hunter2", ["sshpass", "ssh me@h.invalid"])

    def test_aws_configure_set_a_secret(self):
        self.assertMasked("aws configure set aws_secret_access_key wJalrXUtnFEMI",
                          "wJalrXUtnFEMI", ["aws configure set aws_secret_access_key"])

    def test_an_npm_auth_token(self):
        for command in ("npm config set //registry.npmjs.org/:_authToken npm_abc123",
                        "npm config set //registry.npmjs.org/:_authToken=npm_abc123",
                        "npm config set //registry.npmjs.org/:_auth=bnBtX2FiYzEyMw=="):
            with self.subTest(command=command):
                secret = "bnBtX2FiYzEyMw==" if "_auth=" in command else "npm_abc123"
                self.assertMasked(command, secret, ["npm config set //registry.npmjs.org/:_auth"])

    def test_ordinary_flags_are_left_alone(self):
        # -p and -u mean other things in most programs; only the programs
        # above are read as carrying a secret there.
        for command in ("git push -u origin main", "mkdir -p build/out", "ssh -p 2222 me@h.invalid",
                        "sort -u names.txt", "cp -pR a b", "mysql -P3306 -u root shop"):
            with self.subTest(command=command):
                self.assertEqual(log.mask(command), command)


class RotationTest(ApprovalLogTest):
    """Past ROTATE_BYTES the log becomes approvals.jsonl.1 before the next
    line is appended, replacing an older .1, so it never grows past twice the
    threshold."""

    def test_a_full_log_rotates_and_keeps_one_previous(self):
        path = os.path.join(self.tmp.name, "antler", "approvals.jsonl")
        with mock.patch.object(log, "ROTATE_BYTES", 600):
            for i in range(12):
                self.send(event("PermissionRequest", command="make step%d" % i))
                self.send(event("PostToolUse", command="make step%d" % i, tool_response={}))
                self.assertLessEqual(os.path.getsize(path), 600 + 400)
        self.assertTrue(os.path.exists(path + ".1"))
        self.assertFalse(os.path.exists(path + ".2"))
        with open(path + ".1") as f:
            previous = [json.loads(line)["command"] for line in f]
        current = [e["command"] for e in self.entries()]
        self.assertEqual(current[-1], "make step11")
        # Nothing lost between the two files at the last rotation, and the
        # older one is the one replaced.
        self.assertEqual(previous[-1], "make step%d" % (11 - len(current)))
        self.assertNotIn("make step0", previous)
        self.assertEqual(os.stat(path + ".1").st_mode & 0o777, 0o600)

    def test_the_default_threshold_is_ten_mebibytes(self):
        self.assertEqual(log.ROTATE_BYTES, 10 * 1024 * 1024)


class RegistrationTest(unittest.TestCase):
    def test_the_plugin_runs_the_log_on_every_event_it_pairs(self):
        with open(os.path.join(ROOT, ".claude-plugin", "hooks.json")) as f:
            hooks = json.load(f)["hooks"]
        for name in ("PermissionRequest", "PostToolUse", "PostToolUseFailure", "PermissionDenied"):
            commands = [h["command"] for m in hooks.get(name, []) if m.get("matcher") == "Bash"
                        for h in m["hooks"]]
            self.assertTrue(any("antler-approval-log" in c for c in commands), name)


if __name__ == "__main__":
    unittest.main()
