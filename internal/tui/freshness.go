package tui

import (
	"fmt"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// A detail (an issue's description and comments, a pull request's comments)
// is cached under its own key and fetched only on a miss, so it can be hours
// older than the list beside it. The list already says when each row last
// changed, so a landing list uses that: a row whose server "updated" time is
// later than when its detail was stored has its detail dropped, and the next
// time the row is selected the existing miss path fetches it again. No TTL --
// an unchanged row keeps its detail, which is the request budget the cache
// exists to protect.

// parseIssueTime reads a tracker's "updated" string: Jira's own format, which
// is not RFC 3339 (no colon in the offset), or RFC 3339 for the trackers that
// send it. An empty or unreadable string says nothing about freshness, so the
// caller treats false as "keep what is cached".
func parseIssueTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// dropStaleDetails forgets the cached detail of every listed row that changed
// after its detail was stored. It runs before the list's own put and its
// seeds, so a pull request's overview, which the list reseeds, is never
// dropped here -- only what the list does not refill is.
//
// org is the organisation the list was read from: a detail key is scoped by
// it, and dropping the acting organisation's PROJ-100 for another
// organisation's PROJ-100 would be the bare-key mistake the scoping exists to
// prevent. A key whose read is in flight is left alone, since its answer is
// already on its way and is newer than whatever dropped it.
func (m *model) dropStaleDetails(org string, value any) {
	switch v := value.(type) {
	case []tracker.Issue:
		for _, is := range v {
			if is.Key == "" {
				continue
			}
			if t, ok := parseIssueTime(is.Updated); ok {
				m.dropIfOlder(issueKeyFor(org, is.Key), t)
				m.dropIfOlder(issueCommentsKey(org, is.Key), t)
			}
		}
	case []sectionPR:
		// A notifications row names its own organisation; a code section's
		// rows are all the list's.
		for _, r := range v {
			o := org
			if r.Org != "" {
				o = r.Org
			}
			m.dropStalePRComments(o, r.Repo, []forge.PullRequest{r.PR})
		}
	case []CIBuild:
		m.dropContradictedBuilds(org, v)
	case OverviewWork:
		// The Overview's work report is three lists in one value, each of
		// organisation org, and each goes the way its own list would.
		m.dropStaleDetails(org, v.Issues)
		for _, p := range v.PRs {
			m.dropStalePRComments(org, p.Repo, []forge.PullRequest{p.PR})
		}
		m.dropContradictedBuilds(org, v.ciBuilds())
	case JiraBoardView:
		// A board is an issue list with its cards in columns, and each
		// linked pull request is a row of a PR list: both go the way their
		// own lists would, all of organisation org.
		var issues []tracker.Issue
		for _, col := range v.Columns {
			for _, card := range col.Cards {
				issues = append(issues, card.Issue)
				if card.PR != nil {
					m.dropStalePRComments(org, card.PR.Repo, []forge.PullRequest{card.PR.PR})
				}
			}
		}
		m.dropStaleDetails(org, issues)
	case NotificationReport:
		// A row naming no organisation is the list's: an Overview needs
		// report of a bound organisation leaves its rows' Org empty.
		for _, n := range v.Rows {
			if n.PR != nil {
				o := org
				if n.Org != "" {
					o = n.Org
				}
				m.dropStalePRComments(o, n.Repo, []forge.PullRequest{*n.PR})
			}
		}
	}
}

// dropContradictedBuilds is dropStaleDetails for a list of builds.
//
// A build has no "updated", but it has the one fact that matters: whether it
// is running. A detail read while it ran, beside a row that says it has
// finished (or the reverse), is dropped, so a finished build is never shown
// as running.
func (m *model) dropContradictedBuilds(org string, builds []CIBuild) {
	for _, b := range builds {
		k := ciBuildKey(org, b.Build)
		if m.inflight[k] || m.isScreenKey(k) {
			continue
		}
		if cached, _, ok := m.cache.get(k); ok {
			if view, isView := cached.(CIBuildView); isView && view.Running != b.Build.Running {
				m.cache.drop(k)
			}
		}
	}
}

// dropStalePRComments is dropStaleDetails for a plain pull-request list, which
// does not say which repository it came from -- the load does, so putLoaded
// passes it. Only the comments go: the list reseeds each overview itself.
func (m *model) dropStalePRComments(org string, repo forge.RepoRef, prs []forge.PullRequest) {
	for _, pr := range prs {
		if pr.Updated.IsZero() {
			continue
		}
		m.dropIfOlder(commentsKey(org, repo, fmt.Sprintf("%d", pr.ID)), pr.Updated)
	}
}

// dropIfOlder drops k when it was stored before changed.
func (m *model) dropIfOlder(k cacheKey, changed time.Time) {
	if m.inflight[k] || m.isScreenKey(k) {
		return
	}
	if at, ok := m.cache.storedAt(k); ok && changed.After(at) {
		m.cache.drop(k)
	}
}

// isScreenKey reports whether k is some screen's own list -- on the active
// stack or on any tab's saved one. A detail key can be both: an issue's or a
// pull request's comments are the detail beside its row AND the Comments
// screen's rows. Dropping it under that screen reloads it to its placeholder,
// reload clamps the cursor to row 0, and the answer lands with the cursor
// still there, so the next `c` replies on the wrong thread -- and on a tab
// nobody is looking at, nothing even shows it happen. So freshness and expiry
// leave such a key alone; `r` on that screen still drops it, because a person
// asking is the one refresh that may move their cursor.
func (m *model) isScreenKey(k cacheKey) bool {
	for _, s := range m.stack {
		if s.Key.joined != "" && s.Key == k {
			return true
		}
	}
	for _, t := range m.tabs {
		for _, s := range t.stack {
			if s.Key.joined != "" && s.Key == k {
				return true
			}
		}
	}
	return false
}

// defaultDetailExpiry is how old a pull request's detail may be before
// selecting its row asks again, when no refresh interval is set. A pull
// request is the one detail nothing tells us changed: the list carries no
// per-row "updated" for the overview, so age is all there is.
const defaultDetailExpiry = 5 * time.Minute

// minExpiry is the shortest age a detail is allowed to expire at.
const minExpiry = time.Minute

// detailExpiry follows the person's own refresh interval when they set one, so
// the dashboard and the detail share one idea of "stale". It is floored at
// minExpiry: an interval shorter than a read takes would find the detail it
// just fetched already stale, drop it, and ask again from the same reload that
// the answer triggers -- a loop. (Configuration counts whole minutes, so only
// a test or a hand-built Options can reach the floor.)
func (m *model) detailExpiry() time.Duration {
	if m.opts.RefetchEvery > 0 {
		return max(m.opts.RefetchEvery, minExpiry)
	}
	return defaultDetailExpiry
}

// detailKeys are the cache entries the detail on show was drawn from.
func (m *model) detailKeys() []cacheKey { return m.textKeys }

// expireDetail drops every one of keys that is older than the expiry and
// reports whether it dropped any. A key in flight is left alone: its answer is
// on its way and will be newer than anything dropped here. Nothing touches
// throttleTries -- a budget is reset by a landed read or a person, never by
// the clock (rail 429), and an expiry is the clock.
//
// A cached error is left alone for the same reason: it is not a detail that
// aged but an answer, and a 429 whose self-heal budget is spent would
// otherwise be asked again every expiry -- the spin the budget stops. `r`
// is how a person asks again.
//
// A detail kept from before a refresh that failed (G-S9) expires by the
// failure's age, not its stamp: the stamp is its last success's, so measured
// from it the detail was always "expired", and every reload -- the failure's
// own among them -- would ask again; never measured at all, it said "refresh
// failed" until `r` (M4). From the failure, it is asked once per window, and
// the failure that answers starts the next. One a throttle refused waits for
// a person, as a cached 429 does.
func (m *model) expireDetail(keys []cacheKey) bool {
	dropped := false
	for _, k := range keys {
		if m.inflight[k] || m.isScreenKey(k) {
			continue
		}
		if err, failedAgo, stale := m.cache.failure(k); stale {
			if _, throttled := transport.Throttled(err); !throttled && failedAgo > m.detailExpiry() {
				m.cache.drop(k)
				dropped = true
			}
			continue
		}
		v, age, ok := m.cache.get(k)
		if _, failed := v.(error); ok && !failed && age > m.detailExpiry() {
			m.cache.drop(k)
			dropped = true
		}
	}
	return dropped
}

// detailAgeSuffix is what the detail's title says about its age: nothing while
// the youngest thing it was drawn from is under a minute old, because a pane
// that always says "just now" is noise, and "· fetched 2h ago" after that.
// The youngest, not the oldest: a pane is as fresh as the freshest half of it,
// and the other half is the one a list landing or `r` will have replaced. An
// error entry is no part of it: a failure was never fetched, and the pane
// over one says so itself.
//
// A detail kept from before a refresh that failed (G-S9) says that instead,
// "· refresh failed 2m ago": whether it is current outranks how old it is,
// and `!` has the reason.
func (m *model) detailAgeSuffix() string {
	if _, failedAgo, stale := m.recentFailure(m.textKeys); stale {
		return "· refresh failed " + formatAge(failedAgo)
	}
	youngest, found := time.Duration(0), false
	for _, k := range m.textKeys {
		v, age, ok := m.cache.get(k)
		if _, failed := v.(error); ok && !failed && (!found || age < youngest) {
			youngest, found = age, true
		}
	}
	if !found || youngest < time.Minute {
		return ""
	}
	return "· fetched " + formatAge(youngest)
}
