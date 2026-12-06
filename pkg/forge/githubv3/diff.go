package githubv3

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

type wireFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
	// Patch is a unified diff for THIS FILE ONLY, with its own hunk headers.
	// It is absent for a binary file and for one too large for GitHub to
	// render, which is not the same as an empty diff -- see below.
	Patch string `json:"patch"`
}

// GitHub pages a pull request's files a hundred at most to a page, and lists
// at most 3,000 of them in all, which is thirty such pages: the walk stops
// there too. Past the cap GitHub's list is cut with or without a next page,
// so a list that long is checked against the pull request's own count.
const (
	filesPage  = 100
	filesPages = 30
	filesCap   = filesPage * filesPages
)

// Diff reads a pull request's changes.
//
// GitHub returns one unified patch PER FILE rather than one document for the
// whole pull request, so this walks the files and parses each patch with the
// shared parser. That the format is identical to GitLab's is why the parser
// moved into pkg/forge rather than being copied.
//
// A file with no `patch` is reported with no hunks rather than skipped: a
// binary file and a file GitHub declined to render are both real changes, and
// dropping them would make `antler pr diff --file` say a changed file is not in
// the diff.
//
// Every page of the files is read, up to GitHub's own cap. One page used to
// be all, so an anchor or a --file on file 101 was refused as "not in the
// diff" of a pull request it was in, and pr diff showed a hundred files of
// six hundred. GitHub has no one-file diff to ask instead. Narrowed to a
// file, the walk stops at the page holding it.
func (a *Adapter) Diff(ctx context.Context, repo forge.RepoRef, id string, file string, contextLines int, maxBytes int64) (*forge.Diff, error) {
	files, more, err := a.prFiles(ctx, repo, id, file)
	if err != nil {
		return nil, err
	}

	out := &forge.Diff{Files: []forge.FileDiff{}}
	var spent int64
	available := make([]string, 0, len(files))
	for _, f := range files {
		available = append(available, f.Filename)
		if file != "" && f.Filename != file {
			continue
		}
		hunks, capped := forge.ParseUnifiedDiff(f.Patch, maxBytes, &spent)
		if capped {
			out.Truncated = true
		}
		out.Files = append(out.Files, forge.FileDiff{
			Path:    f.Filename,
			SrcPath: srcPath(f),
			Hunks:   hunks,
		})
	}
	// A file found is that file whole, whatever the rest of the list did:
	// Truncated then speaks for its hunks alone. Otherwise the list itself
	// is asked whether it was cut.
	if file != "" && len(out.Files) > 0 {
		return out, nil
	}
	cut, total := a.filesCut(ctx, repo, id, len(files), more)
	out.Truncated = out.Truncated || cut
	out.TotalFiles = total
	if file != "" {
		return nil, &forge.FileNotInDiffError{File: file, Available: available, Truncated: cut}
	}
	return out, nil
}

// prFiles walks a pull request's files, a hundred to a page, until GitHub
// names no next page, the walk reaches filesPages, or -- narrowed to file --
// the page holding it has been read. more is whether a next page was still
// named where it stopped. The first request is the one this read always made,
// per_page=100 and no page, which the recorded corpora are keyed on; the
// first page's bytes are lastRaw, for the listings' reason (comment.go).
func (a *Adapter) prFiles(ctx context.Context, repo forge.RepoRef, id, file string) (files []wireFile, more bool, err error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	for page := 1; page <= filesPages; page++ {
		v := url.Values{"per_page": {strconv.Itoa(filesPage)}}
		if page > 1 {
			v.Set("page", strconv.Itoa(page))
		}
		var batch []wireFile
		raw, hdr, err := a.c.JSONRaw(ctx, base+"/pulls/"+url.PathEscape(id)+"/files", v, &batch)
		if err != nil {
			return nil, false, err
		}
		if page == 1 {
			a.lastRaw = raw
		}
		files = append(files, batch...)
		more = hasNext(hdr.Get("Link"))
		if !more || (file != "" && holds(batch, file)) {
			return files, more, nil
		}
	}
	return files, more, nil
}

func holds(files []wireFile, name string) bool {
	for _, f := range files {
		if f.Filename == name {
			return true
		}
	}
	return false
}

// filesCut says whether a walk that read seen files, with more saying a next
// page was still named, holds the whole list, and the server's count when it
// does not. Short of the cap with no next page it is whole and nothing is
// asked. At the cap GitHub can stop listing without naming a next page, so
// the pull request's changed_files is asked: one request, on the rare pull
// request that large. Bookkeeping never fails the read it rides on, so a
// count that cannot be read leaves a capped list called cut, with no count.
func (a *Adapter) filesCut(ctx context.Context, repo forge.RepoRef, id string, seen int, more bool) (cut bool, total int) {
	if !more && seen < filesCap {
		return false, 0
	}
	base, err := a.base(repo)
	if err != nil {
		return true, 0
	}
	var w wirePR
	if _, _, err := a.c.JSONRaw(ctx, base+"/pulls/"+url.PathEscape(id), nil, &w); err != nil {
		return true, 0
	}
	if w.ChangedFiles > seen {
		return true, w.ChangedFiles
	}
	return more, 0
}

// srcPath is where the file was before, which differs only for a rename.
func srcPath(f wireFile) string {
	if f.PreviousFilename != "" {
		return f.PreviousFilename
	}
	return f.Filename
}

// headSHA is the commit a review comment must cite. GitHub requires commit_id
// on every review comment, and it must be the head of the pull request --
// citing an older commit anchors against a diff the reviewer is not looking at.
func (a *Adapter) headSHA(ctx context.Context, repo forge.RepoRef, id string) (string, error) {
	base, err := a.base(repo)
	if err != nil {
		return "", err
	}
	var w wirePR
	if _, _, err := a.c.JSONRaw(ctx, base+"/pulls/"+url.PathEscape(id), nil, &w); err != nil {
		return "", err
	}
	if w.Head.SHA == "" {
		return "", fmt.Errorf("pull request %s carries no head commit, so a review comment has nothing to cite", id)
	}
	return w.Head.SHA, nil
}
