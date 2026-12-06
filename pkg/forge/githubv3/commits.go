package githubv3

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// commitPage is the one page Commits asks for: GitHub's largest.
const commitPage = 100

type wireCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name  string `json:"name"`
			Email string `json:"email"`
			Date  string `json:"date"`
		} `json:"author"`
	} `json:"commit"`
	// Author is the GitHub account the commit's email maps to, and null when
	// it maps to none -- so the login is optional and the git name is not.
	Author *wireUser `json:"author"`
}

// Commits lists a pull request's commits, oldest first, which is the order
// GitHub already answers in (measured 2026-10-12). A Link header naming a
// next page is GitHub's word on whether there is more.
func (a *Adapter) Commits(ctx context.Context, repo forge.RepoRef, id string) ([]forge.Commit, bool, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, false, err
	}
	v := url.Values{"per_page": {strconv.Itoa(commitPage)}}
	var page []wireCommit
	raw, hdr, err := a.c.JSONRaw(ctx, base+"/pulls/"+url.PathEscape(id)+"/commits", v, &page)
	if err != nil {
		return nil, false, err
	}
	a.lastRaw = raw
	out := make([]forge.Commit, 0, len(page))
	for _, w := range page {
		c := forge.Commit{
			ID:      w.SHA,
			Display: shortSHA(w.SHA),
			Author: forge.User{
				DisplayName: w.Commit.Author.Name,
				Email:       w.Commit.Author.Email,
				Source:      a.source,
			},
			Message: w.Commit.Message,
		}
		if w.Author != nil {
			c.Author.Name = w.Author.Login
		}
		if t, err := time.Parse(time.RFC3339, w.Commit.Author.Date); err == nil {
			c.When = t
		}
		out = append(out, c)
	}
	return out, strings.Contains(hdr.Get("Link"), `rel="next"`), nil
}

// shortSHA is the seven characters git itself abbreviates to. GitHub sends
// no short form of its own.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
