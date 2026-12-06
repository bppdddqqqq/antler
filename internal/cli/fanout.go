package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// fanOut runs one listing per bound organisation, primary first, one after
// another (ruling 11): never concurrently, so a fan-out adds no burst the
// per-host budget does not already pace.
//
// Each block is the command's own output for that organisation, read through
// that organisation's adapters and credentials, with every identifier column
// printing a ref (refRows): a bare key copied out of a fan-out may be the one
// two bound trackers both claim. One organisation failing does not stop the
// rest, and the exit code is still the failure's -- an unreachable host
// exits 3 (#220) through errors.Join.
func fanOut(env *Env, spec Spec, flags flagLookup, args []string, run func(*Env, Spec, flagLookup, []string) error) error {
	r := env.Cfg.Resolution
	if r == nil {
		return resolutionFailure(env.Cfg)
	}
	// Narrowed to the primary is the run --all-orgs starts from anyway, and
	// an MCP call passing its default organisation as `project` beside
	// all_orgs is exactly that; only a run narrowed AWAY from the primary
	// has had something taken out of it.
	if r.Narrowed && r.Org != r.Primary {
		return fmt.Errorf("--for narrowed this run to %q; --all-orgs reads every bound organisation -- pass one",
			config.ShowValue(r.Org))
	}
	if env.Opts != nil && env.Opts.JSONRaw {
		return fmt.Errorf("--json-raw has no one server's payload under --all-orgs; use --json")
	}
	// Refused before anything is resolved or read: the value would go to
	// every bound organisation's server, so one organisation's repository,
	// project or login would reach another's host -- a public one, as often
	// as not -- and mean nothing there.
	for _, f := range spec.Flags {
		if name := strings.TrimPrefix(f.Long, "--"); f.Scopes && flags.Changed(name) {
			return fmt.Errorf("%s names something on one organisation's server, and --all-orgs would send it to every one; "+
				"scope the run to one organisation with --for <org> instead", f.Long)
		}
	}
	asJSON, _ := env.jsonMode()
	type group struct {
		Organisation string          `json:"organisation"`
		Primary      bool            `json:"primary"`
		Result       json.RawMessage `json:"result,omitempty"`
		Error        string          `json:"error,omitempty"`
		Skipped      string          `json:"skipped,omitempty"`
	}
	groups := []group{}
	var errs []error
	// readBy is which organisation's block read each role's source, so a
	// source two bound organisations share is listed once, under the first.
	readBy := map[config.Role]map[string]string{}
	// The project's organisations as DECLARED, not only the ones that
	// resolve (ruling 2): an "also" organisation that is not installed, or
	// does not resolve, is reported as its own failed block -- a heading, a
	// reason and a non-zero exit -- rather than dropped from the run with
	// nothing said.
	declared := r.Declared
	if len(declared) == 0 {
		declared = r.Bound
	}
	for _, org := range declared {
		g := group{Organisation: org, Primary: org == r.Primary}
		// The heading comes first, so a block that fails before it reads
		// anything -- an organisation that does not resolve, or one bound()
		// cannot build -- is still announced, as an unreachable host's is.
		if !asJSON {
			label := "── " + config.ShowValue(org)
			if g.Primary {
				label += "  (primary)"
			}
			fmt.Fprintf(env.Stdout, "\n%s ──\n", label)
		}
		var buf bytes.Buffer
		err := unboundBlockErr(env.Cfg, r, org)
		var be *Env
		if err == nil {
			be, err = env.bound(org)
		}
		if err == nil {
			if why := fanSkip(be, spec, readBy); why != "" {
				g.Skipped = why
				if !asJSON {
					fmt.Fprintf(env.Stdout, "  (%s)\n", why)
				}
				groups = append(groups, g)
				continue
			}
			// bound() hands back env itself for the acting organisation, and
			// a block's Stdout and refRows must not outlive the block.
			block := *be
			block.refRows = true
			if asJSON {
				block.Stdout = &buf
			}
			err = run(&block, spec, flags, args)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", config.ShowValue(org), err))
			g.Error = err.Error()
			if !asJSON {
				fmt.Fprintf(env.Stderr, "antler: %s: %v\n", config.ShowValue(org), err)
			}
		} else if asJSON {
			g.Result = json.RawMessage(bytes.TrimSpace(buf.Bytes()))
			if len(g.Result) == 0 {
				g.Result = json.RawMessage("null")
			}
		}
		groups = append(groups, g)
	}
	if asJSON {
		if _, err := render.Emit(env.Stdout, map[string]any{"organisations": groups}, true); err != nil {
			return err
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return &fanOutError{err: errors.Join(errs...), said: !asJSON}
}

// fanSkip is why a block need not run, or "": its organisation fills none
// of the roles the listing needs -- a block that could only fail on
// configuration -- or every source it would read was read by an earlier
// block, which would list the same entities twice. A block that runs records
// its sources in readBy.
func fanSkip(be *Env, spec Spec, readBy map[config.Role]map[string]string) string {
	roles := spec.Reads
	res := be.Cfg.Resolution
	var missing []string
	srcs := map[config.Role]config.Source{}
	for _, role := range roles {
		s, ok := res.Source(role)
		if !ok {
			missing = append(missing, string(role))
			continue
		}
		srcs[role] = s
	}
	if len(missing) > 0 {
		return "fills no " + strings.Join(missing, " or ") + " role"
	}
	// A read is the same read only when it is asked of the same source
	// with the same scope: two organisations on one Jira with their own
	// projects, or one GitHub with their own repositories, list different
	// rows, and skipping the second would drop its listing while saying it
	// was read.
	keys := map[config.Role]string{}
	for role, s := range srcs {
		keys[role] = s.Name + "\x00" + fanScope(be, spec, role, s)
	}
	firstRead, by := "", ""
	for _, role := range roles {
		org, read := readBy[role][keys[role]]
		if !read {
			firstRead = ""
			break
		}
		if firstRead == "" {
			firstRead, by = srcs[role].Name, org
		}
	}
	if firstRead != "" {
		return fmt.Sprintf("source %s read under %s", config.ShowValue(firstRead), config.ShowValue(by))
	}
	for role := range srcs {
		if readBy[role] == nil {
			readBy[role] = map[string]string{}
		}
		if _, taken := readBy[role][keys[role]]; !taken {
			readBy[role][keys[role]] = res.Org
		}
	}
	return ""
}

// fanScope is what a block's read of role asks for beyond its source: the
// projects an issue listing names (or the repositories, on a tracker with
// no project key), and the project and repositories a pull-request listing
// walks. Empty for a listing of the caller's own issues (OwnIssues), which
// names no project under --all-orgs -- --project is refused there -- so the
// same source answers the same rows for every organisation.
func fanScope(be *Env, spec Spec, role config.Role, s config.Source) string {
	switch role {
	case config.RoleIssues:
		if spec.OwnIssues {
			return ""
		}
		return strings.Join(be.jiraProjects(""), ",") + "\x00" + strings.Join(pkgclient.Projects(be.Cfg.Eff, s), ",")
	case config.RoleCode:
		return be.bbProject("") + "\x00" + strings.Join(be.Cfg.Eff.Strings(be.settingSection(config.RoleCode), "repos"), ",")
	}
	return ""
}

// unboundBlockErr is why a declared organisation is not among the bound
// ones, or nil when it is: the catalog's own refusal (not installed, or a
// lineage that does not resolve), which is what the load-time clash names.
func unboundBlockErr(c *config.Config, r *config.Resolution, org string) error {
	for _, b := range r.Bound {
		if b == org {
			return nil
		}
	}
	why := fmt.Errorf("no organisation named %q", org)
	if c.Catalog != nil {
		if err := c.Catalog.Resolvable(org); err != nil {
			why = err
		}
	}
	return fmt.Errorf("this project binds it, but it is not read: %w", why)
}

// fanOutError is a fan-out's failures, joined. In text mode each was already
// printed beside the block it belongs to, so ExecuteTTY's own line says only
// that; under --json nothing was, so it says every one, once. Either way it
// unwraps to the joined errors, so an unreachable host still exits 3.
type fanOutError struct {
	err  error
	said bool
}

func (e *fanOutError) Error() string {
	if e.said {
		return "one or more organisations failed (see above)"
	}
	return e.err.Error()
}

func (e *fanOutError) Unwrap() error { return e.err }

// rowKey is how an issue listing names a row: the tracker's own key, or --
// in a fan-out block -- the ref naming the source it came from.
func (e *Env) rowKey(src config.Source, key string) string {
	if !e.refRows {
		return key
	}
	return issueRefKey(src, key)
}

// prRowKey is rowKey for a pull-request row: #<id>, or the ref in a
// fan-out block.
func (e *Env) prRowKey(src config.Source, repo string, id int64) string {
	if !e.refRows {
		return fmt.Sprintf("#%d", id)
	}
	return prRefKey(src, repo, id)
}

// prKeyCell is a pull-request row's identifier column, its trailing gap
// included: #<id> padded to seven as the listing always printed it, or the
// ref, which no width fits, followed by two spaces.
func (e *Env) prKeyCell(src config.Source, repo string, id int64) string {
	if !e.refRows {
		return fmt.Sprintf("%-7s ", e.prRowKey(src, repo, id))
	}
	return e.prRowKey(src, repo, id) + "  "
}
