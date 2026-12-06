## What this changes, and why

<!-- One paragraph. Link the issue it closes, if there is one. -->

## The gate

<!-- CONTRIBUTING.md, "The gate". Tick what you ran; say why for anything left. -->

- [ ] `test -z "$(gofmt -l .)"`, `go vet ./...` and `go test ./...`
- [ ] `./dev/check-ios-build.sh`
- [ ] `./dev/build-go.sh` and `./dev/check-public-tree.sh`
- [ ] `python3 -m unittest discover -s tests -t tests`
- [ ] `./install.sh --dry-run` and `./doctor.sh --offline --dev`
- [ ] The terminal browser: `python3 dev/tui-walk.py --bin "$PWD/bin/antler"`, and a look in a real terminal (if anything renders)
- [ ] The plugin: `claude plugin validate .`, `claude plugin validate .claude-plugin/plugin.json` and `claude plugin test .` (if `.claude-plugin/`, `mod/` or `hooks/` changed)
- [ ] A test that fails without this change

## Docs in sync

<!-- CONTRIBUTING.md, "Keeping the docs in sync". -->

- [ ] Every reader's file the behaviour change affects: `docs/antler.md`, `docs/getting-started.md`, `docs/configuration.md`, `docs/antler-tui.md`, `skills/antler/SKILL.md` or the reference it belongs in, `AGENTS.md`, `README.md`
- [ ] A `CHANGELOG.md` entry under "Unreleased" for any `--json`/`--json-raw` shape change, additive ones included
- [ ] Help goldens regenerated and their diff read, if `--help` changed
- [ ] A new write command named in full in the write lists of `skills/antler/SKILL.md` and `AGENTS.md`

## Safety

- [ ] Every write goes through the write gate and takes `--dry-run`
- [ ] No host, project key, repository, login, credential or text from a real server in the code, the tests or this description
