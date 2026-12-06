package gitlabv4

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// diffsPerPage is the page size asked of GitLab's own paginated diffs
// endpoint, and diffPages how many pages one read walks: three thousand
// files. GitLab has no payload-budget truncation the way Bitbucket does; a
// next page is its only way of saying "there is more", which is why
// Truncated below reads the pagination header rather than a body field.
//
// One page used to be all this read, so an anchor or a --file on file 101 was
// refused as not in the diff, and GitLab has no one-file diff endpoint to ask
// instead. A merge request still naming a next page after diffPages is
// reported cut, with GitLab's own count of its files (X-Total) when it sent
// one. Neither the bound nor X-Total on this endpoint has been measured
// against a merge request that large.
const (
	diffsPerPage = 100
	diffPages    = 30
)

// Diff fetches a merge request's diff.
//
// maxBytes <= 0 means no cap, matching the Bitbucket adapter's own
// convention (see its Diff's doc comment) and the Python implementation's "0 for no cap"
// for --max-bytes.
//
// contextLines is accepted and silently ignored: GitLab's diffs endpoint has
// no equivalent knob (unlike Bitbucket's contextLines query parameter,
// there is no way to ask GitLab for a narrower or wider unified diff), the
// same way this adapter already ignores whatever a BranchQuery carries that
// GitLab's own vocabulary has no use for. Whatever context the server put
// in the diff string is what there is.
//
// GitLab's /merge_requests/{iid}/diffs returns one unified-diff string per
// file rather than Bitbucket's pre-split hunks/segments/lines, so parsing
// that string into the same forge.Hunk/forge.Line shape is this adapter's
// own job.
func (a *Adapter) Diff(ctx context.Context, repo forge.RepoRef, id string, file string, contextLines int, maxBytes int64) (*forge.Diff, error) {
	list, more, total, err := a.mrDiffs(ctx, repo, id, file)
	if err != nil {
		return nil, err
	}

	out := &forge.Diff{Files: []forge.FileDiff{}}
	spent := int64(0)
	capped := false

	for _, d := range list {
		if capped {
			break
		}
		path := diffPath(d)
		if file != "" && path != file {
			continue
		}
		hunks, hitCap := forge.ParseUnifiedDiff(str(d["diff"]), maxBytes, &spent)
		out.Files = append(out.Files, forge.FileDiff{
			Path:    path,
			SrcPath: str(d["old_path"]),
			Hunks:   hunks,
		})
		if hitCap {
			capped = true
		}
		if file != "" {
			break
		}
	}
	// A file found is that file whole, whatever the rest of the list did:
	// Truncated then speaks for its hunks alone.
	if file != "" && len(out.Files) > 0 {
		out.Truncated = capped
		return out, nil
	}
	out.Truncated = more || capped

	if file != "" {
		available := make([]string, 0, len(list))
		for _, d := range list {
			available = append(available, diffPath(d))
		}
		return nil, &forge.FileNotInDiffError{File: file, Available: available, Truncated: more}
	}
	// The count a reader says "N of M" with: GitLab's own when it sent one,
	// else the list's length when the list was read to its end and only the
	// byte cap dropped files from it.
	known := total
	if known == 0 && !more {
		known = len(list)
	}
	if out.Truncated && known > len(out.Files) {
		out.TotalFiles = known
	}
	return out, nil
}

// mrDiffs walks a merge request's diffs, a hundred to a page, until GitLab
// names no next page, the walk reaches diffPages, or -- narrowed to file --
// the page holding it has been read. more is whether a next page was still
// named where it stopped, and total GitLab's X-Total, 0 when it sent none.
// The first request is the one this read always made, per_page=100 and no
// page, which the recorded corpora are keyed on.
func (a *Adapter) mrDiffs(ctx context.Context, repo forge.RepoRef, id, file string) (list []map[string]any, more bool, total int, err error) {
	for page := 1; page <= diffPages; page++ {
		q := url.Values{"per_page": {strconv.Itoa(diffsPerPage)}}
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		var batch []map[string]any
		hdr, err := a.c.JSONWithHeaders(ctx, a.base(repo)+"/merge_requests/"+id+"/diffs", q, &batch)
		if err != nil {
			return nil, false, 0, err
		}
		list = append(list, batch...)
		// GitLab answers a truncated page the same way any paginated GitLab
		// list does: a next page exists. There is no per-request "this was
		// cut short" flag to read instead, unlike Bitbucket's own `truncated`.
		more = hdr.Get("X-Next-Page") != ""
		if n, err := strconv.Atoi(hdr.Get("X-Total")); err == nil && n > 0 {
			total = n
		}
		if !more || (file != "" && holdsPath(batch, file)) {
			return list, more, total, nil
		}
	}
	return list, more, total, nil
}

// diffPath is the path a diffs entry is for: the new one, or the old one for
// a deleted file.
func diffPath(d map[string]any) string {
	if p := str(d["new_path"]); p != "" {
		return p
	}
	return str(d["old_path"])
}

func holdsPath(list []map[string]any, name string) bool {
	for _, d := range list {
		if diffPath(d) == name {
			return true
		}
	}
	return false
}
