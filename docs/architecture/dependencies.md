# Go module dependencies

Moved out of `CLAUDE.md`. Every module beyond the standard library has a row here with the reason it earned its place; adding one without a row is what this file exists to prevent.

The Go implementation under `cmd/`, `internal/` and `pkg/` is `CGO_ENABLED=0` and gets
its dependencies through the go tool: `go.mod` pins the versions, `go.sum` pins
their hashes, and `vendor/` is gitignored. Committing the library sources put
25,000 lines of third-party code into a review and bought only a first build
with no network -- `go.sum` already gives the integrity, and the module cache
gives the offline build from the second one on.

Every module beyond the standard library is listed here with the reason it
earned its place; adding one without a row is the thing this section exists to
prevent.

`pkg/` takes no third-party module, because a `pkg/` dependency is a dependency
of an app's build; `TestPkgImportsStayInsideTheBoundary` fails on one.

| Module | Why it is not stdlib |
|---|---|
| `github.com/danieljoos/wincred` | Reading a Windows Credential Manager item needs `CredReadW`, which no standard-library or `golang.org/x` package wraps — `cmdkey` can create an item but never reads one back. The alternative was ~60 lines of hand-written `unsafe.Pointer` and a `CREDENTIALW` layout we would own; 493 lines of MIT-licensed, separately tested wrapper is the smaller liability. Pulls `golang.org/x/sys` transitively. |
| `golang.org/x/sys` | Already in the graph as wincred's dependency; now imported directly by `internal/term`. "Is stdin a terminal" cannot be answered by `os.Stat`: a terminal reports `ModeCharDevice` and so does `/dev/null`, so a stat-based check prompts a caller that cannot answer and rail 9 stops refusing. The real test is an ioctl, and x/sys names the per-platform request. Chosen over `golang.org/x/term`, which does the same thing but would be a new module. Also imported by `internal/guard` for `access(2)`: whether a binary on PATH can be run is what Python's `shutil.which` asked, and mode bits cannot say it for the user asking. |
| `github.com/spf13/cobra` | The command tree, its flag parsing, its dispatch, its completion generator **and its help rendering**. Pre-dates this table and was never recorded -- fixed here. `internal/argparse` used to sit on top of it reproducing argparse's column arithmetic, so that cobra supplied the tree and not the rendering; that port is deleted and `internal/cli/usage.go` is a template plus three helper funcs over cobra's own. |
| `github.com/spf13/pflag` | cobra's flag library, and a direct import where a flag needs defining outside a cobra constructor. Pre-existing and unrecorded. |
| `github.com/inconshreveable/mousetrap` | cobra's Windows-only guard for a binary launched by double-click. Indirect, pulled by cobra, never imported here. Pre-existing and unrecorded. |
| `github.com/charmbracelet/bubbletea` | The terminal program loop for `antler tui`. Chosen over `tcell` and `tview` (decision 3 of the Phase 5 design). Its Elm-style update/view split makes "only one thing renders" a property of the framework rather than a discipline the old Python TUI maintained by hand as its rail 2. Declares `go 1.24.0`, which is why the floor moved. |
| `github.com/charmbracelet/lipgloss` | Styling for the above: colours and attributes, which the Python TUI got from curses colour pairs. Same author, versioned together with bubbletea. |
| `github.com/charmbracelet/x/ansi` | Already in the graph through lipgloss; now imported directly by `internal/render` for `Fit`, `Cut` and `Width`. A column has to be measured in terminal cells, not runes (#154), and this is the measure lipgloss lays the frame out with -- a second width function, such as `go-runewidth`'s, could disagree with it about an emoji and put the row one cell out again. |
| `github.com/muesli/termenv` | Already in the graph through lipgloss; now imported directly, by `internal/tui`'s TESTS only, to build a renderer that believes it is on a terminal with `NO_COLOR` set (#128). lipgloss takes termenv's options and has no spelling of its own for them, and that renderer is the only way to see the escapes a style actually draws -- which is how bold turned out to vanish under `NO_COLOR` while every property test said it was set. Production code names none of termenv's types. |
| `gopkg.in/yaml.v3` | `ci run`'s every-input-shown contract on GitHub Actions: a workflow's `workflow_dispatch` inputs exist only in its YAML file, with no endpoint for them, so `internal/ci/githubv3` fetches the file and parses it into `yaml.Node` (literal scalar text, nothing expanded). Two alternatives were refused: sending only the overrides and letting GitHub fill the defaults breaks the contract that every value is shown before it is sent; and a hand-written reader for the `on.workflow_dispatch.inputs` subset would be the riskiest code in the feature, because YAML's quoting, block scalars, flow collections, anchors and `on`'s three spellings are exactly where a wrong default reaches a confirmation. Imported only by `internal/ci/githubv3`, never by `pkg/`. Its one requirement, `gopkg.in/check.v1`, is used only by its own tests. Upstream is archived; `go.yaml.in/yaml/v3` (the YAML organisation's maintained continuation, same API) is what the 2026-11-18 ci-github-actions plan preferred, and this one was taken because it was complete in the module cache and no network fetch was approved -- the swap is an import-path change plus a module fetch a person approves. Added with the network off and `go mod tidy` not run (tidy wants check.v1's zip for yaml.v3's own tests); a later networked `go mod tidy` may add `gopkg.in/check.v1` lines to `go.sum`, which is expected. |
| ~14 further modules, all transitive | bubbletea's own graph: `x/cellbuf`, `x/term`, `colorprofile`, `go-colorful`, `go-runewidth`, `uniseg`, `cancelreader`, `go-localereader`, `go-isatty`, `go-osc52`, `coninput`, `muesli/ansi`, `xo/terminfo`, `golang.org/x/text`. None is imported directly. They are listed as one row deliberately: individually justifying a library's own dependency graph is not a decision this repo gets to make, and pretending otherwise would make the table a formality. What *is* a decision is taking bubbletea at all, which is the row above. |

**One module was evaluated and refused, and the reasoning belongs here so the
next person to notice an official SDK exists finds it rather than re-running the
measurement.** `github.com/modelcontextprotocol/go-sdk` would have supplied the
protocol `antler mcp` speaks. The grand design's D6 set the threshold in advance --
take it if it adds two modules or fewer -- and it adds **eight**:
`jsonschema-go`, `segmentio/asm`, `segmentio/encoding`, `uritemplate/v3`,
`x/oauth2`, `x/sync`, `x/time` and the SDK itself, of which only `x/sys` was
already ours. It was also refused for declaring `go 1.25.0`, above the floor
of the day; the floor has since been raised past that (below), so that half
of the reasoning no longer holds and the module count stands on its own. So
`internal/mcp` hand-rolls JSON-RPC 2.0 over stdio, which is a few hundred lines
and no row in the table above.

Pinned to `go 1.27.0` deliberately. It was `1.24.0` -- bubbletea's declared
floor, and tcell's too -- until CI, which installs the toolchain the directive
names, turned out to format differently from the 1.27 the tree is developed
on: its gofmt aligned map literals another way, so a file clean locally failed
CI's gofmt step. Raising the floor to the developed-on toolchain makes the
two one. `go get` rewrites the `go` directive to the toolchain's own version,
which quietly raises the floor for everyone else, so
`TestGoDirectiveIsPinnedToTheDecidedFloor` fails the build when that happens.
After any `go get`, check `go.mod` and put the directive back.

## Built without Go's encryption

A program on `pkg/` whose platform makes the connections has no use for Go's
TLS, and may have to declare every cipher it ships. An unused one still counts,
and `net/http` links all of them. So `pkg/` reaches HTTP through
`pkg/transport/web`: aliases of `net/http` ordinarily, and under the tag
`antler_carried` a small client that follows redirects and cannot connect.

No `crypto` package survives the tag, hashes included, because `crypto/sha256`
and `crypto/rand` import the ciphers too. `dev/check-ios-build.sh` fails on one
in the tagged build, and compares the small client's redirects with
`net/http`'s, request by request. They differ in one thing: a credential that
left its host never comes back. The `antler` binary is never built with it.
