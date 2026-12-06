package tracker

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// ErrSkipProject is what a per-project search in SearchEach returns for a
// project that has, by its own report, no issues to show -- GitLab's issues
// switched off. Such a project answers the listing (with nothing) rather
// than failing it: an organisation with one repo whose issues are off must
// not lose the listing of every other repo.
var ErrSkipProject = errors.New("project has no issues to show")

// SearchEach runs one search per project and merges them into one page, for
// a tracker whose search addresses one project at a time (GitLab, GitHub)
// asked about every project it is configured for (#162).
//
// The merge is newest first when the order asked for is updated or created,
// and in configuration order otherwise: a merge by a key this helper cannot
// read would claim an order nobody applied. limit bounds the merged page as
// it bounds each request. The total is the sum when every project reported
// one, and unknown (-1) the moment one did not -- a sum with a hole in it is
// the number that looks right and is wrong.
//
// The requests run concurrently; pkg/transport bounds what is in flight
// against one host, so this does not have to.
func SearchEach(ctx context.Context, projects []string, orderBy string, limit int,
	search func(ctx context.Context, project string) ([]Issue, int, error)) ([]Issue, int, error) {
	type result struct {
		issues []Issue
		total  int
		err    error
	}
	results := make([]result, len(projects))
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			iss, total, err := search(ctx, p)
			results[i] = result{iss, total, err}
		}(i, p)
	}
	wg.Wait()

	var out []Issue
	total := 0
	for _, r := range results {
		if errors.Is(r.err, ErrSkipProject) {
			continue
		}
		if r.err != nil {
			return nil, 0, r.err
		}
		out = append(out, r.issues...)
		if r.total < 0 || total < 0 {
			total = -1
		} else {
			total += r.total
		}
	}
	switch orderBy {
	case "", "updated":
		sort.SliceStable(out, func(a, b int) bool { return out[a].Updated > out[b].Updated })
	case "created":
		sort.SliceStable(out, func(a, b int) bool { return out[a].Created > out[b].Created })
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// JoinRaw is --json-raw for a search that was several requests: the pages, in
// configuration order, as one JSON array of the server's own documents. A
// merged listing never had one response to hand back, so it hands back each
// one rather than pretending (the promise CLAUDE.md words as "the output as
// it was"). A page that never arrived is left out.
func JoinRaw(pages [][]byte) []byte {
	out := []byte{'['}
	first := true
	for _, p := range pages {
		if len(p) == 0 {
			continue
		}
		if !first {
			out = append(out, ',')
		}
		out = append(out, p...)
		first = false
	}
	return append(out, ']')
}
