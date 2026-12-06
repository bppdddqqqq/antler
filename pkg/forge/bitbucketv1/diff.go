package bitbucketv1

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Diff fetches a pull request's diff.
//
// maxBytes <= 0 means no cap, matching the "0 for no cap" convention
// the Python implementation's own api_bytes already uses for --max-bytes; a caller with a
// budget in mind passes a positive one.
//
// contextLines is sent to Bitbucket exactly as given -- computing it from
// --full/--context/file is internal/cli/bitbucket_diff.go's job
// (diffContextLines), because the adapter cannot see either flag and a
// hardcoded guess here (this used to be `3 if file != "" else 0`) silently
// diverged from the Python implementation's own formula for a bare --full and for any
// explicit --context. Fixed as Ruling 22 of the task 9 fix round; see the
// task report for the three-way divergence that guess produced.
//
// Bitbucket caps the whole-PR diff with a payload budget, and past it files
// are simply absent. Two reads make up for it, both only when the server
// says it cut the diff: a --file the capped diff lacks is asked of the
// per-file diff endpoint (#205) when the payload or any entry is flagged,
// and an unnarrowed diff has its file list completed from the paged changes
// endpoint (#206) when the payload itself is. Either failing leaves the
// capped answer standing.
func (a *Adapter) Diff(ctx context.Context, repo forge.RepoRef, id string, file string, contextLines int, maxBytes int64) (*forge.Diff, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("contextLines", strconv.Itoa(contextLines))
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/diff", q, &d); err != nil {
		return nil, err
	}
	// payloadTruncated is the payload's own flag, serverTruncated either it
	// or one entry's (diffCut). Only the first starts the paged changes read
	// below: a flag on one file is not the payload saying files are missing,
	// and that read pages a list. Every other use takes either.
	payloadTruncated := boolOf(d["truncated"])
	serverTruncated := diffCut(d)
	rawDiffs := sliceOf(d["diffs"])

	files, capped := decodeDiffFiles(rawDiffs, file, maxBytes)
	out := &forge.Diff{Files: files, Truncated: serverTruncated || capped}

	if file != "" && len(out.Files) == 0 && serverTruncated {
		// Past Bitbucket's payload budget a file is absent from the whole-PR
		// diff entirely, so on a PR where one large file fills the budget
		// every other file answered "not in this diff" (#205). Ask for the
		// one file instead, as PrepareAnchor does for an anchor. A failure
		// here is not fatal: the capped payload is still the answer, just a
		// worse one, and the refusal below says it may be wrong.
		var scoped map[string]any
		if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/diff/"+quotePath(file), q, &scoped); err == nil {
			if files, capped := decodeDiffFiles(sliceOf(scoped["diffs"]), file, maxBytes); len(files) > 0 {
				// Truncated now describes the one file shown, which is what
				// was asked for, not the whole-PR fetch that missed it.
				out = &forge.Diff{Files: files, Truncated: boolOf(scoped["truncated"]) || capped}
			}
		}
	}

	if file != "" && len(out.Files) == 0 {
		available := make([]string, 0, len(rawDiffs))
		for _, rawx := range rawDiffs {
			available = append(available, diffFilePath(mapOf(rawx)))
		}
		return nil, &forge.FileNotInDiffError{File: file, Available: available, Truncated: serverTruncated}
	}

	if file == "" && (payloadTruncated || capped) {
		// Past the cap the diff carries a subset of the files, and which
		// subset moved between calls (#206). The paged changes list has no
		// budget, so it names every changed path; each one the diff did not
		// carry is added with no hunks and marked as such. A failed read
		// leaves the diff as it was, with FilesListed unset to say so.
		if changed, err := a.changedPaths(ctx, repo, id); err == nil {
			have := make(map[string]bool, len(out.Files))
			for _, fd := range out.Files {
				have[fd.Path] = true
			}
			for _, fd := range changed {
				if !have[fd.Path] {
					out.Files = append(out.Files, fd)
					have[fd.Path] = true
				}
			}
			out.FilesListed = true
		}
	}
	return out, nil
}

// diffCut reports whether Bitbucket says it cut a diff payload short: the
// payload's own `truncated`, or any one entry's. The recorded truncations
// carry the payload's flag; an entry's is the server cutting that file. Read
// with neither, what came back is taken for the whole pull request.
func diffCut(payload map[string]any) bool {
	if boolOf(payload["truncated"]) {
		return true
	}
	for _, raw := range sliceOf(payload["diffs"]) {
		if boolOf(mapOf(raw)["truncated"]) {
			return true
		}
	}
	return false
}

// decodeDiffFiles builds the model's files out of a payload's "diffs",
// narrowed to file when it is non-empty, and stops at maxBytes of line text.
// capped reports that the byte cap, not the input, is what stopped it.
func decodeDiffFiles(rawDiffs []any, file string, maxBytes int64) (files []forge.FileDiff, capped bool) {
	files = []forge.FileDiff{}
	spent := int64(0)

	for _, rawx := range rawDiffs {
		if capped {
			break
		}
		x := mapOf(rawx)
		path := diffFilePath(x)
		if file != "" && path != file {
			continue
		}
		fd := forge.FileDiff{
			Path:    path,
			SrcPath: str(mapOf(x["source"])["toString"]),
			Hunks:   []forge.Hunk{},
		}
		for _, rawh := range sliceOf(x["hunks"]) {
			h := mapOf(rawh)
			hunk := forge.Hunk{
				Header: fmt.Sprintf("@@ -%d,%d +%d,%d @@",
					int64(num(h["sourceLine"])), int64(num(h["sourceSpan"])),
					int64(num(h["destinationLine"])), int64(num(h["destinationSpan"]))),
				Lines: []forge.Line{},
			}
			for _, rawseg := range sliceOf(h["segments"]) {
				seg := mapOf(rawseg)
				lineType := normaliseLineType(str(seg["type"]))
				for _, rawln := range sliceOf(seg["lines"]) {
					// The cap is checked BEFORE a line is added, matching
					// printFileDiff's old budget check -- so what is kept is
					// always a clean prefix, never a line cut mid-text.
					if maxBytes > 0 && spent >= maxBytes {
						capped = true
						break
					}
					ln := mapOf(rawln)
					text := str(ln["line"])
					spent += int64(len(text))
					hunk.Lines = append(hunk.Lines, forge.Line{
						Type:       lineType,
						Text:       text,
						SourceLine: int(num(ln["source"])),
						DestLine:   int(num(ln["destination"])),
					})
				}
				if capped {
					break
				}
			}
			fd.Hunks = append(fd.Hunks, hunk)
			if capped {
				break
			}
		}
		files = append(files, fd)
		if file != "" {
			break
		}
	}
	return files, capped
}

// changesPageSize and changesMaxPages bound the changed-paths read. Twenty
// thousand paths is far past any pull request a diff is read for; reaching it
// fails the read, which leaves the truncated diff unfilled rather than
// claiming a list that stopped short is every changed path.
const (
	changesPageSize = 500
	changesMaxPages = 40
)

// changedPaths is every path a pull request changes, read from the paged
// GET .../pull-requests/{id}/changes, as files with no hunks marked
// HunksMissing. Path is the change's path (the new one for a move, the old
// one for a deletion -- what diffFilePath picks off a diff entry, so the two
// lists key alike); SrcPath is srcPath for a move or copy, empty for an
// addition, and the path itself otherwise, as a diff entry's source reads.
//
// The value shape (path/srcPath as {toString}, type ADD/DELETE/MOVE/COPY/
// MODIFY) is Bitbucket's documented one, not one measured on a server.
func (a *Adapter) changedPaths(ctx context.Context, repo forge.RepoRef, id string) ([]forge.FileDiff, error) {
	// The base is resolved here rather than passed in, so the request's path
	// stays one the conformance inventory can read whole.
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	var out []forge.FileDiff
	start := 0
	for n := 0; ; n++ {
		if n == changesMaxPages {
			return nil, fmt.Errorf("pull request %s changes more than %d paths", id, changesMaxPages*changesPageSize)
		}
		q := url.Values{"limit": {strconv.Itoa(changesPageSize)}}
		if start > 0 {
			q.Set("start", strconv.Itoa(start))
		}
		var page struct {
			Values        []map[string]any `json:"values"`
			IsLastPage    bool             `json:"isLastPage"`
			NextPageStart *int             `json:"nextPageStart"`
		}
		if _, _, err := a.c.JSONRaw(ctx, base+"/pull-requests/"+id+"/changes", q, &page); err != nil {
			return nil, err
		}
		for _, v := range page.Values {
			path := str(mapOf(v["path"])["toString"])
			if path == "" {
				continue
			}
			src := str(mapOf(v["srcPath"])["toString"])
			switch {
			case src != "":
			case str(v["type"]) == "ADD":
			default:
				src = path
			}
			out = append(out, forge.FileDiff{Path: path, SrcPath: src, Hunks: []forge.Hunk{}, HunksMissing: true})
		}
		// A start that does not advance would ask for the same page forever.
		if page.IsLastPage || page.NextPageStart == nil || *page.NextPageStart <= start {
			break
		}
		start = *page.NextPageStart
	}
	return out, nil
}

// diffFilePath is the Python implementation's _diff_path, ported: the destination path when
// there is one, the source path for a file that no longer has a
// destination (a deletion), "?" if somehow neither is set.
func diffFilePath(x map[string]any) string {
	for _, side := range []string{"destination", "source"} {
		if s := str(mapOf(x[side])["toString"]); s != "" {
			return s
		}
	}
	return "?"
}

// normaliseLineType maps Bitbucket's segment type onto the model's.
func normaliseLineType(s string) string {
	switch s {
	case "ADDED":
		return "added"
	case "REMOVED":
		return "removed"
	}
	return "context"
}
