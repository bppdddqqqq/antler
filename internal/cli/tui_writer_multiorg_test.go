package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

const publicPRsSection = `{"title":"Public PRs","role":"code","from":"public"}`

// Carry 1 and ruling 9, the CLI half: public's writer prints public's target
// line in the bytes the modal shows, and its execute half reaches public's
// host and nothing else.
func TestATUIWriteOnAnotherOrganisationsRowReachesOnlyThatHost(t *testing.T) {
	t.Chdir(cliBoardClone(t, boardProjectDoc(`"public"`, publicPRsSection)))
	env, srv, _ := multiorgEnvWith(t, "", nil)
	opts := captureTUI(t, env)
	pub := opts.Orgs["public"]
	w, buf, err := pub.NewWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.CommentPR(context.Background(), forge.ParseRepoRef("public/antler"), "1", forge.CommentIntent{Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), publicTarget+"\n") || !strings.Contains(buf.String(), "api.github.public.example") {
		t.Fatalf("the preview does not name public's host:\n%s", buf)
	}
	for _, p := range srv.paths {
		if !strings.HasPrefix(p, "GET ") {
			t.Fatalf("a preview sent %s", p) // a read the adapter makes first is fine; a mutation is not
		}
	}
	w, _, err = pub.NewWriter(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.CommentPR(context.Background(), forge.ParseRepoRef("public/antler"), "1", forge.CommentIntent{Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	if srv.requestsTo("api.github.public.example") == 0 || srv.requestsTo("gitlab.inhouse.example") != 0 {
		t.Fatalf("the write went to %v", srv.hosts)
	}
}

// The issues half of the same carry: the issue writer public's entry builds
// carries public's target line on its gate, and the acting organisation's
// carries none. Neither gate is Env.gate's, so each has to be told.
func TestATUIIssueWriteForAnotherOrganisationsEntryNamesItsTarget(t *testing.T) {
	t.Chdir(cliBoardClone(t, boardProjectDoc(`"public"`, publicReportsSection)))
	env, _, _ := multiorgEnvWith(t, "", nil)
	opts := captureTUI(t, env)
	pub, ok := opts.Orgs["public"]
	if !ok {
		t.Fatal("no options for public's from section")
	}
	iw, _, err := pub.NewIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := iw.(tuiIssueWriter).gate.Target; got != publicTarget {
		t.Fatalf("public's issue gate target = %q, want %q", got, publicTarget)
	}
	iw, _, err = opts.NewIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := iw.(tuiIssueWriter).gate.Target; got != "" {
		t.Fatalf("the primary's issue gate target = %q", got)
	}
}

// Carry 2, and review focus 6's write half (pre-flight F16): one board, a
// from:inhouse section, narrowed to public. The root acts as public and names
// it; inhouse, the primary, names nothing. Both gates print their lines in
// write.Confirm, inside NewWriter, before any adapter call.
func TestATUIWriteUnderANarrowingForNamesItsTarget(t *testing.T) {
	t.Chdir(cliBoardClone(t, boardProjectDoc(`"public"`, `{"title":"Primary PRs","role":"code","from":"inhouse"}`)))
	env, _, _ := multiorgEnvWith(t, "public", nil)
	opts := captureTUI(t, env)
	_, buf, err := opts.NewWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), publicTarget+"\n") {
		t.Fatalf("the narrowed root's gate does not name public:\n%s", buf)
	}
	iw, _, err := opts.NewIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := iw.(tuiIssueWriter).gate.Target; got != publicTarget {
		t.Fatalf("the narrowed root's issue gate target = %q", got)
	}
	inhouse, ok := opts.Orgs["inhouse"]
	if !ok {
		t.Fatal("no options for the primary's from section")
	}
	_, buf, err = inhouse.NewWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "target:") || !strings.Contains(buf.String(), "the modal is this write's confirmation.") {
		t.Fatalf("the primary's gate printed a target, or nothing at all:\n%s", buf)
	}
}

func TestATUIWriteInASingleOrganisationPrintsNoTargetLine(t *testing.T) {
	t.Chdir(cliBoardClone(t, `{"schema":"3.4","name":"solo","organisations":{"primary":"inhouse"},"settings":{"gitlab":{"repos":["inhouse/app"]}}}`))
	env, _, _ := multiorgEnvWith(t, "", nil)
	opts := captureTUI(t, env)
	_, buf, err := opts.NewWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "target:") || !strings.Contains(buf.String(), "the modal is this write's confirmation.") {
		t.Fatalf("one organisation's gate printed:\n%s", buf)
	}
	iw, _, err := opts.NewIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if got := iw.(tuiIssueWriter).gate.Target; got != "" {
		t.Fatalf("one organisation's issue gate target = %q", got)
	}
}

// Building another organisation's options prints nothing: bbOneRepo says its
// pick on stderr when a checkout's origin beats the list's order, and for an
// organisation a board merely reads, that line would land on the primary
// screen before the alt screen opens. The pick itself is still made -- Repo
// feeds the commands a row hands over.
func TestBuildingAnotherOrganisationsTUIOptionsWritesNothingToStderr(t *testing.T) {
	doc := `{"schema":"3.4","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},` +
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler","public/site"]}},` +
		`"tui":{"sections":[` + publicPRsSection + `]}}`
	t.Chdir(cliBoardClone(t, doc))
	env, _, _ := multiorgEnvWith(t, "", nil)
	var stderr strings.Builder
	env.Stderr = &stderr
	env.checkoutOrigin = func() string { return "https://github.public.example/public/site.git" }
	opts := captureTUI(t, env)
	pub, ok := opts.Orgs["public"]
	if !ok {
		t.Fatal("no options for public")
	}
	if got := pub.Repo.String(); got != "public/site" {
		t.Fatalf("public's Repo = %q, want the checkout's public/site", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("building public's options wrote to stderr:\n%s", stderr.String())
	}
}
