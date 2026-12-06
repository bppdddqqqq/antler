package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- pr-comments ----------

func prCommentsRegistration() registration {
	return registration{
		spec: Spec{
			Name: "comments",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(),
				Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: 100, Help: "at most N activities to scan"},
				Flag{Long: "--file", Short: "-f", Kind: String, Help: "only threads anchored to this file"},
				Flag{Long: "--unresolved", Kind: Bool, Help: "hide resolved threads"},
			),
		},
		help:  "comment threads on a pull request",
		group: "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-comments"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "comment threads on a pull request", runPRComments)
		},
	}
}

// walkComments flattens a raw Bitbucket comment node and its nested replies
// into a depth-tagged list. runPRComments no longer needs this -- it reads
// forge.Comment.Replies instead -- but antler log's threadStats (notif.go)
// still walks the raw activities payload directly to decide whether a
// thread has been answered, so this stays.
func walkComments(c map[string]any, depth int, out *[]struct {
	Depth int
	Node  map[string]any
}) {
	*out = append(*out, struct {
		Depth int
		Node  map[string]any
	}{depth, c})
	for _, raw := range list_(c["comments"]) {
		r, _ := raw.(map[string]any)
		walkComments(r, depth+1, out)
	}
}

func runPRComments(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id := args[0]
	asJSON, raw := env.jsonMode()

	project := env.bbProject(flags.String("project"))
	repoName, err := env.bbOneRepo(flags)
	if err != nil {
		return err
	}

	if raw {
		// The escape hatch answers with the server's own payload (filtered
		// to COMMENTED activities, same as the Python implementation's own --json/--json-raw
		// always did before this command carried a model at all), so it goes
		// round the adapter rather than through it.
		return env.emitRawPRComments(ctx, flags, project, repoName, id)
	}

	repo, err := env.codeRepoRefForRepo(flags, repoName)
	if err != nil {
		return err
	}
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	limit := flags.Int("limit")
	comments, bound, known, err := pagedComments(ctx, c, repo, id, limit)
	if err != nil {
		return err
	}

	// Both filters run BEFORE the --json emit. They used to run after it, so
	// --json answered with the unfiltered set and exited 0: a reader asking
	// for one file was handed comments on every file, and a reader asking for
	// unresolved threads was handed resolved ones, with nothing anywhere to
	// say so. Same bug class 2.18.0 fixed for `pr diff --file`. See #86.
	//
	// --json-raw is unaffected and must stay so: it returns above, and it
	// promises the output as it was, which was never filtered.
	wantFile := flags.String("file")
	unresolved := flags.Bool("unresolved")
	// Empty rather than nil, because a listing filtered down to nothing has
	// to marshal as [] and never null -- the reason forge.PullRequest's
	// Reviewers carries no omitempty. An agent's `.[]` errors on null.
	threads := []forge.Comment{}
	for _, cm := range comments {
		if wantFile != "" && (cm.Anchor == nil || cm.Anchor.File != wantFile) {
			continue
		}
		if unresolved && cm.Resolved {
			continue
		}
		threads = append(threads, cm)
	}

	if asJSON {
		doc := prCommentsDoc{Threads: threads}
		if known {
			doc.Truncated = &bound.Truncated
		}
		_, err := render.Emit(env.Stdout, doc, true)
		return err
	}

	out := env.Stdout
	label := ""
	if wantFile != "" {
		label = " on " + wantFile
	}
	// project is empty on a host that has none -- GitHub addresses a repo as
	// owner/name -- and "%s/%s" then rendered a leading slash: "in /owner/repo".
	where := repoName
	if project != "" {
		where = project + "/" + repoName
	}
	fmt.Fprintf(out, "\n%d comment thread(s)%s on PR #%s in %s\n", len(threads), label, id, where)
	// Before the "(none)" line, because "0 unresolved threads" is exactly the
	// answer a cut walk gets wrong.
	if note := bound.CutNote(limit); note != "" {
		fmt.Fprintf(out, "  (%s -- raise -n to read further)\n", note)
	}
	if len(threads) == 0 {
		hint := ""
		if unresolved {
			hint = "; drop --unresolved to see resolved ones"
		}
		fmt.Fprintf(out, "  (none%s)\n", hint)
		return nil
	}

	// general discussion first, then inline anchors grouped by file and line
	sort.SliceStable(threads, func(i, j int) bool {
		pi, pj := anchorFile(threads[i].Anchor), anchorFile(threads[j].Anchor)
		if pi != pj {
			return pi < pj
		}
		return anchorLine(threads[i].Anchor) < anchorLine(threads[j].Anchor)
	})
	for _, t := range threads {
		fmt.Fprintln(out)
		if t.Anchor != nil && t.Anchor.File != "" {
			orphan := ""
			if t.Anchor.Orphaned {
				orphan = "  ORPHANED"
			}
			kind := ""
			if t.Anchor.LineType != "" {
				kind = "  [" + strings.ToUpper(t.Anchor.LineType) + "]"
			}
			// A comment on the FILE has no line, and saying so in words is
			// the point: `path:0` reads as a line number, and the reply
			// hint two lines down invites acting on it (#87).
			where := t.Anchor.File + "  (file comment)"
			if t.Anchor.Line != nil {
				where = fmt.Sprintf("%s:%d", t.Anchor.File, *t.Anchor.Line)
			}
			fmt.Fprintf(out, "  %s%s%s\n", where, kind, orphan)
		} else {
			fmt.Fprintln(out, "  (general comment)")
		}
		printCommentNode(out, env, t, 0)
	}
	fmt.Fprintf(out, "\n  reply with:  antler pr comment %s --reply <commentId> -m \"...\"\n", id)
	return nil
}

// prCommentsDoc is what `pr comments --json` emits.
//
// An object rather than the bare array it was, because an array has no room
// for the one fact a reader cannot recover from it: whether -n stopped the walk
// before the server's last page (D3). Without it a busy pull request's
// `--unresolved` answered with an empty array and read as "nothing open".
// Truncated is named as `pr diff --json` and `ci log --json` name theirs, and
// is absent only for an adapter that cannot say -- never a false it would be
// guessing at.
type prCommentsDoc struct {
	Threads   []forge.Comment `json:"threads"`
	Truncated *bool           `json:"truncated,omitempty"`
}

// pagedComments is the adapter's Comments with where its walk stopped, when it
// is a forge.CommentPager; known is false for one that is not, whose bound is
// then the zero value and claims nothing.
func pagedComments(ctx context.Context, c forge.Code, repo forge.RepoRef, id string, limit int) ([]forge.Comment, forge.Bound, bool, error) {
	if p, ok := c.(forge.CommentPager); ok {
		cs, b, err := p.PagedComments(ctx, repo, id, limit)
		return cs, b, true, err
	}
	cs, err := c.Comments(ctx, repo, id, limit)
	return cs, forge.Bound{}, false, err
}

// anchorFile/anchorLine read a possibly-nil Anchor the same way the old raw
// map walk read a possibly-absent one: a general comment sorts as "" / 0,
// ahead of every anchored thread's real path -- unchanged from before, only
// reading the model's own nil convention instead of a missing map key.
func anchorFile(a *forge.Anchor) string {
	if a == nil {
		return ""
	}
	return a.File
}

// A file-level anchor sorts at 0, the same place a general comment does:
// it is the file's own thread, so it belongs ahead of every line in it.
func anchorLine(a *forge.Anchor) int {
	if a == nil || a.Line == nil {
		return 0
	}
	return *a.Line
}

// printCommentNode prints one comment and recurses into its own Replies,
// reading the model's fields rather than a server's map keys -- the printed
// bytes are unchanged, only where they come from (renderPR's own doc
// comment, internal/cli/bitbucket_pr.go, makes the same point for `pr`).
func printCommentNode(out io.Writer, env *Env, c forge.Comment, depth int) {
	pad := "    " + strings.Repeat("  ", depth)
	var marks []string
	if c.Severity == "blocker" {
		marks = append(marks, "BLOCKER")
	}
	if c.Resolved {
		marks = append(marks, "RESOLVED")
	}
	markText := ""
	if len(marks) > 0 {
		markText = "  [" + strings.Join(marks, ", ") + "]"
	}
	fmt.Fprintf(out, "%s#%d %s  %s%s\n", pad, c.ID, person(c.Author.DisplayName),
		render.TS(prUpdatedMillis(c.Created)), markText)
	body := render.Trunc(c.Text, env.Opts.MaxChars)
	lines := strings.Split(body, "\n")
	if body == "" {
		lines = []string{""}
	}
	for _, line := range lines {
		fmt.Fprintf(out, "%s  %s\n", pad, line)
	}
	for _, r := range c.Replies {
		printCommentNode(out, env, r, depth+1)
	}
}

// emitRawPRComments is `pr-comments`' --json-raw escape hatch: the exact
// fetch and COMMENTED filter this command has always made, going AROUND the
// forge adapter entirely and preserving the server's own key order via
// rawList. The Python implementation's own cmd_pr_comments treated --json and --json-raw
// identically (`emit(acts, a.json or a.json_raw)`), so this reproduces that
// exact old behaviour -- not the model this command's --json means now.
func (e *Env) emitRawPRComments(ctx context.Context, flags flagLookup, project, repo, id string) error {
	c, err := e.bbClient()
	if err != nil {
		return err
	}
	raw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/pull-requests/"+id+"/activities",
		urlValues("limit", fmt.Sprint(flags.Int("limit"))), nil)
	if err != nil {
		return err
	}
	values, err := rawField(raw, "values")
	if err != nil {
		return err
	}
	all, err := decodeRawList(values)
	if err != nil {
		return err
	}
	var commented []int
	for i := range all.Parsed {
		if str(all.at(i)["action"]) == "COMMENTED" {
			commented = append(commented, i)
		}
	}
	acts := all.keep(commented)
	_, err = render.EmitRaw(e.Stdout, acts.marshal(), true)
	return err
}

// ---------- pr-diff ----------

func prDiffRegistration() registration {
	return registration{
		spec: Spec{
			Name: "diff",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(),
				Flag{Long: "--context", Kind: Int, Help: "context lines around each change (default 3 with code, else 0)"},
				Flag{Long: "--file", Short: "-f", Kind: String, Help: "show this file's hunks with anchorable line numbers"},
				Flag{Long: "--full", Short: "-a", Kind: Bool, Help: "show every file's code, not just the summary"},
				Flag{Long: "--max-lines", Kind: Int, DefInt: 1500, Help: "cap on printed diff lines"},
				Flag{Long: "--width", Kind: Int, DefInt: 140, Help: "truncate each code line to this width"},
			),
		},
		help:  "changed files, or the diff with code",
		group: "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-diff"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "changed files, or the diff with code", runPRDiff)
		},
	}
}

// diffPath is the Python implementation's own _diff_path, read off the RAW map --
// emitRawPRDiff's escape hatch stays on the server's own JSON shape rather
// than the model, so it keeps its own copy of this rather than sharing the
// adapter's decodeDiff-internal equivalent.
func diffPath(x map[string]any) string {
	for _, side := range []string{"destination", "source"} {
		if m, ok := x[side].(map[string]any); ok {
			if s := str(m["toString"]); s != "" {
				return s
			}
		}
	}
	return "?"
}

// diffModelMaxBytes bounds the model Diff builds out of a fetched diff.
// The Python implementation has no equivalent -- its --json was always a passthrough of
// whatever Bitbucket sent, capped only by Bitbucket's own truncation and
// JSONRaw's 32MiB read ceiling. Once --json means the built model rather
// than a byte passthrough, an unbounded diff can build an unbounded Go
// value before anything gets a chance to print it, so this exists as a
// second, generous ceiling on top of Bitbucket's own -- big enough that no
// real PR or fixture in this repo comes near it, so it changes nothing
// observable; it exists for the pathological diff that would.
const diffModelMaxBytes = 32 << 20

// diffCounts counts a file's added/removed lines off the model, replacing
// what used to walk the raw segments' "type" field.
func diffCounts(fd forge.FileDiff) (adds, dels int) {
	for _, h := range fd.Hunks {
		for _, ln := range h.Lines {
			switch ln.Type {
			case "added":
				adds++
			case "removed":
				dels++
			}
		}
	}
	return adds, dels
}

// printFileDiff prints one file's hunks with code, and returns how many lines
// it printed so the caller can hold to a budget. Unchanged from before except
// for reading a forge.FileDiff instead of a raw Bitbucket map: the printed
// bytes are the same, only where they come from is different.
func printFileDiff(out io.Writer, p render.Painter, fd forge.FileDiff, width, budget int) int {
	printed := 0
	for _, h := range fd.Hunks {
		if printed >= budget {
			return printed
		}
		fmt.Fprintln(out, p.Paint("  "+h.Header, "cyan"))
		printed++
		for _, ln := range h.Lines {
			if printed >= budget {
				return printed
			}
			sign, colour := " ", ""
			switch ln.Type {
			case "added":
				sign, colour = "+", "green"
			case "removed":
				sign, colour = "-", "red"
			}
			// added/context are numbered on the destination file, removed on
			// the source.
			n := ln.DestLine
			if ln.Type == "removed" {
				n = ln.SourceLine
			}
			row := fmt.Sprintf("  %s %6d  %s", sign, n, render.Trunc(ln.Text, width))
			if colour != "" {
				fmt.Fprintln(out, p.Paint(row, colour))
			} else {
				fmt.Fprintln(out, row)
			}
			printed++
		}
	}
	return printed
}

// diffContextLines is the Python implementation's own context formula, verbatim: an
// explicit --context always wins; otherwise 3 lines of surrounding code for
// --file or a bare --full, 0 for the plain summary (which only needs
// ADDED/REMOVED lines to count, and a narrower request stays further from
// Bitbucket's own truncation budget). runPRDiff and emitRawPRDiff both
// compute the number through this one function rather than each carrying
// their own copy -- two copies is exactly how the model path's `3 if file
// != "" else 0` guess (fixed as Ruling 22 of the task 9 fix round) silently
// diverged from this one in the first place, and this function is what
// stops there being a second copy to drift again.
func diffContextLines(flags flagLookup, wantFile string, full bool) int {
	if flags.Changed("context") {
		return flags.Int("context")
	}
	if wantFile != "" || full {
		return 3
	}
	return 0
}

// printFileNotInDiff prints the "not in the diff, files that are" message
// and returns the error both runPRDiff and emitRawPRDiff die with, so there
// is exactly one place spelling the three lines of text -- not two copies
// that can drift the way diffContextLines above stops the context formula
// from drifting. runPRDiff's copy is graded by TestPRDiffFileFindsAFilePastTheCap
// (its per-file 404 case) and TestPRDiffFileRefusalCallsACutListPartial;
// emitRawPRDiff's --json-raw copy is exercised by nothing that specific
// (every --json-raw fixture's requested file is present), which is exactly
// the asymmetry that let two copies of this diverge unnoticed.
func printFileNotInDiff(out io.Writer, wantFile, id string, available []string, truncated bool) error {
	printNotInDiff(out, wantFile, id, available, truncated)
	if truncated {
		fmt.Fprint(out, "\n  The file may well be in the pull request. No flag lifts the cut.\n")
	}
	return fmt.Errorf("no such file in this diff.")
}

// printNotInDiff opens both refusals of a path a pull request's diff does not
// carry, `pr diff --file`'s and `pr comment --file`'s, and lists what it does.
//
// A list the server cut short is called a part of the diff, never the diff:
// read as the whole, a 601-file pull request's 25 sent a reader looking for a
// file that was in it. The words name no host, because every host's cut reads
// the same here -- a payload budget, a per-file flag, a next page.
func printNotInDiff(out io.Writer, file, id string, available []string, truncated bool) {
	if truncated {
		fmt.Fprintf(out, "\n%s is not in the part of PR #%s's diff the server sent.\n"+
			"The server TRUNCATED the diff; a partial list of the files it did send:\n\n", pyRepr(file), id)
	} else {
		fmt.Fprintf(out, "\n%s is not in the diff of PR #%s. Files that are:\n\n", pyRepr(file), id)
	}
	for _, path := range available {
		fmt.Fprintf(out, "  %s\n", path)
	}
}

// notePRDiffCut says on stderr that the server cut a pull request's diff,
// in every output mode: a --json document on stdout cannot carry a sentence,
// and a program counting the files is the reader a silent cut misleads. d is
// the model, for its "N of M"; nil on the raw path, which has none.
func notePRDiffCut(env *Env, id string, d *forge.Diff) {
	of := ""
	if d != nil && d.TotalFiles > len(d.Files) {
		of = fmt.Sprintf(" (%d of %d files)", len(d.Files), d.TotalFiles)
	}
	fmt.Fprintf(env.Stderr, "antler: PR #%s's diff came back cut short%s, so it does not show every change; "+
		"read one file with:  antler pr diff %s --file <path>\n", id, of, id)
}

// changedFiles is the count a pr diff header leads with: "N of M changed
// files" when the server counted more than the diff holds -- a list GitHub or
// GitLab still had more of where the paged read stopped -- so a cut list is
// never read as the whole, and "N changed files" otherwise.
func changedFiles(d *forge.Diff) string {
	if d.TotalFiles > len(d.Files) {
		return fmt.Sprintf("%d of %d changed files", len(d.Files), d.TotalFiles)
	}
	return fmt.Sprintf("%d changed files", len(d.Files))
}

// rawDiffCut is the adapter's diffCut over the raw payload --json-raw reads:
// the payload's own `truncated`, or any one entry's.
func rawDiffCut(d map[string]any) bool {
	if b, _ := d["truncated"].(bool); b {
		return true
	}
	for _, rawx := range list_(d["diffs"]) {
		x, _ := rawx.(map[string]any)
		if b, _ := x["truncated"].(bool); b {
			return true
		}
	}
	return false
}

func runPRDiff(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id := args[0]
	wantFile := flags.String("file")
	full := flags.Bool("full")
	asJSON, raw := env.jsonMode()

	if raw {
		// The escape hatch answers with the server's own payload, so it goes
		// round the adapter rather than through it.
		return env.emitRawPRDiff(ctx, flags, id, wantFile)
	}

	repo, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}

	context := diffContextLines(flags, wantFile, full)
	d, err := c.Diff(ctx, repo, id, wantFile, context, diffModelMaxBytes)
	var notFound *forge.FileNotInDiffError
	if errors.As(err, &notFound) {
		return printFileNotInDiff(env.Stdout, wantFile, id, notFound.Available, notFound.Truncated)
	}
	if err != nil {
		return err
	}
	// Unnarrowed only: a --file answer that is cut is that one file's, and
	// the way to read one file is the command it already is.
	if wantFile == "" && d.Truncated {
		defer notePRDiffCut(env, id, d)
	}

	if asJSON {
		_, err := render.Emit(env.Stdout, d, true)
		return err
	}

	out, p := env.Stdout, env.painter()
	maxLines := flags.Int("max-lines")
	width := flags.Int("width")

	if wantFile != "" {
		fmt.Fprintf(out, "\nPR #%s  %s\n", id, wantFile)
		fmt.Fprintf(out, "  the number in the gutter is what --line takes; + = ADDED, - = REMOVED, blank = CONTEXT\n\n")
		used := printFileDiff(out, p, d.Files[0], width, maxLines)
		if used >= maxLines {
			fmt.Fprintf(out, "\n  [output capped at %d lines; raise it with --max-lines]\n", maxLines)
		}
		fmt.Fprintf(out, "\n  comment with:  antler pr comment %s --file %s --line <n> --line-type ADDED -m \"...\"\n", id, wantFile)
		return nil
	}

	if full {
		totalA, totalD := 0, 0
		for _, fd := range d.Files {
			a, dd := diffCounts(fd)
			totalA += a
			totalD += dd
		}
		fmt.Fprintf(out, "\nPR #%s: %s, +%d -%d  (context %d)\n", id, changedFiles(d), totalA, totalD, context)
		fmt.Fprintf(out, "  gutter number = line number; + = ADDED, - = REMOVED, blank = CONTEXT\n")
		budget := maxLines
		for i, fd := range d.Files {
			if budget <= 0 {
				fmt.Fprintf(out, "\n  [output capped at %d lines; %d more file(s) not shown. Raise --max-lines, or read one with --file]\n",
					maxLines, len(d.Files)-i)
				break
			}
			if fd.HunksMissing {
				fmt.Fprintf(out, "\n  === %s  (no hunks: past Bitbucket's diff cap; read it with --file) ===\n", fd.Path)
				budget--
				continue
			}
			adds, dels := diffCounts(fd)
			fmt.Fprintf(out, "\n  === %s  (+%d -%d) ===\n", fd.Path, adds, dels)
			budget -= printFileDiff(out, p, fd, width, budget)
		}
		return nil
	}

	trailer := ""
	if d.Truncated {
		trailer = "  (TRUNCATED)"
	}
	fmt.Fprintf(out, "\nPR #%s: %s%s\n\n", id, changedFiles(d), trailer)
	missing := 0
	for _, fd := range d.Files {
		if fd.HunksMissing {
			// Counts of +0 -0 would read as an empty change; the hunks were
			// never sent, so there is nothing to count.
			missing++
			fmt.Fprintf(out, "  %-13s %s\n", "(no hunks)", fd.Path)
			continue
		}
		adds, dels := diffCounts(fd)
		fmt.Fprintf(out, "  +%-5d -%-5d %s\n", adds, dels, fd.Path)
	}
	// The cap is a payload budget, not a row limit, so one large file collapses
	// a small PR too. Past it a file is absent from the response entirely, which
	// is invisible unless it is said out loud: anything counting these files
	// silently under-reports. Where the changes list filled the gap, the list
	// is whole and only the hunks are missing, so the warning says that instead.
	// Only Bitbucket has that list, so only that warning names it: GitHub and
	// GitLab reach the second one, a list still paged where their walk stops.
	if d.Truncated && d.FilesListed {
		fmt.Fprintf(out, "\n  TRUNCATED: Bitbucket capped this payload. Every changed file is listed, but"+
			"\n  %d of them came back with no hunks, and the counts above cover only what was"+
			"\n  sent. Read one in full with --file <path>.\n", missing)
	} else if d.Truncated {
		fmt.Fprint(out, "\n  TRUNCATED: the server cut this diff short, so files are MISSING from the"+
			"\n  list above. No flag lifts it. The full list is:"+
			"\n    git diff --name-only --merge-base origin/<base> <head-sha>\n")
	}
	if len(d.Files) > 0 {
		fmt.Fprintf(out, "\n  with code:  antler pr diff %s --full   |   one file:  antler pr diff %s --file <path>\n", id, id)
	}
	return nil
}

// emitRawPRDiff is `pr-diff`'s --json-raw escape hatch: the exact fetch this
// command has always made (diffContextLines above, shared with the model
// path so the two cannot diverge on it again), going AROUND the forge
// adapter entirely. The Python implementation's cmd_pr_diff makes exactly one request and
// emits exactly that response, so a merged-document reassembly (the
// pattern `pr`, `branches` and `reviewers` use for --json-raw) is not what
// this command needs -- a single passthrough already reproduces it byte for
// byte, --file narrowing included.
func (e *Env) emitRawPRDiff(ctx context.Context, flags flagLookup, id, wantFile string) error {
	project := e.bbProject(flags.String("project"))
	repo, err := e.bbOneRepo(flags)
	if err != nil {
		return err
	}
	c, err := e.bbClient()
	if err != nil {
		return err
	}
	context := diffContextLines(flags, wantFile, flags.Bool("full"))
	var d map[string]any
	raw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/pull-requests/"+id+"/diff",
		urlValues("contextLines", fmt.Sprint(context)), &d)
	if err != nil {
		return err
	}
	diffs := list_(d["diffs"])
	truncated := rawDiffCut(d)
	if wantFile == "" && truncated {
		defer notePRDiffCut(e, id, nil)
	}

	if wantFile != "" {
		matchIdx := -1
		for i, rawx := range diffs {
			x, _ := rawx.(map[string]any)
			if diffPath(x) == wantFile {
				matchIdx = i
				break
			}
		}
		if matchIdx == -1 && truncated {
			// The same per-file fallback the model path makes (#205): the
			// file the capped payload lacks is asked for on its own, and that
			// answer, still the server's own payload, is what is emitted.
			var scoped map[string]any
			scopedRaw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/pull-requests/"+id+"/diff/"+quotePath(wantFile),
				urlValues("contextLines", fmt.Sprint(context)), &scoped)
			if err == nil {
				for i, rawx := range list_(scoped["diffs"]) {
					x, _ := rawx.(map[string]any)
					if diffPath(x) == wantFile {
						narrowed, err := render.SelectArrayField(scopedRaw, "diffs", []int{i})
						if err != nil {
							return err
						}
						_, err = render.EmitRaw(e.Stdout, narrowed, true)
						return err
					}
				}
			}
		}
		if matchIdx == -1 {
			available := make([]string, 0, len(diffs))
			for _, rawx := range diffs {
				x, _ := rawx.(map[string]any)
				available = append(available, diffPath(x))
			}
			return printFileNotInDiff(e.Stdout, wantFile, id, available, truncated)
		}
		narrowed, err := render.SelectArrayField(raw, "diffs", []int{matchIdx})
		if err != nil {
			return err
		}
		raw = narrowed
	}
	_, err = render.EmitRaw(e.Stdout, raw, true)
	return err
}
