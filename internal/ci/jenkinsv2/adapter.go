// Package jenkinsv2 reads Jenkins through its JSON API, GET only.
package jenkinsv2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Adapter is the jenkins-2 contract's ci.CI.
type Adapter struct {
	c *transport.Client
	// repos is the jenkins.repos mapping, keyed by repository slug: what
	// joins a repository to its builds (repos.go). Empty joins nothing.
	repos map[string]Repo
}

// New wraps an already-authenticated client, with no repository joined to a
// job: it answers every ci.RepoBuilds question with ErrNotJoined.
func New(c *transport.Client) *Adapter { return &Adapter{c: c} }

// NewJoined is New with the jenkins.repos mapping that joins each repository
// to its two multibranch projects. c may be nil for an adapter that is asked
// only Join, PRJob and BranchJob, which read the mapping and nothing else.
func NewJoined(c *transport.Client, repos map[string]Repo) *Adapter {
	return &Adapter{c: c, repos: repos}
}

const (
	buildFields = "number,result,building,timestamp,duration,url," +
		"actions[lastBuiltRevision[SHA1,branch[name]],causes[shortDescription],revision[head[name]]]"
	lastBuildFields = "number,result,building,timestamp,duration"
	jobFields       = "name,_class,color,disabled,buildable,url,property[branch[_class]]," +
		"lastBuild[" + lastBuildFields + "]"
)

// jobURL is a job's path on the wire. Each decoded segment is escaped exactly
// once; a segment that already holds a "/" is the caller's to hand over decoded.
func jobURL(p ci.JobPath) string {
	var sb strings.Builder
	for _, seg := range p {
		sb.WriteString("/job/")
		// Jenkins names a branch's child job with "/" as %2F, and that name is
		// itself a URL segment, so the wire carries %252F: encoded once here.
		sb.WriteString(url.PathEscape(strings.ReplaceAll(seg, "/", "%2F")))
	}
	return sb.String()
}

type wireBuild struct {
	Number    int     `json:"number"`
	Result    *string `json:"result"`
	Building  bool    `json:"building"`
	Timestamp int64   `json:"timestamp"`
	Duration  int64   `json:"duration"`
	URL       string  `json:"url"`
	Actions   []struct {
		LastBuiltRevision *struct {
			SHA1   string `json:"SHA1"`
			Branch []struct {
				Name string `json:"name"`
			} `json:"branch"`
		} `json:"lastBuiltRevision"`
		Causes []struct {
			ShortDescription string `json:"shortDescription"`
		} `json:"causes"`
		Revision *struct {
			Head struct {
				Name string `json:"name"`
			} `json:"head"`
		} `json:"revision"`
	} `json:"actions"`
}

// toBuild reads a build's own state from result and building, never from a job
// colour: a running build whose previous run passed is "blue_anime", and a
// colour-derived result would call it a success.
func toBuild(job ci.JobPath, w wireBuild) ci.Build {
	b := ci.Build{
		Job: job, Number: w.Number, Running: w.Building, URL: w.URL,
		Duration: time.Duration(w.Duration) * time.Millisecond,
	}
	if w.Timestamp > 0 {
		b.Started = time.UnixMilli(w.Timestamp)
	}
	if w.Result != nil && !w.Building {
		b.Result = strings.ToLower(*w.Result)
	}
	for _, a := range w.Actions {
		if a.LastBuiltRevision != nil && b.Commit == "" {
			b.Commit = a.LastBuiltRevision.SHA1
			if len(a.LastBuiltRevision.Branch) > 0 {
				b.Branch = a.LastBuiltRevision.Branch[0].Name
			}
		}
		if len(a.Causes) > 0 && b.Cause == "" {
			b.Cause = a.Causes[0].ShortDescription
		}
		if a.Revision != nil {
			if n, ok := strings.CutPrefix(a.Revision.Head.Name, "PR-"); ok {
				b.PR = n
			}
		}
	}
	return b
}

type wireJob struct {
	Class     string `json:"_class"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Disabled  bool   `json:"disabled"`
	Buildable bool   `json:"buildable"`
	Property  []struct {
		Branch *struct {
			Class string `json:"_class"`
		} `json:"branch"`
	} `json:"property"`
	LastBuild *wireBuild `json:"lastBuild"`
}

func kindOf(class string) string {
	switch {
	// A GitHub Organization or Bitbucket Team/Project folder holds jobs exactly
	// as a Folder does, and setup offers folders by this kind.
	case strings.HasSuffix(class, ".Folder"), strings.HasSuffix(class, ".OrganizationFolder"):
		return "folder"
	case strings.HasSuffix(class, ".WorkflowMultiBranchProject"):
		return "multibranch"
	case strings.HasSuffix(class, ".WorkflowJob"):
		return "pipeline"
	case strings.HasSuffix(class, ".FreeStyleProject"):
		return "freestyle"
	}
	return "other"
}

// toJob decides orphaned from the branch's own class, which Jenkins sets
// to Branch$Dead, and not from "disabled", which a person can set on any job.
func toJob(path ci.JobPath, w wireJob) ci.Job {
	j := ci.Job{Path: path, Kind: kindOf(w.Class), State: ci.StateEnabled, Buildable: w.Buildable, URL: w.URL}
	if w.Disabled {
		j.State = ci.StateDisabled
	}
	for _, p := range w.Property {
		if p.Branch != nil && p.Branch.Class == "jenkins.branch.Branch$Dead" {
			j.State = ci.StateOrphaned
		}
	}
	if w.LastBuild != nil {
		b := toBuild(path, *w.LastBuild)
		j.Last = &b
	}
	return j
}

// decodeName turns a branch child's Jenkins name (feature%2FKEY-1-x) into the
// git spelling a path holds; jobURL encodes it again exactly once.
func decodeName(name string) string {
	if dec, err := url.PathUnescape(name); err == nil {
		return dec
	}
	return name
}

func child(p ci.JobPath, name string) ci.JobPath {
	return append(append(ci.JobPath{}, p...), name)
}

// missing turns Jenkins' 404 into the typed error, leaving every other
// failure (401, unreachable, an HTML portal) as the client reported it.
func missing(err error, typed error) error {
	if errors.Is(err, transport.ErrNotFound) {
		return typed
	}
	return err
}

func (a *Adapter) Jobs(ctx context.Context, under ci.JobPath) ([]ci.Job, error) {
	var out struct {
		Jobs []wireJob `json:"jobs"`
	}
	q := url.Values{"tree": {"jobs[" + jobFields + "]"}}
	if err := a.c.JSON(ctx, jobURL(under)+"/api/json", q, &out); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	jobs := make([]ci.Job, 0, len(out.Jobs))
	for _, w := range out.Jobs {
		jobs = append(jobs, toJob(child(under, decodeName(w.Name)), w))
	}
	return jobs, nil
}

func (a *Adapter) Job(ctx context.Context, p ci.JobPath) (*ci.Job, error) {
	var w wireJob
	q := url.Values{"tree": {jobFields}}
	if err := a.c.JSON(ctx, jobURL(p)+"/api/json", q, &w); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	j := toJob(p, w)
	return &j, nil
}

func (a *Adapter) Builds(ctx context.Context, p ci.JobPath, limit int) ([]ci.Build, error) {
	if limit <= 0 {
		limit = 20
	}
	var out struct {
		Builds []wireBuild `json:"builds"`
	}
	q := url.Values{"tree": {fmt.Sprintf("builds[%s]{0,%d}", buildFields, limit)}}
	if err := a.c.JSON(ctx, jobURL(p)+"/api/json", q, &out); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	builds := make([]ci.Build, 0, len(out.Builds))
	for _, w := range out.Builds {
		builds = append(builds, toBuild(p, w))
	}
	return builds, nil
}

// ChildBuilds is one request for the newest builds of every child of a
// multibranch project, with the number a child is asked for bounded to limit.
// It is what RecentPRBuilds and RecentBranchBuilds read (repos.go): a search
// by commit or by pull request needs every child's builds, and asking each
// child would spend a request apiece. The builds carry their child's own path.
func (a *Adapter) ChildBuilds(ctx context.Context, project ci.JobPath, limit int) ([]ci.Build, error) {
	if limit <= 0 {
		limit = 20
	}
	var out struct {
		Jobs []struct {
			Name   string      `json:"name"`
			Builds []wireBuild `json:"builds"`
		} `json:"jobs"`
	}
	q := url.Values{"tree": {fmt.Sprintf("jobs[name,builds[%s]{0,%d}]", buildFields, limit)}}
	if err := a.c.JSON(ctx, jobURL(project)+"/api/json", q, &out); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	builds := []ci.Build{}
	for _, j := range out.Jobs {
		// A branch child is named with its "/" as %2F; the path holds decoded
		// segments (see jobURL), so the name is decoded once here.
		p := child(project, decodeName(j.Name))
		for _, w := range j.Builds {
			builds = append(builds, toBuild(p, w))
		}
	}
	return builds, nil
}

func buildSegment(number int) string {
	if number <= 0 {
		return "lastBuild"
	}
	return strconv.Itoa(number)
}

func (a *Adapter) Build(ctx context.Context, p ci.JobPath, number int) (*ci.Build, error) {
	var w wireBuild
	q := url.Values{"tree": {buildFields}}
	if err := a.c.JSON(ctx, jobURL(p)+"/"+buildSegment(number)+"/api/json", q, &w); err != nil {
		return nil, missing(err, ci.ErrNoSuchBuild)
	}
	b := toBuild(p, w)
	return &b, nil
}

func (a *Adapter) Console(ctx context.Context, p ci.JobPath, number, tailLines int) (string, bool, error) {
	build := jobURL(p) + "/" + buildSegment(number)
	// consoleText is plain text, so it cannot go through the JSON path that
	// refuses anything else; OpenText carries that path's HTML rail.
	resp, err := a.c.OpenText(ctx, build+"/consoleText", nil)
	if err != nil {
		return "", false, missing(err, ci.ErrNoSuchBuild)
	}
	if tailLines > 0 {
		return readTail(resp, tailLines)
	}
	body, cut, err := readText(resp)
	if err != nil {
		return "", false, err
	}
	return string(body), cut, nil
}

// logCap is the most of a log one read keeps, ci.LogCap.
const logCap = ci.LogCap

// tailWindow is how many bytes before the end of a log a tail of n lines
// keeps to start with: a generous 512 a line, and never under 64 KiB.
func tailWindow(n int) int64 { return max(int64(n)*512, 64<<10) }

// readTail is the last n lines of a plain-text log, read to its end and
// closed. Only a window of the last bytes is held while it arrives, so the
// memory a tail costs is the window's, whatever the log's length.
//
// The console's tail used to be consoleText from the start, capped at 64 MiB,
// with the last lines of that kept -- so a log past the cap had its "tail"
// from the middle (D7). It was then progressiveText from an offset near the
// end, after a read from 0 for X-Text-Size, the log's length. That first read
// was the cost: Stapler's LargeText.doProgressText spools the text from start
// into memory before it sends a header, so a size probe from 0 made the shared
// Jenkins hold the whole log, and could keep the headers back past the idle
// window (M1). consoleText is streamed, so it is read to its end here instead,
// and nothing but the window is kept. Nothing caps how much is READ: the end
// is the end of the log, never a cap read as one.
func readTail(resp *http.Response, n int) (string, bool, error) {
	defer resp.Body.Close()
	text, cut, _, err := tailOf(resp.Body, n)
	return text, cut, err
}

// tailOf is readTail's body. held is the most it held at once, which is what
// a test needs to say the window stayed a window.
//
// The window starts at tailWindow(n) and widens fourfold, up to logCap,
// whenever it would be cut to fewer than n lines, so lines longer than the
// guess still come back as n of them. A window is cut only once twice its
// size has arrived, so the copy is paid once per window's worth of log.
func tailOf(r io.Reader, n int) (text string, truncated bool, held int, err error) {
	keep := int(tailWindow(n))
	buf := make([]byte, 64<<10)
	var b []byte
	cut := false
	for {
		m, rerr := r.Read(buf)
		b = append(b, buf[:m]...)
		held = max(held, len(b))
		for len(b) > 2*keep {
			// More than n line ends, because the window's first line is a
			// fragment of one the cut went through and is dropped below.
			if keep < logCap && bytes.Count(b[len(b)-keep:], []byte{'\n'}) <= n {
				keep = min(keep*4, logCap)
				continue
			}
			b, cut = append([]byte(nil), b[len(b)-keep:]...), true
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", false, held, rerr
		}
	}
	text = string(b)
	if cut {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	text, truncated = tail(text, n)
	return text, truncated || cut, held, nil
}

// lf turns progressiveText's CRLF line ends into the LF consoleText has.
func lf(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }

// readText reads and closes a plain-text body, capped at logCap. cut says the
// cap is where it stopped: one byte past it is asked for, so a log of exactly
// the cap is not called cut, and one longer is never read as complete.
func readText(resp *http.Response) (b []byte, cut bool, err error) {
	defer resp.Body.Close()
	b, err = io.ReadAll(io.LimitReader(resp.Body, logCap+1))
	if err != nil {
		return nil, false, err
	}
	if len(b) > logCap {
		return b[:logCap], true, nil
	}
	return b, false, nil
}

// tail keeps the last n lines; n <= 0 keeps everything.
func tail(text string, n int) (string, bool) {
	if n <= 0 {
		return text, false
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) <= n {
		return text, false
	}
	return strings.Join(lines[len(lines)-n:], "\n") + "\n", true
}

func nodeURL(p ci.JobPath, number int, id string) string {
	return jobURL(p) + "/" + buildSegment(number) + "/execution/node/" + url.PathEscape(id)
}

// Stages reads the stage view. A 404 on the run's wfapi means the server lacks
// the plugin, which is a capability gap and not a missing build.
func (a *Adapter) Stages(ctx context.Context, p ci.JobPath, number int) ([]ci.Stage, error) {
	var run struct {
		Stages []struct {
			ID, Name, Status string
			DurationMillis   int64 `json:"durationMillis"`
		} `json:"stages"`
	}
	if err := a.c.JSON(ctx, jobURL(p)+"/"+buildSegment(number)+"/wfapi/describe", nil, &run); err != nil {
		if !errors.Is(err, transport.ErrNotFound) {
			return nil, err
		}
		// A 404 is either a missing build or a server without the plugin;
		// the build's own document tells them apart.
		var probe struct{}
		perr := a.c.JSON(ctx, jobURL(p)+"/"+buildSegment(number)+"/api/json", url.Values{"tree": {"number"}}, &probe)
		if perr == nil {
			return nil, ci.ErrNoStageView
		}
		return nil, missing(perr, ci.ErrNoSuchBuild)
	}
	out := make([]ci.Stage, 0, len(run.Stages))
	for _, w := range run.Stages {
		st := ci.Stage{ID: w.ID, Name: w.Name, Status: w.Status, Duration: time.Duration(w.DurationMillis) * time.Millisecond}
		if w.Status == "FAILED" || w.Status == "UNSTABLE" {
			var d struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Flow []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"stageFlowNodes"`
			}
			// A stage whose detail cannot be read is still reported; the
			// detail is garnish on a status already known.
			if err := a.c.JSON(ctx, nodeURL(p, number, w.ID)+"/wfapi/describe", nil, &d); err == nil {
				if d.Error != nil {
					st.Error = d.Error.Message
				}
				for _, f := range d.Flow {
					if f.Status == "FAILED" {
						st.FailedStepID = f.ID
						break
					}
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
}

// StepLog returns a step's log tail. wfapi/log caps its text and says so with
// hasMore, in which case the whole node log is fetched for the true tail.
func (a *Adapter) StepLog(ctx context.Context, p ci.JobPath, number int, stepID string, tailLines int) (string, bool, error) {
	var l struct {
		HasMore bool   `json:"hasMore"`
		Text    string `json:"text"`
	}
	if err := a.c.JSON(ctx, nodeURL(p, number, stepID)+"/wfapi/log", nil, &l); err != nil {
		return "", false, missing(err, ci.ErrNoSuchStep)
	}
	if !l.HasMore {
		// wfapi/log HTML-escapes its text (measured: &gt; where the console has
		// >). The progressiveText fallback below is plain text, not escaped.
		text, trunc := tail(html.UnescapeString(l.Text), tailLines)
		return text, trunc, nil
	}
	// Not <node>/log: that answers 302 to Jenkins' HTML page for the step.
	// progressiveText is the plain, un-escaped log (measured), CRLF-ended. A
	// tail of it is read from its end, as the console's is.
	//
	// It has no streamed form, so a tail is this same read from 0 kept to a
	// window as it arrives (readTail), never a read from 0 for X-Text-Size
	// and a second from near the end: the first alone has the server spool
	// the whole log, as readTail says, and the tail can only add a second.
	progressive := nodeURL(p, number, stepID) + "/log/logText/progressiveText"
	resp, err := a.c.OpenText(ctx, progressive, url.Values{"start": {"0"}})
	if err != nil {
		return "", false, missing(err, ci.ErrNoSuchStep)
	}
	if tailLines > 0 {
		text, trunc, err := readTail(resp, tailLines)
		return strings.TrimSuffix(lf([]byte(text)), "\r"), trunc, err
	}
	body, cut, err := readText(resp)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(lf(body), "\r"), cut, nil
}

// FailedTests lists failing JUnit cases, capped at limit, with the full count.
func (a *Adapter) FailedTests(ctx context.Context, p ci.JobPath, number, limit int) ([]ci.TestFailure, int, error) {
	var r struct {
		Suites []struct {
			Cases []struct {
				ClassName    string  `json:"className"`
				Name         string  `json:"name"`
				Status       string  `json:"status"`
				ErrorDetails *string `json:"errorDetails"`
			} `json:"cases"`
		} `json:"suites"`
	}
	q := url.Values{"tree": {"suites[cases[className,name,status,errorDetails]]"}}
	if err := a.c.JSON(ctx, jobURL(p)+"/"+buildSegment(number)+"/testReport/api/json", q, &r); err != nil {
		return nil, 0, missing(err, ci.ErrNoTestReport)
	}
	var shown []ci.TestFailure
	total := 0
	for _, s := range r.Suites {
		for _, c := range s.Cases {
			if c.Status != "FAILED" && c.Status != "REGRESSION" {
				continue
			}
			total++
			if limit > 0 && len(shown) >= limit {
				continue
			}
			f := ci.TestFailure{Class: c.ClassName, Name: c.Name}
			if c.ErrorDetails != nil {
				f.Message = *c.ErrorDetails
			}
			shown = append(shown, f)
		}
	}
	return shown, total, nil
}

var _ ci.StageReader = (*Adapter)(nil)
var _ ci.TestReader = (*Adapter)(nil)
var _ ci.CI = (*Adapter)(nil)
