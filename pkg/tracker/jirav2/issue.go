package jirav2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// issueFields is the field list every read of one issue asks for as a
// baseline, before any extra custom field ids a caller resolved are appended.
// It is kept byte-identical to what internal/cli asked for before this
// adapter existed: dev/parity.py's replay fixtures are keyed on the request,
// so a query that drifted by even one field would leave every recorded
// response unreachable.
const issueFields = "summary,status,issuetype,priority,assignee,reporter,labels," +
	"components,fixVersions,versions,description,issuelinks,subtasks," +
	"attachment,created,updated,parent,watches,votes,creator"

// wireIssue is one GET /rest/api/2/issue/{key} response, decoded as far as
// building tracker.Issue and tracker.Attachment needs. Everything `antler issue`
// prints is modelled somewhere on tracker.Issue now -- status's colour
// category, issue links, subtasks, watches and votes included -- so
// internal/cli has no reason left to decode this response's shape itself.
// (*Adapter).LastRaw() exists only for --json-raw, which hands back the
// server's own bytes verbatim rather than reading them.
type wireIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string           `json:"summary"`
		IssueType   wireNamed        `json:"issuetype"`
		Status      wireStatus       `json:"status"`
		Priority    wireNamed        `json:"priority"`
		Assignee    *wireUser        `json:"assignee"`
		Reporter    *wireUser        `json:"reporter"`
		Creator     *wireUser        `json:"creator"`
		Parent      *wireParent      `json:"parent"`
		Labels      []string         `json:"labels"`
		Components  []wireNamed      `json:"components"`
		FixVersions []wireNamed      `json:"fixVersions"`
		Versions    []wireNamed      `json:"versions"`
		Updated     string           `json:"updated"`
		Created     string           `json:"created"`
		Description string           `json:"description"`
		Attachment  []wireAttachment `json:"attachment"`
		IssueLinks  []wireIssueLink  `json:"issuelinks"`
		Subtasks    []wireSubtask    `json:"subtasks"`
		Watches     wireWatches      `json:"watches"`
		Votes       wireVotes        `json:"votes"`
		// Comment is present only when the field list asked for it, which
		// only IssueWithComments does.
		Comment *wireCommentPage `json:"comment"`
	} `json:"fields"`
}

// wireNamed is Data Center's ubiquitous {"name": "..."} shape: issue type,
// priority, a component, a fix version all take this form.
type wireNamed struct {
	Name string `json:"name"`
}

// wireStatus is a status object -- the issue's own, or a subtask's. Category
// is Jira's coarse bucket for it ("new"/"indeterminate"/"done"/...), which is
// what `antler issue` colours the status text by; see tracker.Issue.
// StatusCategory's own comment for why that lives on the model.
type wireStatus struct {
	// ID is what a board's columns map statuses by; see tracker.BoardColumn.
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category struct {
		Key string `json:"key"`
	} `json:"statusCategory"`
}

// wireUser is a Jira account, Data Center's or Cloud's. tracker.User documents
// ID as source-local, and which field that is depends on the deployment: Data
// Center's is the login (`name`, or `key` for an account with no name), never
// displayName or emailAddress, both of which can be blank or duplicated; Cloud
// removed usernames from every API version and identifies a person by
// `accountId` alone. /rest/api/2 is served by both, so the two shapes arrive
// through one decoder.
type wireUser struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	Email       string `json:"emailAddress"`
}

// userID is the one reduction from those fields to a tracker.User's ID, shared
// with Me() because they must agree: a "mine" comparison matches a decoded
// user against Me()'s answer, and two orders of preference would match on one
// deployment and silently never on the other. The login stays first, as Me()'s
// own test pins (a login wins over an accountId): only one of the two is ever
// sent in practice, Cloud sending accountId and Data Center the login, so the
// order matters only to keep the two readers agreeing. `key` is last, for a
// Data Center account with no name.
func userID(name, accountID, key string) string {
	for _, id := range []string{name, accountID, key} {
		if id != "" {
			return id
		}
	}
	return ""
}

// toUser is nil exactly when the field itself was null or absent, so a
// caller can tell "no assignee" from "an assignee with no display name" --
// even though nothing here currently needs that distinction.
func (u *wireUser) toUser() *tracker.User {
	if u == nil {
		return nil
	}
	return &tracker.User{ID: userID(u.Name, u.AccountID, u.Key), DisplayName: u.DisplayName, Email: u.Email}
}

type wireParent struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
	} `json:"fields"`
}

type wireAttachment struct {
	ID       string    `json:"id"`
	Filename string    `json:"filename"`
	Size     *int64    `json:"size"`
	MimeType string    `json:"mimeType"`
	Created  string    `json:"created"`
	Author   *wireUser `json:"author"`
	// Content is the server's own URL for the bytes, when it sent one. See
	// attachmentContentPath for what happens to it.
	Content string `json:"content"`
}

// wireIssueLink is one raw issuelink entry. A real response populates
// exactly one of OutwardIssue/InwardIssue -- the direction the link was
// created in -- with Type carrying both directions' phrasing so either side
// can print a sentence that reads correctly. toLinks is what picks the one
// that applies.
type wireIssueLink struct {
	Type struct {
		Inward  string `json:"inward"`
		Outward string `json:"outward"`
	} `json:"type"`
	OutwardIssue *wireLinkedIssue `json:"outwardIssue"`
	InwardIssue  *wireLinkedIssue `json:"inwardIssue"`
}

type wireLinkedIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
	} `json:"fields"`
}

type wireSubtask struct {
	Key    string `json:"key"`
	Fields struct {
		Status  wireStatus `json:"status"`
		Summary string     `json:"summary"`
	} `json:"fields"`
}

type wireWatches struct {
	Count      int64 `json:"watchCount"`
	IsWatching bool  `json:"isWatching"`
}

type wireVotes struct {
	Count    int64 `json:"votes"`
	HasVoted bool  `json:"hasVoted"`
}

func namesOf(ns []wireNamed) []string {
	if len(ns) == 0 {
		return nil
	}
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.Name
	}
	return out
}

// toLinks keeps both the per-link order and, within a link, outward-before-
// inward -- the same two orderings internal/cli's own issuelinks loop used to
// walk the raw array in, so the printed list is unchanged.
func toLinks(ws []wireIssueLink) []tracker.IssueLink {
	if len(ws) == 0 {
		return nil
	}
	var out []tracker.IssueLink
	for _, w := range ws {
		if w.OutwardIssue != nil {
			out = append(out, tracker.IssueLink{
				Label: w.Type.Outward, Key: w.OutwardIssue.Key, Summary: w.OutwardIssue.Fields.Summary,
			})
		}
		if w.InwardIssue != nil {
			out = append(out, tracker.IssueLink{
				Label: w.Type.Inward, Key: w.InwardIssue.Key, Summary: w.InwardIssue.Fields.Summary,
			})
		}
	}
	return out
}

func toSubtasks(ws []wireSubtask) []tracker.Subtask {
	if len(ws) == 0 {
		return nil
	}
	out := make([]tracker.Subtask, len(ws))
	for i, w := range ws {
		out[i] = tracker.Subtask{
			Key:            w.Key,
			Status:         w.Fields.Status.Name,
			StatusCategory: w.Fields.Status.Category.Key,
			Summary:        w.Fields.Summary,
		}
	}
	return out
}

// toIssue normalises one decoded response. host is the adapter's own client's
// host, threaded through rather than read off a package global, so every
// attachment's ContentPath is computed against the source this particular
// response actually came from.
func (w *wireIssue) toIssue(host string) *tracker.Issue {
	f := &w.Fields
	iss := &tracker.Issue{
		Key:             w.Key,
		Summary:         f.Summary,
		Type:            f.IssueType.Name,
		Status:          f.Status.Name,
		StatusCategory:  f.Status.Category.Key,
		Priority:        f.Priority.Name,
		Assignee:        f.Assignee.toUser(),
		Reporter:        f.Reporter.toUser(),
		Creator:         f.Creator.toUser(),
		Labels:          f.Labels,
		Components:      namesOf(f.Components),
		FixVersions:     namesOf(f.FixVersions),
		AffectsVersions: namesOf(f.Versions),
		Updated:         f.Updated,
		Created:         f.Created,
		Description:     tracker.Doc{Rows: markup.WikiToLines(f.Description), Source: f.Description},
		Attachments:     toAttachments(f.Attachment, host),
		Links:           toLinks(f.IssueLinks),
		Subtasks:        toSubtasks(f.Subtasks),
		WatchCount:      f.Watches.Count,
		Watching:        f.Watches.IsWatching,
		VoteCount:       f.Votes.Count,
		HasVoted:        f.Votes.HasVoted,
	}
	if f.Parent != nil {
		iss.ParentKey = f.Parent.Key
		iss.ParentTitle = f.Parent.Fields.Summary
	}
	return iss
}

func toAttachments(ws []wireAttachment, host string) []tracker.Attachment {
	if len(ws) == 0 {
		return nil
	}
	out := make([]tracker.Attachment, len(ws))
	for i, w := range ws {
		out[i] = tracker.Attachment{
			ID:          w.ID,
			Filename:    w.Filename,
			Size:        w.Size,
			MimeType:    w.MimeType,
			Author:      w.Author.toUser(),
			Created:     w.Created,
			ContentPath: attachmentContentPath(w.Content, w.ID, w.Filename, host),
		}
	}
	return out
}

// attachmentContentPath is the request path for one attachment's bytes,
// moved here from internal/cli/attachment_get.go's own attachmentPath: Cloud
// has no /secure/attachment/{id}/{filename} route, so once a second Jira kind
// exists the fallback is host policy, not something internal/cli can go on
// hardcoding for every kind.
//
// The content URL the server returned is preferred: it already carries
// whatever route and escaping this Jira version uses. A foreign host in it is
// ignored rather than followed -- honouring someone else's netloc would turn a
// field in a JSON response into a fetch from wherever it pointed.
//
// transport.Client.Do takes an already-escaped path (see its own doc comment), so
// this returns u.EscapedPath(), never u.Path -- u.Path is the DECODED form
// url.Parse hands back, and a filename that itself contains a valid
// percent-escape (a real file named "a%2Fb.txt", say) would pass through Do
// unescaped and the server would read the embedded %2F as a path separator it
// never was.
func attachmentContentPath(content, id, filename, host string) string {
	if u, err := url.Parse(content); err == nil && u.Path != "" && u.Host == host {
		if u.RawQuery != "" {
			return u.EscapedPath() + "?" + u.RawQuery
		}
		return u.EscapedPath()
	}
	return "/secure/attachment/" + id + "/" + url.QueryEscape(filename)
}

// extraFieldText renders each requested custom field id's value as text, the
// same two-step conversion Description gets: fieldText turns whatever shape
// the field holds (a string, a list, an object with a name/value/displayName)
// into a display string, and WikiToText interprets THAT as wiki markup, which
// is what a text-type custom field actually stores. generic is the same
// response decoded a second time into a plain map -- unavoidable, because a
// caller can ask for any field id on this Jira, so there is no fixed struct
// field for one the way there is for summary or status.
func extraFieldText(generic map[string]any, ids []string) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	f, _ := generic["fields"].(map[string]any)
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = markup.WikiToText(fieldText(f[id]))
	}
	return out
}

// extraFieldIDs is fieldIDs for each requested custom field id that has any,
// keyed as extraFieldText keys its text, or nil when none has.
func extraFieldIDs(generic map[string]any, ids []string) map[string][]string {
	f, _ := generic["fields"].(map[string]any)
	var out map[string][]string
	for _, id := range ids {
		if got := fieldIDs(f[id]); len(got) > 0 {
			if out == nil {
				out = map[string][]string{}
			}
			out[id] = got
		}
	}
	return out
}

// Issue fetches one issue, asking for the base field list plus whatever extra
// custom field ids the caller resolved -- CLI policy, per tracker.Issues' own
// doc comment: --field is a flag, and this adapter has no business knowing
// about it.
func (a *Adapter) Issue(ctx context.Context, key string, fields []string) (*tracker.Issue, error) {
	list := issueFields
	for _, id := range fields {
		list += "," + id
	}
	w, generic, err := a.fetchIssue(ctx, key, list)
	if err != nil {
		return nil, err
	}
	iss := w.toIssue(a.c.Host())
	iss.Extra = extraFieldText(generic, fields)
	iss.ExtraIDs = extraFieldIDs(generic, fields)
	return iss, nil
}

// IssueWithComments is Issue and Comments in one request: the base field
// list plus "comment", whose page Data Center embeds in the issue's own
// response. See tracker.IssueWithCommentsReader for the measurement.
//
// Cloud is not measured, so it does not declare FeatureIssueWithComments and
// is refused here before any request: a caller that reached it anyway is one
// that forgot to ask, and two requests glued into one error would cost the
// description whenever only the comments failed.
func (a *Adapter) IssueWithComments(ctx context.Context, key string) (*tracker.Issue, []tracker.Comment, int, error) {
	if !a.Capabilities().Can(tracker.FeatureIssueWithComments) {
		return nil, nil, 0, fmt.Errorf("this tracker does not read an issue and its comments in one request")
	}
	w, _, err := a.fetchIssue(ctx, key, issueFields+",comment")
	if err != nil {
		return nil, nil, 0, err
	}
	iss := w.toIssue(a.c.Host())
	var out []tracker.Comment
	total := 0
	if page := w.Fields.Comment; page != nil {
		out = make([]tracker.Comment, len(page.Comments))
		for i, c := range page.Comments {
			out[i] = c.toComment()
		}
		total = len(out)
		if page.Total != nil {
			total = *page.Total
		}
	}
	return iss, out, total, nil
}

// IssueWithFields fetches one issue asking ONLY for the given field list,
// bypassing issueFields entirely -- it exists because Issue's own list is
// additive-only (fields above only ever appends to issueFields, never
// narrows it), so a caller that reads a handful of an issue's fields has no
// way to ask Issue for less without widening every OTHER caller's request
// too. antler log's watched-issue refresh is that caller: it reads three of
// Issue's eighteen fields, and this is a second, narrow entry point rather
// than a fifth churn of the tracker.Issues interface for one caller's
// efficiency. It is deliberately not part of that interface -- only this
// kind offers it today -- so a caller reaches it through a type assertion
// (see narrowIssueReader in internal/cli/notif.go) and falls back to Issue
// when a source has no such concept.
//
// No Extra is populated: unlike Issue, the caller's field list here is not
// --field's resolved custom-field ids, so there is nothing for
// extraFieldText to read back out.
func (a *Adapter) IssueWithFields(ctx context.Context, key, fields string) (*tracker.Issue, error) {
	w, _, err := a.fetchIssue(ctx, key, fields)
	if err != nil {
		return nil, err
	}
	return w.toIssue(a.c.Host()), nil
}

// Attachments lists an issue's attachments. There is no dedicated endpoint
// for them on either kind of Jira -- they ride along on the issue's own
// response -- so this is the same GET Issue makes, just asking for the one
// field: listing what is attached should not also drag a description or a
// comment thread along for the ride.
func (a *Adapter) Attachments(ctx context.Context, key string) ([]tracker.Attachment, error) {
	w, _, err := a.fetchIssue(ctx, key, "attachment")
	if err != nil {
		return nil, err
	}
	// `antler issue attachments` has only ever printed the attachment array, so
	// that is what LastRaw owes a --json-raw caller -- not the issue envelope
	// it rides in. Same rule as innerDocument's, one level deeper.
	a.lastRaw = attachmentArrayOf(a.lastRaw)
	return toAttachments(w.Fields.Attachment, a.c.Host()), nil
}

// attachmentArrayOf narrows an issue response to fields.attachment. An issue
// with none answers "[]", which is the empty list the command has always
// printed rather than a null.
func attachmentArrayOf(raw []byte) []byte {
	var outer struct {
		Fields struct {
			Attachment json.RawMessage `json:"attachment"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &outer); err != nil || len(outer.Fields.Attachment) == 0 {
		return []byte("[]")
	}
	return outer.Fields.Attachment
}

// fetchIssue is the one request both Issue and Attachments make, and the one
// place lastRaw is set -- so whichever of the two a caller reached for last,
// LastRaw answers for that same response.
//
// It decodes the body twice: once into the typed wireIssue, and once into a
// plain map for extraFieldText to read an arbitrary custom field id out of.
// Both decodes are of the same bytes already held in memory, so this costs no
// second request -- only a second, cheap unmarshal.
func (a *Adapter) fetchIssue(ctx context.Context, key, fieldsParam string) (*wireIssue, map[string]any, error) {
	var w wireIssue
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key, url.Values{"fields": {fieldsParam}}, &w)
	if err != nil {
		return nil, nil, err
	}
	a.lastRaw = raw
	var generic map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, nil, err
	}
	return &w, generic, nil
}

// innerDocument narrows a response to the one sub-document a command has
// always printed, and is what three of this adapter's methods set lastRaw to
// rather than the whole body.
//
// --json-raw promises "the output as it was", which is not the same as one
// endpoint's bytes -- the wording pkg/forge settled on for exactly this
// case. A createmeta screen, a transitions listing and the link types all
// arrive wrapped in an envelope (paging counts, an "expand" string) that
// the Python implementation has never printed: it reads the one array out and emits that.
// Handing back the envelope instead would be a NEW document, not the old
// one, and it is the only escape hatch a caller has left once --json answers
// with the model.
//
// An absent key answers "[]", the same as the `d.get(key, [])` this mirrors:
// a response carrying no array at all printed an empty one, never null.
func innerDocument(raw []byte, key string) []byte {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw
	}
	v, ok := m[key]
	if !ok {
		return []byte("[]")
	}
	return v
}

// LastRaw is the bytes of the most recent GET this adapter made, kept for
// --json-raw in the same spirit as the CLI's gating sender keeping a write's last payload:
// tracker.Issue is deliberately the only thing Issue and Attachments return,
// but the server's own payload is still owed to anyone who asks for it by
// name, and this is the only place that still has it. "Most recent" is exact
// rather than loose -- fetchIssue is one request, and a caller wanting a
// particular response's bytes must read this right after making it.
//
// What is owed is the output as it was, not the body as it arrived: where a
// command has only ever printed one array out of an envelope, that is what
// lands here. See innerDocument.
func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// CustomFields is every custom field the issue has a value in, named (#216).
// One request: fields=*all brings every value, and expand=names brings the
// id-to-name map with them, so nothing is guessed and no field list is
// fetched. An absent or empty value is left out -- the question is "which
// fields does this issue use", and a screen's worth of nulls answers nothing.
func (a *Adapter) CustomFields(ctx context.Context, key string) ([]tracker.CustomField, error) {
	var d struct {
		Fields map[string]any    `json:"fields"`
		Names  map[string]string `json:"names"`
	}
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/issue/"+key,
		url.Values{"fields": {"*all"}, "expand": {"names"}}, &d)
	if err != nil {
		return nil, err
	}
	a.lastRaw = raw
	var out []tracker.CustomField
	for id, v := range d.Fields {
		if !strings.HasPrefix(id, "customfield_") || v == nil {
			continue
		}
		text := strings.TrimSpace(markup.WikiToText(fieldText(v)))
		if text == "" {
			continue
		}
		name := d.Names[id]
		if name == "" {
			name = id
		}
		out = append(out, tracker.CustomField{ID: id, Name: name, Value: text, ValueIDs: fieldIDs(v)})
	}
	sort.Slice(out, func(i, j int) bool {
		if !strings.EqualFold(out[i].Name, out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
