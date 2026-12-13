# Releasing antler

The checklist for cutting a release. Pushing a tag `v<x.y.z>` builds and
publishes it (`.github/workflows/release.yml`); everything around that push is
here, in order.

Once the tag is pushed, a mistake is expensive to take back: the release may
already have been downloaded, and the tap's formula installed. That is why
step 5 runs the workflow's own steps locally first, and why the workflow
refuses a tag it cannot stand behind before it builds anything.

Throughout, `X.Y.Z` is the new version.

## 1. Pick the version

A plain `X.Y.Z`. There are no pre-releases: `internal/version.Number` is always
`x.y.z` (`TestTheNumberIsASemver`), and the release workflow publishes only a
tag that is `v` plus that number.

## 2. Bump the version everywhere it is written

`internal/version`'s tests grade every one of these against the others, so a
place missed fails `go test ./internal/version/`:

| File | What to change | Graded by |
|---|---|---|
| `internal/version/version.go` | `const Number` | the source of truth |
| `.claude-plugin/plugin.json` | `"version"` | `TestThePluginVersionIsTheToolchainVersion` |
| every `plugins/org-*/.claude-plugin/plugin.json` | `"version"` | the same test, which globs them |

An organisation's plugin under `plugins/` leaves this tree with the repository
split's overlay; the public tree has none, and nothing to bump there.

## 3. Move the changelog

In `CHANGELOG.md`, put a `## X.Y.Z` heading directly under `## Unreleased`, so
that every entry that was under "Unreleased" is now under it, and leave
`## Unreleased` at the top with nothing under it.

Then read the notes exactly as the release will publish them:

```sh
python3 dev/release-notes.py X.Y.Z
```

A version with no section, an empty one, or two is refused, by this, by the
Python suite (`test_the_current_version_has_notes`) and by the workflow.

## 4. The gate, and the bump commit

The whole suite, from the checkout ([CLAUDE.md](../CLAUDE.md), "Verifying a
change", has the rest):

```sh
test -z "$(gofmt -l .)" && go vet ./... && go test ./...
./dev/check-ios-build.sh
./dev/check-public-tree.sh
./dev/build-go.sh
python3 -m unittest discover -s tests -t tests
python3 dev/tui-walk.py --bin "$PWD/bin/antler"
claude plugin validate . && claude plugin validate .claude-plugin/plugin.json
nix flake check        # where Nix is installed: the package, with the Go suite as its check
```

Commit the bump and the changelog together ("Bump to X.Y.Z and move the
changelog entries under it"), push `master`, and wait for the `go` workflow to
pass on that commit.

## 5. Rehearse the release

The workflow's own steps, run locally into a scratch directory. Nothing here
publishes anything:

```sh
./dev/release-check.sh vX.Y.Z          # prints X.Y.Z, or says why the tag would be refused
out=$(mktemp -d)
for t in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64; do
  ./dev/dist.sh "$t" "$out"
done
./dev/checksums.sh "$out"
python3 dev/gen-formula.py X.Y.Z "$out/SHA256SUMS" -o "$out/antler.rb"
ruby -c "$out/antler.rb"               # if ruby is installed
ls "$out"                              # five archives, SHA256SUMS, antler.rb
```

The five targets are both workflows' matrix; `tests/test_release_workflow.py`
holds `go.yml`'s and `release.yml`'s lists equal.

## 6. Tag, and push the tag

On the commit from step 4:

```sh
git tag -a vX.Y.Z -m "antler X.Y.Z"
git push origin vX.Y.Z
```

The release workflow then:

1. **check** — `dev/release-check.sh` refuses the tag unless it is
   `v<version.Number>` with notes in `CHANGELOG.md`; the tag is refused,
   too, when its commit is not on `master` (push `master` first, step 4);
   then what the `go` workflow's build and public-tree jobs run: `gofmt`,
   `go vet`, the Go suite, the Python suite and `./dev/check-public-tree.sh`;
2. **build** — `dev/dist.sh` builds and packs each of the five targets;
3. **release** — the only job allowed to write to the repository: it writes
   `SHA256SUMS` and `antler.rb`, and publishes the release "antler X.Y.Z" with
   the version's changelog section as its notes and the five archives,
   `SHA256SUMS` and `antler.rb` as its assets;
4. **tap** — commits `antler.rb` to the tap (step 8), when it can.

**release** and **tap** run only in `bppdddqqqq/antler`. In any other
repository — the private one this tree is developed in, or a fork — a tag is
still checked and built, both are skipped, and **check** leaves a notice, "Not
published", saying so. That is what keeps a tag pushed to the wrong remote from
publishing a formula that names a private repository into the public tap. A
fork that means to publish changes the `if:` on both jobs.

If **check** or **build** fails, nothing was published: fix the cause, move the
tag to the fixed commit (`git tag -d vX.Y.Z`, `git push origin
:refs/tags/vX.Y.Z`, then step 6 again). If **release** fails after the release
was created, delete the release on GitHub before re-running the job, since
`gh release create` refuses a tag that already has one.

## 7. Check the published assets

Unauthenticated, in an empty directory, as somebody downloading it would:

```sh
version=X.Y.Z
base=https://github.com/bppdddqqqq/antler/releases/download/v$version
cd "$(mktemp -d)"
curl -fLO "$base/SHA256SUMS"
for f in $(awk '{print $2}' SHA256SUMS); do curl -fLO "$base/$f"; done
sha256sum -c SHA256SUMS                # a Mac without sha256sum: shasum -a 256 -c SHA256SUMS
curl -fLO "$base/antler.rb"
grep -o '[0-9a-f]\{64\}' antler.rb | while read -r h; do
  grep -q "^$h " SHA256SUMS || echo "antler.rb has a hash SHA256SUMS does not: $h"
done                                   # prints nothing when the formula is the release's
```

Every line of `sha256sum -c` should say `OK`. Then unpack the archive for this
machine and run its `antler --version`: it names `X.Y.Z`.

## 8. The Homebrew tap

The tap is the repository `<owner>/homebrew-antler` (Homebrew's naming, which
is what lets `brew install bppdddqqqq/antler/antler` find it), holding the
formula at `Formula/antler.rb`.

**Automatically.** With a `TAP_TOKEN` Actions secret on this repository — a
fine-grained token with *Contents: read and write* on the tap repository and on
nothing else — the workflow's **tap** job commits the release's `antler.rb`
there. Without the secret the release is still complete, and the run carries a
notice, "Homebrew tap not updated". Creating the tap repository and the secret
is done once, before the first release.

**By hand**, when there is no token or the job failed:

```sh
git clone git@github.com:bppdddqqqq/homebrew-antler.git
cd homebrew-antler
mkdir -p Formula
curl -fL -o Formula/antler.rb https://github.com/bppdddqqqq/antler/releases/download/vX.Y.Z/antler.rb
git add Formula/antler.rb
git commit -m "antler X.Y.Z"
git push
```

Either way, then:

```sh
brew update
brew install bppdddqqqq/antler/antler  # or: brew upgrade antler
brew test antler
antler --version                       # antler X.Y.Z (...)
```

## 9. The plugin marketplace entry

The repository is its own Claude Code marketplace
(`.claude-plugin/marketplace.json`, source `./`), and the plugin's version is
the one bumped in step 2, so the release commit is already what the marketplace
serves once it is on `master`. `claude plugin validate` passed in step 4.
People who installed the plugin pick the release up with:

```sh
claude plugin marketplace update antler
claude plugin update antler
```

If the plugin is also listed in a marketplace other than this repository's
own, point that entry at the new tag.

The plugin brings no binary of its own yet (`bin/` is not in the repository):
somebody installing it from a URL needs `antler` on their `PATH` first, by one
of the README's install routes.
