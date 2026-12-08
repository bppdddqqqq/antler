# Recording the README's Claude walk

The README shows a short GIF of Claude Code using antler: it asks what is on
your plate, reads a pull request, queues a review comment, and you approve it.
It is recorded against an invented project (a bill splitter) in a public
GitHub repository of yours, so nothing real, no host, no ticket and no
colleague, appears in it. `run.sh` cuts Claude Code and antler off from your own
setup (a separate Claude config folder and one demo profile). The setup is done
once and is not recorded; every take then reuses the same tree and the same
login, so the recording holds only the session.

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

5. Install a recorder and make the terminal about 100 by 30:

   ```sh
   brew install asciinema agg
   ```

6. Record a take. Record into a path outside the checkout, so the cast is
   never committed:

   ```sh
   asciinema rec "${TMPDIR:-/tmp}/claude-walk.cast" -c "dev/demo/run.sh --again <TREE>"
   ```

   The four beats: ask Claude a question, for example "What's on my plate?";
   Claude runs `antler status`, opens the pull request's diff and queues a
   review comment on a line; the strip shows `1 waiting`; you type
   `/antler-approve 1` and the card turns to sent. Type the approval yourself;
   nothing else may type an `/antler-*` command.

   Each take posts a real comment on the pull request, which the next take's
   Claude would see: before another take, delete the previous take's comment on
   GitHub.

7. Convert, and aim for under 3 MB:

   ```sh
   mkdir -p docs/media
   agg "${TMPDIR:-/tmp}/claude-walk.cast" docs/media/claude-walk.gif
   ```

8. Check every frame. Extract them and look at each one, and make sure none
   shows a host, a path of yours, an e-mail address, an organisation, a
   credential name, a ticket or another plugin:

   ```sh
   mkdir -p <dir> && ffmpeg -i docs/media/claude-walk.gif <dir>/frame-%04d.png
   ```

To record again later, repeat steps 6 to 8 with the same tree: `seed.sh` is
refused on a repository that is already seeded.
