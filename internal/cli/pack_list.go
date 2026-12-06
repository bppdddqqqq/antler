package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/pack"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// ---------- pack list ----------

// packRow is one row of pack list --json and of context --list --json's
// "packs". install.sh and doctor.sh read these field names (ruling 18).
type packRow struct {
	Name        string   `json:"name"`   // "" for a directory read with no manifest
	Source      string   `json:"source"` // "git" | "file" | "path"
	Origin      string   `json:"origin"` // Record.Origin(), or the directory for "path"
	Version     string   `json:"version"`
	Installed   string   `json:"installed"` // RFC 3339
	Dir         string   `json:"dir"`
	Marketplace string   `json:"marketplace"` // the pack name when it has plugins, else ""
	Plugins     []string `json:"plugins"`     // plugin dirs, [] not null
	Profiles    []string `json:"profiles"`    // profile names, [] not null
	Behind      *int     `json:"behind,omitempty"`
	Fetched     string   `json:"fetched,omitempty"`
	Error       string   `json:"error,omitempty"`
}

func runPackList(env *Env, spec Spec, flags flagLookup, args []string) error {
	rows := packRows(env)
	if handled, err := render.Emit(env.Stdout, rows, env.Opts.JSON); handled {
		return err
	}
	out := env.Stdout
	fmt.Fprintln(out)
	packs := 0
	for _, r := range rows {
		if r.Source != "path" {
			packs++
		}
	}
	if packs == 0 {
		fmt.Fprintf(out, "no packs installed.\n  install one with:  antler pack add <git-url or archive>\n")
		if len(rows) > 0 {
			fmt.Fprintln(out)
		}
	}
	for _, r := range rows {
		name, origin := r.Name, r.Origin
		if name == "" {
			name = "(no manifest)"
		}
		if r.Source == "path" {
			origin = render.Tilde(origin)
		}
		row := fmt.Sprintf("  %-18s %-8s %-40s %s", render.Line(name), render.Line(r.Version), config.ShowValue(origin), dateOf(r.Installed))
		fmt.Fprintf(out, "%s\n", strings.TrimRight(row, " "))
		if len(r.Plugins) > 0 {
			fmt.Fprintf(out, "    plugins  %s\n", shownList(r.Plugins))
		}
		if len(r.Profiles) > 0 {
			fmt.Fprintf(out, "    profiles %s\n", shownList(r.Profiles))
		}
		if r.Behind != nil && *r.Behind > 0 {
			fmt.Fprintf(out, "    behind by %s as of %s; antler pack update %s\n", commits(*r.Behind), fetchedWhen(r.Fetched), r.Name)
		}
		if r.Error != "" {
			fmt.Fprintf(out, "    error  %s\n", render.Line(r.Error))
		}
	}
	return nil
}

// packRows lists the installed packs, then one "path" row for each other
// directory a profile was read from -- the user's profile directory and
// each $ANTLER_PROFILE_PATH directory -- which are the packs with no
// manifest. It never fails: a pack that cannot be read is a row carrying
// why, and so is how far behind a git pack is, which is left out when it
// cannot be counted.
func packRows(env *Env) []packRow {
	rows := []packRow{}
	found, err := config.DiscoverAll()
	if err != nil {
		fmt.Fprintf(env.Stderr, "antler: warning: %v\n", err)
		found = &config.Discovery{}
	}
	docs := found.Docs
	if root := config.PacksDir(); root != "" {
		for _, e := range pack.List(root, othersOf(found)) {
			rows = append(rows, installedRow(e))
		}
		rows = append(rows, interruptedRows(root)...)
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	}
	at := map[string]int{}
	for _, d := range docs {
		if config.PackOf(d.Origin) != "" {
			continue
		}
		dir := filepath.Dir(d.Origin)
		i, ok := at[dir]
		if !ok {
			rows = append(rows, packRow{Source: "path", Origin: dir, Dir: dir, Plugins: []string{}, Profiles: []string{}})
			i = len(rows) - 1
			at[dir] = i
		}
		rows[i].Profiles = append(rows[i].Profiles, d.Name)
	}
	return rows
}

// interruptedRows is a row for each pack a crash between a swap's two
// renames left only as an .old- copy. A read may not restore it -- Recover
// renames -- but it must not drop it either: its organisations are gone
// until the next pack command for that name puts it back, and "not
// installed" would send the person to install it again. Its marketplace
// stays "": install.sh reads a pack's marketplace as gone only when its row
// is, and this one is coming back.
func interruptedRows(root string) []packRow {
	var out []packRow
	for _, n := range pack.Names(root) {
		dir := filepath.Join(root, n)
		if _, err := os.Lstat(dir); err == nil {
			continue
		}
		out = append(out, packRow{
			Name: n, Dir: dir, Plugins: []string{}, Profiles: []string{},
			Error: fmt.Sprintf("an interrupted update left it only as an .old- copy; antler pack update %s or antler pack remove %s restores it first", n, n),
		})
	}
	return out
}

func installedRow(e pack.Installed) packRow {
	r := packRow{Name: e.Name, Dir: e.Dir, Plugins: []string{}, Profiles: []string{}}
	if e.Record != nil {
		r.Source, r.Origin, r.Version, r.Installed = e.Record.Source, e.Record.Origin(), e.Record.Version, e.Record.Installed
	}
	if e.Manifest != nil {
		r.Version = e.Manifest.Version
	}
	if e.Contents != nil {
		for _, p := range e.Contents.Plugins {
			r.Plugins = append(r.Plugins, p.Dir)
		}
		for _, d := range e.Contents.Docs {
			r.Profiles = append(r.Profiles, d.Name)
		}
		if len(r.Plugins) > 0 {
			r.Marketplace = e.Name
		}
	}
	if e.Err != nil {
		r.Error = e.Err.Error()
	}
	if e.Record != nil && e.Record.Source == "git" {
		r.Behind, r.Fetched = behindOf(e.Dir, *e.Record)
	}
	return r
}

// behindOf is how many commits a git pack's tracked ref was ahead of its
// checkout at the last fetch, and when that fetch was (RFC 3339, "" for
// never). It reads the clone only -- antler never fetches from a read
// (ruling 7) -- and gives up after two seconds, and on any error answers
// nil, so a listing never waits on or fails for it.
func behindOf(dir string, rec pack.Record) (*int, string) {
	ctx, cancel := context.WithTimeout(pack.Unattended(context.Background()), 2*time.Second)
	defer cancel()
	n, fetched, err := pack.Behind(ctx, dir, pack.GitRef{Name: rec.Ref, Kind: rec.RefKind})
	if err != nil {
		return nil, ""
	}
	when := ""
	if !fetched.IsZero() {
		when = fetched.UTC().Format(time.RFC3339)
	}
	return &n, when
}

// behindNotices is a line for each git pack whose last fetch saw commits it
// has not taken, for antler context to end with. Only the install record
// and the clone are read -- not the pack's profiles, which context has
// already loaded -- so it costs a few git calls per git pack.
func behindNotices() []string {
	root := config.PacksDir()
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || pack.CheckName(e.Name()) != nil {
			continue
		}
		dir := filepath.Join(root, e.Name())
		rec, err := pack.ReadRecord(dir)
		if err != nil || rec.Source != "git" {
			continue
		}
		n, fetched := behindOf(dir, *rec)
		if n == nil || *n <= 0 {
			continue
		}
		out = append(out, fmt.Sprintf("pack %s is %s behind %s as of %s; update it with antler pack update %s",
			e.Name(), commits(*n), render.Line(strings.TrimPrefix(rec.Origin(), "git ")), fetchedWhen(fetched), e.Name()))
	}
	return out
}

// commits is "1 commit", "3 commits".
func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

// packListZone is the zone an installed or fetched date is shown in: the
// machine's. A variable so a test can pick a zone where the UTC and the
// local date differ without assigning time.Local under every other test.
var packListZone = func() *time.Location { return time.Local }

// dateOf is an RFC 3339 time as its local date, "" when it is not one.
func dateOf(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return ""
	}
	return t.In(packListZone()).Format("2006-01-02")
}

func fetchedWhen(rfc string) string {
	if d := dateOf(rfc); d != "" {
		return d
	}
	return "the last fetch"
}
