package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Outcome is what detection decided about a product at a host.
type Outcome string

const (
	// Found is a deployment the answers decide: Detection.Contract names it.
	Found Outcome = "found"
	// Ask is a host that answered, but not so as to decide: for Jira and
	// Confluence the person says which deployment (--deployment cloud|dc);
	// for a code host, which has one contract, whether to connect anyway.
	Ask Outcome = "ask"
	// Absent is the host saying no: no such product at this address.
	Absent Outcome = "absent"
	// NotAPI is something other than the API answering in its place: a web
	// page under a 200, or a redirect to another host -- a sign-in portal, a
	// VPN that is down.
	NotAPI Outcome = "not-api"
	// Unreachable is no answer at all.
	Unreachable Outcome = "unreachable"
	// Unsupported is an address naming something no contract covers:
	// GitHub Enterprise Server, Bitbucket Cloud. Refused before any request.
	Unsupported Outcome = "unsupported"
)

// Probe is one request detection sent and what came back, as `antler setup
// detect --json` prints it. It carries the shape of the answer and never its
// content: Body is json, html, empty or other; Redirect is "", same-host or
// other-host, never where it pointed (a login page's Location carries
// session state in its query); Keys are a JSON object's top-level keys in
// the server's order, never a value.
type Probe struct {
	Path        string   `json:"path"`
	Status      int      `json:"status"`
	ContentType string   `json:"contentType"`
	Body        string   `json:"body"`
	Redirect    string   `json:"redirect"`
	Keys        []string `json:"keys"`
	Error       string   `json:"error,omitempty"`
}

// Detection is detection's verdict on one product at one host.
type Detection struct {
	Product Product `json:"product"`
	Host    string  `json:"host"`
	Outcome Outcome `json:"outcome"`
	// Deployment and Contract are set for Found alone: cloud, dc or saas,
	// and the contract that deployment is held to.
	Deployment string `json:"deployment"`
	Contract   string `json:"contract"`
	// Why is the evidence, in a sentence. It quotes no server text but the
	// constants the classifier reads.
	Why string `json:"why"`
	// ConfluenceOnSite is Jira found on Atlassian Cloud with Confluence
	// answering on the same site. setup add reports it and adds nothing for
	// it: a product nobody named is never added.
	ConfluenceOnSite bool    `json:"confluenceOnSite"`
	Probes           []Probe `json:"probes"`
}

// Prober asks one host one path, without a credential: internal/cli adapts
// transport.Anonymous's Probe to it, and a test answers from the measurement.
type Prober interface {
	Probe(ctx context.Context, host, path string) (transport.ProbeAnswer, error)
}

// The paths detection asks, each measured (tests/fixtures/setup-detect).
// Jira's serverInfo is v2 because Data Center has no v3.
const (
	pathServerInfo = "/rest/api/2/serverInfo"
	pathWikiSpace  = "/wiki/rest/api/space?limit=1"
	pathSpace      = "/rest/api/space?limit=1"
	pathAppProps   = "/rest/api/1.0/application-properties"
	pathMeta       = "/meta"
	pathVersion    = "/api/v4/version"
	pathWhoAmI     = "/whoAmI/api/json"
)

// Detect asks host the questions that tell p's deployment apart, in A6's
// order, and stops once the answers decide. The person has named the product
// (A1); detection decides only the deployment, and that the product answers.
//
// Everywhere: no answer is Unreachable; a web page under a 2xx, or a redirect
// to another host, is NotAPI and is never read as a deployment; a 404 from
// the probe that decides is Absent; anything else is Ask, never a guess.
func Detect(ctx context.Context, p Product, host string, pr Prober) Detection {
	r := &detection{ctx: ctx, pr: pr, d: Detection{Product: p, Host: host, Probes: []Probe{}}}
	switch p {
	case Jira:
		r.jira()
	case Confluence:
		r.confluence()
	case Bitbucket:
		r.bitbucket()
	case GitHub:
		r.github()
	case GitLab:
		r.gitlab()
	case Jenkins:
		r.jenkins()
	case Actions:
		r.decide(Unsupported, whyActions)
	default:
		r.decide(Unsupported, fmt.Sprintf("%q is not a product antler setup connects", p))
	}
	return r.d
}

type detection struct {
	ctx context.Context
	pr  Prober
	d   Detection
}

// answer is a recorded probe with its body read as a JSON object when it is
// one, for the classifier to read a constant from.
type answer struct {
	Probe
	obj map[string]json.RawMessage
}

func (a answer) json() bool { return a.Body == "json" }

// has is whether a JSON object body carries key: a 200 counts only in the
// shape the product was measured giving, so a gateway that answers every path
// with the same object is not every product.
func (a answer) has(key string) bool {
	_, ok := a.obj[key]
	return ok
}

// str is a top-level string field of a JSON object body, "" otherwise.
func (a answer) str(key string) string {
	var s string
	if raw, ok := a.obj[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// shape is how an answer is named in a Why: its status and what came back,
// never what it said.
func (a answer) shape() string {
	out := fmt.Sprintf("HTTP %d", a.Status)
	switch {
	case a.Redirect == "same-host":
		return out + ", a redirect on the same host"
	case a.Body == "json":
		return out + " in JSON"
	case a.Body == "html":
		return out + " with a web page"
	case a.Body == "empty":
		return out + " with no body"
	}
	return out
}

func (r *detection) decide(o Outcome, why string) {
	r.d.Outcome, r.d.Why = o, why
}

func (r *detection) found(contract, why string) {
	r.d.Outcome, r.d.Contract, r.d.Deployment, r.d.Why = Found, contract, deploymentOf(contract), why
}

// send asks one path and records it, deciding nothing.
func (r *detection) send(path string) (answer, error) {
	pb := Probe{Path: path, Keys: []string{}}
	ans, err := r.pr.Probe(r.ctx, r.d.Host, path)
	if err != nil {
		pb.Error = err.Error()
		r.d.Probes = append(r.d.Probes, pb)
		return answer{Probe: pb}, err
	}
	pb.Status, pb.ContentType = ans.Status, ans.ContentType
	var obj map[string]json.RawMessage
	pb.Body, pb.Keys, obj = readBody(ans)
	pb.Redirect = redirectOf(ans, r.d.Host)
	r.d.Probes = append(r.d.Probes, pb)
	return answer{Probe: pb, obj: obj}, nil
}

// ask is send, deciding the detection when the answer rules every product
// out: no answer, or something other than an API answering. ok is false once
// it has decided.
func (r *detection) ask(path string) (a answer, ok bool) {
	a, err := r.send(path)
	switch {
	case err != nil:
		r.decide(Unreachable, err.Error())
		return a, false
	case a.Redirect == "other-host":
		r.decide(NotAPI, fmt.Sprintf("%s redirected to another host, as a sign-in page in front of the server does", path))
		return a, false
	case a.Status/100 == 2 && a.Body == "html":
		r.decide(NotAPI, fmt.Sprintf("%s answered HTTP %d with a web page, not the API", path, a.Status))
		return a, false
	}
	return a, true
}

// undecided is the Why for an answer no rule reads.
func undecided(path string, a answer) string {
	return fmt.Sprintf("%s answered %s, which says neither", path, a.shape())
}

func (r *detection) absent(path string, a answer, what string) {
	r.decide(Absent, fmt.Sprintf("%s answered %s: the host says it has no %s", path, a.shape(), what))
}

// jira reads serverInfo: Cloud answers it anonymously with its deployment
// type; Data Center with anonymous access off refuses it in JSON (measured),
// and with anonymous access on names itself (documented).
func (r *detection) jira() {
	a, ok := r.ask(pathServerInfo)
	if !ok {
		return
	}
	switch {
	case a.Status == 404:
		r.absent(pathServerInfo, a, "Jira API")
	case a.json() && a.Status == 200:
		switch dt := a.str("deploymentType"); dt {
		case "Cloud":
			r.found("jira-cloud", "serverInfo answered without signing in, with deploymentType Cloud")
			r.confluenceOnSite()
		case "Server", "DataCenter":
			r.found("jira-dc-11", "serverInfo answered without signing in, with deploymentType "+dt)
		default:
			r.decide(Ask, "serverInfo answered without signing in, but with no deploymentType antler knows")
		}
	case a.json() && (a.Status == 401 || a.Status == 403):
		// The disagreement the fallback question is for: Cloud answered this
		// path anonymously when measured, so a refusal on a Cloud address is
		// something nobody measured, and a guess either way could be wrong.
		if strings.HasSuffix(r.d.Host, ".atlassian.net") {
			r.decide(Ask, fmt.Sprintf("serverInfo refused an anonymous read (HTTP %d), as Jira Data Center does, "+
				"but this is an Atlassian Cloud address, where Jira answers it", a.Status))
			return
		}
		r.found("jira-dc-11", fmt.Sprintf("serverInfo refused an anonymous read in JSON (HTTP %d), as Jira Data Center "+
			"does with anonymous access off; Atlassian Cloud answers it", a.Status))
	default:
		r.decide(Ask, undecided(pathServerInfo, a))
	}
}

// confluenceOnSite asks a Jira Cloud site whether Confluence answers under
// /wiki too. It records the probe and decides nothing: Jira is found either
// way.
func (r *detection) confluenceOnSite() {
	a, err := r.send(pathWikiSpace)
	r.d.ConfluenceOnSite = err == nil && a.json() && ((a.Status == 200 && a.has("results")) || a.Status == 401)
}

// confluence asks /wiki first, where Cloud serves the API (200 measured now,
// 401 in the 2026-09-21 measurement); then serverInfo, which rules a Jira
// out; then /rest/api, where Data Center serves it (401 measured 2026-12-01).
func (r *detection) confluence() {
	a, ok := r.ask(pathWikiSpace)
	if !ok {
		return
	}
	if a.json() && ((a.Status == 200 && a.has("results")) || a.Status == 401) {
		r.found("confluence-cloud", fmt.Sprintf("Confluence's API answered under /wiki (%s), where Atlassian Cloud serves it", a.shape()))
		return
	}
	si, ok := r.ask(pathServerInfo)
	if !ok {
		return
	}
	if si.json() {
		switch {
		case si.Status == 200 && si.str("deploymentType") == "Cloud":
			r.decide(Absent, "this is an Atlassian Cloud site with no Confluence on it: /wiki has no Confluence API, and Jira's serverInfo says Cloud")
			return
		case si.Status == 200 || si.Status == 401 || si.Status == 403:
			r.decide(Absent, fmt.Sprintf("a Jira answers here (serverInfo, %s), not Confluence", si.shape()))
			return
		}
	}
	sp, ok := r.ask(pathSpace)
	if !ok {
		return
	}
	switch {
	case sp.json() && ((sp.Status == 200 && sp.has("results")) || sp.Status == 401 || sp.Status == 403):
		r.found("confluence-dc-10", fmt.Sprintf("Confluence's API answered at /rest/api (%s), where Data Center serves it, and no Jira answers here", sp.shape()))
	case sp.Status == 404:
		r.absent(pathSpace, sp, "Confluence API")
	default:
		r.decide(Ask, undecided(pathSpace, sp))
	}
}

func (r *detection) bitbucket() {
	if isBitbucketCloud(r.d.Host) {
		r.decide(Unsupported, whyBitbucketCloud)
		return
	}
	a, ok := r.ask(pathAppProps)
	if !ok {
		return
	}
	switch {
	case a.json() && a.Status == 200 && a.str("displayName") == "Bitbucket":
		r.found("bitbucket-dc-10", "application-properties answered without signing in, with displayName Bitbucket")
	case a.Status == 404:
		r.absent(pathAppProps, a, "Bitbucket API")
	default:
		r.decide(Ask, undecided(pathAppProps, a))
	}
}

func (r *detection) github() {
	if r.d.Host != GitHubHost {
		r.decide(Unsupported, whyGitHubEnterprise)
		return
	}
	a, ok := r.ask(pathMeta)
	if !ok {
		return
	}
	switch {
	case a.json() && a.Status == 200:
		r.found("github-saas-v3", "/meta answered without signing in, as github.com does")
	case a.Status == 404:
		r.absent(pathMeta, a, "GitHub API")
	default:
		r.decide(Ask, undecided(pathMeta, a))
	}
}

// gitlab reads /api/v4/version, which gitlab.com refuses anonymously in
// GitLab's own JSON error, {"message": ...} (measured), and which a server
// that allows it answers with its version (documented).
func (r *detection) gitlab() {
	a, ok := r.ask(pathVersion)
	if !ok {
		return
	}
	switch {
	case a.json() && ((a.Status == 200 && a.has("version")) || ((a.Status == 401 || a.Status == 403) && a.has("message"))):
		r.found("gitlab-saas-v4", fmt.Sprintf("/api/v4/version answered %s, as GitLab does", a.shape()))
	case a.Status == 404:
		r.absent(pathVersion, a, "GitLab API")
	default:
		r.decide(Ask, undecided(pathVersion, a))
	}
}

// whyActions is Actions' Unsupported: it is a role GitHub fills at GitHub's
// own host, so there is no address to ask and nothing is sent.
const whyActions = "GitHub Actions has no address of its own: it is connected beside GitHub (antler setup add <name> --github --actions)"

// jenkins reads /whoAmI/api/json, which answers anonymously even with
// anonymous read off (measured on a Jenkins behind a sign-in realm), and
// names itself by _class. A body shape alone cannot decide: ci.jenkins.io sits
// behind an Apache that answers every /api/json path with a static {}
// (measured), so that host lands on Ask rather than being guessed either way.
func (r *detection) jenkins() {
	a, ok := r.ask(pathWhoAmI)
	if !ok {
		return
	}
	switch {
	case a.json() && a.Status == 200 && a.str("_class") == "hudson.security.WhoAmI":
		r.found("jenkins-2", "/whoAmI/api/json answered without signing in, with Jenkins' WhoAmI class")
	case a.Status == 404:
		r.absent(pathWhoAmI, a, "Jenkins")
	default:
		r.decide(Ask, undecided(pathWhoAmI, a))
	}
}

// readBody names what a body is and, for a JSON object, its top-level keys in
// the server's order and their raw values.
//
// JSON is read from the shape and, when the body was cut at the probe's cap,
// from the content type: GitHub's /meta lists every address range it owns, and
// a body cut mid-list is still GitHub's JSON. The keys are those read before
// the cut.
func readBody(ans transport.ProbeAnswer) (body string, keys []string, obj map[string]json.RawMessage) {
	keys = []string{}
	t := bytes.TrimSpace(ans.Body)
	switch {
	case len(t) == 0:
		return "empty", keys, nil
	case looksLikeHTML(t):
		return "html", keys, nil
	case t[0] != '{' && t[0] != '[':
		return "other", keys, nil
	case !json.Valid(t) && !strings.Contains(strings.ToLower(ans.ContentType), "json"):
		return "other", keys, nil
	}
	if t[0] == '{' {
		keys, obj = objectKeys(t)
	}
	return "json", keys, obj
}

func looksLikeHTML(t []byte) bool {
	l := bytes.ToLower(t[:min(len(t), 16)])
	return bytes.HasPrefix(l, []byte("<!doctype")) || bytes.HasPrefix(l, []byte("<html"))
}

// objectKeys walks a JSON object's top level, keeping the key order the
// decoder into a map would lose, and stops quietly where the body was cut.
func objectKeys(raw []byte) ([]string, map[string]json.RawMessage) {
	keys := []string{}
	obj := map[string]json.RawMessage{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return keys, obj
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			break
		}
		k, ok := kt.(string)
		if !ok {
			break
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			break
		}
		if _, seen := obj[k]; !seen {
			keys = append(keys, k)
		}
		obj[k] = v
	}
	return keys, obj
}

// redirectOf is "" for an answer that is not a redirect, else whether it
// points at host or away from it. A Location that cannot be read is treated
// as pointing away, which can only ever make a host less trusted.
func redirectOf(ans transport.ProbeAnswer, host string) string {
	if ans.Status < 300 || ans.Status >= 400 {
		return ""
	}
	if ans.Location == "" {
		return "same-host"
	}
	u, err := url.Parse(ans.Location)
	if err != nil {
		return "other-host"
	}
	if u.Host == "" {
		return "same-host"
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if p := u.Port(); p != "" && p != "443" && p != "80" {
		h = net.JoinHostPort(h, p)
	}
	if h == host {
		return "same-host"
	}
	return "other-host"
}

// Phrase is the verdict as a person reads it, after "<product> at <host>: ".
func (d Detection) Phrase() string {
	switch d.Outcome {
	case Found:
		return deploymentWords(d) + " (" + d.Contract + ")"
	case Ask:
		if d.Product.SingleContract() {
			return fmt.Sprintf("could not confirm %s answers there; antler setup add connects it without asking", d.Product.Name())
		}
		return "could not tell; antler setup add takes --deployment cloud or --deployment dc"
	case Absent:
		return fmt.Sprintf("no %s answers at %s", d.Product.Name(), d.Host)
	case NotAPI:
		// A VPN only where the hint would ask about one: in front of
		// github.com it is a proxy, never a VPN that is down.
		if transport.BehindAVPN(ProbeTarget(d.Host)) {
			return "can't reach the server's API (a sign-in page or a VPN may be in the way)"
		}
		return "can't reach the server's API (a sign-in page or a proxy may be in the way)"
	case Unreachable:
		// The transport's hint, as a clause: "is the VPN up?" for a
		// company's own server, the network for a service on the internet.
		h := strings.TrimSuffix(transport.NetworkHint(ProbeTarget(d.Host)), ".")
		return "no answer (" + strings.ToLower(h[:1]) + h[1:] + ")"
	case Unsupported:
		return "not supported"
	}
	return string(d.Outcome)
}

func deploymentWords(d Detection) string {
	switch d.Contract {
	case "jira-cloud", "confluence-cloud":
		return "Atlassian Cloud"
	case "github-saas-v3":
		return "GitHub.com"
	case "gitlab-saas-v4":
		if d.Host == GitLabComHost {
			return "gitlab.com"
		}
		return "GitLab"
	}
	return "your company's own server"
}
