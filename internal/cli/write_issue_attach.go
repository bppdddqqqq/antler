package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// maxUploadBytes caps each file AND the whole set. The upload is built in
// memory -- write.Call has to be able to describe the body before it sends
// it, and the body is copied on its way to the wire -- so the cap is what
// stops a mistyped path to a disk image, or a glob matching a hundred logs,
// from being read whole. It is the download cap too, attachment-get's, so a
// file this tool attached is one it can fetch back. A var so a test can lower
// it.
var maxUploadBytes int64 = maxAttachmentBytes

// ---------- issue-attach ----------

func issueAttachRegistration() registration {
	const blurb = "WRITE: attach files to an issue (not GitHub)"
	return registration{
		spec: Spec{
			Name: "attach",
			Args: []Arg{
				{Name: "key"},
				{Name: "file", Nargs: "+", Help: "a file to upload; repeatable", InputFile: true},
			},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: writeFlags(),
		},
		help:   blurb,
		writes: scopeShared,
		group:  "issue",
		// No retired name: attach never existed as a flat command, so there
		// is no old spelling to keep resolving.
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runIssueAttach)
		},
	}
}

func runIssueAttach(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	// Asked for before anything else, as voting and linking are: a tracker
	// without uploads should say so rather than fail downstream.
	attacher, sender, err := env.issueAttacher(flags)
	if err != nil {
		return err
	}
	key := args[0]
	// Every file is checked and read before the issue is, so a typo in the
	// third path is found before anything is asked or sent -- not after the
	// first two landed.
	files, err := readUploads(args[1:])
	if err != nil {
		return err
	}
	iss, err := env.issueForWrite(ctx, key)
	if err != nil {
		return err
	}
	noun := "files"
	if len(files) == 1 {
		noun = "file"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  ATTACH %d %s to %s (%s)?\n    %s", len(files), noun, key,
		render.Line(iss.Summary), env.jiraURL(key))
	for _, f := range files {
		n := int64(len(f.Content))
		fmt.Fprintf(&b, "\n    %s (%s)", render.Line(f.Name), render.HumanSize(&n))
	}
	// Said in the prompt because it is not what "attach" means on Jira, and
	// the second half -- a note everyone watching the issue is told about
	// -- is the part a person would not expect.
	if env.settingSection(config.RoleIssues) == "gitlab" {
		fmt.Fprintf(&b, "\n  Each file becomes a project file, linked from one new note on the issue.")
	}
	approval, err := write.Confirm(env.gate(flags), b.String())
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := attacher.Attach(ctx, key, files)
	if err != nil || res == nil {
		return err
	}
	switch asJSON, raw := env.jsonMode(); {
	case raw:
		_, err := render.EmitRaw(env.Stdout, res.Raw, true)
		return err
	case asJSON:
		_, err := render.Emit(env.Stdout, res, true)
		return err
	}
	// The closing lines name what the SERVER reports it created, not the
	// files sent, so an upload it renamed or dropped reads as it has it.
	fmt.Fprintln(env.Stdout)
	for _, a := range res.Attachments {
		if a.URL != "" {
			// A project file: its own link is the one worth having, since
			// the issue's link shows it only through the note.
			fmt.Fprintf(env.Stdout, "  uploaded %s (%s) for %s\n    %s\n",
				render.Line(a.Filename), render.HumanSize(a.Size), key, render.Line(a.URL))
			continue
		}
		fmt.Fprintf(env.Stdout, "  attached %s (id %s, %s) to %s\n",
			render.Line(a.Filename), a.ID, render.HumanSize(a.Size), key)
	}
	if res.Note != "" {
		fmt.Fprintf(env.Stdout, "  linked from note %s on %s\n", res.Note, key)
	}
	fmt.Fprintf(env.Stdout, "  %s\n", env.jiraURL(key))
	return nil
}

// readUploads checks and reads every path, refusing the whole set on the
// first bad one. Two paths with one base name are refused too: Jira would
// keep both under one filename, and `antler issue attachment-get --name` could
// then fetch neither without an id.
func readUploads(paths []string) ([]tracker.Upload, error) {
	seen := map[string]string{}
	out := make([]tracker.Upload, 0, len(paths))
	var total int64
	for _, p := range paths {
		name := filepath.Base(p)
		if prev, dup := seen[name]; dup {
			return nil, fmt.Errorf("cannot attach %s and %s together: both named %s", prev, p, name)
		}
		seen[name] = p
		content, err := readUpload(p)
		if err != nil {
			return nil, err
		}
		if total += int64(len(content)); total > maxUploadBytes {
			return nil, fmt.Errorf("cannot attach these files together: they come to more than the %d bytes this tool uploads at once",
				maxUploadBytes)
		}
		out = append(out, tracker.Upload{Name: name, Content: content})
	}
	return out, nil
}

// readUpload checks and reads one path through ONE open file, so what is
// checked is what is read: a path swapped between a stat and a read could
// otherwise be a FIFO that blocks the read, or a file grown past the cap.
// A non-regular path is refused before it is opened, because opening a FIFO
// blocks too; the handle's own stat then confirms nothing changed meanwhile.
func readUpload(p string) ([]byte, error) {
	if st, err := os.Stat(p); err != nil {
		return nil, fmt.Errorf("cannot attach %s: %v", p, err)
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot attach %s: not a regular file", p)
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot attach %s: %v", p, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("cannot attach %s: %v", p, err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot attach %s: not a regular file", p)
	}
	if st.Size() == 0 {
		return nil, fmt.Errorf("cannot attach %s: it is empty", p)
	}
	if st.Size() > maxUploadBytes {
		return nil, fmt.Errorf("cannot attach %s: %d bytes is larger than the %d this tool uploads",
			p, st.Size(), maxUploadBytes)
	}
	content, err := io.ReadAll(io.LimitReader(f, maxUploadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot attach %s: %v", p, err)
	}
	if int64(len(content)) > maxUploadBytes {
		return nil, fmt.Errorf("cannot attach %s: it grew past the %d bytes this tool uploads while it was read",
			p, maxUploadBytes)
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("cannot attach %s: it is empty", p)
	}
	return content, nil
}
