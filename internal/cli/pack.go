package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/pack"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// ---------- pack ----------
//
// A pack is a directory of organisation profiles and plugins, installed from
// git or from a downloaded archive into <config>/packs/<name>/; both routes
// produce the same tree. antler makes no network call for one: git fetches
// with the person's own credentials, and an archive is downloaded by
// whatever they like.
//
// Installing one changes which organisations, sources and projects every
// later command resolves against, and which hosts the person's tokens are
// sent to, so it goes through the write gate like a server write: the gate
// prints everything the pack declares, and refuses without a terminal unless
// --yes. It is scopeConfig, which keeps it off the MCP server.

func packAddRegistration() registration {
	const help = "install a pack from a git repository or a downloaded .zip/.tar.gz, after showing what it declares"
	return registration{
		spec: Spec{
			Name: "add",
			Args: []Arg{{Name: "source", Help: "a git URL or path, or a .zip / .tar.gz file",
				// Only when it is a file: a git URL is not one, and __classify leaves it out.
				InputFile: true, IsFile: packSourceIsFile}},
			Flags: []Flag{
				{Long: "--ref", Kind: String, Help: "a branch or tag to track (git only; the remote's default branch otherwise)"},
				{Long: "--sha256", Kind: String, Help: "the archive's published sha256, checked before anything is extracted (archive only)"},
				{Long: "--force", Kind: Bool, Help: "replace an installed pack of the same name, or install an older or equal version of a file pack"},
				{Long: "--yes", Kind: Bool, Help: "install without asking (required when stdin is not a terminal)"},
				{Long: "--dry-run", Kind: Bool, Help: "validate the pack and show what it declares, and install nothing"},
			},
		},
		help:   help,
		writes: scopeConfig,
		group:  "pack",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runPackAdd)
		},
	}
}

// fetched is a pack's tree in a stage, and how it got there.
type fetched struct {
	stage string
	rec   pack.Record
	file  bool // an archive, whose version is compared with the installed one
}

func runPackAdd(env *Env, spec Spec, flags flagLookup, args []string) error {
	source := args[0]
	ref, sum := flags.String("ref"), flags.String("sha256")
	force := flags.Bool("force")
	g := env.gate(flags)

	root := config.PacksDir()
	if root == "" {
		return fmt.Errorf("there is no config directory to install a pack into")
	}

	if err := refuseBeforeFetching(g); err != nil {
		return err
	}

	// A first install makes the packs directory for its stage. Refused, it
	// takes it away again, so a refusal leaves nothing behind; this defer
	// runs after the stage's own removal below. os.Remove leaves a directory
	// anything else has been put in since.
	done := false
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		defer func() {
			if !done {
				os.Remove(root)
			}
		}()
	}

	f, err := fetchPack(gitContext(g), source, ref, sum, root, g.DryRun)
	if f.stage != "" {
		// Every refusal and the dry run leave nothing behind. After a
		// successful swap the stage path no longer exists.
		defer os.RemoveAll(f.stage)
	}
	if err != nil {
		return err
	}

	m, err := stagedManifest(f.stage, source)
	if err != nil {
		return err
	}
	name := m.Name

	if err := refuseANonDirectory(root, name, "add the pack again"); err != nil {
		return err
	}
	if err := recoverPack(g, root, name); err != nil {
		return err
	}
	found, err := discoverWarning(env)
	if err != nil {
		return err
	}
	// The pack's own installed copy is what this install replaces, never a
	// second claimant: leaving it in would refuse an update that moves a
	// source's host as one key at two hosts, and that move is said by the
	// summary instead (ruling 6). A skipped pack's claims stay in: it loads
	// again once antler is updated, with its keys still at its hosts.
	if err := found.CheckSkippedClaims(name); err != nil {
		return err
	}
	others := found.Others(name)

	c, err := pack.Validate(f.stage, others, found.OtherProjects(name))
	if err != nil {
		return err
	}
	if err := pack.WriteMarketplace(f.stage, c); err != nil {
		return err
	}

	installed := installedPack(root, name, found)
	installedVersion := ""
	if installed != nil {
		installedVersion = installed.version()
		if !force {
			return installedRefusal(name, installed, m, f.file)
		}
	}

	var before *pack.Contents
	var orphans []orphan
	var installedDocs []*config.Document
	if installed != nil {
		before = installed.contents
		installedDocs = installed.contents.Docs
		orphans = orphanedBy(installedDocs, c.Docs, others)
	}
	dest := filepath.Join(root, name)
	f.rec.Version = m.Version
	summary := packSummary("INSTALL", installed.shown(c), f.rec, installedVersion, pack.Diff(before, c), dest, orphans,
		revivedBy(installedDocs, c.Docs, others))
	a, err := write.Confirm(g, summary)
	if err != nil {
		return err
	}

	// Into the stage, before the swap: the record arrives with the tree in
	// one rename, so no crash can leave a live pack without one.
	if !g.DryRun {
		f.rec.Installed = time.Now().UTC().Format(time.RFC3339)
		if err := pack.WriteRecord(f.stage, f.rec); err != nil {
			return err
		}
	}
	if err := pack.Swap(a, g, root, name, f.stage); err != nil {
		return err
	}
	if g.DryRun {
		return nil
	}
	done = true
	fmt.Fprintf(env.Stdout, "installed pack %s %s into %s\n", name, m.Version, render.Tilde(dest))
	if len(c.Plugins) > 0 {
		fmt.Fprintf(env.Stdout, "run ./install.sh to register its plugins (marketplace %s) in the clones that use them\n", name)
	}
	return nil
}

// refuseBeforeFetching is the gate's own refusal, said before anything is
// fetched: the gate itself only asks once the pack has been read, and a git
// fetch with the person's credentials -- a password prompt, a passphrase --
// that is certain to be refused afterwards is a fetch nobody should be made
// to answer, least of all an agent. pack remove fetches nothing, and says it
// first for the same reason: nothing is read or restored for a refusal.
func refuseBeforeFetching(g write.Gate) error {
	if !g.Yes && !g.DryRun && !g.StdinIsTTY {
		return write.ErrNoConfirmation
	}
	return nil
}

// refuseANonDirectory refuses a link or a file at root/name. It runs before
// Recover, which would read a link there as a live copy and trash the old
// ones beside it, and before a swap or a remove, which would rename it away.
// Nothing antler installs is a link, so somebody made it by hand, and it is
// theirs to take down. then is what to do once they have, "" for nothing.
func refuseANonDirectory(root, name, then string) error {
	if st, err := os.Lstat(filepath.Join(root, name)); err == nil && !st.IsDir() {
		msg := fmt.Sprintf("%s is not a directory antler installed (a symlink or a file); remove it yourself",
			render.Tilde(filepath.Join(root, name)))
		if then != "" {
			msg += ", then " + then
		}
		return errors.New(msg)
	}
	return nil
}

// recoverPack runs before anything is read about name's installed copy, so a
// crash between a swap's two renames reads as the pack the person still has
// rather than as no pack at all (ruling 12) -- for a remove, too, which
// would otherwise answer "not installed" and leave the copy for a later
// Recover to bring back. Never under --dry-run: it renames.
func recoverPack(g write.Gate, root, name string) error {
	if g.DryRun {
		return nil
	}
	restored, err := pack.Recover(root, name)
	if err != nil {
		return err
	}
	if restored {
		fmt.Fprintf(g.Stdout, "restored %s from an interrupted update\n", name)
	}
	return nil
}

// gitContext is the context a pack's git calls run under. At a terminal it
// is an ordinary one: behind the write gate, a private pack's https password
// or ssh passphrase is the person's own to type. Without one -- which a
// --dry-run or --yes lets through the gate -- it is pack.Unattended, so git
// fails rather than asking: an askpass or passphrase prompt reads /dev/tty,
// and an agent with no terminal to answer it would hang until killed.
func gitContext(g write.Gate) context.Context {
	if g.StdinIsTTY {
		return context.Background()
	}
	return pack.Unattended(context.Background())
}

// discoverWarning is config.DiscoverAll, saying each skipped pack on stderr.
func discoverWarning(env *Env) (*config.Discovery, error) {
	found, err := config.DiscoverAll()
	if err != nil {
		return nil, err
	}
	for _, s := range found.Warnings {
		fmt.Fprintf(env.Stderr, "antler: warning: %s\n", s)
	}
	return found, nil
}

// fetchPack puts source's tree into a fresh stage: an archive extracted, a
// repository cloned. The stage is under root, beside the live copies, so
// the swap is a rename -- except under --dry-run, which swaps nothing and
// must change nothing on disk, so it stages in the system's temporary
// directory and never creates root.
//
// The stage is returned whenever one was made, error or not, for the caller
// to remove.
func fetchPack(ctx context.Context, source, ref, sum, root string, dryRun bool) (fetched, error) {
	var f fetched
	st, statErr := os.Stat(source)
	isArchive := pack.ArchiveKind(source) != "" && statErr == nil && st.Mode().IsRegular()
	switch {
	case isArchive:
		if ref != "" {
			return f, fmt.Errorf("--ref names a git branch or tag, and %s is an archive; leave it out", source)
		}
	case pack.ArchiveKind(source) != "" && errors.Is(statErr, fs.ErrNotExist) && !strings.Contains(source, "://"):
		// Spelled like an archive and not there: saying so beats git's
		// "repository does not exist" about a file nobody meant to clone.
		return f, statErr
	case statErr == nil && st.IsDir():
		if _, err := os.Stat(filepath.Join(source, ".git")); err != nil {
			return f, fmt.Errorf("%s is a directory but not a git repository; make it one, or pack it as a .zip or .tar.gz", source)
		}
	}
	if !isArchive && sum != "" {
		// DisplayURL: this refusal comes before CheckGitURL's, so the source
		// may still carry a password.
		return f, fmt.Errorf("--sha256 checks a downloaded archive, and %s is a git source; leave it out", pack.DisplayURL(source))
	}
	if !isArchive {
		if err := pack.CheckGitURL(source); err != nil {
			return f, err
		}
	}

	var err error
	if dryRun {
		f.stage, err = os.MkdirTemp("", "antler-pack-")
	} else {
		f.stage, err = pack.Stage(root)
	}
	if err != nil {
		return f, err
	}

	if isArchive {
		// One read: the bytes checked against --sha256 and recorded are the
		// bytes extracted, and nothing is extracted from a file that is not
		// the published one.
		digest, err := pack.ExtractVerified(source, sum, f.stage, pack.DefaultLimits)
		if err != nil {
			return f, err
		}
		f.file = true
		f.rec = pack.Record{Source: "file", File: filepath.Base(source), SHA256: digest}
		return f, nil
	}

	// A local repository is recorded by its absolute path, so pack update
	// finds it again from any directory.
	url := source
	if statErr == nil && st.IsDir() {
		if abs, err := filepath.Abs(source); err == nil {
			url = abs
		}
	}
	// ctx is gitContext's: at a terminal a private pack's https password or
	// ssh passphrase is the person's to type, and without one git must not
	// ask at all.
	commit, r, err := pack.Clone(ctx, url, ref, f.stage)
	if err != nil {
		return f, err
	}
	f.rec = pack.Record{Source: "git", URL: url, Ref: r.String(), RefKind: r.Kind, Commit: commit}
	return f, nil
}

// stagedManifest reads the staged tree's manifest, naming source rather than
// the stage when there is none: the stage's name says nothing to the person.
func stagedManifest(stage, source string) (*pack.Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(stage, config.PackManifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s has no %s at its root; is it a pack?", pack.DisplayURL(source), config.PackManifestName)
	}
	if err != nil {
		return nil, err
	}
	return pack.ParseManifest(raw, config.PackManifestName)
}

// installedCopy is what is installed under a pack's name, as far as it reads.
type installedCopy struct {
	entry    pack.Installed
	contents *pack.Contents // what Diff compares against; never nil
}

// shown is c as the summary shows it over this installed copy. When the copy
// cannot be read the diff stands on its discovered profiles alone, which is
// nothing when discovery skipped the pack: a source moved to a new host
// would go unsaid, so the summary says it cannot say. A nil copy is a first
// install, and c is shown as it is.
func (i *installedCopy) shown(c *pack.Contents) *pack.Contents {
	if i == nil || i.entry.Contents != nil {
		return c
	}
	cp := *c
	cp.Warnings = append([]string{fmt.Sprintf(
		"the installed copy could not be read (%v), so what this changes about it, host moves included, cannot be shown",
		i.entry.Err)}, c.Warnings...)
	return &cp
}

func (i *installedCopy) version() string {
	switch {
	case i.entry.Manifest != nil:
		return i.entry.Manifest.Version
	case i.entry.Record != nil:
		return i.entry.Record.Version
	}
	return "an unreadable version"
}

// installedPack is root/name when it is installed, nil otherwise. A copy
// that no longer validates -- an antler downgrade, a hand edit -- still
// counts as installed, and its profiles as discovered stand in for its
// contents, so the summary still says what the update changes about them.
func installedPack(root, name string, found *config.Discovery) *installedCopy {
	if _, err := os.Lstat(filepath.Join(root, name)); err != nil {
		return nil
	}
	docs := found.Docs
	for _, e := range pack.List(root, othersOf(found)) {
		if e.Name != name {
			continue
		}
		i := &installedCopy{entry: e, contents: e.Contents}
		if i.contents == nil {
			i.contents = &pack.Contents{}
			for _, d := range docs {
				if config.PackOf(d.Origin) == name {
					i.contents.Docs = append(i.contents.Docs, d)
				}
			}
			// Its project configs too, so an update over it diffs a
			// project it already had as a change, not an addition.
			for _, p := range found.Projects {
				if config.ProjectPackOf(p.Origin) == name {
					i.contents.Projects = append(i.contents.Projects, p)
				}
			}
		}
		return i
	}
	return nil
}

// othersOf is what each installed pack is read against: every discovered
// document and central project config but its own.
func othersOf(found *config.Discovery) func(string) ([]*config.Document, []*config.ProjectConfig) {
	return func(n string) ([]*config.Document, []*config.ProjectConfig) {
		return config.NotFromPack(found.Docs, n), found.OtherProjects(n)
	}
}

// installedRefusal is ruling 14 for a pack already installed without
// --force. A file whose version is not newer says that first, since it is
// what --force would have to override; anything else points at pack update.
func installedRefusal(name string, i *installedCopy, m *pack.Manifest, file bool) error {
	if file && i.entry.Manifest != nil {
		switch m.Parsed.Compare(i.entry.Manifest.Parsed) {
		case -1:
			return fmt.Errorf("pack %s %s is older than the installed %s; --force installs it anyway", name, m.Version, i.entry.Manifest.Version)
		case 0:
			return fmt.Errorf("pack %s %s is already installed; --force reinstalls it", name, m.Version)
		}
	}
	origin := "no install record"
	if i.entry.Record != nil {
		origin = i.entry.Record.Origin()
	}
	return fmt.Errorf("pack %s is already installed (%s, %s); update it with antler pack update %s, or replace it with --force",
		name, origin, i.version(), name)
}

func packUpdateRegistration() registration {
	const help = "fetch a git pack's tracked branch or tag, show what changed, and swap it in after asking"
	return registration{
		spec: Spec{
			Name: "update",
			Args: []Arg{{Name: "name", Nargs: "?", Help: "the installed pack to update; every git pack when left out"}},
			Flags: []Flag{
				{Long: "--yes", Kind: Bool, Help: "update without asking (required when stdin is not a terminal)"},
				{Long: "--dry-run", Kind: Bool, Help: "fetch into a scratch copy and show what would change, and swap nothing"},
			},
		},
		help:   help,
		writes: scopeConfig,
		group:  "pack",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runPackUpdate)
		},
	}
}

func packListRegistration() registration {
	const help = "every installed pack, where it came from, its version and when it was installed"
	return registration{
		spec:  Spec{Name: "list"},
		help:  help,
		group: "pack",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runPackList)
		},
	}
}

func packRemoveRegistration() registration {
	const help = "remove an installed pack, its profiles and its plugins, after asking"
	return registration{
		spec: Spec{
			Name: "remove",
			Args: []Arg{{Name: "name", Help: "the installed pack's name, as antler pack list prints it"}},
			Flags: []Flag{
				{Long: "--yes", Kind: Bool, Help: "remove without asking (required when stdin is not a terminal)"},
				{Long: "--dry-run", Kind: Bool, Help: "show what would be removed, and remove nothing"},
			},
		},
		help: help,
		// Ruling 13: it removes organisations every later command resolves
		// against, so it is gated like an install. profile remove is not, and
		// that asymmetry is deliberate: a pack is a set of organisations and
		// the plugins that go with them, and a person removing one should
		// see the set before it goes.
		writes: scopeConfig,
		group:  "pack",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runPackRemove)
		},
	}
}

// ---------- pack update ----------

func runPackUpdate(env *Env, spec Spec, flags flagLookup, args []string) error {
	g := env.gate(flags)
	root := config.PacksDir()
	if root == "" {
		return fmt.Errorf("there is no config directory, so no pack is installed")
	}
	if err := refuseBeforeFetching(g); err != nil {
		return err
	}
	// Once, here, rather than per pack: each pack re-reads discovery, since
	// the one before it may have changed what the next is checked against,
	// and a skipped pack would otherwise be warned about once per pack.
	if _, err := discoverWarning(env); err != nil {
		return err
	}
	if len(args) > 0 {
		name := args[0]
		if err := pack.CheckName(name); err != nil {
			return err
		}
		return updatePack(env, g, root, name, true)
	}

	names := pack.Names(root)
	if len(names) == 0 {
		fmt.Fprintf(env.Stdout, "no packs installed.\n")
		return nil
	}
	failed := 0
	for _, name := range names {
		err := updatePack(env, g, root, name, false)
		switch {
		case errors.Is(err, write.ErrAborted):
			// A "no" to one pack is an answer, not a failure: the rest are
			// still asked.
			fmt.Fprintf(env.Stdout, "pack %s was not updated\n", name)
		case err != nil:
			fmt.Fprintf(env.Stderr, "antler: %v\n", err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d packs were not updated", failed, len(names))
	}
	return nil
}

// updatePack updates one pack. named says the person asked for it by name,
// which makes a file pack a refusal rather than a skip.
func updatePack(env *Env, g write.Gate, root, name string, named bool) error {
	if err := refuseANonDirectory(root, name, "add the pack again"); err != nil {
		return err
	}
	if err := recoverPack(g, root, name); err != nil {
		return err
	}
	found, err := config.DiscoverAll()
	if err != nil {
		return err
	}
	installed := installedPack(root, name, found)
	if installed == nil {
		return notInstalled(root, name)
	}
	rec := installed.entry.Record
	if rec == nil {
		return fmt.Errorf("pack %s was not updated: its install record cannot be read (%v), so where it came from is unknown; "+
			"replace it with antler pack add <source> --force", name, installed.entry.Err)
	}
	switch rec.Source {
	case "file":
		if !named {
			fmt.Fprintf(env.Stdout, "pack %s was installed from file %s; skipped -- download a newer archive and run antler pack add <newer file>\n",
				name, render.Line(rec.File))
			return nil
		}
		return fmt.Errorf("pack %s was installed from file %s; download a newer archive and run antler pack add <newer file>", name, render.Line(rec.File))
	case "git":
	default:
		return fmt.Errorf("pack %s was not updated: its install record names source %q, which this antler does not know", name, rec.Source)
	}

	// The pack's own installed copy is what this update replaces, never a
	// second claimant (ruling 6); a host move is said by the summary. A
	// skipped pack's claims stay in, as they do for pack add.
	if err := found.CheckSkippedClaims(name); err != nil {
		return fmt.Errorf("pack %s was not updated: %w", name, err)
	}
	err = updateGitPack(env, g, root, name, installed, *rec, found.Others(name), found.OtherProjects(name))
	if err != nil && !errors.Is(err, write.ErrAborted) {
		return fmt.Errorf("pack %s was not updated: %w; the installed %s stays", name, err, installed.version())
	}
	return err
}

// updateGitPack is ruling 11: fetch into the live clone, which only moves
// its remote-tracking refs, so it keeps serving; stop if the target is
// what is checked out; otherwise clone the live copy locally into a stage at
// the target, validate it, ask, and swap.
//
// Under --dry-run the live clone is not fetched into, because a dry run
// changes nothing on disk: a scratch clone of it is, and the stage is cloned
// from that. Both are in the system's temporary directory.
func updateGitPack(env *Env, g write.Gate, root, name string, installed *installedCopy, rec pack.Record,
	others []*config.Document, otherProjects []*config.ProjectConfig) error {
	ctx := gitContext(g)
	live := filepath.Join(root, name)
	r := pack.GitRef{Name: rec.Ref, Kind: rec.RefKind}
	head, err := pack.Head(ctx, live)
	if err != nil {
		return err
	}

	from := live
	if g.DryRun {
		scratch, err := os.MkdirTemp("", "antler-pack-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		if err := pack.CloneLocal(ctx, live, scratch, head, rec.URL); err != nil {
			return err
		}
		from = scratch
	}
	target, err := pack.FetchTarget(ctx, from, r)
	if err != nil {
		return err
	}
	if target == head {
		fmt.Fprintf(env.Stdout, "pack %s is up to date (%s at %s)\n", name, render.Line(installed.version()), shortHex(head, 8))
		return nil
	}

	var stage string
	if g.DryRun {
		stage, err = os.MkdirTemp("", "antler-pack-")
	} else {
		stage, err = pack.Stage(root)
	}
	if err != nil {
		return err
	}
	// After a successful swap the stage path no longer exists.
	defer os.RemoveAll(stage)
	if err := pack.CloneLocal(ctx, from, stage, target, rec.URL); err != nil {
		return err
	}
	m, err := stagedManifest(stage, rec.Origin())
	if err != nil {
		return err
	}
	if m.Name != name {
		// Swapped in under the old name, its directory and its manifest
		// would disagree about which pack this is, and so would its
		// marketplace.
		return fmt.Errorf("%s now declares itself pack %s; install it under that name with antler pack add %s, and remove this one with antler pack remove %s",
			render.Line(rec.Origin()), render.Line(m.Name), render.Line(pack.DisplayURL(rec.URL)), name)
	}
	c, err := pack.Validate(stage, others, otherProjects)
	if err != nil {
		return err
	}
	if err := pack.WriteMarketplace(stage, c); err != nil {
		return err
	}

	next := rec
	next.Commit, next.Version, next.Installed = target, m.Version, ""
	summary := packSummary("UPDATE", installed.shown(c), next, installed.version(), pack.Diff(installed.contents, c), live,
		orphanedBy(installed.contents.Docs, c.Docs, others), revivedBy(installed.contents.Docs, c.Docs, others))
	a, err := write.Confirm(g, summary)
	if err != nil {
		return err
	}
	// Into the stage, before the swap, as pack add does: the record arrives
	// with the tree in one rename.
	if !g.DryRun {
		next.Installed = time.Now().UTC().Format(time.RFC3339)
		if err := pack.WriteRecord(stage, next); err != nil {
			return err
		}
	}
	if err := pack.Swap(a, g, root, name, stage); err != nil {
		return err
	}
	if g.DryRun {
		return nil
	}
	fmt.Fprintf(env.Stdout, "updated pack %s %s -> %s\n", name, render.Line(installed.version()), m.Version)
	if len(c.Plugins) > 0 {
		fmt.Fprintf(env.Stdout, "run ./install.sh to refresh its plugins (marketplace %s) in the clones that use them\n", name)
	}
	return nil
}

// notInstalled is the refusal for a name with no live copy, naming what is
// installed. A name only an interrupted swap's old copy holds is reached
// only under --dry-run, which may not restore it, so it says so rather than
// "not installed" about a pack the next real run will find.
func notInstalled(root, name string) error {
	names := pack.Names(root)
	for _, n := range names {
		if n == name {
			return fmt.Errorf("pack %s is held only by the copy an interrupted update left in %s; run this again without --dry-run, which restores it first",
				name, render.Tilde(root))
		}
	}
	msg := fmt.Sprintf("no pack %q is installed in %s", name, render.Tilde(root))
	if len(names) > 0 {
		msg += "; installed: " + strings.Join(names, ", ")
	}
	return errors.New(msg)
}

// ---------- pack remove ----------

func runPackRemove(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	g := env.gate(flags)
	if err := pack.CheckName(name); err != nil {
		return err
	}
	root := config.PacksDir()
	if root == "" {
		return fmt.Errorf("there is no config directory, so no pack is installed")
	}
	if err := refuseBeforeFetching(g); err != nil {
		return err
	}
	if err := refuseANonDirectory(root, name, ""); err != nil {
		return err
	}
	if err := recoverPack(g, root, name); err != nil {
		return err
	}
	found, err := discoverWarning(env)
	if err != nil {
		return err
	}
	installed := installedPack(root, name, found)
	if installed == nil {
		return notInstalled(root, name)
	}

	dest := filepath.Join(root, name)
	var unreadable error
	if installed.entry.Contents == nil {
		unreadable = installed.entry.Err
	}
	// Read before the remove: afterwards there is nothing to ask. A copy
	// that no longer validates lists no plugins, but may still have them.
	plugins := len(installed.contents.Plugins) > 0
	if st, err := os.Stat(filepath.Join(dest, "plugins")); err == nil && st.IsDir() {
		plugins = true
	}
	orphans := orphanedBy(installed.contents.Docs, nil, found.Others(name))
	a, err := write.Confirm(g, packRemoveSummary(name, installed.version(), installed.contents, dest, unreadable, orphans))
	if err != nil {
		return err
	}
	if err := pack.Remove(a, g, root, name); err != nil {
		return err
	}
	if g.DryRun {
		return nil
	}
	fmt.Fprintf(env.Stdout, "removed pack %s\n", name)
	if plugins {
		fmt.Fprintf(env.Stdout, "run ./install.sh to unregister its marketplace %s and its plugins\n", name)
	}
	return nil
}

// revivedBy is every organisation outside the pack that is declared but
// does not resolve with the pack's installed documents (nil: none, a first
// install) and will with the staged ones -- the reverse of orphanedBy, and
// as much a change to that organisation's work (final review I1).
func revivedBy(installed, staged, others []*config.Document) map[string]bool {
	before := config.BuildCatalog(pack.InDiscoveryOrder(others, installed))
	after := config.BuildCatalog(pack.InDiscoveryOrder(others, staged))
	out := map[string]bool{}
	for n, o := range before.Organisations {
		if o.Declares() && o.Broken != "" && after.Resolvable(n) == nil {
			out[n] = true
		}
	}
	return out
}

// orphan is an installed organisation outside a pack that resolves now and
// will not once the pack is updated or removed, because its lineage runs
// through the pack's organisation Extends (the nearest). Reason is why it
// will not, as the catalog says it at load.
type orphan struct{ Org, Origin, Extends, Reason string }

// orphanedBy is every orphan of replacing the pack's installed documents by
// staged ones (nil for a remove), each catalog read in discovery order.
// Neither is refused -- a broken organisation refuses only itself (ruling 6)
// -- but the person is told before saying yes: an update that renames,
// drops or re-parents a parent into a cycle breaks its children as surely
// as a remove does (ruling 8).
func orphanedBy(installed, staged, others []*config.Document) []orphan {
	ours, packDoc := map[string]bool{}, map[string]bool{}
	for _, docs := range [][]*config.Document{installed, staged} {
		for _, d := range docs {
			packDoc[d.Origin] = true
		}
	}
	for _, d := range installed {
		for n, o := range d.Organisations {
			if o.Declares() {
				ours[n] = true
			}
		}
	}
	if len(ours) == 0 {
		return nil
	}
	before := config.BuildCatalog(pack.InDiscoveryOrder(others, installed))
	after := config.BuildCatalog(pack.InDiscoveryOrder(others, staged))
	names := make([]string, 0, len(before.Organisations))
	for n := range before.Organisations {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []orphan
	for _, n := range names {
		origin := before.Origin("organisation", n)
		if packDoc[origin] || before.Resolvable(n) != nil || after.Resolvable(n) == nil {
			continue
		}
		for _, a := range before.Organisations[n].Lineage {
			if ours[a] {
				out = append(out, orphan{Org: n, Origin: origin, Extends: a, Reason: after.Organisations[n].Broken})
				break
			}
		}
	}
	return out
}

// packSourceIsFile is whether a `pack add` source is a local file rather than
// a git URL, by the first fork fetchPack takes: a name spelled like an archive
// is a file unless it is a URL. A directory or a bare repository name is a git
// source and is not copied by a queue; a URL ending in .zip is cloned, not read
// from disk (fetchPack's "://" test), so listing it would make a queue refuse
// a call at snapshot for a file that was never going to be read.
func packSourceIsFile(source string) bool {
	return pack.ArchiveKind(source) != "" && !strings.Contains(source, "://")
}
