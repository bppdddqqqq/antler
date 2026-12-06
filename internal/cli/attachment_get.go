package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// maxAttachmentBytes is the default cap. --all on a ticket full of crash dumps
// must not quietly fill the disk.
const maxAttachmentBytes = 100 * 1024 * 1024

func attachmentGetRegistration() registration {
	return registration{
		spec: Spec{
			Name: "attachment-get",
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: []Flag{
				{Long: "--name", Kind: String, Help: "filename to fetch (case-insensitive)"},
				// No backquotes in a help string: pflag reads the first
				// backquoted word as the value placeholder and prints
				// `--id antler attachments` instead of `--id string`.
				{Long: "--id", Kind: String, Help: "attachment id to fetch, as antler issue attachments lists it"},
				{Long: "--all", Kind: Bool, Help: "fetch every attachment"},
				// No --out and no --force (B1): see jira.AttachRoot.
				{Long: "--max-bytes", Kind: Int, DefInt: maxAttachmentBytes,
					Help: "skip anything larger; 0 for no cap"},
			},
		},
		// A read, not a local write: see pageAttachmentGetRegistration.
		help:  "download a Jira issue's attachments",
		group: "issue",
		// The name is unchanged by this move -- attachment-get is still
		// attachment-get -- but it still needs a retired entry: the command
		// lives under "issue" now, so without one "antler attachment-get" would
		// stop resolving at the top level. Deriving "issue-"+name here would
		// give it a second, wrong retired name instead of restoring its own.
		retired: []string{"attachment-get"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "download a Jira issue's attachments", runAttachmentGet)
		},
	}
}

// selectAttachments picks what was asked for. A wrong pick downloads the wrong
// file rather than failing, so an ambiguous request dies instead of choosing.
// The one request needing no selector is an issue holding exactly one.
func selectAttachments(atts []tracker.Attachment, name, id string, wantAll bool, noun string) ([]tracker.Attachment, error) {
	if len(atts) == 0 {
		return nil, fmt.Errorf("no attachments on that %s", noun)
	}
	if id != "" {
		var hit []tracker.Attachment
		var ids []string
		for _, a := range atts {
			ids = append(ids, a.ID)
			if a.ID == id {
				hit = append(hit, a)
			}
		}
		if len(hit) == 0 {
			return nil, fmt.Errorf("no attachment with id %s on that %s. Ids: %s", id, noun, strings.Join(ids, ", "))
		}
		return hit, nil
	}
	if name != "" {
		var hit []tracker.Attachment
		var names []string
		for _, a := range atts {
			fn := a.Filename
			if fn == "" {
				fn = "?"
			}
			names = append(names, fn)
			if strings.EqualFold(a.Filename, name) {
				hit = append(hit, a)
			}
		}
		if len(hit) == 0 {
			return nil, fmt.Errorf("no attachment named %s on that %s. Names: %s",
				pyRepr(name), noun, strings.Join(names, ", "))
		}
		return hit, nil
	}
	if wantAll || len(atts) == 1 {
		return atts, nil
	}
	var lines []string
	for _, a := range atts {
		id := a.ID
		if id == "" {
			id = "?"
		}
		fn := a.Filename
		if fn == "" {
			fn = "?"
		}
		lines = append(lines, fmt.Sprintf("    %-10s %s", id, fn))
	}
	return nil, fmt.Errorf("%d attachments on that %s - pick one with --name or --id, or take them all with --all:\n%s",
		len(atts), noun, strings.Join(lines, "\n"))
}

// numberedName turns a.png into a-2.png when the name is already spoken for.
// One issue can hold the same filename twice -- two screenshots both called
// image.png is the normal way a bug report grows -- so --all has to land both
// instead of writing one over the other. Only names this run wrote count:
// a run is replacing the earlier copies, so the second image.png lands on
// image-2.png every time rather than on a new number each run.
func numberedName(name string, taken map[string]bool) string {
	if !taken[name] {
		return name
	}
	ext := filepath.Ext(name)
	root := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d%s", root, n, ext)
		if !taken[candidate] {
			return candidate
		}
	}
}

func runAttachmentGet(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	key := args[0]
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	atts, err := issues.Attachments(ctx, key)
	if err != nil {
		return err
	}
	picked, err := selectAttachments(atts, flags.String("name"), flags.String("id"), flags.Bool("all"), "issue")
	if err != nil {
		return err
	}
	client, _, err := env.jiraClient()
	if err != nil {
		return err
	}
	return downloadAttachments(ctx, env, flags, client, key, jira.AttachDir(key), picked)
}

// downloadAttachments is attachment-get once it knows what to fetch, shared by
// the issue and the page command so the two cannot come to disagree about the
// cap, the numbering of a repeated name, or what --json says (#225). Every
// byte goes through transport.Client.Stream, which writes a .part sibling and
// renames it only on success.
//
// destDir is always one of antler's own (jira.AttachDir, pageAttachmentDir),
// and it is checked before anything is fetched: Stream's refusal to follow a
// planted .part holds only in a folder nobody else can write. Because nobody
// else can, a file already there is this account's earlier copy of the same
// attachment, and it is replaced -- which is why there is no --force.
func downloadAttachments(ctx context.Context, env *Env, flags flagLookup, client *transport.Client,
	key, destDir string, picked []tracker.Attachment) error {
	cap := int64(flags.Int("max-bytes"))

	if err := jira.PrepareAttachDir(destDir); err != nil {
		return err
	}

	// Progress is printed as each file lands rather than collected, because a
	// slow attachment over the VPN is otherwise a silent wait. Under --json it
	// is suppressed: the whole point of --json is a parseable stdout.
	note := func(format string, a ...any) {
		if !env.Opts.JSON {
			fmt.Fprintf(env.Stdout, format+"\n", a...)
		}
	}

	written := map[string]bool{}
	type saved struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
		Bytes    int64  `json:"bytes"`
		Path     string `json:"path"`
	}
	type skip struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
		Why      string `json:"why"`
	}
	results := []saved{}
	skipped := []skip{}

	for _, at := range picked {
		name := jira.SafeFilename(at.Filename, "attachment-"+at.ID)
		if cap > 0 && at.Size != nil && *at.Size > cap {
			note("  too big  %s  (%s > %s; --max-bytes 0 for no cap)", name, render.HumanSize(at.Size), sizeOf(cap))
			skipped = append(skipped, skip{at.ID, name, "too big"})
			continue
		}
		// The same filename twice on one issue, not a file already here.
		name = numberedName(name, written)
		target := filepath.Join(destDir, name)
		// at.ContentPath is the adapter's own answer to where these bytes
		// live -- a Data Center content URL, Cloud's equivalent once #48
		// lands, or the Data Center fallback path when the server sent
		// neither. internal/cli no longer builds this path itself; see
		// tracker.Attachment's own doc comment for why.
		// A content path may carry a query -- Confluence's download links
		// always do, Jira's when its content URL does -- and transport.Do takes
		// a PATH: a "?" left in it is escaped to %3F and the server answers
		// 404. So the query is split off and handed over as one.
		path, q := splitContentPath(at.ContentPath)
		n, err := client.Stream(ctx, path, q, target, cap)
		if err != nil {
			return err
		}
		written[name] = true
		results = append(results, saved{at.ID, name, n, target})
		note("  saved    %-40s %s", name, sizeOf(n))
	}

	if env.Opts.JSON {
		body, err := marshalAttachmentResult(key, destDir, results, skipped)
		if err != nil {
			return err
		}
		if handled, err := render.EmitRaw(env.Stdout, body, true); handled {
			return err
		}
	}
	if len(results) > 0 {
		plural := "s"
		if len(results) == 1 {
			plural = ""
		}
		fmt.Fprintf(env.Stdout, "\n  %d file%s in %s\n", len(results), plural, render.Tilde(destDir))
	}
	return nil
}

// splitContentPath separates an attachment's content path from its query.
func splitContentPath(p string) (string, url.Values) {
	path, raw, found := strings.Cut(p, "?")
	if !found {
		return p, nil
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return p, nil
	}
	return path, q
}

func (e *Env) jiraHost() string { return e.host(config.RoleIssues) }

// marshalAttachmentResult builds the --json payload in Python's key order.
func marshalAttachmentResult(key, dir string, saved, skipped any) ([]byte, error) {
	var b strings.Builder
	b.WriteString("{")
	for i, part := range []struct {
		k string
		v any
	}{{"key", key}, {"dir", dir}, {"saved", saved}, {"skipped", skipped}} {
		if i > 0 {
			b.WriteString(",")
		}
		kk, err := json.Marshal(part.k)
		if err != nil {
			return nil, err
		}
		vv, err := json.Marshal(part.v)
		if err != nil {
			return nil, err
		}
		b.Write(kk)
		b.WriteString(":")
		b.Write(vv)
	}
	b.WriteString("}")
	return []byte(b.String()), nil
}
