// Package gitlabv4 speaks GitLab's /api/v4: reads from P1, writes from P2b.
//
// Named for the REST contract rather than the deployment, like its siblings --
// though here the name says something slightly different, because gitlab.com
// and a self-managed instance serve the same /api/v4 and there is nothing for a
// deployment name to distinguish. The version is still what would change.
package gitlabv4

import (
	"sync"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Adapter implements forge.Code, and forge.CodeWriter once it has a Sender --
// the same arrangement the Bitbucket adapter has. An Adapter without one reads
// perfectly well and refuses every write with a message.
type Adapter struct {
	// source is the configured source's NAME, stamped onto every forge.User
	// this adapter decodes. Taken at construction because an adapter binds one
	// source the same way its client binds one host -- a login decoded without
	// it is a login nobody can place (#45).
	source string
	c      *transport.Client
	host   string
	sender forge.Sender
	me     *forge.User // memoised; one process is one run
	// meMu is held for the whole of Me, lookup included, so callers asking
	// at the same moment -- a dashboard's launch does -- share one request
	// rather than each sending their own, and the memo is not a data race.
	meMu sync.Mutex
	// pipelines remembers, per merge request PR has read, the head pipeline
	// GitLab named on it, so PRChecks need not read the merge request a
	// second time. Guarded by pipelinesMu: a dashboard reads several at once.
	pipelines   map[string]mrPipeline
	pipelinesMu sync.Mutex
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
// Diff lives in diff.go, next to its own unified-diff parser. Comments lives
// in comment.go, next to its own decoding.

var _ forge.Code = (*Adapter)(nil)
var _ forge.CodeWriter = (*Adapter)(nil)

// ActivityReader is optional, so nothing else in the build would notice this
// adapter losing it: antler log would fall back to updated_at and the tui's
// notifications section would be refused again, with no error anywhere.
var _ forge.ActivityReader = (*Adapter)(nil)
