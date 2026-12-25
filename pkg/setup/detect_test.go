package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fixtureProber answers from tests/fixtures/setup-detect/answers.json, the
// sanitised measurement the classifier is written from (D4: measured before
// it is trusted). A request the measurement does not hold fails the test:
// the classifier asking something nobody measured is the finding.
type fixtureProber struct {
	t       *testing.T
	answers map[[2]string]transport.ProbeAnswer
	asked   []string
}

func (f *fixtureProber) Probe(_ context.Context, host, path string) (transport.ProbeAnswer, error) {
	f.t.Helper()
	f.asked = append(f.asked, host+path)
	a, ok := f.answers[[2]string{host, path}]
	if !ok {
		f.t.Fatalf("the classifier asked %s%s, which the measurement does not hold", host, path)
	}
	return a, nil
}

// measured is answers.json as the classifier's tests read it: each answer
// keyed by its example hostname -- the part of the fixture's "hosts" value
// before the first colon -- and its path.
func measured(t *testing.T) map[[2]string]transport.ProbeAnswer {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "setup-detect", "answers.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hosts   map[string]string `json:"hosts"`
		Answers []struct {
			Host        string          `json:"host"`
			Path        string          `json:"path"`
			Status      int             `json:"status"`
			ContentType string          `json:"contentType"`
			Location    string          `json:"location"`
			Body        string          `json:"body"`
			JSON        json.RawMessage `json:"json"`
			Text        string          `json:"text"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[[2]string]transport.ProbeAnswer{}
	for _, a := range doc.Answers {
		name, _, _ := strings.Cut(doc.Hosts[a.Host], ":")
		if name == "" {
			t.Fatalf("answer for %q names a host the fixture does not list", a.Host)
		}
		ans := transport.ProbeAnswer{Status: a.Status, ContentType: a.ContentType, Location: a.Location}
		switch a.Body {
		case "json":
			ans.Body = a.JSON
		case "html":
			ans.Body = []byte(a.Text)
		}
		out[[2]string{name, a.Path}] = ans
	}
	return out
}

func TestTheClassifierReadsTheMeasuredAnswers(t *testing.T) {
	answers := measured(t)
	for _, c := range []struct {
		product    Product
		host       string
		outcome    Outcome
		contract   string
		deployment string
		onSite     bool
	}{
		{Jira, "example.atlassian.net", Found, "jira-cloud", "cloud", true},
		{Jira, "jira.example.com", Found, "jira-dc-11", "dc", false},
		{Jira, "confluence.example.com", Absent, "", "", false},
		{Jira, "bitbucket.example.com", Absent, "", "", false},
		{Confluence, "example.atlassian.net", Found, "confluence-cloud", "cloud", false},
		{Confluence, "confluence.example.com", Found, "confluence-dc-10", "dc", false},
		{Confluence, "jira.example.com", Absent, "", "", false},
		{Bitbucket, "bitbucket.example.com", Found, "bitbucket-dc-10", "dc", false},
		{GitHub, "api.github.com", Found, "github-saas-v3", "saas", false},
		{GitLab, "gitlab.com", Found, "gitlab-saas-v4", "saas", false},
		// ci.jenkins.io's Apache answers every /api/json path with a static
		// {}, so no body there can name Jenkins: it is asked, not guessed.
		{Jenkins, "jenkins.example.com", Found, "jenkins-2", "dc", false},
		{Jenkins, "ci.jenkins.io", Ask, "", "", false},
	} {
		pr := &fixtureProber{t: t, answers: answers}
		d := Detect(context.Background(), c.product, c.host, pr)
		if d.Outcome != c.outcome || d.Contract != c.contract || d.Deployment != c.deployment || d.ConfluenceOnSite != c.onSite {
			t.Errorf("%s at %s: %s %q %q onSite=%v (%s); want %s %q %q onSite=%v",
				c.product, c.host, d.Outcome, d.Contract, d.Deployment, d.ConfluenceOnSite, d.Why,
				c.outcome, c.contract, c.deployment, c.onSite)
		}
		if d.Product != c.product || d.Host != c.host || d.Why == "" {
			t.Errorf("%s at %s: detection says %s at %s, why %q", c.product, c.host, d.Product, d.Host, d.Why)
		}
		if len(d.Probes) != len(pr.asked) {
			t.Errorf("%s at %s: %d probes recorded for %d requests", c.product, c.host, len(d.Probes), len(pr.asked))
		}
		for _, p := range d.Probes {
			if p.Keys == nil {
				t.Errorf("%s at %s: %s has null keys; the document promises []", c.product, c.host, p.Path)
			}
			// Keys are names, never values: a value is the server's text,
			// and the probe output is no place to repeat it.
			for _, k := range p.Keys {
				switch k {
				case "Cloud", "RUNNING", "Bitbucket", "DataCenter":
					t.Errorf("%s at %s: %s lists a value as a key: %q", c.product, c.host, p.Path, k)
				}
			}
		}
	}
}

// One serverInfo body's keys, in the server's order.
func TestAProbeListsTheTopLevelKeysInOrder(t *testing.T) {
	pr := &fixtureProber{t: t, answers: measured(t)}
	d := Detect(context.Background(), Jira, "jira.example.com", pr)
	if len(d.Probes) != 1 {
		t.Fatalf("probes %+v", d.Probes)
	}
	p := d.Probes[0]
	if strings.Join(p.Keys, ",") != "message,status-code,sub-code" || p.Body != "json" || p.Status != 401 {
		t.Fatalf("probe %+v", p)
	}
}

// synthetic answers one host's paths as given, and fails on any other.
type synthetic struct {
	t       *testing.T
	answers map[string]transport.ProbeAnswer
	err     error
}

func (s synthetic) Probe(_ context.Context, host, path string) (transport.ProbeAnswer, error) {
	s.t.Helper()
	if s.err != nil {
		return transport.ProbeAnswer{}, s.err
	}
	a, ok := s.answers[path]
	if !ok {
		s.t.Fatalf("asked %s%s, which this test does not answer", host, path)
	}
	return a, nil
}

func jsonAnswer(status int, body string) transport.ProbeAnswer {
	return transport.ProbeAnswer{Status: status, ContentType: "application/json", Body: []byte(body)}
}

// Review Focus 2: a sign-in portal, a VPN that is down, a path the server does
// not serve -- none of them is a deployment.
func TestHTMLAndForeignRedirectsAreNotAnAPI(t *testing.T) {
	const si = "/rest/api/2/serverInfo"
	for _, c := range []struct {
		name string
		ans  transport.ProbeAnswer
		want Outcome
	}{
		{"200 html", transport.ProbeAnswer{Status: 200, ContentType: "text/html", Body: []byte("<!DOCTYPE html><html>sign in</html>")}, NotAPI},
		{"302 to another host", transport.ProbeAnswer{Status: 302, Location: "https://sso.example.invalid/login"}, NotAPI},
		{"404 html", transport.ProbeAnswer{Status: 404, ContentType: "text/html", Body: []byte("<!DOCTYPE html><html>no</html>")}, Absent},
		{"302 on the same host", transport.ProbeAnswer{Status: 302, Location: "/login.jsp?permissionViolation=true"}, Ask},
		{"302 to the same host, absolute", transport.ProbeAnswer{Status: 302, Location: "https://jira.example.com/login.jsp"}, Ask},
	} {
		d := Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{si: c.ans}})
		if d.Outcome != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, d.Outcome, d.Why, c.want)
		}
		if d.Contract != "" || d.Deployment != "" {
			t.Errorf("%s: an undecided detection names %q %q", c.name, d.Contract, d.Deployment)
		}
	}
	d := Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, err: errors.New("host unreachable: jira.example.com. Is the VPN up?")})
	if d.Outcome != Unreachable || !strings.Contains(d.Why, "Is the VPN up?") {
		t.Errorf("a prober error: %s (%s), want unreachable", d.Outcome, d.Why)
	}
	if len(d.Probes) != 1 || d.Probes[0].Error == "" || d.Probes[0].Keys == nil {
		t.Errorf("the unanswered probe is not recorded: %+v", d.Probes)
	}
	// The redirect is classified, never repeated: a Location pointing at a
	// login page carries session state in its query.
	d = Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{
		si: {Status: 302, Location: "https://sso.example.invalid/login?state=SECRETSTATE"}}})
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "SECRETSTATE") || strings.Contains(string(raw), "sso.example.invalid") {
		t.Errorf("the detection repeats where the redirect pointed: %s", raw)
	}
	if d.Probes[0].Redirect != "other-host" {
		t.Errorf("redirect %q", d.Probes[0].Redirect)
	}
}

// Cloud answers serverInfo anonymously; Data Center with anonymous access off
// refuses it. On an Atlassian Cloud address the refusal is the disagreement
// the fallback question is for, not a guess.
func TestA401OnAnAtlassianCloudHostIsAsked(t *testing.T) {
	ans := map[string]transport.ProbeAnswer{"/rest/api/2/serverInfo": jsonAnswer(401, `{"message":"no"}`)}
	d := Detect(context.Background(), Jira, "example.atlassian.net", synthetic{t: t, answers: ans})
	if d.Outcome != Ask {
		t.Errorf("on example.atlassian.net: %s (%s), want ask", d.Outcome, d.Why)
	}
	d = Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, answers: ans})
	if d.Outcome != Found || d.Contract != "jira-dc-11" {
		t.Errorf("on jira.example.com: %s %q (%s)", d.Outcome, d.Contract, d.Why)
	}
}

// Documented, not measured: a Data Center that allows anonymous access says
// which it is.
func TestAnAnonymousDataCenterIsDataCenter(t *testing.T) {
	for _, dt := range []string{"DataCenter", "Server"} {
		ans := map[string]transport.ProbeAnswer{"/rest/api/2/serverInfo": jsonAnswer(200, `{"deploymentType":"`+dt+`"}`)}
		d := Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, answers: ans})
		if d.Outcome != Found || d.Contract != "jira-dc-11" || d.Deployment != "dc" {
			t.Errorf("%s: %s %q (%s)", dt, d.Outcome, d.Contract, d.Why)
		}
	}
	// A deploymentType nobody knows is not guessed at.
	ans := map[string]transport.ProbeAnswer{"/rest/api/2/serverInfo": jsonAnswer(200, `{"deploymentType":"Elsewhere"}`)}
	if d := Detect(context.Background(), Jira, "jira.example.com", synthetic{t: t, answers: ans}); d.Outcome != Ask {
		t.Errorf("an unknown deploymentType: %s (%s)", d.Outcome, d.Why)
	}
}

func TestACloudSiteWithoutConfluenceIsAbsent(t *testing.T) {
	ans := map[string]transport.ProbeAnswer{
		"/wiki/rest/api/space?limit=1": jsonAnswer(404, `{"message":"not found"}`),
		"/rest/api/2/serverInfo":       jsonAnswer(200, `{"deploymentType":"Cloud"}`),
	}
	d := Detect(context.Background(), Confluence, "example.atlassian.net", synthetic{t: t, answers: ans})
	if d.Outcome != Absent || !strings.Contains(d.Why, "no Confluence") {
		t.Errorf("%s (%s), want absent naming no Confluence", d.Outcome, d.Why)
	}
}

// A gateway that answers every path with an empty JSON object is not every
// product: a 200 counts only in the shape the product was measured giving.
func TestACatchAllJSONAnswerIsNotAProduct(t *testing.T) {
	ok := jsonAnswer(200, `{}`)
	conf := Detect(context.Background(), Confluence, "wiki.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{
		"/wiki/rest/api/space?limit=1": ok, "/rest/api/2/serverInfo": ok, "/rest/api/space?limit=1": ok,
	}})
	if conf.Outcome == Found {
		t.Errorf("Confluence: %s %q (%s)", conf.Outcome, conf.Contract, conf.Why)
	}
	gl := Detect(context.Background(), GitLab, "gitlab.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{
		"/api/v4/version": ok,
	}})
	if gl.Outcome == Found {
		t.Errorf("GitLab: %s %q (%s)", gl.Outcome, gl.Contract, gl.Why)
	}
	// A self-hosted GitLab that lets anybody read its version is GitLab.
	gl = Detect(context.Background(), GitLab, "gitlab.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{
		"/api/v4/version": jsonAnswer(200, `{"version":"17.0.0","revision":"x"}`),
	}})
	if gl.Outcome != Found {
		t.Errorf("GitLab with a version: %s (%s)", gl.Outcome, gl.Why)
	}
}

// The code hosts that cannot be connected are refused by name, before any
// request: there is nothing to ask a host no contract covers.
func TestAnUnsupportedCodeHostIsRefusedWithoutARequest(t *testing.T) {
	never := synthetic{t: t, answers: map[string]transport.ProbeAnswer{}}
	for _, c := range []struct {
		p    Product
		host string
	}{{GitHub, "ghe.example.com"}, {Bitbucket, "bitbucket.org"}, {Bitbucket, "api.bitbucket.org"}} {
		d := Detect(context.Background(), c.p, c.host, never)
		if d.Outcome != Unsupported || len(d.Probes) != 0 {
			t.Errorf("%s at %s: %s with %d probes", c.p, c.host, d.Outcome, len(d.Probes))
		}
	}
}

// Every contract the classifier can name is one the contract table holds, so
// a detected source is one antler can open.
func TestEveryContractTheClassifierNamesIsRegistered(t *testing.T) {
	for _, p := range Products {
		for _, dep := range []string{"cloud", "dc", ""} {
			id, err := ContractFor(p, dep)
			if err != nil {
				if !p.CodeHost() && dep == "" {
					continue // Jira and Confluence need a deployment
				}
				t.Errorf("ContractFor(%s, %q): %v", p, dep, err)
				continue
			}
			c, ok := client.ContractByID(id)
			if !ok {
				t.Errorf("ContractFor(%s, %q) = %q, which the contract table does not hold", p, dep, id)
				continue
			}
			if c.Kind != string(p) {
				t.Errorf("ContractFor(%s, %q) = %q, a %s contract", p, dep, id, c.Kind)
			}
		}
	}
	if _, err := ContractFor(Jira, "saas"); err == nil {
		t.Error("a Jira deployment of saas was accepted")
	}
}

// What a person reads first.
func TestThePhraseSaysWhatWasFound(t *testing.T) {
	for _, c := range []struct {
		d    Detection
		want string
	}{
		{Detection{Product: Jira, Host: "example.atlassian.net", Outcome: Found, Contract: "jira-cloud"}, "Atlassian Cloud (jira-cloud)"},
		{Detection{Product: Jira, Host: "jira.example.com", Outcome: Found, Contract: "jira-dc-11"}, "your company's own server (jira-dc-11)"},
		{Detection{Product: GitHub, Host: GitHubHost, Outcome: Found, Contract: "github-saas-v3"}, "GitHub.com (github-saas-v3)"},
		{Detection{Product: Jira, Host: "x", Outcome: Ask}, "could not tell; antler setup add takes --deployment cloud or --deployment dc"},
		{Detection{Product: Jenkins, Host: "ci.jenkins.io", Outcome: Ask}, "could not confirm Jenkins answers there; antler setup add connects it without asking"},
		{Detection{Product: Jira, Host: "jira.example.com", Outcome: Absent}, "no Jira answers at jira.example.com"},
		// No answer is a VPN question for a company's own server and not for
		// a service on the internet (E5).
		{Detection{Product: Jira, Host: "jira.example.com", Outcome: Unreachable}, "no answer (is the VPN up?)"},
		{Detection{Product: Jira, Host: "example.atlassian.net", Outcome: Unreachable}, "no answer (check your network connection, or the host's status page)"},
		{Detection{Product: GitHub, Host: GitHubHost, Outcome: Unreachable}, "no answer (check your network connection, or the host's status page)"},
		{Detection{Product: GitLab, Host: GitLabComHost, Outcome: Unreachable}, "no answer (check your network connection, or the host's status page)"},
		{Detection{Product: GitLab, Host: "gitlab.example.com", Outcome: Unreachable}, "no answer (is the VPN up?)"},
		{Detection{Product: Jira, Host: "jira.example.com", Outcome: NotAPI}, "can't reach the server's API (a sign-in page or a VPN may be in the way)"},
		{Detection{Product: GitHub, Host: GitHubHost, Outcome: NotAPI}, "can't reach the server's API (a sign-in page or a proxy may be in the way)"},
	} {
		if got := c.d.Phrase(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.d, got, c.want)
		}
	}
}

// The anonymous probe goes out on what can be told of a host before anything
// answered, so the transport's own "unreachable" text fits the host too.
func TestAProbeTargetCarriesWhatTheHostSays(t *testing.T) {
	for _, c := range []struct {
		host, deployment string
		public           bool
	}{
		{GitHubHost, "saas", true},
		{GitLabComHost, "saas", true},
		{"example.atlassian.net", "cloud", false},
		{"jira.example.com", "", false},
	} {
		got := ProbeTarget(c.host)
		if got.Host != c.host || got.Deployment != c.deployment || got.Public != c.public || got.CredentialKey != "" {
			t.Errorf("ProbeTarget(%q) = %+v, want deployment %q public %v and no credential", c.host, got, c.deployment, c.public)
		}
	}
}

// A Jenkins that does not serve whoAmI is saying there is none: Absent, as
// every other classifier's 404.
func TestAJenkinsThatSaysNotFoundIsAbsent(t *testing.T) {
	d := Detect(context.Background(), Jenkins, "jenkins.example.com", synthetic{t: t, answers: map[string]transport.ProbeAnswer{
		"/whoAmI/api/json": jsonAnswer(404, `{"message":"not found"}`)}})
	if d.Outcome != Absent || d.Contract != "" {
		t.Errorf("%s %q (%s), want absent", d.Outcome, d.Contract, d.Why)
	}
}

// GitHub Actions is the same host as GitHub, so there is no address to ask:
// nothing is sent.
func TestActionsHasNothingToDetect(t *testing.T) {
	pr := &fixtureProber{t: t, answers: map[[2]string]transport.ProbeAnswer{}}
	d := Detect(context.Background(), Actions, "api.github.com", pr)
	if d.Outcome != Unsupported || len(pr.asked) != 0 || len(d.Probes) != 0 {
		t.Errorf("%s, %d requests (%s), want unsupported and none", d.Outcome, len(pr.asked), d.Why)
	}
	if !strings.Contains(d.Why, "antler setup add <name> --github --actions") {
		t.Errorf("why %q does not say how Actions is connected", d.Why)
	}
}
