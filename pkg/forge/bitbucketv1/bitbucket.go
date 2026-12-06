// Package bitbucketv1 speaks Bitbucket Server's /rest/api/1.0.
//
// Named for the REST contract rather than the deployment: the version is what
// actually differs, and Bitbucket Cloud's /2.0 is a different API rather than a
// newer one, so it earns its own package rather than a flag on this one.
package bitbucketv1

import (
	"sync"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Adapter implements forge.Code, and forge.CodeWriter once it has a Sender.
//
// The Sender is what a write goes through, and it comes from the caller rather
// than being built here: it carries the gate's answer about whether anything
// may be sent at all. An Adapter without one reads perfectly well and refuses
// every write with a message -- see send().
type Adapter struct {
	// source is the configured source's NAME, stamped onto every forge.User
	// this adapter decodes. Taken at construction because an adapter binds one
	// source the same way its client binds one host -- a login decoded without
	// it is a login nobody can place (#45).
	source string
	c      *transport.Client
	host   string
	sender forge.Sender
	me     *forge.User // memoised; one process is one run, so one lookup
	// listTruncated is whether the last PRs call stopped short of the
	// server's whole answer; see ListTruncated. As githubv3's is.
	listTruncated bool
	// meMu is held for the whole of Me, lookup included, so callers asking
	// at the same moment -- a dashboard's launch does -- share one request
	// rather than each sending their own, and the memo is not a data race.
	meMu sync.Mutex
	// meSlugVal is Me's user slug, read under meMu; see meSlug.
	meSlugVal string
	// meSlugMiss is why the directory gave no slug, once it has been asked
	// and could not; read under meMu, so a second review in one process
	// does not walk the directory again to learn the same thing.
	meSlugMiss string
	// notes is what TakeWriteNotes hands out, under meMu.
	notes []string
}

// New builds the adapter around an already-authenticated client, for reads.
func New(c *transport.Client, host, source string) *Adapter {
	return &Adapter{c: c, host: host, source: source}
}

// NewWriter is New plus the Sender every mutation goes through.
func NewWriter(c *transport.Client, host, source string, s forge.Sender) *Adapter {
	return &Adapter{c: c, host: host, source: source, sender: s}
}

// base, PR and PRs live in pr.go, next to the decoding they depend on.
// Branches, Repos and Reviewers live in repo.go, next to their own decoding.
// Diff lives in diff.go, next to its own decoding. Comments lives in
// comment.go, next to its own decoding.

var _ forge.Code = (*Adapter)(nil)

// The assertion P1 could not make. Its Ruling 1 left CodeWriter implemented by
// nobody, which meant (*Env).codeWriter's gate had only ever been seen to
// refuse -- and a gate that refuses everything is indistinguishable from a
// broken one.
var _ forge.CodeWriter = (*Adapter)(nil)

// ActivityReader is optional, so nothing else in the build would notice this
// adapter losing it -- notif would simply stop asking and fall back to
// updatedDate, which is the defect #91 exists about, with no error anywhere.
var _ forge.ActivityReader = (*Adapter)(nil)

// WriteNoter is how a review that fell back to the login says so; see meSlug.
var _ forge.WriteNoter = (*Adapter)(nil)
