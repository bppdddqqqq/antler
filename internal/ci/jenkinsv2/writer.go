package jenkinsv2

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Writer is the jenkins-2 contract's ci.Writer. It is a separate type from
// Adapter on purpose: Adapter is built without a Sender and sends GET only
// (TestTheAdapterSendsOnlyGET), and the only way to a POST is through a
// Writer, which the CLI builds per command with its write gate as the Sender.
// The embedded Adapter is what the writes read through before they ask.
type Writer struct {
	*Adapter
	s    ci.Sender
	host string
}

// NewWriter wraps an authenticated client and the gate's Sender. host is the
// source's own host, against which a redirect after a stop is judged.
func NewWriter(c *transport.Client, host string, s ci.Sender) *Writer {
	return &Writer{Adapter: New(c), s: s, host: host}
}

// paramKinds are the parameter value classes known to come back from the API
// as the value the build ran with, and the JSON type each arrives as. Every
// other class is refused by name: a password's value is not exported at all,
// a file parameter's is an upload, a run parameter names another build, a
// credentials parameter names a credential -- and a plugin's class is a type
// nobody here has seen round-trip. Guessing would rebuild with a different
// value, or with the job's default, which is the failure a rebuild must not
// have.
var paramKinds = map[string]string{
	"hudson.model.StringParameterValue":  "string",
	"hudson.model.TextParameterValue":    "string",
	"hudson.model.BooleanParameterValue": "bool",
}

// PlanRebuild resolves the build (0 = the last one) to its number first, and
// reads the parameters of that number, so the plan cannot mix the parameters
// of one build with the number of a newer one.
func (w *Writer) PlanRebuild(ctx context.Context, p ci.JobPath, number int) (*ci.RebuildPlan, error) {
	b, ran, err := w.ranWith(ctx, p, number)
	if err != nil {
		return nil, err
	}
	plan := &ci.RebuildPlan{Build: *b, Params: []ci.Param{}}
	var bad []ci.UnsendableParam
	for _, v := range ran {
		if v.Why != "" {
			bad = append(bad, ci.UnsendableParam{Name: v.Name, Class: v.Class, Why: v.Why})
			continue
		}
		plan.Params = append(plan.Params, ci.Param{Name: v.Name, Value: v.Value, Class: v.Class})
	}
	if len(bad) > 0 {
		return nil, &ci.RebuildRefused{Job: p, Number: b.Number, Params: bad}
	}
	return plan, nil
}

// ranWith reads build number of p (0 = the last) and then the parameters of
// that build's own number, each as the value it can be sent back as, or why
// it cannot be.
func (w *Writer) ranWith(ctx context.Context, p ci.JobPath, number int) (*ci.Build, []ci.BuildValue, error) {
	b, err := w.Build(ctx, p, number)
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Actions []struct {
			Parameters []struct {
				Class string          `json:"_class"`
				Name  string          `json:"name"`
				Value json.RawMessage `json:"value"`
			} `json:"parameters"`
		} `json:"actions"`
	}
	q := url.Values{"tree": {"actions[parameters[_class,name,value]]"}}
	if err := w.c.JSON(ctx, jobURL(p)+"/"+strconv.Itoa(b.Number)+"/api/json", q, &out); err != nil {
		return nil, nil, missing(err, ci.ErrNoSuchBuild)
	}
	ran := []ci.BuildValue{}
	for _, a := range out.Actions {
		for _, wp := range a.Parameters {
			v, why := paramValue(wp.Class, wp.Value)
			ran = append(ran, ci.BuildValue{Name: wp.Name, Class: wp.Class, Value: v, Why: why})
		}
	}
	return b, ran, nil
}

// PlanRun reads the job, refusing anything but an enabled pipeline or
// freestyle job; then its parameter definitions; then, when from is not 0,
// build from's values. ci.ResolveRun decides every value from those and the
// overrides, and refuses what it cannot send. Nothing is sent.
func (w *Writer) PlanRun(ctx context.Context, p ci.JobPath, from int, overrides []ci.Override) (*ci.RunPlan, error) {
	var j wireJob
	if err := w.c.JSON(ctx, jobURL(p)+"/api/json", url.Values{"tree": {jobFields}}, &j); err != nil {
		return nil, missing(err, ci.ErrNoSuchJob)
	}
	// A folder's or a multibranch project's build is a scan of its
	// children, and an organisation folder's a scan of a whole code host;
	// "buildable" is true for the last two, so the class decides.
	switch kind := kindOf(j.Class); {
	case kind != "pipeline" && kind != "freestyle":
		return nil, fmt.Errorf("refusing to run %q: it is a %q (%s), and ci run starts only a pipeline or a freestyle job",
			strings.Join(p, "/"), j.Class, kind)
	case j.Disabled || !j.Buildable:
		return nil, fmt.Errorf("refusing to run %q: it is disabled, and Jenkins does not start a disabled job", strings.Join(p, "/"))
	}
	defs, err := w.Params(ctx, p)
	if err != nil {
		return nil, err
	}
	var b *ci.Build
	var ran []ci.BuildValue
	if from > 0 {
		if b, ran, err = w.ranWith(ctx, p, from); err != nil {
			return nil, err
		}
	}
	plan, err := ci.ResolveRun(p, defs, b, ran, overrides)
	if err != nil {
		return nil, err
	}
	plan.JobURL = j.URL
	return plan, nil
}

// paramValue is a parameter's value as the form will carry it, or why it
// cannot be carried. A known class whose value is missing or of the wrong
// JSON type is refused too: the class says it round-trips, the reply says it
// did not this time, and the reply wins.
func paramValue(class string, raw json.RawMessage) (string, string) {
	kind, ok := paramKinds[class]
	if !ok {
		return "", "not a type antler can send back unchanged"
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "", "Jenkins returned no value for it"
	}
	switch kind {
	case "string":
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, ""
		}
	case "bool":
		var v bool
		if json.Unmarshal(raw, &v) == nil {
			return strconv.FormatBool(v), ""
		}
	}
	return "", "its value is not a " + kind
}

// Rebuild queues the build's own parameters (see queue).
func (w *Writer) Rebuild(ctx context.Context, plan *ci.RebuildPlan) (*ci.Queued, error) {
	f := url.Values{}
	for _, p := range plan.Params {
		f.Add(p.Name, p.Value)
	}
	return w.queue(ctx, plan.Build.Job, f)
}

// Run queues every parameter the plan resolved, defaults included, so what
// Jenkins runs is what the confirmation showed rather than whatever it would
// fill in for a parameter left out.
func (w *Writer) Run(ctx context.Context, plan *ci.RunPlan) (*ci.Queued, error) {
	f := url.Values{}
	for _, p := range plan.Params {
		f.Add(p.Name, p.Value)
	}
	return w.queue(ctx, plan.Job, f)
}

// queue POSTs to build when f is empty and to buildWithParameters,
// form-encoded, when it is not. Jenkins answers 201 with the queue item in
// Location; anything else is reported, not assumed.
func (w *Writer) queue(ctx context.Context, job ci.JobPath, f url.Values) (*ci.Queued, error) {
	path := jobURL(job)
	var body any
	if len(f) == 0 {
		path += "/build"
	} else {
		path += "/buildWithParameters"
		body = transport.Form(f)
	}
	r, sent, err := w.s.SendReply(ctx, "POST", path, nil, body)
	if err != nil {
		return nil, refusal(err, ci.ErrNoSuchJob)
	}
	if !sent {
		return nil, nil
	}
	if r.Status == 201 {
		return &ci.Queued{QueueURL: w.absolute(r.Location)}, nil
	}
	return nil, w.unexpected(r, "queueing the build", w.absolute(r.Location))
}

// Abort POSTs to the build's stop. Jenkins answers that with a redirect back
// to the build's page, which SendReply hands back rather than following; one
// that leaves this host is not Jenkins' answer, so it is reported.
func (w *Writer) Abort(ctx context.Context, p ci.JobPath, number int) (bool, error) {
	if number <= 0 {
		return false, errors.New("internal: abort needs the number of a build that was read")
	}
	r, sent, err := w.s.SendReply(ctx, "POST", jobURL(p)+"/"+strconv.Itoa(number)+"/stop", nil, nil)
	if err != nil {
		return false, refusal(err, ci.ErrNoSuchBuild)
	}
	if !sent {
		return false, nil
	}
	switch {
	case r.Status >= 300 && r.Status < 400:
		if loc := w.absolute(r.Location); !w.onThisHost(loc) {
			return false, fmt.Errorf("Jenkins was asked to stop the build and answered %d with a redirect to %q, "+
				"which is not this server (an SSO portal?). The build may still be running: check it with antler ci build",
				r.Status, loc)
		}
		return true, nil
	case r.Status >= 200 && r.Status < 300 && !looksLikeHTML(r.Body):
		return true, nil
	}
	return false, w.unexpected(r, "stopping the build", w.absolute(r.Location))
}

// absolute resolves a Location against this server, so a relative one ("."
// is what Jenkins sends when the request had no Referer) still names a place.
func (w *Writer) absolute(loc string) string {
	if loc == "" {
		return ""
	}
	u, err := url.Parse(loc)
	if err != nil || u.IsAbs() {
		return loc
	}
	base := &url.URL{Scheme: "https", Host: w.host, Path: "/"}
	return base.ResolveReference(u).String()
}

func (w *Writer) onThisHost(loc string) bool {
	u, err := url.Parse(loc)
	return err == nil && strings.EqualFold(u.Host, w.host)
}

func looksLikeHTML(b []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(b), []byte("<"))
}

// unexpected is a reply that is neither Jenkins' success nor an error status.
// The request did reach the server, so it says so rather than "nothing
// changed": a 302 to a login page and a 200 from a proxy both leave the
// outcome unknown. An HTML page ends on the client's own network hint, as
// every other HTML refusal does (transport.NetworkHint).
func (w *Writer) unexpected(r ci.Reply, doing, loc string) error {
	what := fmt.Sprintf("Jenkins answered %d", r.Status)
	switch {
	case loc != "":
		what += fmt.Sprintf(" (to %q)", loc)
	case looksLikeHTML(r.Body):
		what += " with an HTML page, not the API (an SSO portal? " + w.c.NetworkHint() + ")"
	}
	return fmt.Errorf("%s, which is not its answer to %s. The request reached the server, so it may have "+
		"taken effect: check with antler ci builds before running this again", what, doing)
}

// crumbMessage finds Jenkins' own sentence about a missing crumb in its HTML
// error page: the text between two tags that mentions one.
var crumbMessage = regexp.MustCompile(`(?i)[^<>]*crumb[^<>]*`)

// refusal translates the errors a write can meet. A 404 is the typed missing
// job or build. A 403 that names a CSRF crumb is surfaced with Jenkins' own
// words: an API token is exempt from crumbs, so this is a server configured
// otherwise, and antler does not fetch one -- guessing at a crumb dance is
// how a write gets sent twice.
func refusal(err error, typed error) error {
	if errors.Is(err, transport.ErrNotFound) {
		return typed
	}
	var se *transport.StatusError
	if errors.As(err, &se) && se.Code == 403 {
		if m := crumbMessage.FindString(se.Body); m != "" {
			return fmt.Errorf("Jenkins refused the request for want of a CSRF crumb: %q. "+
				"An API token should be exempt from crumbs; antler does not fetch one, and nothing was changed", strings.TrimSpace(m))
		}
	}
	return err
}

var _ ci.Writer = (*Writer)(nil)
