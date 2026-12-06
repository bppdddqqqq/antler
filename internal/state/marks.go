package state

// The isatty gate (rail 14) and the one-write-path rule for a mark now live
// in internal/cli's (*Env).markSeen, not here: a mark reader or writer needs
// the migrating loader (loadState), and loadState needs role resolution,
// which is internal/cli's alone -- state.Load and state.Migrate deliberately
// know nothing about it. MarkSeen used to duplicate that gate over a plain
// state.Load, which is exactly how a v1-spelled key kept getting written
// into a file everything else read as v2.

// Badge is what a list row shows: never opened, changed since it was read, or
// nothing at all.
type Badge string

const (
	BadgeNew  Badge = "NEW "
	BadgeUpd  Badge = "UPD "
	BadgeNone Badge = "    "
)

// Row is one list entry to badge.
type Row struct {
	Key     string
	Updated any
}

// Badges reads the marks off an already-loaded *State and never writes.
//
// A list says a thing moved; opening it says you read it. If scrolling `antler prs`
// marked everything it printed, `antler log` would have nothing left to report --
// which is exactly the "have I seen this already?" question the badge answers,
// so the two must not cancel each other out.
//
// It takes a *State rather than a path so a caller that has already migrated
// one in memory (internal/cli's loadState) badges against the migrated keys
// directly -- a second, unmigrated Load here would badge a v1-spelled mark
// against the v2-spelled row a listing mints, and miss it. The state is still
// read once for the whole list rather than once per row: forty re-reads to
// render forty lines is forty chances for the file to change underneath the
// page.
func Badges(st *State, rows []Row) []Badge {
	seen := st.Seen()
	out := make([]Badge, 0, len(rows))
	for _, r := range rows {
		mark, known := seen[r.Key]
		switch {
		case !known:
			out = append(out, BadgeNew)
		case Epoch(r.Updated) > mark:
			out = append(out, BadgeUpd)
		default:
			out = append(out, BadgeNone)
		}
	}
	return out
}
