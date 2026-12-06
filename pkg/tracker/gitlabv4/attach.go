package gitlabv4

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// wireUpload is POST /projects/:id/uploads' reply. Measured on gitlab.com
// 2026-09-30: every field below came back, and the note posted with the
// markdown link as its body was stored verbatim.
type wireUpload struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	FullPath string `json:"full_path"`
	Markdown string `json:"markdown"`
}

// Attach uploads each file as a project file and posts one note linking them.
//
// Two facts about GitLab decide the shape. An upload takes ONE file, so a
// set is one request per file. And an upload is a project file that nothing
// on the issue shows until something links it, so the note is what makes it
// an attachment at all -- a note rather than a description edit, because a
// note only adds and cannot overwrite a concurrent edit.
//
// The note's body is the links GitLab returned, one per line, and nothing
// else: it is prose other people read on a shared server.
//
// Nothing is retried, and nothing is undone. GitLab's API gives a token no
// way to delete an upload, so a failure part-way says exactly what is now
// orphaned, and a failed note hands back the links to post by hand.
func (a *Adapter) Attach(ctx context.Context, key string, files []tracker.Upload) (*tracker.Attached, error) {
	r, err := a.parseKey(key)
	if err != nil {
		return nil, err
	}
	var (
		uploaded []wireUpload
		raws     []json.RawMessage
		links    []string
		dryRun   bool
	)
	for i, f := range files {
		raw, err := a.send(ctx, "POST", base(r.Project)+"/uploads", nil, transport.Multipart{
			Field: "file",
			Files: []transport.File{{Name: f.Name, Content: f.Content}},
		})
		if err != nil {
			return nil, uploadFailed(r.Project, files[:i], f.Name, err)
		}
		if raw == nil {
			// --dry-run: no reply, so no link. The note is still shown,
			// saying which upload's link would stand where.
			dryRun = true
			links = append(links, fmt.Sprintf("[%s](<link from upload %d>)", f.Name, i+1))
			continue
		}
		var u wireUpload
		if err := json.Unmarshal(raw, &u); err != nil || u.Markdown == "" {
			return nil, fmt.Errorf("%s was uploaded to %s, but GitLab's reply carried no link to post, so "+
				"no note was written; it is an orphaned project file", f.Name, r.Project)
		}
		uploaded = append(uploaded, u)
		raws = append(raws, raw)
		links = append(links, u.Markdown)
	}
	body := strings.Join(links, "\n")
	noteRaw, err := a.send(ctx, "POST", a.issuePath(r)+"/notes", nil, jsonorder.New().Set("body", body))
	if err != nil {
		return nil, fmt.Errorf("every file was uploaded to %s, but the note linking them on %s was not "+
			"posted: %w\n  nothing on the issue shows them; post these links yourself:\n%s",
			r.Project, r, err, indent(body))
	}
	if dryRun || noteRaw == nil {
		return nil, nil
	}
	var note struct {
		ID json.Number `json:"id"`
	}
	_ = json.Unmarshal(noteRaw, &note)

	out := &tracker.Attached{Note: note.ID.String()}
	for i, u := range uploaded {
		size := int64(len(files[i].Content))
		at := tracker.Attachment{Filename: files[i].Name, Size: &size}
		if u.ID != 0 {
			at.ID = strconv.FormatInt(u.ID, 10)
		}
		if u.FullPath != "" {
			at.URL = "https://" + a.c.Host() + u.FullPath
		}
		out.Attachments = append(out.Attachments, at)
	}
	raw, err := json.Marshal(struct {
		Uploads []json.RawMessage `json:"uploads"`
		Note    json.RawMessage   `json:"note"`
	}{raws, noteRaw})
	if err != nil {
		return nil, err
	}
	out.Raw = raw
	return out, nil
}

func uploadFailed(project string, done []tracker.Upload, failed string, err error) error {
	if len(done) == 0 {
		return fmt.Errorf("uploading %s to %s failed: %w", failed, project, err)
	}
	names := make([]string, len(done))
	for i, d := range done {
		names[i] = d.Name
	}
	return fmt.Errorf("uploading %s to %s failed: %w\n  already uploaded, and orphaned -- no note links them, "+
		"and GitLab's API cannot delete them: %s", failed, project, err, strings.Join(names, ", "))
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}

var _ tracker.IssueAttacher = (*Adapter)(nil)
