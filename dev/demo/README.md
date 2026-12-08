# Recording the README's Claude walk

The README shows a short GIF of Claude Code using antler: asked what is on
your plate, it lists your open issues; asked to comment on one, it queues the
comment, and you decide it. Record it against a public repository only, so
nothing private, no host, no ticket and no colleague, appears in it: either an
invented project (a bill splitter) seeded into a new repository of yours
(steps 1 to 8), or a public repository that already has issues of yours, which
needs no seeding (steps 2 and 4 to 8, with that repository in step 4); the
README's current GIF was recorded the second way, against Antler's own issues.
`run.sh` cuts Claude Code and antler off from your own setup (a separate Claude
config folder and one demo profile). The setup is done once and is not
recorded; every take then reuses the same tree and the same login, so the
recording holds only the session.

1. Create an empty public repository on GitHub, for example
   `<you>/antler-demo`, with no README, licence or `.gitignore`: `seed.sh`
   refuses a repository that already has a branch.

2. Build the binary the recording will show:

   ```sh
   ./dev/build-go.sh
   ```

3. Seed the repository: two commits, three issues and a pull request. The
   commits carry your GitHub no-reply identity, not your own git name or
   address. Each antler write asks you to approve it. The credential's name is
   the `credentialKey` that `antler auth list --json` gives for a GitHub source
   bound to `api.github.com` (the plain `antler auth list` leads with the
   source's name, which is not it). `seed.sh --print` shows every step without running any.

   ```sh
   dev/demo/seed.sh <you>/antler-demo <credential>
   ```

   If the seed stops partway (a write declined or failed), the repository is no
   longer empty and `seed.sh` refuses it: delete the repository on GitHub,
   create it again empty, and run `seed.sh` again.

4. Set up the demo tree. This is not recorded. It clones the repository,
   installs the plugin, runs `antler whoami`, and starts Claude Code once:

   ```sh
   dev/demo/run.sh <you>/antler-demo <credential>
   ```

   Log in there, with an account whose name is fine to show (a personal
   account, not an organisation's). Then type `/mcp`: it should list only
   antler's server. If anything else shows, stop and do not record. Exit Claude
   Code; the script prints the command for the takes, with the tree's path
   (a temporary folder; delete it when you are done).

5. Install a recorder:

   ```sh
   brew install asciinema agg
   ```

6. Record a take, into a path outside the checkout so the cast is never
   committed. Put the tree's real path in place of `<TREE>` (step 4 printed
   it). `--window-size` fixes the size the session draws at whatever the
   terminal's own size (some terminals ignore a resize request), and
   `--overwrite` replaces an earlier take:

   ```sh
   asciinema rec --overwrite --window-size 100x30 -i 2 "${TMPDIR:-/tmp}/claude-walk.cast" -c "dev/demo/run.sh --again <TREE>"
   ```

   The beats: ask Claude a question, for example "What's on my plate?";
   Claude runs `antler status` and lists what it found; ask it to comment on
   one item, and it queues the comment; the strip shows `1 waiting`; you
   decide it, `/antler-approve 1` (the card turns to sent) or `/antler-deny 1
   <reason>` (nothing is posted; the README's GIF shows this one). Type the
   decision yourself; nothing else may type an `/antler-*` command.

   An approved take posts a real comment, which the next take's Claude would
   see: before another take, delete it on GitHub.

7. Convert, and aim for under 3 MB. The README's GIF was cut first after
   Claude's last reply, so it does not end on `/exit` and the resume line: a
   cast is one JSON header line and then one event per line, so keeping the
   lines up to that reply is enough. It was converted with:

   ```sh
   mkdir -p docs/media
   agg --speed 1.6 --idle-time-limit 2 --font-size 16 --last-frame-duration 5 \
     "${TMPDIR:-/tmp}/claude-walk.cast" docs/media/claude-walk.gif
   ```

8. Check every frame. Extract them and look at each one, and make sure none
   shows a host, a path of yours, an e-mail address, an organisation, a
   credential name, a ticket or another plugin:

   ```sh
   mkdir -p <dir> && ffmpeg -i docs/media/claude-walk.gif <dir>/frame-%04d.png
   ```

To record again later, repeat steps 6 to 8 with the same tree: `seed.sh` is
refused on a repository that is already seeded.
