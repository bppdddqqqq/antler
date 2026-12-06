package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- pr activity ----------

// cursorLayout is the cursor's spelling: RFC 3339 in UTC with exactly three
// fractional digits, because the feed's stamps are milliseconds and a cursor
// that dropped them would repeat every event in the millisecond it names.
const cursorLayout = "2006-01-02T15:04:05.000Z07:00"

// followFloor is the shortest --interval accepted. A poll reads the whole
// feed (see forge.ActivityFeed for why), so the interval is a request budget
// spent on a shared host, and thirty seconds keeps one follower to a few
// requests a minute however busy the pull request is.
const followFloor = 30 * time.Second

func prActivityRegistration() registration {
	const blurb = "what happened on a pull request after a cursor"
	return registration{
		spec: Spec{
			Name: "activity",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(),
				Flag{Long: "--since", Kind: String, Help: "only events after this cursor (RFC 3339, as the last run printed); default: the whole feed"},
				Flag{Long: "--follow", Kind: Bool, Endless: true, Help: "keep polling and print each new event; never returns until the pull request is merged or declined, or on Ctrl-C"},
				Flag{Long: "--interval", Kind: String, DefStr: "60s", Help: "how often --follow polls; 30s at least"},
			),
		},
		help:  blurb,
		group: "pr",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runPRActivity)
		},
	}
}

// runPRActivity is a read that stores nothing: the cursor goes out on stdout
// and comes back as --since, so a caller that wants to resume keeps it, and
// antler never learns who is following what. It never reads or advances a seen
// mark either -- a follower is an agent or a script, and a mark is what its
// human has read.
func runPRActivity(env *Env, spec Spec, flags flagLookup, args []string) error {
	id := args[0]
	asJSON, _ := env.jsonMode()

	since, err := parseCursor(flags.String("since"))
	if err != nil {
		return err
	}
	follow := flags.Bool("follow")
	interval, err := time.ParseDuration(flags.String("interval"))
	if err != nil {
		return fmt.Errorf("--interval %q: %v (write it as 60s or 2m)", flags.String("interval"), err)
	}
	if follow && interval < followFloor && env.activityWait == nil {
		return fmt.Errorf("--interval %s is below the %s floor: every poll reads the whole feed from a shared host", interval, followFloor)
	}

	repoName, err := env.bbOneRepo(flags)
	if err != nil {
		return err
	}
	repo, err := env.codeRepoRefForRepo(flags, repoName)
	if err != nil {
		return err
	}
	c, src, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	feed, ok := c.(forge.ActivityFeed)
	if !ok {
		return fmt.Errorf("%s (%s) keeps no activity feed antler can read, so there is no pull request activity to report there", src.Name, src.Kind)
	}

	ctx := context.Background()
	if !follow {
		evs, err := feed.Feed(ctx, repo, id, since)
		if err != nil {
			return err
		}
		cursor := nextCursor(evs, since)
		if asJSON {
			_, err := render.Emit(env.Stdout, struct {
				Events []forge.Activity `json:"events"`
				Cursor string           `json:"cursor"`
			}{evs, cursor}, true)
			return err
		}
		for _, ev := range evs {
			fmt.Fprintln(env.Stdout, activityLine(ev))
		}
		if len(evs) == 0 {
			fmt.Fprintln(env.Stdout, "(no events)")
		}
		fmt.Fprintf(env.Stdout, "cursor: %s\n", cursor)
		return nil
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	wait := env.activityWait
	if wait == nil {
		wait = sleepCtx
	}
	return followActivity(ctx, env.Stdout, env.Stderr, asJSON, interval, since, wait,
		func(ctx context.Context, since time.Time) ([]forge.Activity, error) {
			return feed.Feed(ctx, repo, id, since)
		})
}

// followActivity is --follow's loop, apart from how it reads and how it
// waits so a test can drive two polls without a clock.
//
// The first read failing ends the command: that is a wrong id, a wrong repo
// or no VPN, and polling it every minute forever would only hide the
// mistake. A later failure prints one line and the loop carries on from the
// cursor it already had, which is what makes a transient outage cost nothing
// but the wait.
func followActivity(ctx context.Context, out, errw io.Writer, asJSON bool, interval time.Duration, since time.Time,
	wait func(context.Context, time.Duration) error,
	read func(context.Context, time.Time) ([]forge.Activity, error)) error {
	for first := true; ; first = false {
		evs, err := read(ctx, since)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil && first:
			return err
		case err != nil:
			fmt.Fprintf(errw, "antler: poll failed, trying again in %s: %v\n", interval, err)
		default:
			for _, ev := range evs {
				if asJSON {
					if _, err := render.EmitLine(out, ev); err != nil {
						return err
					}
				} else {
					fmt.Fprintln(out, activityLine(ev))
				}
			}
			since = cursorTime(nextCursor(evs, since))
			for _, ev := range evs {
				if ev.Kind == "merged" || ev.Kind == "declined" {
					return nil
				}
			}
		}
		if err := wait(ctx, interval); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func parseCursor(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("--since %q is not a cursor: pass the RFC 3339 stamp a previous run printed after \"cursor:\"", s)
	}
	return t, nil
}

func cursorTime(s string) time.Time {
	t, _ := parseCursor(s)
	return t
}

// nextCursor is the newest event's stamp, or the cursor passed in when
// there is none, so feeding it back never repeats an event and never skips
// one. A first run on an empty feed has no stamp to give and answers "".
func nextCursor(evs []forge.Activity, since time.Time) string {
	newest := since
	for _, ev := range evs {
		if ev.When.After(newest) {
			newest = ev.When
		}
	}
	if newest.IsZero() {
		return ""
	}
	return newest.UTC().Format(cursorLayout)
}

// activityLine is one event: when, who, what, and the one fact that says
// which -- the commits a push added, or where a comment is and how it
// starts. Every server string is one line through render.Line, because an
// excerpt carrying a newline could otherwise forge a line of this format.
// The stamp is the --since cursor, so the newest line can be handed back.
func activityLine(ev forge.Activity) string {
	return activityLineAt(ev, ev.When.UTC().Format(cursorLayout))
}

// activityLineAt is activityLine with the stamp chosen by the caller. The
// TUI's Activity pane hands in displayStamp: a pane has no flag to paste a
// cursor into, and the rest of the line stays the command's own.
func activityLineAt(ev forge.Activity, when string) string {
	who := ev.Actor.DisplayName
	if who == "" {
		who = ev.Actor.Name
	}
	what := ev.Kind
	if ev.CommentAction != "" {
		what += "/" + ev.CommentAction
	}
	line := fmt.Sprintf("%s  %s  %s", when, person(who), what)
	if detail := activityDetail(ev); detail != "" {
		line += "  " + detail
	}
	return line
}

func activityDetail(ev forge.Activity) string {
	if p := ev.Push; p != nil {
		s := strings.Join(p.Added, " ")
		if len(p.Removed) > 0 {
			s += fmt.Sprintf(" (removed %d)", len(p.Removed))
		}
		return render.Line(strings.TrimSpace(s))
	}
	c := ev.Comment
	if c == nil {
		return ""
	}
	where := fmt.Sprintf("#%d", c.ID)
	if a := c.Anchor; a != nil && a.File != "" {
		where += " " + a.File
		if a.Line != nil {
			where += fmt.Sprintf(":%d", *a.Line)
		}
	}
	text := strings.Join(strings.Fields(c.Text), " ")
	return render.Line(where + "  " + render.Fit(text, 72))
}
