package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The ci commands in this file are reads, every one, and nothing here holds a
// client method that could write: they work through ci.CI, which has no
// Sender. The three ci writes, rebuild, run and abort, live in write_ci.go and reach
// the server only through ci.Writer.

const (
	// ciBuildTail is how much of a failing step's log `ci build` shows. It is
	// enough to see why without turning a summary into a log.
	ciBuildTail = 40
	// ciTestsShown caps the failing tests `ci build` lists; the rest are
	// counted, so a broken suite is not a screenful.
	ciTestsShown = 20
	// ciBuildsLimit is how many builds `ci builds` lists, and how many it scans
	// a project for --commit and --key.
	ciBuildsLimit = 20
	// ciPRsScanned is how many open and how many merged pull requests --key asks
	// the code host for. A merged one is only worth having while its job lives.
	ciPRsScanned = 50
)

func ciGroupRegistration() registration {
	return groupRegistration("ci", "read jobs, builds, logs and job parameters from the continuous-integration server, and start, rebuild or stop a build")
}

// ciKeys is every ci command's one positional: a job path or build ref, which
// Env.route sends to the organisation a <source>: prefix names.
func ciKeys() []KeyArg { return []KeyArg{{Index: 0, Role: config.RoleCI}} }

func ciJobsRegistration() registration {
	const help = "list jobs in the profile's folders, or under one job, with their state and last build"
	return registration{
		spec: Spec{
			Name: "jobs",
			Args: []Arg{{Name: "path", Nargs: "?", Help: "a folder, project or repository to list; a path without its prefix is looked for under each of the ci source's folders (jenkins.folders) or repositories (github.repos)"}},
			Keys: ciKeys(),
			Flags: []Flag{
				{Long: "--all", Kind: Bool, Help: "list the server's root rather than the profile's folders"},
				{Long: "--disabled", Kind: Bool, Help: "also show orphaned branch jobs (a branch that no longer exists), which are left out otherwise"},
			},
		},
		help:  help,
		group: "ci",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIJobs) },
	}
}

func ciBuildsRegistration() registration {
	const help = "list recent builds of a job, a branch, a pull request, a commit or a ticket key, newest first"
	return registration{
		spec: Spec{
			Name: "builds",
			Args: []Arg{{Name: "path", Nargs: "?", Help: "a job path; or search with one of --branch, --pr, --commit, --key instead"}},
			Keys: ciKeys(),
			Flags: []Flag{
				{Long: "--branch", Kind: String, Help: "builds of this branch, as git spells it, in each covered repo"},
				{Long: "--pr", Kind: String, Help: "builds of this pull request, in each covered repo"},
				{Long: "--commit", Kind: String, Help: "builds of this commit (a prefix of at least 4 characters) among the newest of each covered repo's two projects"},
				{Long: "--key", Kind: String, Help: "builds for this ticket: branches naming it, and open or recently merged pull requests whose branch does"},
				{Long: "--repo", Kind: StringSlice, Scopes: true, Help: "repo slug; repeatable. Default: remembered repos the ci source joins to builds"},
				{Long: "--limit", Kind: Int, DefInt: ciBuildsLimit, Help: "at most N builds to list; for --commit and --key, also the newest builds read per job (a project is one request, bounded per job)"},
			},
			Mutex: [][]string{{"--branch", "--pr"}, {"--branch", "--commit"}, {"--branch", "--key"},
				{"--pr", "--commit"}, {"--pr", "--key"}, {"--commit", "--key"}},
		},
		help:  help,
		group: "ci",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIBuilds) },
	}
}

func ciBuildRegistration() registration {
	const help = "show a build: result, stages, the failing step's log tail and the failing tests"
	return registration{
		spec: Spec{
			Name: "build",
			Args: []Arg{{Name: "build", Help: "<job path>#<n>, or the job path alone for its last build"}},
			Keys: ciKeys(),
		},
		help:  help,
		group: "ci",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIBuild) },
	}
}

func ciLogRegistration() registration {
	const help = "print a build's log: the failing step's when it failed, else the console"
	return registration{
		spec: Spec{
			Name: "log",
			Args: []Arg{{Name: "build", Help: "<job path>#<n>, or the job path alone for its last build"}},
			Keys: ciKeys(),
			Flags: []Flag{
				{Long: "--step", Kind: String, Help: "the log of one step, by its flow-node id (as ci build prints it)"},
				{Long: "--stage", Kind: String, Help: "the log of one stage, by name"},
				{Long: "--full", Kind: Bool, Help: "the whole console, not a tail (still capped by --max-chars; ignores --tail)"},
				{Long: "--tail", Kind: Int, DefInt: 200, Help: "last N lines"},
			},
			Mutex: [][]string{{"--step", "--stage"}, {"--step", "--full"}, {"--stage", "--full"}},
		},
		help:  help,
		group: "ci",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCILog) },
	}
}

// ---------- addressing ----------

// ciPath is a job path as a person types it. Each segment goes through
// render.Line: a name is server text.
func ciPath(p ci.JobPath) string {
	segs := make([]string, len(p))
	for i, s := range p {
		segs[i] = render.Line(s)
	}
	return strings.Join(segs, "/")
}

// ciNotFound is a typed not-found that says what was asked for and still
// answers errors.Is for the sentinel, so a caller can tell a job from a build
// without reading text.
type ciNotFound struct {
	what string
	err  error
}

func (e *ciNotFound) Error() string { return e.what }
func (e *ciNotFound) Unwrap() error { return e.err }

func ciJobMissing(p ci.JobPath) error {
	return &ciNotFound{what: "no such job " + ciPath(p), err: ci.ErrNoSuchJob}
}

func ciBuildMissing(p ci.JobPath, n int) error {
	what := "no such build of " + ciPath(p)
	if n > 0 {
		what = fmt.Sprintf("no such build %s #%d", ciPath(p), n)
	}
	return &ciNotFound{what: what, err: ci.ErrNoSuchBuild}
}

// walkJob follows segments from base down the job tree, asking the server for
// each one. That is the only way to know where a branch name begins: a
// multibranch project's children are named by the branch, and a branch such as
// feature/KEY-123-x holds the "/" the path is split on. Once a segment names a
// multibranch project, everything after it is one branch segment.
//
// The last job is asked for even when that was a joined branch, so a branch
// that does not exist is a missing job here rather than a missing build later.
func walkJob(ctx context.Context, c ci.CI, base ci.JobPath, rest []string) (ci.JobPath, error) {
	cur := append(ci.JobPath(nil), base...)
	for i, seg := range rest {
		cur = append(cur, seg)
		j, err := c.Job(ctx, cur)
		if err != nil {
			return nil, err
		}
		if j.Kind == "multibranch" && i < len(rest)-1 {
			cur = append(cur, strings.Join(rest[i+1:], "/"))
			if _, err := c.Job(ctx, cur); err != nil {
				return nil, err
			}
			return cur, nil
		}
	}
	return cur, nil
}

// ciBases is the job paths that bound a listing and a short path's lookup on
// the ci source, and the setting they are spelled in, for the words of a
// refusal.
//
// It switches on the source's settings section because the bases bound reads
// on a shared server, and each kind spells them in its own section: Jenkins
// as one-segment folders in jenkins.folders, GitHub as the owner/repo entries
// of github.repos, which the code role on that host already reads. It reads
// configuration only -- no client, no credential, no request.
func (e *Env) ciBases() (bases []ci.JobPath, setting string) {
	switch e.settingSection(config.RoleCI) {
	case "jenkins":
		for _, f := range e.Cfg.Eff.Strings("jenkins", "folders") {
			bases = append(bases, ci.JobPath{f})
		}
		return bases, "jenkins.folders"
	case "github":
		// An entry without an owner names no repository a path can sit under.
		for _, r := range e.Cfg.Eff.Strings("github", "repos") {
			owner, repo, ok := strings.Cut(r, "/")
			if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
				continue
			}
			bases = append(bases, ci.JobPath{owner, repo})
		}
		return bases, "github.repos"
	}
	return nil, ""
}

// ciFullGitHubPath is the fewest segments a GitHub job path names in full:
// owner, repository, workflow.
const ciFullGitHubPath = 3

// resolveJob turns the "/"-split segments of a typed path into a job's path.
//
// A path that starts with one of the ci source's bases (ciBases) is taken from
// the server root. Any other path is looked for under each base, and used
// when exactly one has it; more than one is refused, naming them, because
// guessing which team's job was meant is how a person reads the wrong build.
// A path under none of them is tried from the root, so a folder or repository
// the configuration does not list can still be named in full -- on GitHub as
// owner/repo[/workflow[/branch]], which is a full path for a write too. One
// segment on GitHub is not: its root is an owner named after a workflow,
// which no one types meaning an owner, and "no such job" says more.
//
// forWrite is set by a write's resolution, which on GitHub takes no base the
// repository itself chose (see the guard below).
func (e *Env) resolveJob(ctx context.Context, c ci.CI, raw []string, forWrite bool) (ci.JobPath, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("a job path is needed")
	}
	typed := ci.JobPath(raw)
	bases, setting := e.ciBases()
	github := setting == "github.repos"
	// A cloned repository may not choose where a write lands: jenkins.folders
	// is refused outright in a repository's project file or marker, but
	// github.repos is the code role's setting and may arrive with a clone, so
	// a write expands a short path only when no such layer set it. The
	// effective view cannot say which layer a base came from, so the layers
	// are asked; a full path needs no base and is still taken.
	if forWrite && github && e.Cfg.Resolution.RepositorySettingsCarry("github", "repos") {
		if len(raw) < ciFullGitHubPath {
			return nil, fmt.Errorf("a write takes the full path owner/repo/workflow[/branch] here: " +
				"github.repos comes from this repository's own configuration, which may not choose where a write goes")
		}
		bases = nil
	}
	if !slices.ContainsFunc(bases, func(b ci.JobPath) bool { return len(raw) >= len(b) && slices.Equal(raw[:len(b)], b) }) {
		var matches []ci.JobPath
		for _, b := range bases {
			p, err := walkJob(ctx, c, b, raw)
			switch {
			case errors.Is(err, ci.ErrNoSuchJob):
			case err != nil:
				return nil, err
			default:
				matches = append(matches, p)
			}
		}
		switch len(matches) {
		case 1:
			return matches[0], nil
		case 0:
		default:
			var sb strings.Builder
			fmt.Fprintf(&sb, "%s is under more than one of %s; name one in full:", ciPath(typed), setting)
			for _, m := range matches {
				sb.WriteString("\n  " + ciPath(m))
			}
			return nil, errors.New(sb.String())
		}
		if github && len(raw) < 2 {
			return nil, ciJobMissing(typed)
		}
	}
	p, err := walkJob(ctx, c, nil, raw)
	if errors.Is(err, ci.ErrNoSuchJob) {
		return nil, ciJobMissing(typed)
	}
	return p, err
}

// ciTarget is the CI source, the job and the build number a typed ref names.
// Env.route has already stripped a <source>: prefix and chosen the
// organisation, so env here is the one to ask.
func ciTarget(ctx context.Context, env *Env, arg string) (ci.CI, ci.JobPath, int, error) {
	raw, n, err := ci.ParseRef(arg)
	if err != nil {
		return nil, nil, 0, err
	}
	c, _, err := env.ciFor(config.RoleCI)
	if err != nil {
		return nil, nil, 0, err
	}
	p, err := env.resolveJob(ctx, c, raw, false)
	if err != nil {
		return nil, nil, 0, err
	}
	return c, p, n, nil
}

// ---------- ci jobs ----------

func runCIJobs(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	all, disabled := flags.Bool("all"), flags.Bool("disabled")
	if all && len(args) > 0 {
		return fmt.Errorf("--all lists the server's root; it cannot be combined with a path")
	}
	c, _, err := env.ciFor(config.RoleCI)
	if err != nil {
		return err
	}
	var jobs []ci.Job
	switch {
	case len(args) > 0:
		raw, n, err := ci.ParseRef(args[0])
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("ci jobs lists jobs; %q names a build (try: antler ci build %s)", args[0], args[0])
		}
		p, err := env.resolveJob(ctx, c, raw, false)
		if err != nil {
			return err
		}
		if jobs, err = c.Jobs(ctx, p); err != nil {
			return ciListErr(err, p)
		}
		if len(jobs) == 0 {
			// A leaf job has no children; show it rather than an empty list.
			// A folder with nothing in it -- a repository with no workflows --
			// stays an empty list: shown as a row, it read as a job.
			j, err := c.Job(ctx, p)
			if err != nil {
				return ciListErr(err, p)
			}
			if j.Kind != "folder" {
				jobs = []ci.Job{*j}
			}
		}
	case all:
		if jobs, err = c.Jobs(ctx, nil); err != nil {
			return err
		}
	default:
		bases, setting := env.ciBases()
		if len(bases) == 0 {
			if setting == "github.repos" {
				return fmt.Errorf("no github.repos are configured here, so there is nothing to bound the listing; " +
					"name a repository (antler ci jobs owner/repo)")
			}
			return fmt.Errorf("no jenkins.folders are configured here, so there is nothing to bound the listing; " +
				"name a folder (antler ci jobs <folder>) or pass --all")
		}
		for _, b := range bases {
			js, err := c.Jobs(ctx, b)
			if err != nil {
				return ciListErr(err, b)
			}
			jobs = append(jobs, js...)
		}
	}

	hidden := 0
	if !disabled {
		kept := jobs[:0:0]
		for _, j := range jobs {
			if j.State == ci.StateOrphaned {
				hidden++
				continue
			}
			kept = append(kept, j)
		}
		jobs = kept
	}
	if jobs == nil {
		jobs = []ci.Job{}
	}
	if handled, err := emitModelOrRaw(env, c, jobs); handled {
		return err
	}
	out := env.Stdout
	fmt.Fprintln(out)
	for _, j := range jobs {
		ciJobRow(out, j)
	}
	if len(jobs) == 0 {
		fmt.Fprintln(out, "  (no jobs)")
	}
	if hidden > 0 {
		fmt.Fprintf(out, "\n  %d orphaned branch job(s) left out; --disabled shows them\n", hidden)
	}
	return nil
}

func ciListErr(err error, p ci.JobPath) error {
	if errors.Is(err, ci.ErrNoSuchJob) {
		return ciJobMissing(p)
	}
	return err
}

// ciJobRow prints one `ci jobs` row with the path LAST and never truncated: a
// path is the identifier ci builds and ci build take next, so a cut one cannot
// be copied. The fixed-width columns come first so they stay aligned.
func ciJobRow(out io.Writer, j ci.Job) {
	fmt.Fprintf(out, "  %-9s %-11s %-14s %s\n", j.State, render.Line(j.Kind), ciLast(j.Last), ciPath(j.Path))
}

// ciText prepares CI log text where it is gathered, so the text view, --json
// and MCP all carry it clean: colour and other terminal sequences are removed
// before render.Guard could turn an ESC into U+FFFD. The rest of the control
// characters still reach the Guard. --json-raw stays the server's bytes.
func ciText(s string) string { return ci.StripANSI(s) }

// ciLast is a job's last build in one cell. A running build says so and is
// never given the result of the one before it.
func ciLast(b *ci.Build) string {
	switch {
	case b == nil:
		return "-"
	case b.Running:
		return fmt.Sprintf("running #%d", b.Number)
	case b.Result == "":
		return fmt.Sprintf("no result #%d", b.Number)
	}
	return fmt.Sprintf("%s #%d", render.Line(b.Result), b.Number)
}

// ---------- ci build ----------

// ciStepLog is the tail of one failing step's log, as ci build gathered it.
type ciStepLog struct {
	Stage     string `json:"stage"`
	Step      string `json:"step"`
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Note      string `json:"note,omitempty"`
}

type ciTests struct {
	Shown []ci.TestFailure `json:"shown"`
	Total int              `json:"total"`
}

// ciBuildDetail is what `ci build --json` emits.
type ciBuildDetail struct {
	Build             ci.Build    `json:"build"`
	Stages            []ci.Stage  `json:"stages,omitempty"`
	StagesUnavailable string      `json:"stagesUnavailable,omitempty"`
	StepLogs          []ciStepLog `json:"stepLogs,omitempty"`
	FailedTests       *ciTests    `json:"failedTests,omitempty"`
}

const ciNoStageView = "the server has no pipeline stage view"

func ciStageFailed(s ci.Stage) bool {
	return s.Status == "FAILED" || s.Status == "UNSTABLE" || s.FailedStepID != ""
}

func runCIBuild(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	c, p, n, err := ciTarget(ctx, env, args[0])
	if err != nil {
		return err
	}
	d, err := ciBuildDetailFor(ctx, c, p, n)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, c, d); handled {
		return err
	}
	renderCIBuild(env, p, d)
	return nil
}

// ciBuildDetailFor reads what `ci build` shows of build n of p: the build,
// its stages, and for a failed one the failed steps' logs and failing tests.
// The TUI's CI tab reads a build's detail through it too, so the pane and
// the command cannot disagree about what a build is.
func ciBuildDetailFor(ctx context.Context, c ci.CI, p ci.JobPath, n int) (ciBuildDetail, error) {
	b, err := c.Build(ctx, p, n)
	if err != nil {
		if errors.Is(err, ci.ErrNoSuchBuild) {
			return ciBuildDetail{}, ciBuildMissing(p, n)
		}
		return ciBuildDetail{}, err
	}
	d := ciBuildDetail{Build: *b}
	d.Build.Job = p

	// Stages are asked for by type, and a server without them still gets the
	// header: the result, cause and commit come from the build itself.
	if sr, ok := c.(ci.StageReader); ok {
		stages, err := sr.Stages(ctx, p, b.Number)
		switch {
		case errors.Is(err, ci.ErrNoStageView):
			d.StagesUnavailable = ciNoStageView
		case errors.Is(err, ci.ErrNoSuchBuild):
			return ciBuildDetail{}, ciBuildMissing(p, b.Number)
		case err != nil:
			return ciBuildDetail{}, err
		default:
			d.Stages = stages
		}
	} else {
		d.StagesUnavailable = ciNoStageView
	}

	// A build in progress has no failure to explain yet, and a passing one
	// needs no log: the header and stages are the answer.
	if !b.Running && (b.Result == "failure" || b.Result == "unstable") {
		for _, s := range d.Stages {
			if !ciStageFailed(s) || s.FailedStepID == "" {
				continue
			}
			sl := ciStepLog{Stage: s.Name, Step: s.FailedStepID}
			text, trunc, err := c.(ci.StageReader).StepLog(ctx, p, b.Number, s.FailedStepID, ciBuildTail)
			switch {
			case errors.Is(err, ci.ErrNoSuchStep):
				sl.Note = "the step log is omitted: no such step " + s.FailedStepID
			case err != nil:
				sl.Note = "the step log is unavailable: " + err.Error()
			default:
				sl.Text, sl.Truncated = ciText(text), trunc
			}
			d.StepLogs = append(d.StepLogs, sl)
		}
		if tr, ok := c.(ci.TestReader); ok {
			shown, total, err := tr.FailedTests(ctx, p, b.Number, ciTestsShown)
			switch {
			case errors.Is(err, ci.ErrNoTestReport):
				// No JUnit report is a build that publishes none, not a fault.
			case err != nil:
				return ciBuildDetail{}, err
			case total > 0:
				d.FailedTests = &ciTests{Shown: shown, Total: total}
			}
		}
	}

	return d, nil
}

func ciWhen(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

func ciDur(d time.Duration) string { return d.Round(time.Second).String() }

func renderCIBuild(env *Env, p ci.JobPath, d ciBuildDetail) {
	writeCIBuild(env.Stdout, p, d)
}

// writeCIBuild is `ci build`'s text for d, written to out: to stdout by the
// command, and to a buffer for the TUI's CI pane, which shows exactly this.
func writeCIBuild(out io.Writer, p ci.JobPath, d ciBuildDetail) {
	b := d.Build
	status := b.Result
	switch {
	case b.Running:
		status = "running"
	case status == "":
		status = "no result"
	}
	fmt.Fprintf(out, "\n%s #%d  %s\n", ciPath(p), b.Number, render.Line(status))
	if b.Running {
		fmt.Fprintf(out, "  started=%s\n", ciWhen(b.Started))
	} else {
		fmt.Fprintf(out, "  started=%s  duration=%s\n", ciWhen(b.Started), ciDur(b.Duration))
	}
	if b.Cause != "" {
		fmt.Fprintf(out, "  cause=%s\n", render.Line(b.Cause))
	}
	if b.Commit != "" {
		fmt.Fprintf(out, "  commit=%s\n", render.Line(b.Commit))
	}
	if b.PR != "" {
		fmt.Fprintf(out, "  pr=%s\n", render.Line(b.PR))
	}
	if b.Branch != "" {
		fmt.Fprintf(out, "  branch=%s\n", render.Line(b.Branch))
	}
	if b.URL != "" {
		fmt.Fprintf(out, "  url=%s\n", render.Line(b.URL))
	}

	if d.StagesUnavailable != "" {
		fmt.Fprintf(out, "\nstages unavailable: %s\n", d.StagesUnavailable)
	} else if len(d.Stages) > 0 {
		fmt.Fprintln(out, "\nstages:")
		for _, s := range d.Stages {
			fmt.Fprintf(out, "  %-12s %-32s %s\n", render.Line(s.Status), render.Trunc(render.Line(s.Name), 32), ciDur(s.Duration))
		}
	}

	for _, s := range d.Stages {
		if !ciStageFailed(s) {
			continue
		}
		fmt.Fprintf(out, "\nfailed stage: %s\n", render.Line(s.Name))
		if s.Error != "" {
			fmt.Fprintf(out, "  error: %s\n", render.Trunc(render.Line(s.Error), 300))
		}
		for _, sl := range d.StepLogs {
			if sl.Stage != s.Name || sl.Step != s.FailedStepID {
				continue
			}
			if sl.Note != "" {
				fmt.Fprintf(out, "  (%s)\n", render.Line(sl.Note))
				continue
			}
			if sl.Truncated {
				fmt.Fprintf(out, "  --- last %d lines of step %s ---\n", ciBuildTail, render.Line(sl.Step))
			} else {
				fmt.Fprintf(out, "  --- log of step %s ---\n", render.Line(sl.Step))
			}
			for _, line := range strings.Split(strings.TrimRight(sl.Text, "\n"), "\n") {
				fmt.Fprintf(out, "    %s\n", line)
			}
		}
	}

	if t := d.FailedTests; t != nil {
		fmt.Fprintf(out, "\nfailing tests (%d):\n", t.Total)
		for _, f := range t.Shown {
			msg, _, _ := strings.Cut(f.Message, "\n")
			line := fmt.Sprintf("  %s.%s", render.Line(f.Class), render.Line(f.Name))
			if msg != "" {
				line += "  " + render.Trunc(render.Line(msg), 160)
			}
			fmt.Fprintln(out, line)
		}
		if rest := t.Total - len(t.Shown); rest > 0 {
			fmt.Fprintf(out, "  ... and %d more\n", rest)
		}
	}
}

// ---------- ci log ----------

// ciLogDoc is what `ci log --json` emits.
type ciLogDoc struct {
	Job       ci.JobPath `json:"job"`
	Number    int        `json:"number"`
	Source    string     `json:"source"` // console|step|stage
	Step      string     `json:"step,omitempty"`
	Stage     string     `json:"stage,omitempty"`
	Text      string     `json:"text"`
	Truncated bool       `json:"truncated"`
}

func runCILog(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	c, p, n, err := ciTarget(ctx, env, args[0])
	if err != nil {
		return err
	}
	tail := flags.Int("tail")
	if flags.Bool("full") {
		tail = 0
	} else if tail <= 0 {
		return fmt.Errorf("--tail must be a positive number of lines (use --full for everything)")
	}
	b, err := c.Build(ctx, p, n)
	if err != nil {
		if errors.Is(err, ci.ErrNoSuchBuild) {
			return ciBuildMissing(p, n)
		}
		return err
	}
	doc := ciLogDoc{Job: p, Number: b.Number, Source: "console"}

	stepOf := func() (ci.StageReader, error) {
		sr, ok := c.(ci.StageReader)
		if !ok {
			return nil, fmt.Errorf("this CI source cannot read one step's or stage's log; use the console (--full)")
		}
		return sr, nil
	}
	stepLog := func(sr ci.StageReader, id string) error {
		text, trunc, err := sr.StepLog(ctx, p, b.Number, id, tail)
		if errors.Is(err, ci.ErrNoSuchStep) {
			return fmt.Errorf("build %s #%d has no step %s: %w", ciPath(p), b.Number, render.Line(id), err)
		}
		doc.Text, doc.Truncated = ciText(text), trunc
		return err
	}

	switch {
	case flags.String("step") != "":
		sr, err := stepOf()
		if err != nil {
			return err
		}
		doc.Source, doc.Step = "step", flags.String("step")
		err = stepLog(sr, doc.Step)
		if err != nil {
			return err
		}
	case flags.String("stage") != "":
		sr, err := stepOf()
		if err != nil {
			return err
		}
		stages, err := sr.Stages(ctx, p, b.Number)
		if errors.Is(err, ci.ErrNoStageView) {
			return fmt.Errorf("stages unavailable: %s", ciNoStageView)
		}
		if err != nil {
			return err
		}
		want := flags.String("stage")
		var found *ci.Stage
		names := make([]string, 0, len(stages))
		for i, s := range stages {
			names = append(names, render.Line(s.Name))
			if found == nil && strings.EqualFold(s.Name, want) {
				found = &stages[i]
			}
		}
		if found == nil {
			return fmt.Errorf("build %s #%d has no stage %q; its stages are: %s", ciPath(p), b.Number, render.Line(want), strings.Join(names, ", "))
		}
		// The stage's own node holds the log of every step in it.
		doc.Source, doc.Stage, doc.Step = "stage", found.Name, found.ID
		if err := stepLog(sr, found.ID); err != nil {
			return err
		}
	default:
		done := false
		if !flags.Bool("full") && !b.Running && (b.Result == "failure" || b.Result == "unstable") {
			if sr, ok := c.(ci.StageReader); ok {
				if stages, err := sr.Stages(ctx, p, b.Number); err == nil {
					for _, s := range stages {
						if s.FailedStepID == "" {
							continue
						}
						if err := stepLog(sr, s.FailedStepID); err == nil {
							doc.Source, doc.Stage, doc.Step, done = "step", s.Name, s.FailedStepID, true
						}
						break
					}
				}
			}
		}
		if !done {
			text, trunc, err := c.Console(ctx, p, b.Number, tail)
			if err != nil {
				if errors.Is(err, ci.ErrNoSuchBuild) {
					return ciBuildMissing(p, b.Number)
				}
				return err
			}
			doc.Text, doc.Truncated = ciText(text), trunc
		}
	}

	if handled, err := emitModelOrRaw(env, c, doc); handled {
		return err
	}
	// Where the text came from goes to stderr, so stdout is the log alone.
	what := "console"
	if doc.Source != "console" {
		what = fmt.Sprintf("step %s", render.Line(doc.Step))
		if doc.Stage != "" {
			what += fmt.Sprintf(" of stage %s", render.Line(doc.Stage))
		}
	}
	fmt.Fprintf(env.Stderr, "[%s #%d: %s", ciPath(p), b.Number, what)
	switch {
	case doc.Truncated && tail > 0:
		fmt.Fprintf(env.Stderr, ", last %d lines; --tail or --full for more", tail)
	case doc.Truncated:
		fmt.Fprintf(env.Stderr, ", cut at %s; the log continues on the server", ciLogCapText)
	}
	fmt.Fprintln(env.Stderr, "]")
	if strings.TrimSpace(doc.Text) == "" && b.Running {
		// GitHub serves a job's log only once the job has finished (measured):
		// an empty log of a running build is that, not a build that printed
		// nothing, and silence read as the latter.
		fmt.Fprintf(env.Stderr, "[the build is still running, and the server has no log for it yet; try again when it finishes (antler ci build %s#%d)]\n",
			ciPath(p), b.Number)
	}
	// A tail is the part of the log somebody asked for, and the error is at
	// its end, so --max-chars does not cut it. Only --full is capped, and the
	// cap keeps the end for the same reason.
	text := doc.Text
	if flags.Bool("full") {
		text = ciKeepEnd(text, env.Opts.MaxChars)
	}
	fmt.Fprint(env.Stdout, text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Fprintln(env.Stdout)
	}
	if doc.Truncated && tail <= 0 {
		// On stdout, where the log is, because what was read stopped
		// mid-log: read as the end, the failure further on is never looked
		// for. ci.LogCap stopped it (P2-A) -- the console's, or on GitHub one
		// job's, so the words hold for either.
		fmt.Fprintf(env.Stdout, "[... the log continues past the %s antler reads of it, so this is not all of it]\n", ciLogCapText)
	}
	return nil
}

// ciLogCapText is ci.LogCap as the person reads it.
var ciLogCapText = fmt.Sprintf("%d MiB", ci.LogCap>>20)

// ciKeepEnd caps s at n characters from the end, saying what was cut from the
// top. render.Trunc keeps the head, which for a log drops the failure.
func ciKeepEnd(s string, n int) string {
	rs := []rune(s)
	if n <= 0 || len(rs) <= n {
		return s
	}
	return fmt.Sprintf("[... %d chars cut from the top; --max-chars 0 for all]\n", len(rs)-n) + string(rs[len(rs)-n:])
}

// ---------- ci builds ----------

// ciCoveredRepos is the repositories a search looks in: --repo if given,
// otherwise the ones the code role would use here (the remembered repos, as
// `antler pr list` takes them) that the ci source joins to a job. Never the
// whole folder: a listing that quietly covered every repo would be a search
// nobody asked for, on a server the whole company shares.
//
// join answers from configuration (Env.ciJoin), so this costs no request.
func (e *Env) ciCoveredRepos(join ci.RepoBuilds, flags flagLookup) ([]string, error) {
	if given := flags.Strings("repo"); len(given) > 0 {
		for _, r := range given {
			if _, err := join.Join(r); err != nil {
				return nil, err
			}
		}
		return given, nil
	}
	var out []string
	for _, r := range e.Cfg.Eff.Strings(e.settingSection(config.RoleCode), "repos") {
		if _, err := join.Join(r); err == nil && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no repository here is joined to the ci source; pass --repo")
	}
	return out, nil
}

var ciShaRe = regexp.MustCompile(`^[0-9a-fA-F]{4,40}$`)

// ciKeyRe matches key where the characters around it are not part of a longer
// word, so KEY-1 is in feature/KEY-1-x and not in feature/KEY-12-y or XKEY-1.
func ciKeyRe(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])` + regexp.QuoteMeta(key) + `($|[^A-Za-z0-9])`)
}

// ciStatus is a build's state in one word; a running build is never given a result.
func ciStatus(b ci.Build) string {
	switch {
	case b.Running:
		return "running"
	case b.Result == "":
		return "no result"
	}
	return render.Line(b.Result)
}

func ciSortNewest(bs []ci.Build) {
	sort.SliceStable(bs, func(i, j int) bool { return bs[i].Started.After(bs[j].Started) })
}

// ciBuildCells is the four cells `ci builds` prints for b beside its number:
// its state, its start, its commit cut to eight characters, and its job. The
// TUI's CI tab draws the same cells, so a row there reads as the command's.
func ciBuildCells(b ci.Build) (status, when, commit, job string) {
	sha := b.Commit
	if len(sha) > 8 {
		sha = sha[:8]
	}
	return ciStatus(b), ciWhen(b.Started), render.Line(sha), ciPath(b.Job)
}

// ciReposRecent is the recent builds of every covered repo's branches and
// then its pull requests, at most perJob builds of each branch or pull
// request, read at the bounded cost RepoBuilds promises (on Jenkins one
// request a project). A repo the server lacks one half of is skipped there:
// in a listing that covers several, that is not an error.
func ciReposRecent(ctx context.Context, rb ci.RepoBuilds, repos []string, perJob int) ([]ci.Build, error) {
	var out []ci.Build
	for _, repo := range repos {
		j, err := rb.Join(repo)
		if err != nil {
			continue
		}
		var halves []ciRecentHalf
		if j.Branches {
			halves = append(halves, rb.RecentBranchBuilds)
		}
		if j.PullRequests {
			halves = append(halves, rb.RecentPRBuilds)
		}
		for _, half := range halves {
			bs, err := ciRecentOf(ctx, half, repo, perJob)
			if err != nil {
				return nil, err
			}
			out = append(out, bs...)
		}
	}
	return out, nil
}

// ciRecentHalf is RepoBuilds.RecentBranchBuilds or RecentPRBuilds.
type ciRecentHalf func(ctx context.Context, repo string, perJob int) ([]ci.Build, error)

// ciRecentOf is one half of repo's recent builds. A half the server does not
// have is no builds rather than an error: in a listing that covers several
// repositories, a repo without one of its jobs is not a fault.
func ciRecentOf(ctx context.Context, half ciRecentHalf, repo string, perJob int) ([]ci.Build, error) {
	bs, err := half(ctx, repo, perJob)
	if errors.Is(err, ci.ErrNoSuchJob) {
		return nil, nil
	}
	return bs, err
}

// ciRecentBuilds is the newest limit builds across the covered repos: what
// the TUI's CI tab lists. It READS them the way `ci builds --commit` does --
// the same reads, limit builds of each branch and pull request -- but unlike
// --commit, which keeps every build matching the commit, it truncates the
// merged list to the newest limit: a tab of recent builds wants that many
// rows, not that many per job.
func ciRecentBuilds(ctx context.Context, rb ci.RepoBuilds, repos []string, limit int) ([]ci.Build, error) {
	bs, err := ciReposRecent(ctx, rb, repos, limit)
	if err != nil {
		return nil, err
	}
	ciSortNewest(bs)
	if len(bs) > limit {
		bs = bs[:limit]
	}
	return bs, nil
}

func runCIBuilds(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	branch, pr, commit, key := flags.String("branch"), flags.String("pr"), flags.String("commit"), flags.String("key")
	searches := 0
	for _, s := range []string{branch, pr, commit, key} {
		if s != "" {
			searches++
		}
	}
	switch {
	case len(args) > 0 && searches > 0:
		return fmt.Errorf("give a job path or one of --branch, --pr, --commit, --key, not both")
	case len(args) == 0 && searches == 0:
		return fmt.Errorf("give a job path, or search with one of --branch, --pr, --commit, --key")
	case len(args) > 0 && len(flags.Strings("repo")) > 0:
		return fmt.Errorf("--repo goes with a search; a job path names its job already")
	}
	limit := flags.Int("limit")
	if limit <= 0 {
		return fmt.Errorf("--limit must be a positive number of builds")
	}
	// Everything that can be refused without a request is, first.
	if commit != "" && !ciShaRe.MatchString(commit) {
		return fmt.Errorf("--commit takes at least 4 hex characters of a commit id; %q is not one", render.Line(commit))
	}
	if key != "" && !jiraKeyRe.MatchString(key) {
		return fmt.Errorf("--key looks for a ticket key like PROJ-123 in branch names; %q is not one", render.Line(key))
	}
	var prID int64
	if pr != "" {
		pr = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(pr, "PR-"), "pr-"), "#")
		n, err := strconv.Atoi(pr)
		if err != nil || n <= 0 {
			return fmt.Errorf("--pr takes a pull request number, or PR-<number>; got %q", render.Line(flags.String("pr")))
		}
		prID = int64(n)
	}

	if len(args) > 0 {
		c, _, err := env.ciFor(config.RoleCI)
		if err != nil {
			return err
		}
		raw, n, err := ci.ParseRef(args[0])
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("ci builds lists a job's builds; %q names one build (try: antler ci build %s)", args[0], args[0])
		}
		p, err := env.resolveJob(ctx, c, raw, false)
		if err != nil {
			return err
		}
		builds, err := c.Builds(ctx, p, limit)
		if err != nil {
			return ciListErr(err, p)
		}
		return emitCIBuilds(env, c, builds, limit)
	}

	// Which repositories are searched is the ci source's join, asked from
	// configuration before any credential is read.
	join, err := env.ciJoin()
	if err != nil {
		return err
	}
	repos, err := env.ciCoveredRepos(join, flags)
	if err != nil {
		return err
	}
	c, rb, err := env.ciRepoBuilds()
	if err != nil {
		return err
	}

	var builds []ci.Build
	switch {
	case branch != "" || pr != "":
		// A job a repo does not have is not an error in a search that covers
		// several, and is one when it was named.
		explicit := len(flags.Strings("repo")) == 1
		for _, repo := range repos {
			var bs []ci.Build
			var job ci.JobPath
			var err error
			flag := "--pr"
			if branch != "" {
				flag, job = "--branch", rb.BranchJob(repo, branch)
				bs, err = rb.BranchBuilds(ctx, repo, branch, limit)
			} else {
				job = rb.PRJob(repo, prID)
				bs, err = rb.PRBuilds(ctx, repo, prID, limit)
			}
			switch {
			case errors.Is(err, ci.ErrNotJoined):
				return fmt.Errorf("%s; %s has nowhere to look", err.Error(), flag)
			case errors.Is(err, ci.ErrNoSuchJob):
				if explicit {
					// With no job to name, "no such job" would name an
					// empty path; the server's own error says more.
					if job == nil {
						return err
					}
					return ciListErr(err, job)
				}
				continue
			case errors.Is(err, ci.ErrNoHeadRepository) && !explicit:
				// One repository's pull request whose fork is gone has no
				// builds to tell apart; the other repositories still do.
				continue
			case err != nil:
				return err
			}
			builds = append(builds, bs...)
		}
	case commit != "":
		want := strings.ToLower(commit)
		// Every build read, and only then filtered: the limit below is on
		// the matches, so it must not cut the builds they are found among.
		bs, err := ciReposRecent(ctx, rb, repos, limit)
		if err != nil {
			return err
		}
		for _, b := range bs {
			if strings.HasPrefix(strings.ToLower(b.Commit), want) {
				builds = append(builds, b)
			}
		}
	default:
		if builds, err = env.ciBuildsForKey(ctx, rb, repos, key, limit, flags); err != nil {
			return err
		}
	}
	return emitCIBuilds(env, c, builds, limit)
}

// emitCIBuilds is `ci builds`' output: builds newest first, cut to limit.
func emitCIBuilds(env *Env, c ci.CI, builds []ci.Build, limit int) error {
	ciSortNewest(builds)
	if len(builds) > limit {
		builds = builds[:limit]
	}
	if builds == nil {
		builds = []ci.Build{}
	}
	if handled, err := emitModelOrRaw(env, c, builds); handled {
		return err
	}
	out := env.Stdout
	fmt.Fprintln(out)
	for _, b := range builds {
		status, when, commit, job := ciBuildCells(b)
		fmt.Fprintf(out, "  %-9s #%-5d %-17s %-8s %s\n", status, b.Number, when, commit, job)
	}
	if len(builds) == 0 {
		fmt.Fprintln(out, "  (no builds found)")
	}
	return nil
}

// ciBuildsForKey finds a ticket's builds two ways. Branches of each repo
// whose name holds the key; and the pull requests the code host lists, open
// and recently merged, whose source branch holds it, picked out of the
// repo's recent pull-request builds by ci.RepoBuilds.IsPRBuild. The second
// costs one code-host listing and one CI read a repo. It joins two roles --
// the code host's pull requests and the CI's builds -- so it stays here,
// asking ci.RepoBuilds for the CI half.
func (e *Env) ciBuildsForKey(ctx context.Context, rb ci.RepoBuilds, repos []string, key string, limit int, flags flagLookup) ([]ci.Build, error) {
	re := ciKeyRe(key)
	var builds []ci.Build

	var code forge.Code
	if _, ok := e.Cfg.Resolution.Source(config.RoleCode); ok {
		var err error
		if code, _, err = e.code(config.RoleCode); err != nil {
			return nil, err
		}
	} else {
		fmt.Fprintln(e.Stderr, "antler: this organisation has no code role, so only branches were searched, not pull requests.")
	}

	for _, repo := range repos {
		j, err := rb.Join(repo)
		if err != nil {
			continue
		}
		if j.Branches {
			names, err := rb.Branches(ctx, repo)
			if err != nil && !errors.Is(err, ci.ErrNoSuchJob) {
				return nil, err
			}
			for _, name := range names {
				if !re.MatchString(name) {
					continue
				}
				bs, err := rb.BranchBuilds(ctx, repo, name, limit)
				if err != nil && !errors.Is(err, ci.ErrNoSuchJob) {
					return nil, err
				}
				builds = append(builds, bs...)
			}
		}

		if code == nil || !j.PullRequests {
			continue
		}
		if !strings.Contains(repo, "/") && e.bbProject("") == "" {
			return nil, fmt.Errorf("repo %q needs a project; set one in %s or pass --repo PROJECT/%s", repo, config.Path(), repo)
		}
		ref, err := e.codeRepoRefForRepo(flags, repo)
		if err != nil {
			return nil, err
		}
		var want []int64
		for _, state := range []string{"open", "merged"} {
			list, err := code.PRs(ctx, ref, forge.PRFilter{State: state, Limit: ciPRsScanned})
			if err != nil {
				return nil, err
			}
			for _, p := range list {
				if re.MatchString(p.Source.Display) {
					want = append(want, p.ID)
				}
			}
		}
		if len(want) == 0 {
			continue
		}
		bs, err := rb.RecentPRBuilds(ctx, repo, limit)
		if err != nil && !errors.Is(err, ci.ErrNoSuchJob) {
			return nil, err
		}
		for _, b := range bs {
			if slices.ContainsFunc(want, func(id int64) bool { return rb.IsPRBuild(repo, id, b) }) {
				builds = append(builds, b)
			}
		}
	}
	return builds, nil
}
