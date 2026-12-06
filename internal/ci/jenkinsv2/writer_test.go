package jenkinsv2

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// sent is one request as the server saw it.
type sent struct {
	method, path, query, contentType, body string
}

// directSender is the Sender with the gate taken out: it sends through the
// real client's SendReply, so the test sees the wire, or under dry sends
// nothing at all, as the gate's --dry-run does.
type directSender struct {
	c   *transport.Client
	dry bool
}

func (s *directSender) SendReply(ctx context.Context, method, path string, q url.Values, body any) (ci.Reply, bool, error) {
	if s.dry {
		return ci.Reply{}, false, nil
	}
	r, err := s.c.SendReply(ctx, method, path, q, body)
	if err != nil {
		return ci.Reply{}, false, err
	}
	return ci.Reply{Status: r.Status, Location: r.Header.Get("Location"), Body: r.Body}, true, nil
}

type answer struct {
	code     int
	body     string
	location string
}

// writeRig answers from route(method, escaped path) and records every request.
func writeRig(t *testing.T, dry bool, route func(method, path string) answer) (*Writer, *[]sent, string) {
	t.Helper()
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, sent{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type"), string(b)})
		a := route(r.Method, r.URL.EscapedPath())
		if a.location != "" {
			w.Header().Set("Location", a.location)
		}
		if strings.HasPrefix(a.body, "{") {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(a.code)
		_, _ = w.Write([]byte(a.body))
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	c, err := transport.New(config.Target{Name: "t", Host: host, CredentialKey: "k", Kind: "jenkins"}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return NewWriter(c, host, &directSender{c: c, dry: dry}), &got, host
}

const deployJob = "/job/team-folder/job/deploy-one"

func buildDoc(number int, building bool) string {
	b := "false"
	if building {
		b = "true"
	}
	return `{"number":` + strconv.Itoa(number) + `,"result":null,"building":` + b + `,"timestamp":1,"duration":0,"url":"u","actions":[]}`
}

func posts(got []sent) []sent {
	var out []sent
	for _, s := range got {
		if s.method != "GET" {
			out = append(out, s)
		}
	}
	return out
}

func TestRebuildSendsTheBuildsOwnParametersFormEncoded(t *testing.T) {
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		switch {
		case m == "GET" && p == deployJob+"/3/api/json":
			return answer{200, `{"number":3,"result":"FAILURE","building":false,"timestamp":1,"duration":5,"url":"u",` +
				`"actions":[{"parameters":[` +
				`{"_class":"hudson.model.StringParameterValue","name":"ENV","value":"dev & test"},` +
				`{"_class":"hudson.model.BooleanParameterValue","name":"DRY","value":false},` +
				`{"_class":"hudson.model.TextParameterValue","name":"NOTES","value":"a\nb"}]},{}]}`, ""}
		case m == "POST" && p == deployJob+"/buildWithParameters":
			return answer{201, "", "https://" + "ci.example.invalid/queue/item/41/"}
		}
		return answer{404, "", ""}
	})
	ctx := context.Background()
	plan, err := w.PlanRebuild(ctx, ci.JobPath{"team-folder", "deploy-one"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Build.Number != 3 || len(plan.Params) != 3 {
		t.Fatalf("plan = %+v", plan)
	}
	q, err := w.Rebuild(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if q.QueueURL != "https://ci.example.invalid/queue/item/41/" {
		t.Errorf("queue = %q", q.QueueURL)
	}
	ps := posts(*got)
	if len(ps) != 1 {
		t.Fatalf("posts = %+v", ps)
	}
	if ps[0].contentType != "application/x-www-form-urlencoded" {
		t.Errorf("content type %q", ps[0].contentType)
	}
	form, _ := url.ParseQuery(ps[0].body)
	want := url.Values{"ENV": {"dev & test"}, "DRY": {"false"}, "NOTES": {"a\nb"}}
	if form.Encode() != want.Encode() {
		t.Errorf("form = %v, want %v", form, want)
	}
	// The parameters are read with the tree the spec names, from the number.
	var asked bool
	for _, s := range *got {
		if s.method == "GET" && s.path == deployJob+"/3/api/json" &&
			strings.Contains(mustUnescape(s.query), "actions[parameters[_class,name,value]]") {
			asked = true
		}
	}
	if !asked {
		t.Errorf("parameters never read: %+v", *got)
	}
}

func mustUnescape(s string) string {
	u, _ := url.QueryUnescape(s)
	return u
}

func TestRebuildWithoutParametersPostsToBuildWithNoBody(t *testing.T) {
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		switch {
		case m == "GET" && p == deployJob+"/lastBuild/api/json":
			return answer{200, buildDoc(5, false), ""}
		case m == "GET" && p == deployJob+"/5/api/json":
			return answer{200, `{"actions":[{},{"causes":[]}]}`, ""}
		case m == "POST" && p == deployJob+"/build":
			return answer{201, "", "/queue/item/9/"}
		}
		return answer{404, "", ""}
	})
	ctx := context.Background()
	// 0 is the last build, and the parameters are read from its number.
	plan, err := w.PlanRebuild(ctx, ci.JobPath{"team-folder", "deploy-one"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Build.Number != 5 || len(plan.Params) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	q, err := w.Rebuild(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(q.QueueURL, "/queue/item/9/") || !strings.HasPrefix(q.QueueURL, "https://") {
		t.Errorf("a relative Location is resolved against the server: %q", q.QueueURL)
	}
	ps := posts(*got)
	if len(ps) != 1 || ps[0].body != "" || ps[0].contentType != "" {
		t.Fatalf("posts = %+v", ps)
	}
}

// A parameter Jenkins does not hand back as the value that ran is refused by
// name and type, every one of them, and nothing is sent: a rebuild that
// silently dropped one would run with the job's default instead.
func TestRebuildRefusesEveryParameterThatDoesNotRoundTrip(t *testing.T) {
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		if m == "GET" && p == deployJob+"/3/api/json" {
			return answer{200, `{"number":3,"building":false,"actions":[{"parameters":[` +
				`{"_class":"hudson.model.StringParameterValue","name":"OK","value":"x"},` +
				`{"_class":"hudson.model.PasswordParameterValue","name":"SECRET"},` +
				`{"_class":"hudson.model.FileParameterValue","name":"UPLOAD"},` +
				`{"_class":"com.cloudbees.plugins.credentials.CredentialsParameterValue","name":"CRED","value":"id"},` +
				`{"_class":"hudson.model.RunParameterValue","name":"UPSTREAM","value":"x#1"},` +
				`{"_class":"hudson.model.StringParameterValue","name":"NULLED","value":null},` +
				`{"_class":"hudson.model.BooleanParameterValue","name":"WRONG","value":"yes"}]}]}`, ""}
		}
		return answer{404, "", ""}
	})
	_, err := w.PlanRebuild(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 3)
	if !errors.Is(err, ci.ErrNotRoundTrippable) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		`"SECRET" is a "hudson.model.PasswordParameterValue"`,
		`"UPLOAD" is a "hudson.model.FileParameterValue"`,
		`"CRED" is a "com.cloudbees.plugins.credentials.CredentialsParameterValue"`,
		`"UPSTREAM" is a "hudson.model.RunParameterValue"`,
		`"NULLED" is a "hudson.model.StringParameterValue": Jenkins returned no value`,
		`"WRONG" is a "hudson.model.BooleanParameterValue": its value is not a bool`,
		"never substitutes a default",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, `"OK"`) {
		t.Errorf("a parameter that round-trips is named:\n%s", msg)
	}
	if len(posts(*got)) != 0 {
		t.Errorf("a refused rebuild sent %+v", posts(*got))
	}
}

// A branch's "/" is encoded once, as the reads encode it.
func TestAbortPostsToTheBuildsStopAndTakesJenkinsRedirect(t *testing.T) {
	const branch = "/job/team-folder/job/repo-one.commit.check/job/feature%252FKEY-1-x"
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		if m == "POST" && p == branch+"/12/stop" {
			return answer{302, "", "."}
		}
		return answer{404, "", ""}
	})
	ok, err := w.Abort(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check", "feature/KEY-1-x"}, 12)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if ps := posts(*got); len(ps) != 1 || ps[0].body != "" {
		t.Fatalf("posts = %+v", ps)
	}
	if len(*got) != 1 {
		t.Errorf("the redirect was followed: %+v", *got)
	}
}

func TestAbortReportsARedirectOffThisServer(t *testing.T) {
	w, _, _ := writeRig(t, false, func(m, p string) answer {
		return answer{302, "", "https://sso.example.invalid/login"}
	})
	_, err := w.Abort(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 4)
	if err == nil || !strings.Contains(err.Error(), "sso.example.invalid") || !strings.Contains(err.Error(), "may still be running") {
		t.Fatalf("err = %v", err)
	}
}

// A 403 naming a crumb is surfaced in Jenkins' own words, and no crumb is
// fetched or retried: exactly one request reaches the server.
func TestACrumbRefusalIsSurfacedNotRetried(t *testing.T) {
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		return answer{403, "<html><head><title>Error 403 No valid crumb was included in the request</title></head></html>", ""}
	})
	_, err := w.Abort(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 4)
	if err == nil || !strings.Contains(err.Error(), `"Error 403 No valid crumb was included in the request"`) {
		t.Fatalf("err = %v", err)
	}
	if len(*got) != 1 {
		t.Errorf("requests = %+v", *got)
	}
}

// Anything but 201 to a build request leaves the outcome unknown, and says
// so rather than reporting a queue item that may not exist.
func TestRebuildReportsAnUnexpectedAnswer(t *testing.T) {
	w, _, _ := writeRig(t, false, func(m, p string) answer {
		if m == "POST" {
			return answer{200, "<html>login</html>", ""}
		}
		return answer{404, "", ""}
	})
	plan := &ci.RebuildPlan{Build: ci.Build{Job: ci.JobPath{"team-folder", "deploy-one"}, Number: 3}}
	_, err := w.Rebuild(context.Background(), plan)
	if err == nil || !strings.Contains(err.Error(), "answered 200 with an HTML page") || !strings.Contains(err.Error(), "may have taken effect") {
		t.Fatalf("err = %v", err)
	}
}

func TestADryRunSendsNothing(t *testing.T) {
	w, got, _ := writeRig(t, true, func(m, p string) answer { return answer{500, "", ""} })
	plan := &ci.RebuildPlan{Build: ci.Build{Job: ci.JobPath{"team-folder", "deploy-one"}, Number: 3},
		Params: []ci.Param{{Name: "A", Value: "1"}}}
	if q, err := w.Rebuild(context.Background(), plan); q != nil || err != nil {
		t.Fatalf("q=%v err=%v", q, err)
	}
	if ok, err := w.Abort(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 3); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if len(*got) != 0 {
		t.Errorf("a dry run reached the server: %+v", *got)
	}
}

func TestAMissingBuildIsTyped(t *testing.T) {
	w, _, _ := writeRig(t, false, func(m, p string) answer { return answer{404, "", ""} })
	if _, err := w.Abort(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 3); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("abort: %v", err)
	}
	if _, err := w.PlanRebuild(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 3); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("plan: %v", err)
	}
}
